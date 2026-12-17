// Package asg_suspended_processes implements the ebhelper_asg_suspended_processes resource
// which suspends specific scaling processes on EB-managed Auto Scaling Groups.
package asg_suspended_processes

import (
	"context"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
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
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
)

var validProcesses = []string{
	"Launch",
	"Terminate",
	"AddToLoadBalancer",
	"AlarmNotification",
	"AZRebalance",
	"HealthCheck",
	"InstanceRefresh",
	"ReplaceUnhealthy",
	"ScheduledActions",
}

type Resource struct {
	clients *awsclient.Clients
}

func NewResource() resource.Resource {
	return &Resource{}
}

func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_asg_suspended_processes"
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Suspends specified scaling processes on an EB-managed Auto Scaling Group.",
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
			"processes": schema.SetAttribute{
				Description: "Set of Auto Scaling processes to suspend.",
				Required:    true,
				ElementType: types.StringType,
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(1),
					setvalidator.ValueStringsAre(stringvalidator.OneOf(validProcesses...)),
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
	var plan ASGSuspendedProcessesModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := plan.ASGName.ValueString()

	var procs []string
	resp.Diagnostics.Append(plan.Processes.ElementsAs(ctx, &procs, false)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if len(procs) > 0 {
		if _, err := r.clients.AutoScaling.SuspendProcesses(ctx, &autoscaling.SuspendProcessesInput{
			AutoScalingGroupName: aws.String(asgName),
			ScalingProcesses:     procs,
		}); err != nil {
			resp.Diagnostics.AddError(
				"Failed to suspend ASG processes",
				fmt.Sprintf("[ebhelper_asg_suspended_processes] create failed for ASG %q: %s", asgName, err.Error()),
			)
			return
		}
	}

	plan.ID = types.StringValue(asgName)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ASGSuspendedProcessesModel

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
			fmt.Sprintf("[ebhelper_asg_suspended_processes] read failed for ASG %q: %s", asgName, err.Error()),
		)
		return
	}

	if len(output.AutoScalingGroups) == 0 {
		resp.State.RemoveResource(ctx)
		return
	}

	asg := output.AutoScalingGroups[0]
	suspended := make(map[string]bool, len(asg.SuspendedProcesses))
	allSuspended := make([]string, 0, len(asg.SuspendedProcesses))
	for _, sp := range asg.SuspendedProcesses {
		name := aws.ToString(sp.ProcessName)
		if name != "" {
			suspended[name] = true
			allSuspended = append(allSuspended, name)
		}
	}

	var tracked []string
	if state.Processes.IsNull() {
		// ImportState: populate all currently suspended processes.
		if len(allSuspended) == 0 {
			resp.State.RemoveResource(ctx)
			return
		}
		tracked = allSuspended
	} else {
		var configured []string
		resp.Diagnostics.Append(state.Processes.ElementsAs(ctx, &configured, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
		for _, p := range configured {
			if suspended[p] {
				tracked = append(tracked, p)
			}
		}
	}

	procsSet, diags := types.SetValueFrom(ctx, types.StringType, tracked)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	state.Processes = procsSet

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ASGSuspendedProcessesModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := plan.ASGName.ValueString()

	var oldProcs, newProcs []string
	resp.Diagnostics.Append(state.Processes.ElementsAs(ctx, &oldProcs, false)...)
	resp.Diagnostics.Append(plan.Processes.ElementsAs(ctx, &newProcs, false)...)
	if resp.Diagnostics.HasError() {
		return
	}

	toResume := diffStrings(oldProcs, newProcs)
	toSuspend := diffStrings(newProcs, oldProcs)

	// Guard empty slices: ResumeProcesses/SuspendProcesses treat empty as ALL.
	if len(toResume) > 0 {
		if _, err := r.clients.AutoScaling.ResumeProcesses(ctx, &autoscaling.ResumeProcessesInput{
			AutoScalingGroupName: aws.String(asgName),
			ScalingProcesses:     toResume,
		}); err != nil {
			resp.Diagnostics.AddError(
				"Failed to resume ASG processes",
				fmt.Sprintf("[ebhelper_asg_suspended_processes] update failed for ASG %q: %s", asgName, err.Error()),
			)
			return
		}
	}

	if len(toSuspend) > 0 {
		if _, err := r.clients.AutoScaling.SuspendProcesses(ctx, &autoscaling.SuspendProcessesInput{
			AutoScalingGroupName: aws.String(asgName),
			ScalingProcesses:     toSuspend,
		}); err != nil {
			resp.Diagnostics.AddError(
				"Failed to suspend ASG processes",
				fmt.Sprintf("[ebhelper_asg_suspended_processes] update failed for ASG %q: %s", asgName, err.Error()),
			)
			return
		}
	}

	plan.ID = types.StringValue(asgName)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ASGSuspendedProcessesModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := state.ASGName.ValueString()

	var procs []string
	resp.Diagnostics.Append(state.Processes.ElementsAs(ctx, &procs, false)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if len(procs) == 0 {
		return
	}

	if _, err := r.clients.AutoScaling.ResumeProcesses(ctx, &autoscaling.ResumeProcessesInput{
		AutoScalingGroupName: aws.String(asgName),
		ScalingProcesses:     procs,
	}); err != nil && !awsclient.IsASGNotFound(err) {
		resp.Diagnostics.AddError(
			"Failed to resume ASG processes",
			fmt.Sprintf("[ebhelper_asg_suspended_processes] delete failed for ASG %q: %s", asgName, err.Error()),
		)
	}
}

func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("asg_name"), req.ID)...)
}

func diffStrings(a, b []string) []string {
	var out []string
	for _, item := range a {
		if !slices.Contains(b, item) {
			out = append(out, item)
		}
	}
	return out
}
