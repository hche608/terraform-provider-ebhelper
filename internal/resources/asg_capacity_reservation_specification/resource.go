// Package asg_capacity_reservation_specification implements the
// ebhelper_asg_capacity_reservation_specification resource which configures EC2
// Capacity Reservation preferences and targets on EB-managed Auto Scaling Groups.
package asg_capacity_reservation_specification

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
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
	_ resource.Resource                   = &Resource{}
	_ resource.ResourceWithConfigure      = &Resource{}
	_ resource.ResourceWithImportState    = &Resource{}
	_ resource.ResourceWithValidateConfig = &Resource{}
)

type Resource struct {
	clients *awsclient.Clients
}

func NewResource() resource.Resource {
	return &Resource{}
}

func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_asg_capacity_reservation_specification"
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Configures the EC2 Capacity Reservation specification on an EB-managed Auto Scaling Group.",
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
			"capacity_reservation_preference": schema.StringAttribute{
				Description: "Capacity Reservation preference (`capacity-reservations-only`, `capacity-reservations-first`, `none`, or `default`).",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("capacity-reservations-only", "capacity-reservations-first", "none", "default"),
				},
			},
			"capacity_reservation_ids": schema.SetAttribute{
				Description: "Set of Capacity Reservation IDs to target. Only valid with `capacity-reservations-only` or `capacity-reservations-first`.",
				Optional:    true,
				ElementType: types.StringType,
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(1),
				},
			},
			"capacity_reservation_resource_group_arns": schema.SetAttribute{
				Description: "Set of Capacity Reservation resource group ARNs to target. Only valid with `capacity-reservations-only` or `capacity-reservations-first`.",
				Optional:    true,
				ElementType: types.StringType,
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(1),
				},
			},
		},
	}
}

func (r *Resource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config ASGCapacityReservationSpecificationModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if config.CapacityReservationPreference.IsNull() || config.CapacityReservationPreference.IsUnknown() {
		return
	}

	pref := config.CapacityReservationPreference.ValueString()
	if pref != "none" && pref != "default" {
		return
	}

	if !config.CapacityReservationIDs.IsNull() && !config.CapacityReservationIDs.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			path.Root("capacity_reservation_ids"),
			"Invalid Capacity Reservation target",
			fmt.Sprintf("capacity_reservation_ids cannot be set when capacity_reservation_preference is %q.", pref),
		)
	}
	if !config.CapacityReservationResourceGroupARNs.IsNull() && !config.CapacityReservationResourceGroupARNs.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			path.Root("capacity_reservation_resource_group_arns"),
			"Invalid Capacity Reservation target",
			fmt.Sprintf("capacity_reservation_resource_group_arns cannot be set when capacity_reservation_preference is %q.", pref),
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
	var plan ASGCapacityReservationSpecificationModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := plan.ASGName.ValueString()
	spec, errMsg := r.buildSpec(ctx, &plan)
	if errMsg != "" {
		resp.Diagnostics.AddError("Invalid Capacity Reservation target", errMsg)
		return
	}

	if _, err := r.clients.AutoScaling.UpdateAutoScalingGroup(ctx, &autoscaling.UpdateAutoScalingGroupInput{
		AutoScalingGroupName:             aws.String(asgName),
		CapacityReservationSpecification: spec,
	}); err != nil {
		resp.Diagnostics.AddError(
			"Failed to update ASG capacity reservation specification",
			fmt.Sprintf("[ebhelper_asg_capacity_reservation_specification] create failed for ASG %q: %s", asgName, err.Error()),
		)
		return
	}

	plan.ID = types.StringValue(asgName)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ASGCapacityReservationSpecificationModel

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
			fmt.Sprintf("[ebhelper_asg_capacity_reservation_specification] read failed for ASG %q: %s", asgName, err.Error()),
		)
		return
	}

	if len(output.AutoScalingGroups) == 0 {
		resp.State.RemoveResource(ctx)
		return
	}

	asg := output.AutoScalingGroups[0]
	pref := "default"
	if asg.CapacityReservationSpecification != nil && asg.CapacityReservationSpecification.CapacityReservationPreference != "" {
		pref = string(asg.CapacityReservationSpecification.CapacityReservationPreference)
	}
	state.CapacityReservationPreference = types.StringValue(pref)

	state.CapacityReservationIDs = types.SetNull(types.StringType)
	state.CapacityReservationResourceGroupARNs = types.SetNull(types.StringType)
	if asg.CapacityReservationSpecification != nil && asg.CapacityReservationSpecification.CapacityReservationTarget != nil {
		tgt := asg.CapacityReservationSpecification.CapacityReservationTarget
		if len(tgt.CapacityReservationIds) > 0 {
			s, diags := types.SetValueFrom(ctx, types.StringType, tgt.CapacityReservationIds)
			resp.Diagnostics.Append(diags...)
			state.CapacityReservationIDs = s
		}
		if len(tgt.CapacityReservationResourceGroupArns) > 0 {
			s, diags := types.SetValueFrom(ctx, types.StringType, tgt.CapacityReservationResourceGroupArns)
			resp.Diagnostics.Append(diags...)
			state.CapacityReservationResourceGroupARNs = s
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan ASGCapacityReservationSpecificationModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := plan.ASGName.ValueString()
	spec, errMsg := r.buildSpec(ctx, &plan)
	if errMsg != "" {
		resp.Diagnostics.AddError("Invalid Capacity Reservation target", errMsg)
		return
	}

	if _, err := r.clients.AutoScaling.UpdateAutoScalingGroup(ctx, &autoscaling.UpdateAutoScalingGroupInput{
		AutoScalingGroupName:             aws.String(asgName),
		CapacityReservationSpecification: spec,
	}); err != nil {
		resp.Diagnostics.AddError(
			"Failed to update ASG capacity reservation specification",
			fmt.Sprintf("[ebhelper_asg_capacity_reservation_specification] update failed for ASG %q: %s", asgName, err.Error()),
		)
		return
	}

	plan.ID = types.StringValue(asgName)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ASGCapacityReservationSpecificationModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := state.ASGName.ValueString()

	if _, err := r.clients.AutoScaling.UpdateAutoScalingGroup(ctx, &autoscaling.UpdateAutoScalingGroupInput{
		AutoScalingGroupName: aws.String(asgName),
		CapacityReservationSpecification: &asgtypes.CapacityReservationSpecification{
			CapacityReservationPreference: asgtypes.CapacityReservationPreferenceDefault,
		},
	}); err != nil && !awsclient.IsASGNotFound(err) {
		resp.Diagnostics.AddError(
			"Failed to reset ASG capacity reservation specification",
			fmt.Sprintf("[ebhelper_asg_capacity_reservation_specification] delete failed for ASG %q: %s", asgName, err.Error()),
		)
	}
}

func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("asg_name"), req.ID)...)
}

func (r *Resource) buildSpec(ctx context.Context, m *ASGCapacityReservationSpecificationModel) (*asgtypes.CapacityReservationSpecification, string) {
	spec := &asgtypes.CapacityReservationSpecification{
		CapacityReservationPreference: asgtypes.CapacityReservationPreference(m.CapacityReservationPreference.ValueString()),
	}

	hasIDs := !m.CapacityReservationIDs.IsNull() && !m.CapacityReservationIDs.IsUnknown()
	hasARNs := !m.CapacityReservationResourceGroupARNs.IsNull() && !m.CapacityReservationResourceGroupARNs.IsUnknown()
	if !hasIDs && !hasARNs {
		return spec, ""
	}

	tgt := &asgtypes.CapacityReservationTarget{}
	if hasIDs {
		var ids []string
		if diags := m.CapacityReservationIDs.ElementsAs(ctx, &ids, false); diags.HasError() {
			return nil, "failed to read capacity_reservation_ids"
		}
		tgt.CapacityReservationIds = ids
	}
	if hasARNs {
		var arns []string
		if diags := m.CapacityReservationResourceGroupARNs.ElementsAs(ctx, &arns, false); diags.HasError() {
			return nil, "failed to read capacity_reservation_resource_group_arns"
		}
		tgt.CapacityReservationResourceGroupArns = arns
	}
	spec.CapacityReservationTarget = tgt
	return spec, ""
}
