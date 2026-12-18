// Package target_group_attributes implements the ebhelper_target_group_attributes resource
// which configures attributes on an ELBv2 Target Group managed by Elastic Beanstalk.
package target_group_attributes

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/aws/smithy-go"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
)

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
)

// Resource defines the ebhelper_target_group_attributes resource implementation.
type Resource struct {
	clients *awsclient.Clients
}

// NewResource returns a new ebhelper_target_group_attributes resource instance.
func NewResource() resource.Resource {
	return &Resource{}
}

func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_target_group_attributes"
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Configures attributes on an ELBv2 Target Group managed by Elastic Beanstalk.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Resource identifier (target group ARN).",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"target_group_arn": schema.StringAttribute{
				Description: "ARN of the Target Group to configure. Changing this forces a new resource.",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"attributes": schema.MapAttribute{
				Description: "Map of Target Group attribute key-value pairs to set.",
				Required:    true,
				ElementType: types.StringType,
				Validators: []validator.Map{
					mapvalidator.SizeAtLeast(1),
					mapvalidator.KeysAre(stringvalidator.LengthAtLeast(1)),
				},
			},
		},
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
	var plan TargetGroupAttributesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	tgARN := plan.TargetGroupARN.ValueString()
	resp.Diagnostics.Append(r.applyAttributes(ctx, "create", tgARN, plan.Attributes)...)
	if resp.Diagnostics.HasError() {
		return
	}

	plan.ID = types.StringValue(tgARN)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state TargetGroupAttributesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	tgARN := state.TargetGroupARN.ValueString()

	var configuredAttrs map[string]string
	resp.Diagnostics.Append(state.Attributes.ElementsAs(ctx, &configuredAttrs, false)...)
	if resp.Diagnostics.HasError() {
		return
	}

	output, err := r.clients.ELBv2.DescribeTargetGroupAttributes(ctx, &elasticloadbalancingv2.DescribeTargetGroupAttributesInput{
		TargetGroupArn: aws.String(tgARN),
	})
	if err != nil {
		var notFound *elbv2types.TargetGroupNotFoundException
		var apiErr smithy.APIError
		if errors.As(err, &notFound) || (errors.As(err, &apiErr) && apiErr.ErrorCode() == "TargetGroupNotFound") {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError(
			"Failed to read Target Group attributes",
			fmt.Sprintf("[ebhelper_target_group_attributes] read failed for Target Group %q: %s", tgARN, err.Error()),
		)
		return
	}

	// Only track attributes that are in the config (ignore AWS defaults).
	tracked := make(map[string]string)
	for _, attr := range output.Attributes {
		key := aws.ToString(attr.Key)
		if _, exists := configuredAttrs[key]; exists {
			tracked[key] = aws.ToString(attr.Value)
		}
	}

	attrsValue, diags := types.MapValueFrom(ctx, types.StringType, tracked)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	state.Attributes = attrsValue
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan TargetGroupAttributesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	tgARN := plan.TargetGroupARN.ValueString()
	resp.Diagnostics.Append(r.applyAttributes(ctx, "update", tgARN, plan.Attributes)...)
	if resp.Diagnostics.HasError() {
		return
	}

	plan.ID = types.StringValue(tgARN)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
	// No-op: Target Group defaults vary by protocol and target type, so attributes
	// cannot be generically reset on destroy. Simply remove from state.
}

func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("target_group_arn"), req.ID)...)
}

func (r *Resource) applyAttributes(ctx context.Context, op, tgARN string, attrMap types.Map) diag.Diagnostics {
	var diags diag.Diagnostics
	var attrs map[string]string
	diags.Append(attrMap.ElementsAs(ctx, &attrs, false)...)
	if diags.HasError() {
		return diags
	}

	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	tgAttrs := make([]elbv2types.TargetGroupAttribute, 0, len(attrs))
	for _, k := range keys {
		tgAttrs = append(tgAttrs, elbv2types.TargetGroupAttribute{
			Key:   aws.String(k),
			Value: aws.String(attrs[k]),
		})
	}

	if _, err := r.clients.ELBv2.ModifyTargetGroupAttributes(ctx, &elasticloadbalancingv2.ModifyTargetGroupAttributesInput{
		TargetGroupArn: aws.String(tgARN),
		Attributes:     tgAttrs,
	}); err != nil {
		diags.AddError(
			"Failed to modify Target Group attributes",
			fmt.Sprintf("[ebhelper_target_group_attributes] %s failed for Target Group %q: %s", op, tgARN, err.Error()),
		)
	}
	return diags
}
