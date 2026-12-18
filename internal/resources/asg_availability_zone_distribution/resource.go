// Package asg_availability_zone_distribution implements the ebhelper_asg_availability_zone_distribution
// resource which configures Availability Zone capacity distribution on EB-managed Auto Scaling Groups.
package asg_availability_zone_distribution

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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

type Resource struct {
	clients *awsclient.Clients
}

func NewResource() resource.Resource {
	return &Resource{}
}

func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_asg_availability_zone_distribution"
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Configures the Availability Zone capacity distribution strategy on an EB-managed Auto Scaling Group.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Resource identifier (ASG name).",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"asg_name": schema.StringAttribute{
				Description: "Name of the Auto Scaling Group to configure.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"capacity_distribution_strategy": schema.StringAttribute{
				Description: "Capacity distribution strategy across Availability Zones (`balanced-only`, `balanced-best-effort`, or `reservations-then-balanced`).",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("balanced-only", "balanced-best-effort", "reservations-then-balanced"),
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
	var plan ASGAvailabilityZoneDistributionModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := plan.ASGName.ValueString()
	strategy := plan.CapacityDistributionStrategy.ValueString()

	if _, err := r.clients.AutoScaling.UpdateAutoScalingGroup(ctx, &autoscaling.UpdateAutoScalingGroupInput{
		AutoScalingGroupName: aws.String(asgName),
		AvailabilityZoneDistribution: &asgtypes.AvailabilityZoneDistribution{
			CapacityDistributionStrategy: asgtypes.CapacityDistributionStrategy(strategy),
		},
	}); err != nil {
		resp.Diagnostics.AddError(
			"Failed to update ASG availability zone distribution",
			fmt.Sprintf("[ebhelper_asg_availability_zone_distribution] create failed for ASG %q: %s", asgName, err.Error()),
		)
		return
	}

	plan.ID = types.StringValue(asgName)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ASGAvailabilityZoneDistributionModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := state.ASGName.ValueString()

	output, err := r.clients.AutoScaling.DescribeAutoScalingGroups(ctx, &autoscaling.DescribeAutoScalingGroupsInput{
		AutoScalingGroupNames: []string{asgName},
	})
	if err != nil {
		resp.Diagnostics.AddError(
			"Failed to read ASG",
			fmt.Sprintf("[ebhelper_asg_availability_zone_distribution] read failed for ASG %q: %s", asgName, err.Error()),
		)
		return
	}

	if len(output.AutoScalingGroups) == 0 {
		resp.State.RemoveResource(ctx)
		return
	}

	asg := output.AutoScalingGroups[0]
	strategy := "balanced-best-effort"
	if asg.AvailabilityZoneDistribution != nil && asg.AvailabilityZoneDistribution.CapacityDistributionStrategy != "" {
		strategy = string(asg.AvailabilityZoneDistribution.CapacityDistributionStrategy)
	}
	state.CapacityDistributionStrategy = types.StringValue(strategy)

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan ASGAvailabilityZoneDistributionModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := plan.ASGName.ValueString()
	strategy := plan.CapacityDistributionStrategy.ValueString()

	if _, err := r.clients.AutoScaling.UpdateAutoScalingGroup(ctx, &autoscaling.UpdateAutoScalingGroupInput{
		AutoScalingGroupName: aws.String(asgName),
		AvailabilityZoneDistribution: &asgtypes.AvailabilityZoneDistribution{
			CapacityDistributionStrategy: asgtypes.CapacityDistributionStrategy(strategy),
		},
	}); err != nil {
		resp.Diagnostics.AddError(
			"Failed to update ASG availability zone distribution",
			fmt.Sprintf("[ebhelper_asg_availability_zone_distribution] update failed for ASG %q: %s", asgName, err.Error()),
		)
		return
	}

	plan.ID = types.StringValue(asgName)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ASGAvailabilityZoneDistributionModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := state.ASGName.ValueString()

	if _, err := r.clients.AutoScaling.UpdateAutoScalingGroup(ctx, &autoscaling.UpdateAutoScalingGroupInput{
		AutoScalingGroupName: aws.String(asgName),
		AvailabilityZoneDistribution: &asgtypes.AvailabilityZoneDistribution{
			CapacityDistributionStrategy: asgtypes.CapacityDistributionStrategyBalancedBestEffort,
		},
	}); err != nil && !awsclient.IsASGNotFound(err) {
		resp.Diagnostics.AddError(
			"Failed to reset ASG availability zone distribution",
			fmt.Sprintf("[ebhelper_asg_availability_zone_distribution] delete failed for ASG %q: %s", asgName, err.Error()),
		)
	}
}

func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("asg_name"), req.ID)...)
}
