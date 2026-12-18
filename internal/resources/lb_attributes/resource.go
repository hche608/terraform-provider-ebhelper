// Package lb_attributes implements the ebhelper_lb_attributes resource (and
// the shared backing implementation for ebhelper_alb_attributes) which
// configures attributes on an ELBv2 Load Balancer managed by Elastic Beanstalk.
package lb_attributes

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

type resourceConfig struct {
	typeSuffix   string
	resourceName string
	label        string
	schemaDesc   string
	lbARNDesc    string
	attrsDesc    string
}

var lbConfig = resourceConfig{
	typeSuffix:   "_lb_attributes",
	resourceName: "ebhelper_lb_attributes",
	label:        "load balancer",
	schemaDesc:   "Configures attributes on an ELBv2 Load Balancer (ALB, NLB, or GWLB) managed by Elastic Beanstalk.",
	lbARNDesc:    "ARN of the ELBv2 Load Balancer (ALB, NLB, or GWLB) to configure.",
	attrsDesc:    "Map of load balancer attribute key-value pairs to set.",
}

var albConfig = resourceConfig{
	typeSuffix:   "_alb_attributes",
	resourceName: "ebhelper_alb_attributes",
	label:        "ALB",
	schemaDesc:   "Configures attributes on an ALB managed by Elastic Beanstalk.",
	lbARNDesc:    "ARN of the Application Load Balancer to configure.",
	attrsDesc:    "Map of ALB attribute key-value pairs to set.",
}

// Resource implements both ebhelper_lb_attributes and ebhelper_alb_attributes.
type Resource struct {
	clients *awsclient.Clients
	cfg     resourceConfig
}

// NewResource returns a new ebhelper_lb_attributes resource.
func NewResource() resource.Resource {
	return &Resource{cfg: lbConfig}
}

// NewALBResource returns a new ebhelper_alb_attributes resource sharing the
// underlying ELBv2 attribute patcher implementation.
func NewALBResource() resource.Resource {
	return &Resource{cfg: albConfig}
}

func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + r.cfg.typeSuffix
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: r.cfg.schemaDesc,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Resource identifier (load balancer ARN).",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"load_balancer_arn": schema.StringAttribute{
				Description: r.cfg.lbARNDesc,
				Required:    true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"attributes": schema.MapAttribute{
				Description: r.cfg.attrsDesc,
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
	var plan LBAttributesModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	r.applyAttributes(ctx, "create", &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state LBAttributesModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	lbARN := state.LoadBalancerARN.ValueString()

	// Get the configured attribute keys from state so we only track those
	var configuredAttrs map[string]string
	resp.Diagnostics.Append(state.Attributes.ElementsAs(ctx, &configuredAttrs, false)...)
	if resp.Diagnostics.HasError() {
		return
	}

	output, err := r.clients.ELBv2.DescribeLoadBalancerAttributes(ctx, &elasticloadbalancingv2.DescribeLoadBalancerAttributesInput{
		LoadBalancerArn: aws.String(lbARN),
	})
	if err != nil {
		var notFound *elbv2types.LoadBalancerNotFoundException
		var apiErr smithy.APIError
		if errors.As(err, &notFound) || (errors.As(err, &apiErr) && apiErr.ErrorCode() == "LoadBalancerNotFound") {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError(
			fmt.Sprintf("Failed to read %s attributes", r.cfg.label),
			fmt.Sprintf("[%s] read failed for %s %q: %s", r.cfg.resourceName, r.cfg.label, lbARN, err.Error()),
		)
		return
	}

	// Only track attributes that are in the config (ignore AWS defaults)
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
	var plan LBAttributesModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	r.applyAttributes(ctx, "update", &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) applyAttributes(ctx context.Context, op string, plan *LBAttributesModel, diags *diag.Diagnostics) {
	lbARN := plan.LoadBalancerARN.ValueString()

	var attrs map[string]string
	diags.Append(plan.Attributes.ElementsAs(ctx, &attrs, false)...)
	if diags.HasError() {
		return
	}

	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	elbAttrs := make([]elbv2types.LoadBalancerAttribute, 0, len(attrs))
	for _, k := range keys {
		elbAttrs = append(elbAttrs, elbv2types.LoadBalancerAttribute{
			Key:   aws.String(k),
			Value: aws.String(attrs[k]),
		})
	}

	_, err := r.clients.ELBv2.ModifyLoadBalancerAttributes(ctx, &elasticloadbalancingv2.ModifyLoadBalancerAttributesInput{
		LoadBalancerArn: aws.String(lbARN),
		Attributes:      elbAttrs,
	})
	if err != nil {
		diags.AddError(
			fmt.Sprintf("Failed to modify %s attributes", r.cfg.label),
			fmt.Sprintf("[%s] %s failed: %s %q: %s", r.cfg.resourceName, op, r.cfg.label, lbARN, err.Error()),
		)
		return
	}

	plan.ID = types.StringValue(lbARN)
}

func (r *Resource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
	// No-op: load balancer attributes can't be "unset" to a known default generically.
	// Simply remove from state.
}

func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("load_balancer_arn"), req.ID)...)
}
