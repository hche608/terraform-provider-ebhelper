// Package listener_attributes implements the ebhelper_listener_attributes resource
// which configures ALPN policy and mutual authentication (mTLS) on an ELBv2 Listener
// managed by Elastic Beanstalk without clobbering certificates or default actions.
package listener_attributes

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/aws/smithy-go"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
)

var (
	_ resource.Resource                   = &Resource{}
	_ resource.ResourceWithConfigure      = &Resource{}
	_ resource.ResourceWithImportState    = &Resource{}
	_ resource.ResourceWithValidateConfig = &Resource{}
)

// Resource defines the ebhelper_listener_attributes resource implementation.
type Resource struct {
	clients *awsclient.Clients
}

// NewResource returns a new ebhelper_listener_attributes resource instance.
func NewResource() resource.Resource {
	return &Resource{}
}

func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_listener_attributes"
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Configures ALPN policy and mutual authentication (mTLS) on an ELBv2 Listener managed by Elastic Beanstalk.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Resource identifier (listener ARN).",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"listener_arn": schema.StringAttribute{
				Description: "ARN of the ELBv2 Listener to configure. Changing this forces a new resource.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"alpn_policy": schema.StringAttribute{
				Description: "ALPN policy for TLS listeners (HTTP1Only, HTTP2Only, HTTP2Optional, HTTP2Preferred, or None).",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("HTTP1Only", "HTTP2Only", "HTTP2Optional", "HTTP2Preferred", "None"),
				},
			},
			"mutual_authentication": schema.SingleNestedAttribute{
				Description: "Mutual authentication (mTLS) configuration for HTTPS or TLS listeners.",
				Optional:    true,
				Attributes: map[string]schema.Attribute{
					"mode": schema.StringAttribute{
						Description: "Client certificate handling method (off, passthrough, or verify).",
						Required:    true,
						Validators: []validator.String{
							stringvalidator.OneOf("off", "passthrough", "verify"),
						},
					},
					"trust_store_arn": schema.StringAttribute{
						Description: "ARN of the trust store. Required when mode is verify.",
						Optional:    true,
					},
					"advertise_trust_store_ca_names": schema.StringAttribute{
						Description: "Whether trust store CA certificate names are advertised (on or off). Only valid when mode is verify.",
						Optional:    true,
						Validators: []validator.String{
							stringvalidator.OneOf("on", "off"),
						},
					},
					"ignore_client_certificate_expiry": schema.BoolAttribute{
						Description: "Whether expired client certificates are ignored. Only valid when mode is verify.",
						Optional:    true,
					},
				},
			},
		},
	}
}

func (r *Resource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var alpnPolicy types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("alpn_policy"), &alpnPolicy)...)
	var maObj types.Object
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("mutual_authentication"), &maObj)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if alpnPolicy.IsNull() && maObj.IsNull() {
		resp.Diagnostics.AddError(
			"Missing listener attribute",
			"[ebhelper_listener_attributes] at least one of alpn_policy or mutual_authentication must be specified.",
		)
		return
	}

	if maObj.IsNull() || maObj.IsUnknown() {
		return
	}

	var ma MutualAuthenticationModel
	resp.Diagnostics.Append(maObj.As(ctx, &ma, basetypes.ObjectAsOptions{})...)
	if resp.Diagnostics.HasError() || ma.Mode.IsNull() || ma.Mode.IsUnknown() {
		return
	}

	maPath := path.Root("mutual_authentication")
	mode := ma.Mode.ValueString()
	if mode == "verify" {
		if ma.TrustStoreARN.IsNull() || (!ma.TrustStoreARN.IsUnknown() && ma.TrustStoreARN.ValueString() == "") {
			resp.Diagnostics.AddAttributeError(
				maPath.AtName("trust_store_arn"),
				"Missing trust_store_arn",
				"[ebhelper_listener_attributes] trust_store_arn must be non-empty when mutual_authentication.mode is \"verify\".",
			)
		}
		return
	}

	// mode is "off" or "passthrough"
	if !ma.TrustStoreARN.IsNull() && !ma.TrustStoreARN.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			maPath.AtName("trust_store_arn"),
			"Invalid mutual_authentication attribute",
			fmt.Sprintf("[ebhelper_listener_attributes] trust_store_arn cannot be set when mutual_authentication.mode is %q.", mode),
		)
	}
	if !ma.AdvertiseTrustStoreCaNames.IsNull() && !ma.AdvertiseTrustStoreCaNames.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			maPath.AtName("advertise_trust_store_ca_names"),
			"Invalid mutual_authentication attribute",
			fmt.Sprintf("[ebhelper_listener_attributes] advertise_trust_store_ca_names cannot be set when mutual_authentication.mode is %q.", mode),
		)
	}
	if !ma.IgnoreClientCertificateExpiry.IsNull() && !ma.IgnoreClientCertificateExpiry.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			maPath.AtName("ignore_client_certificate_expiry"),
			"Invalid mutual_authentication attribute",
			fmt.Sprintf("[ebhelper_listener_attributes] ignore_client_certificate_expiry cannot be set when mutual_authentication.mode is %q.", mode),
		)
	}
}

func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	clients, ok := req.ProviderData.(*awsclient.Clients)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			"Expected *awsclient.Clients, got unexpected type.",
		)
		return
	}

	r.clients = clients
}

func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ListenerAttributesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	listenerARN := plan.ListenerARN.ValueString()
	input, _ := buildModifyInput(&plan, nil)
	if _, err := r.clients.ELBv2.ModifyListener(ctx, input); err != nil {
		resp.Diagnostics.AddError(
			"Failed to modify Listener",
			fmt.Sprintf("[ebhelper_listener_attributes] create failed for Listener %q: %s", listenerARN, err.Error()),
		)
		return
	}

	plan.ID = types.StringValue(listenerARN)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ListenerAttributesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	listenerARN := state.ListenerARN.ValueString()
	output, err := r.clients.ELBv2.DescribeListeners(ctx, &elasticloadbalancingv2.DescribeListenersInput{
		ListenerArns: []string{listenerARN},
	})
	if err != nil {
		if isListenerNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError(
			"Failed to read Listener",
			fmt.Sprintf("[ebhelper_listener_attributes] read failed for Listener %q: %s", listenerARN, err.Error()),
		)
		return
	}
	if len(output.Listeners) == 0 {
		resp.State.RemoveResource(ctx)
		return
	}

	listener := output.Listeners[0]
	isImport := state.AlpnPolicy.IsNull() && state.MutualAuthentication == nil

	if !state.AlpnPolicy.IsNull() || (isImport && len(listener.AlpnPolicy) > 0 && listener.AlpnPolicy[0] != "None") {
		if len(listener.AlpnPolicy) > 0 {
			state.AlpnPolicy = types.StringValue(listener.AlpnPolicy[0])
		} else {
			state.AlpnPolicy = types.StringNull()
		}
	}

	maMode := ""
	if listener.MutualAuthentication != nil {
		maMode = aws.ToString(listener.MutualAuthentication.Mode)
	}
	if state.MutualAuthentication != nil || (isImport && maMode != "" && maMode != "off") {
		state.MutualAuthentication = readMutualAuth(listener.MutualAuthentication, state.MutualAuthentication)
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ListenerAttributesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	listenerARN := plan.ListenerARN.ValueString()
	if input, hasChanges := buildModifyInput(&plan, &state); hasChanges {
		if _, err := r.clients.ELBv2.ModifyListener(ctx, input); err != nil {
			resp.Diagnostics.AddError(
				"Failed to modify Listener",
				fmt.Sprintf("[ebhelper_listener_attributes] update failed for Listener %q: %s", listenerARN, err.Error()),
			)
			return
		}
	}

	plan.ID = types.StringValue(listenerARN)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ListenerAttributesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	listenerARN := state.ListenerARN.ValueString()
	input := &elasticloadbalancingv2.ModifyListenerInput{
		ListenerArn: aws.String(listenerARN),
	}
	hasReset := false

	if !state.AlpnPolicy.IsNull() {
		input.AlpnPolicy = []string{"None"}
		hasReset = true
	}
	if state.MutualAuthentication != nil {
		input.MutualAuthentication = &elbv2types.MutualAuthenticationAttributes{
			Mode: aws.String("off"),
		}
		hasReset = true
	}

	if !hasReset {
		return
	}

	if _, err := r.clients.ELBv2.ModifyListener(ctx, input); err != nil {
		if isListenerNotFound(err) {
			return
		}
		resp.Diagnostics.AddError(
			"Failed to reset Listener attributes",
			fmt.Sprintf("[ebhelper_listener_attributes] delete failed for Listener %q: %s", listenerARN, err.Error()),
		)
	}
}

func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("listener_arn"), req.ID)...)
}

// buildModifyInput constructs a non-clobbering ModifyListenerInput with only
// ListenerArn and the managed AlpnPolicy / MutualAuthentication fields.
func buildModifyInput(plan, prior *ListenerAttributesModel) (*elasticloadbalancingv2.ModifyListenerInput, bool) {
	input := &elasticloadbalancingv2.ModifyListenerInput{
		ListenerArn: aws.String(plan.ListenerARN.ValueString()),
	}
	hasChanges := false

	if !plan.AlpnPolicy.IsNull() && !plan.AlpnPolicy.IsUnknown() {
		input.AlpnPolicy = []string{plan.AlpnPolicy.ValueString()}
		hasChanges = true
	} else if prior != nil && !prior.AlpnPolicy.IsNull() {
		input.AlpnPolicy = []string{"None"}
		hasChanges = true
	}

	if plan.MutualAuthentication != nil {
		ma := &elbv2types.MutualAuthenticationAttributes{
			Mode: aws.String(plan.MutualAuthentication.Mode.ValueString()),
		}
		if !plan.MutualAuthentication.TrustStoreARN.IsNull() && !plan.MutualAuthentication.TrustStoreARN.IsUnknown() {
			ma.TrustStoreArn = aws.String(plan.MutualAuthentication.TrustStoreARN.ValueString())
		}
		if !plan.MutualAuthentication.AdvertiseTrustStoreCaNames.IsNull() && !plan.MutualAuthentication.AdvertiseTrustStoreCaNames.IsUnknown() {
			ma.AdvertiseTrustStoreCaNames = elbv2types.AdvertiseTrustStoreCaNamesEnum(plan.MutualAuthentication.AdvertiseTrustStoreCaNames.ValueString())
		} else if prior != nil && prior.MutualAuthentication != nil && !prior.MutualAuthentication.AdvertiseTrustStoreCaNames.IsNull() && plan.MutualAuthentication.Mode.ValueString() == "verify" {
			ma.AdvertiseTrustStoreCaNames = elbv2types.AdvertiseTrustStoreCaNamesEnumOff
		}
		if !plan.MutualAuthentication.IgnoreClientCertificateExpiry.IsNull() && !plan.MutualAuthentication.IgnoreClientCertificateExpiry.IsUnknown() {
			ma.IgnoreClientCertificateExpiry = aws.Bool(plan.MutualAuthentication.IgnoreClientCertificateExpiry.ValueBool())
		} else if prior != nil && prior.MutualAuthentication != nil && !prior.MutualAuthentication.IgnoreClientCertificateExpiry.IsNull() && plan.MutualAuthentication.Mode.ValueString() == "verify" {
			ma.IgnoreClientCertificateExpiry = aws.Bool(false)
		}
		input.MutualAuthentication = ma
		hasChanges = true
	} else if prior != nil && prior.MutualAuthentication != nil {
		input.MutualAuthentication = &elbv2types.MutualAuthenticationAttributes{
			Mode: aws.String("off"),
		}
		hasChanges = true
	}

	return input, hasChanges
}

func readMutualAuth(remote *elbv2types.MutualAuthenticationAttributes, prior *MutualAuthenticationModel) *MutualAuthenticationModel {
	if remote == nil || aws.ToString(remote.Mode) == "" {
		return nil
	}

	out := &MutualAuthenticationModel{
		Mode:                          types.StringValue(aws.ToString(remote.Mode)),
		TrustStoreARN:                 types.StringNull(),
		AdvertiseTrustStoreCaNames:    types.StringNull(),
		IgnoreClientCertificateExpiry: types.BoolNull(),
	}

	if trustARN := aws.ToString(remote.TrustStoreArn); trustARN != "" {
		out.TrustStoreARN = types.StringValue(trustARN)
	}

	// Preserve null for optional sub-fields omitted in prior config/state (or at AWS
	// implicit defaults "off"/false on import) so they do not cause perpetual diffs.
	if remote.AdvertiseTrustStoreCaNames != "" &&
		((prior != nil && !prior.AdvertiseTrustStoreCaNames.IsNull()) ||
			(prior == nil && remote.AdvertiseTrustStoreCaNames != elbv2types.AdvertiseTrustStoreCaNamesEnumOff)) {
		out.AdvertiseTrustStoreCaNames = types.StringValue(string(remote.AdvertiseTrustStoreCaNames))
	}
	if remote.IgnoreClientCertificateExpiry != nil &&
		((prior != nil && !prior.IgnoreClientCertificateExpiry.IsNull()) ||
			(prior == nil && *remote.IgnoreClientCertificateExpiry)) {
		out.IgnoreClientCertificateExpiry = types.BoolValue(*remote.IgnoreClientCertificateExpiry)
	}

	return out
}

func isListenerNotFound(err error) bool {
	var notFound *elbv2types.ListenerNotFoundException
	var apiErr smithy.APIError
	return errors.As(err, &notFound) || (errors.As(err, &apiErr) && apiErr.ErrorCode() == "ListenerNotFound")
}
