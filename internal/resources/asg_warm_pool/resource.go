// Package asg_warm_pool implements the ebhelper_asg_warm_pool resource
// which configures warm pools on EB-managed Auto Scaling Groups.
package asg_warm_pool

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/smithy-go"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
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

var (
	pollInterval      = 2 * time.Second
	createWaitTimeout = 5 * time.Minute
	deleteWaitTimeout = 5 * time.Minute
)

type Resource struct {
	clients *awsclient.Clients
}

func NewResource() resource.Resource {
	return &Resource{}
}

func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_asg_warm_pool"
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Configures a warm pool on an EB-managed Auto Scaling Group.",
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
			"pool_state": schema.StringAttribute{
				Description: "Instance state to transition to after lifecycle actions complete (`Stopped`, `Running`, or `Hibernated`). Defaults to `Stopped`.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString("Stopped"),
				Validators: []validator.String{
					stringvalidator.OneOf("Stopped", "Running", "Hibernated"),
				},
			},
			"min_size": schema.Int64Attribute{
				Description: "Minimum number of instances to maintain in the warm pool. Defaults to `0`.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(0),
				Validators: []validator.Int64{
					int64validator.AtLeast(0),
					int64validator.AtMost(math.MaxInt32),
				},
			},
			"max_group_prepared_capacity": schema.Int64Attribute{
				Description: "Maximum number of instances allowed in the warm pool or in any state except `Terminated` for the ASG. Omit or set to `-1` to clear a previously set value.",
				Optional:    true,
				Validators: []validator.Int64{
					int64validator.AtLeast(-1),
					int64validator.AtMost(math.MaxInt32),
				},
			},
			"reuse_on_scale_in": schema.BoolAttribute{
				Description: "Whether instances in the ASG can be returned to the warm pool on scale-in. Defaults to `false`.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"force_delete": schema.BoolAttribute{
				Description: "Whether destroying this resource force-deletes the warm pool and all its instances. Defaults to `true`.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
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
	var plan ASGWarmPoolModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := plan.ASGName.ValueString()

	// If a prior DeleteWarmPool left the pool in PendingDelete, wait for it to finish before PutWarmPool.
	if err := r.waitUntilWarmPoolGoneIfPendingDelete(ctx, asgName); err != nil {
		resp.Diagnostics.AddError(
			"Failed waiting for previous warm pool deletion",
			fmt.Sprintf("[ebhelper_asg_warm_pool] create failed for ASG %q: %s", asgName, err.Error()),
		)
		return
	}

	input := &autoscaling.PutWarmPoolInput{
		AutoScalingGroupName: aws.String(asgName),
		PoolState:            asgtypes.WarmPoolState(plan.PoolState.ValueString()),
		MinSize:              aws.Int32(int32(plan.MinSize.ValueInt64())),
		InstanceReusePolicy: &asgtypes.InstanceReusePolicy{
			ReuseOnScaleIn: aws.Bool(plan.ReuseOnScaleIn.ValueBool()),
		},
	}
	if !plan.MaxGroupPreparedCapacity.IsNull() && !plan.MaxGroupPreparedCapacity.IsUnknown() {
		input.MaxGroupPreparedCapacity = aws.Int32(int32(plan.MaxGroupPreparedCapacity.ValueInt64()))
	}

	if _, err := r.clients.AutoScaling.PutWarmPool(ctx, input); err != nil {
		resp.Diagnostics.AddError(
			"Failed to create ASG warm pool",
			fmt.Sprintf("[ebhelper_asg_warm_pool] create failed for ASG %q: %s", asgName, err.Error()),
		)
		return
	}

	plan.ID = types.StringValue(asgName)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ASGWarmPoolModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := state.ASGName.ValueString()

	out, err := r.clients.AutoScaling.DescribeWarmPool(ctx, &autoscaling.DescribeWarmPoolInput{
		AutoScalingGroupName: aws.String(asgName),
	})
	if err != nil {
		// Check if the ASG itself is missing; if so remove from state cleanly.
		asgOut, asgErr := r.clients.AutoScaling.DescribeAutoScalingGroups(ctx, &autoscaling.DescribeAutoScalingGroupsInput{
			AutoScalingGroupNames: []string{asgName},
		})
		if asgErr == nil && len(asgOut.AutoScalingGroups) == 0 {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError(
			"Failed to read ASG warm pool",
			fmt.Sprintf("[ebhelper_asg_warm_pool] read failed for ASG %q: %s", asgName, err.Error()),
		)
		return
	}

	wp := out.WarmPoolConfiguration
	if wp == nil || wp.Status == asgtypes.WarmPoolStatusPendingDelete {
		resp.State.RemoveResource(ctx)
		return
	}

	if wp.PoolState != "" {
		state.PoolState = types.StringValue(string(wp.PoolState))
	} else {
		state.PoolState = types.StringValue("Stopped")
	}
	state.MinSize = types.Int64Value(int64(aws.ToInt32(wp.MinSize)))
	if wp.MaxGroupPreparedCapacity != nil {
		state.MaxGroupPreparedCapacity = types.Int64Value(int64(*wp.MaxGroupPreparedCapacity))
	} else if !state.MaxGroupPreparedCapacity.IsNull() && state.MaxGroupPreparedCapacity.ValueInt64() == -1 {
		// AWS clears MaxGroupPreparedCapacity to nil when -1 is sent; preserve -1 to avoid drift.
		state.MaxGroupPreparedCapacity = types.Int64Value(-1)
	} else {
		state.MaxGroupPreparedCapacity = types.Int64Null()
	}
	if wp.InstanceReusePolicy != nil {
		state.ReuseOnScaleIn = types.BoolValue(aws.ToBool(wp.InstanceReusePolicy.ReuseOnScaleIn))
	} else {
		state.ReuseOnScaleIn = types.BoolValue(false)
	}
	if state.ForceDelete.IsNull() {
		state.ForceDelete = types.BoolValue(true)
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ASGWarmPoolModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := plan.ASGName.ValueString()

	input := &autoscaling.PutWarmPoolInput{
		AutoScalingGroupName: aws.String(asgName),
		PoolState:            asgtypes.WarmPoolState(plan.PoolState.ValueString()),
		MinSize:              aws.Int32(int32(plan.MinSize.ValueInt64())),
		InstanceReusePolicy: &asgtypes.InstanceReusePolicy{
			ReuseOnScaleIn: aws.Bool(plan.ReuseOnScaleIn.ValueBool()),
		},
	}
	if !plan.MaxGroupPreparedCapacity.IsNull() && !plan.MaxGroupPreparedCapacity.IsUnknown() {
		input.MaxGroupPreparedCapacity = aws.Int32(int32(plan.MaxGroupPreparedCapacity.ValueInt64()))
	} else if !state.MaxGroupPreparedCapacity.IsNull() {
		// AWS requires -1 to clear a previously set MaxGroupPreparedCapacity.
		input.MaxGroupPreparedCapacity = aws.Int32(-1)
	}

	if _, err := r.clients.AutoScaling.PutWarmPool(ctx, input); err != nil {
		resp.Diagnostics.AddError(
			"Failed to update ASG warm pool",
			fmt.Sprintf("[ebhelper_asg_warm_pool] update failed for ASG %q: %s", asgName, err.Error()),
		)
		return
	}

	plan.ID = types.StringValue(asgName)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ASGWarmPoolModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := state.ASGName.ValueString()
	forceDelete := true
	if !state.ForceDelete.IsNull() {
		forceDelete = state.ForceDelete.ValueBool()
	}

	if _, err := r.clients.AutoScaling.DeleteWarmPool(ctx, &autoscaling.DeleteWarmPoolInput{
		AutoScalingGroupName: aws.String(asgName),
		ForceDelete:          aws.Bool(forceDelete),
	}); err != nil {
		if awsclient.IsASGNotFound(err) {
			return
		}
		resp.Diagnostics.AddError(
			"Failed to delete ASG warm pool",
			fmt.Sprintf("[ebhelper_asg_warm_pool] delete failed for ASG %q: %s", asgName, err.Error()),
		)
		return
	}

	// DeleteWarmPool is async and leaves Status=PendingDelete briefly; wait until completely gone.
	waitCtx, cancel := context.WithTimeout(ctx, deleteWaitTimeout)
	defer cancel()
	if err := r.waitUntilWarmPoolGone(waitCtx, asgName); err != nil {
		resp.Diagnostics.AddError(
			"Failed waiting for ASG warm pool deletion",
			fmt.Sprintf("[ebhelper_asg_warm_pool] delete wait failed for ASG %q: %s", asgName, err.Error()),
		)
	}
}

func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("asg_name"), req.ID)...)
}

func (r *Resource) waitUntilWarmPoolGoneIfPendingDelete(ctx context.Context, asgName string) error {
	out, err := r.clients.AutoScaling.DescribeWarmPool(ctx, &autoscaling.DescribeWarmPoolInput{
		AutoScalingGroupName: aws.String(asgName),
	})
	if err != nil {
		if awsclient.IsASGNotFound(err) {
			return nil
		}
		return err
	}
	if out.WarmPoolConfiguration == nil || out.WarmPoolConfiguration.Status != asgtypes.WarmPoolStatusPendingDelete {
		return nil
	}
	waitCtx, cancel := context.WithTimeout(ctx, createWaitTimeout)
	defer cancel()
	return r.waitUntilWarmPoolGone(waitCtx, asgName)
}

func isTransientWarmPoolPollError(err error) bool {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "Throttling", "ThrottlingException", "RequestLimitExceeded", "ServiceUnavailable", "InternalError":
			return true
		}
	}
	return false
}

func (r *Resource) waitUntilWarmPoolGone(ctx context.Context, asgName string) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		out, err := r.clients.AutoScaling.DescribeWarmPool(ctx, &autoscaling.DescribeWarmPoolInput{
			AutoScalingGroupName: aws.String(asgName),
		})
		if err != nil {
			if awsclient.IsASGNotFound(err) {
				return nil
			}
			if !isTransientWarmPoolPollError(err) {
				return err
			}
		} else if out.WarmPoolConfiguration == nil {
			return nil
		}
		timer := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
