// Package asg_metrics_collection implements the ebhelper_asg_metrics_collection resource
// which configures CloudWatch metrics collection on EB-managed Auto Scaling Groups.
package asg_metrics_collection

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

var validMetrics = []string{
	"GroupMinSize",
	"GroupMaxSize",
	"GroupDesiredCapacity",
	"GroupInServiceInstances",
	"GroupPendingInstances",
	"GroupStandbyInstances",
	"GroupTerminatingInstances",
	"GroupTotalInstances",
	"GroupInServiceCapacity",
	"GroupPendingCapacity",
	"GroupStandbyCapacity",
	"GroupTerminatingCapacity",
	"GroupTotalCapacity",
	"WarmPoolDesiredCapacity",
	"WarmPoolWarmedCapacity",
	"WarmPoolPendingCapacity",
	"WarmPoolTerminatingCapacity",
	"WarmPoolTotalCapacity",
	"GroupAndWarmPoolDesiredCapacity",
	"GroupAndWarmPoolTotalCapacity",
}

type Resource struct {
	clients *awsclient.Clients
}

func NewResource() resource.Resource {
	return &Resource{}
}

func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_asg_metrics_collection"
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Configures CloudWatch metrics collection on an EB-managed Auto Scaling Group.",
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
			"granularity": schema.StringAttribute{
				Description: "Frequency at which Amazon EC2 Auto Scaling sends aggregated data to CloudWatch. Defaults to `1Minute`.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString("1Minute"),
				Validators: []validator.String{
					stringvalidator.OneOf("1Minute"),
				},
			},
			"metrics": schema.SetAttribute{
				Description: "Set of Auto Scaling metrics to enable. Omit to enable all metrics.",
				Optional:    true,
				ElementType: types.StringType,
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(1),
					setvalidator.ValueStringsAre(stringvalidator.OneOf(validMetrics...)),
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
	var plan ASGMetricsCollectionModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := plan.ASGName.ValueString()
	granularity := plan.Granularity.ValueString()

	input := &autoscaling.EnableMetricsCollectionInput{
		AutoScalingGroupName: aws.String(asgName),
		Granularity:          aws.String(granularity),
	}

	if !plan.Metrics.IsNull() && !plan.Metrics.IsUnknown() {
		var metrics []string
		resp.Diagnostics.Append(plan.Metrics.ElementsAs(ctx, &metrics, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
		input.Metrics = metrics
	}

	if _, err := r.clients.AutoScaling.EnableMetricsCollection(ctx, input); err != nil {
		resp.Diagnostics.AddError(
			"Failed to enable ASG metrics collection",
			fmt.Sprintf("[ebhelper_asg_metrics_collection] create failed for ASG %q: %s", asgName, err.Error()),
		)
		return
	}

	plan.ID = types.StringValue(asgName)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ASGMetricsCollectionModel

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
			fmt.Sprintf("[ebhelper_asg_metrics_collection] read failed for ASG %q: %s", asgName, err.Error()),
		)
		return
	}

	if len(output.AutoScalingGroups) == 0 {
		resp.State.RemoveResource(ctx)
		return
	}

	asg := output.AutoScalingGroups[0]
	enabledByName := make(map[string]string, len(asg.EnabledMetrics))
	allEnabled := make([]string, 0, len(asg.EnabledMetrics))
	for _, m := range asg.EnabledMetrics {
		name := aws.ToString(m.Metric)
		if name != "" {
			enabledByName[name] = aws.ToString(m.Granularity)
			allEnabled = append(allEnabled, name)
		}
	}

	// After ImportState both Metrics and Granularity are null; populate from AWS.
	if state.Metrics.IsNull() && state.Granularity.IsNull() {
		if len(allEnabled) == 0 {
			resp.State.RemoveResource(ctx)
			return
		}
		gran := enabledByName[allEnabled[0]]
		if gran == "" {
			gran = "1Minute"
		}
		state.Granularity = types.StringValue(gran)
		metricsSet, diags := types.SetValueFrom(ctx, types.StringType, allEnabled)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		state.Metrics = metricsSet
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		return
	}

	// Configured for all metrics (metrics omitted / null).
	if state.Metrics.IsNull() {
		if len(allEnabled) == 0 || len(enabledByName) < len(validMetrics) {
			// All or some metrics were disabled externally; remove from state so Terraform re-enables them without corrupting IsNull().
			resp.State.RemoveResource(ctx)
			return
		}
		if gran := enabledByName[allEnabled[0]]; gran != "" {
			state.Granularity = types.StringValue(gran)
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		return
	}

	// Configured with explicit metrics set: track configured metrics present on ASG.
	var configured []string
	resp.Diagnostics.Append(state.Metrics.ElementsAs(ctx, &configured, false)...)
	if resp.Diagnostics.HasError() {
		return
	}

	matched := make([]string, 0, len(configured))
	for _, name := range configured {
		if gran, ok := enabledByName[name]; ok {
			matched = append(matched, name)
			if gran != "" {
				state.Granularity = types.StringValue(gran)
			}
		}
	}

	if len(matched) == 0 {
		resp.State.RemoveResource(ctx)
		return
	}

	metricsSet, diags := types.SetValueFrom(ctx, types.StringType, matched)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	state.Metrics = metricsSet

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ASGMetricsCollectionModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := plan.ASGName.ValueString()
	granularity := plan.Granularity.ValueString()

	switch {
	case plan.Metrics.IsNull():
		// Transitioning to "all metrics".
		if _, err := r.clients.AutoScaling.EnableMetricsCollection(ctx, &autoscaling.EnableMetricsCollectionInput{
			AutoScalingGroupName: aws.String(asgName),
			Granularity:          aws.String(granularity),
		}); err != nil {
			resp.Diagnostics.AddError(
				"Failed to enable ASG metrics collection",
				fmt.Sprintf("[ebhelper_asg_metrics_collection] update failed for ASG %q: %s", asgName, err.Error()),
			)
			return
		}
	case state.Metrics.IsNull():
		// Transitioning from "all metrics" to an explicit set: disable only metrics not in newMetrics.
		var newMetrics []string
		resp.Diagnostics.Append(plan.Metrics.ElementsAs(ctx, &newMetrics, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
		toDisable := diffStrings(validMetrics, newMetrics)
		if len(toDisable) > 0 {
			if _, err := r.clients.AutoScaling.DisableMetricsCollection(ctx, &autoscaling.DisableMetricsCollectionInput{
				AutoScalingGroupName: aws.String(asgName),
				Metrics:              toDisable,
			}); err != nil {
				resp.Diagnostics.AddError(
					"Failed to disable ASG metrics collection",
					fmt.Sprintf("[ebhelper_asg_metrics_collection] update failed for ASG %q: %s", asgName, err.Error()),
				)
				return
			}
		}
		if len(newMetrics) > 0 {
			if _, err := r.clients.AutoScaling.EnableMetricsCollection(ctx, &autoscaling.EnableMetricsCollectionInput{
				AutoScalingGroupName: aws.String(asgName),
				Granularity:          aws.String(granularity),
				Metrics:              newMetrics,
			}); err != nil {
				resp.Diagnostics.AddError(
					"Failed to enable ASG metrics collection",
					fmt.Sprintf("[ebhelper_asg_metrics_collection] update failed for ASG %q: %s", asgName, err.Error()),
				)
				return
			}
		}
	default:
		var oldMetrics, newMetrics []string
		resp.Diagnostics.Append(state.Metrics.ElementsAs(ctx, &oldMetrics, false)...)
		resp.Diagnostics.Append(plan.Metrics.ElementsAs(ctx, &newMetrics, false)...)
		if resp.Diagnostics.HasError() {
			return
		}

		toDisable := diffStrings(oldMetrics, newMetrics)
		toEnable := diffStrings(newMetrics, oldMetrics)

		// Guard empty slices: DisableMetricsCollection/EnableMetricsCollection treat empty as ALL.
		if len(toDisable) > 0 {
			if _, err := r.clients.AutoScaling.DisableMetricsCollection(ctx, &autoscaling.DisableMetricsCollectionInput{
				AutoScalingGroupName: aws.String(asgName),
				Metrics:              toDisable,
			}); err != nil {
				resp.Diagnostics.AddError(
					"Failed to disable ASG metrics collection",
					fmt.Sprintf("[ebhelper_asg_metrics_collection] update failed for ASG %q: %s", asgName, err.Error()),
				)
				return
			}
		}
		if len(toEnable) > 0 {
			if _, err := r.clients.AutoScaling.EnableMetricsCollection(ctx, &autoscaling.EnableMetricsCollectionInput{
				AutoScalingGroupName: aws.String(asgName),
				Granularity:          aws.String(granularity),
				Metrics:              toEnable,
			}); err != nil {
				resp.Diagnostics.AddError(
					"Failed to enable ASG metrics collection",
					fmt.Sprintf("[ebhelper_asg_metrics_collection] update failed for ASG %q: %s", asgName, err.Error()),
				)
				return
			}
		}
	}

	plan.ID = types.StringValue(asgName)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ASGMetricsCollectionModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	asgName := state.ASGName.ValueString()
	input := &autoscaling.DisableMetricsCollectionInput{
		AutoScalingGroupName: aws.String(asgName),
	}

	if !state.Metrics.IsNull() {
		var metrics []string
		resp.Diagnostics.Append(state.Metrics.ElementsAs(ctx, &metrics, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if len(metrics) == 0 {
			return
		}
		input.Metrics = metrics
	}

	if _, err := r.clients.AutoScaling.DisableMetricsCollection(ctx, input); err != nil && !awsclient.IsASGNotFound(err) {
		resp.Diagnostics.AddError(
			"Failed to disable ASG metrics collection",
			fmt.Sprintf("[ebhelper_asg_metrics_collection] delete failed for ASG %q: %s", asgName, err.Error()),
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
