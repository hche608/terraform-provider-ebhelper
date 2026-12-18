package asg_metrics_collection_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
	"github.com/hche608/terraform-provider-ebhelper/internal/mocks"
	tfprovider "github.com/hche608/terraform-provider-ebhelper/internal/provider"
	"github.com/hche608/terraform-provider-ebhelper/internal/resources/asg_metrics_collection"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func providerFactories(mockASG *mocks.MockASGClient) map[string]func() (tfprotov6.ProviderServer, error) {
	clients := &awsclient.Clients{AutoScaling: mockASG}
	return map[string]func() (tfprotov6.ProviderServer, error){
		"ebhelper": providerserver.NewProtocol6WithError(tfprovider.NewTestProvider(clients)),
	}
}

func TestMetadataAndConfigure(t *testing.T) {
	r := asg_metrics_collection.NewResource()
	metaResp := &resource.MetadataResponse{}
	r.(resource.Resource).Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "ebhelper"}, metaResp)
	assert.Equal(t, "ebhelper_asg_metrics_collection", metaResp.TypeName)

	cfgResp := &resource.ConfigureResponse{}
	r.(resource.ResourceWithConfigure).Configure(context.Background(), resource.ConfigureRequest{ProviderData: "wrong"}, cfgResp)
	assert.True(t, cfgResp.Diagnostics.HasError())
}

func TestASGMetricsCollection_CRUDImportAndValidation(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	var enableCalls [][]string
	var disableCalls [][]string

	mockASG.On("EnableMetricsCollection", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*autoscaling.EnableMetricsCollectionInput)
			enableCalls = append(enableCalls, append([]string(nil), in.Metrics...))
		}).
		Return(&autoscaling.EnableMetricsCollectionOutput{}, nil)

	mockASG.On("DisableMetricsCollection", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*autoscaling.DisableMetricsCollectionInput)
			disableCalls = append(disableCalls, append([]string(nil), in.Metrics...))
		}).
		Return(&autoscaling.DisableMetricsCollectionOutput{}, nil)

	// Step 2: create + post-create refresh + pre-update refresh
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				EnabledMetrics: []asgtypes.EnabledMetric{
					{Metric: aws.String("GroupMinSize"), Granularity: aws.String("1Minute")},
					{Metric: aws.String("GroupMaxSize"), Granularity: aws.String("1Minute")},
				},
			}},
		}, nil).Times(2)

	// Step 3: update + post-update refresh + Step 4 import
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				EnabledMetrics: []asgtypes.EnabledMetric{
					{Metric: aws.String("GroupMinSize"), Granularity: aws.String("1Minute")},
					{Metric: aws.String("GroupTotalInstances"), Granularity: aws.String("1Minute")},
				},
			}},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{
			{
				Config: `resource "ebhelper_asg_metrics_collection" "test" {
  asg_name = "test-asg"
  metrics  = ["InvalidMetric"]
}`,
				ExpectError: regexp.MustCompile(`metrics`),
			},
			{
				Config: `resource "ebhelper_asg_metrics_collection" "test" {
  asg_name = "test-asg"
  metrics  = ["GroupMinSize", "GroupMaxSize"]
}`,
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_asg_metrics_collection.test", "id", "test-asg"),
					tfresource.TestCheckResourceAttr("ebhelper_asg_metrics_collection.test", "granularity", "1Minute"),
					tfresource.TestCheckResourceAttr("ebhelper_asg_metrics_collection.test", "metrics.#", "2"),
				),
			},
			{
				Config: `resource "ebhelper_asg_metrics_collection" "test" {
  asg_name = "test-asg"
  metrics  = ["GroupMinSize", "GroupTotalInstances"]
}`,
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_asg_metrics_collection.test", "metrics.#", "2"),
					tfresource.TestCheckTypeSetElemAttr("ebhelper_asg_metrics_collection.test", "metrics.*", "GroupTotalInstances"),
				),
			},
			{
				ResourceName:      "ebhelper_asg_metrics_collection.test",
				ImportState:       true,
				ImportStateId:     "test-asg",
				ImportStateVerify: true,
			},
		},
	})

	// Update disabled only GroupMaxSize and enabled only GroupTotalInstances; Delete disabled the 2 tracked metrics.
	assert.Contains(t, disableCalls, []string{"GroupMaxSize"})
	assert.Contains(t, enableCalls, []string{"GroupTotalInstances"})
	lastDisable := disableCalls[len(disableCalls)-1]
	assert.ElementsMatch(t, []string{"GroupMinSize", "GroupTotalInstances"}, lastDisable)
}

func TestASGMetricsCollection_AllMetricsAndMissingASG(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	var enableMetricsArg []string
	var disableMetricsArg []string

	mockASG.On("EnableMetricsCollection", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*autoscaling.EnableMetricsCollectionInput)
			enableMetricsArg = in.Metrics
		}).
		Return(&autoscaling.EnableMetricsCollectionOutput{}, nil)

	mockASG.On("DisableMetricsCollection", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*autoscaling.DisableMetricsCollectionInput)
			disableMetricsArg = in.Metrics
		}).
		Return(&autoscaling.DisableMetricsCollectionOutput{}, nil)

	// Post-create refresh returns all enabled metrics; final refresh returns ASG missing to test state removal.
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				EnabledMetrics:       allEnabledMetrics("1Minute"),
			}},
		}, nil).Once()

	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{
			{
				Config: `resource "ebhelper_asg_metrics_collection" "test" {
  asg_name = "test-asg"
}`,
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_asg_metrics_collection.test", "id", "test-asg"),
					tfresource.TestCheckNoResourceAttr("ebhelper_asg_metrics_collection.test", "metrics"),
				),
			},
			{
				Config: `resource "ebhelper_asg_metrics_collection" "test" {
  asg_name = "test-asg"
}`,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})

	assert.Nil(t, enableMetricsArg)
	assert.Nil(t, disableMetricsArg)
}

func TestASGMetricsCollection_APIError(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	mockASG.On("EnableMetricsCollection", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, fmt.Errorf("ValidationError"))

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{{
			Config: `resource "ebhelper_asg_metrics_collection" "test" {
  asg_name = "missing-asg"
  metrics  = ["GroupMinSize"]
}`,
			ExpectError: regexp.MustCompile(`Failed to enable ASG metrics collection`),
		}},
	})
}

func TestASGMetricsCollection_AllMetricsExternallyDisabledAndDeleteMissingASG(t *testing.T) {
	t.Run("externally disabled removes state and triggers re-create", func(t *testing.T) {
		mockASG := new(mocks.MockASGClient)
		mockASG.On("EnableMetricsCollection", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.EnableMetricsCollectionOutput{}, nil)
		mockASG.On("DisableMetricsCollection", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DisableMetricsCollectionOutput{}, nil)
		mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DescribeAutoScalingGroupsOutput{
				AutoScalingGroups: []asgtypes.AutoScalingGroup{{
					AutoScalingGroupName: aws.String("test-asg"),
					EnabledMetrics:       allEnabledMetrics("1Minute"),
				}},
			}, nil).Once()
		mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DescribeAutoScalingGroupsOutput{
				AutoScalingGroups: []asgtypes.AutoScalingGroup{{
					AutoScalingGroupName: aws.String("test-asg"),
					EnabledMetrics:       []asgtypes.EnabledMetric{},
				}},
			}, nil)

		cfg := `resource "ebhelper_asg_metrics_collection" "test" {
  asg_name = "test-asg"
}`
		tfresource.UnitTest(t, tfresource.TestCase{
			ProtoV6ProviderFactories: providerFactories(mockASG),
			Steps: []tfresource.TestStep{
				{Config: cfg},
				{
					Config:             cfg,
					PlanOnly:           true,
					ExpectNonEmptyPlan: true,
				},
			},
		})
	})

	t.Run("delete ignores missing ASG", func(t *testing.T) {
		mockASG := new(mocks.MockASGClient)
		mockASG.On("DisableMetricsCollection", mock.Anything, mock.Anything, mock.Anything).
			Return(nil, fmt.Errorf("ValidationError: AutoScalingGroup name not found"))

		ctx := context.Background()
		r := asg_metrics_collection.NewResource()
		r.(resource.ResourceWithConfigure).Configure(ctx, resource.ConfigureRequest{
			ProviderData: &awsclient.Clients{AutoScaling: mockASG},
		}, &resource.ConfigureResponse{})

		schemaResp := &resource.SchemaResponse{}
		r.Schema(ctx, resource.SchemaRequest{}, schemaResp)

		state := tfsdk.State{Schema: schemaResp.Schema}
		diags := state.Set(ctx, asg_metrics_collection.ASGMetricsCollectionModel{
			ID:          types.StringValue("missing-asg"),
			ASGName:     types.StringValue("missing-asg"),
			Granularity: types.StringValue("1Minute"),
			Metrics:     types.SetNull(types.StringType),
		})
		assert.False(t, diags.HasError())

		delResp := &resource.DeleteResponse{}
		r.Delete(ctx, resource.DeleteRequest{State: state}, delResp)
		assert.False(t, delResp.Diagnostics.HasError())
	})
}

func allEnabledMetrics(granularity string) []asgtypes.EnabledMetric {
	names := []string{
		"GroupMinSize", "GroupMaxSize", "GroupDesiredCapacity",
		"GroupInServiceInstances", "GroupPendingInstances", "GroupStandbyInstances",
		"GroupTerminatingInstances", "GroupTotalInstances",
		"GroupInServiceCapacity", "GroupPendingCapacity", "GroupStandbyCapacity",
		"GroupTerminatingCapacity", "GroupTotalCapacity",
		"WarmPoolDesiredCapacity", "WarmPoolWarmedCapacity", "WarmPoolPendingCapacity",
		"WarmPoolTerminatingCapacity", "WarmPoolTotalCapacity",
		"GroupAndWarmPoolDesiredCapacity", "GroupAndWarmPoolTotalCapacity",
	}
	out := make([]asgtypes.EnabledMetric, 0, len(names))
	for _, n := range names {
		out = append(out, asgtypes.EnabledMetric{Metric: aws.String(n), Granularity: aws.String(granularity)})
	}
	return out
}

func TestASGMetricsCollection_AllToExplicitAndExplicitToAll(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	var disableCalls [][]string
	var enableCalls [][]string

	descOut := &autoscaling.DescribeAutoScalingGroupsOutput{
		AutoScalingGroups: []asgtypes.AutoScalingGroup{{
			AutoScalingGroupName: aws.String("test-asg"),
			EnabledMetrics:       allEnabledMetrics("1Minute"),
		}},
	}

	mockASG.On("EnableMetricsCollection", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*autoscaling.EnableMetricsCollectionInput)
			enableCalls = append(enableCalls, in.Metrics)
			if len(in.Metrics) == 0 {
				descOut.AutoScalingGroups[0].EnabledMetrics = allEnabledMetrics("1Minute")
			} else {
				enabled := make([]asgtypes.EnabledMetric, 0, len(in.Metrics))
				for _, m := range in.Metrics {
					enabled = append(enabled, asgtypes.EnabledMetric{Metric: aws.String(m), Granularity: aws.String("1Minute")})
				}
				descOut.AutoScalingGroups[0].EnabledMetrics = enabled
			}
		}).
		Return(&autoscaling.EnableMetricsCollectionOutput{}, nil)

	mockASG.On("DisableMetricsCollection", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*autoscaling.DisableMetricsCollectionInput)
			disableCalls = append(disableCalls, in.Metrics)
		}).
		Return(&autoscaling.DisableMetricsCollectionOutput{}, nil)

	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(descOut, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{
			{
				Config: `resource "ebhelper_asg_metrics_collection" "test" {
  asg_name = "test-asg"
}`,
			},
			{
				// All -> explicit: must disable only the 18 non-selected metrics (never Metrics=nil).
				Config: `resource "ebhelper_asg_metrics_collection" "test" {
  asg_name = "test-asg"
  metrics  = ["GroupMinSize", "GroupMaxSize"]
}`,
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_asg_metrics_collection.test", "metrics.#", "2"),
				),
			},
			{
				// Explicit -> all: must call EnableMetricsCollection with nil Metrics.
				Config: `resource "ebhelper_asg_metrics_collection" "test" {
  asg_name = "test-asg"
}`,
				Check: tfresource.TestCheckNoResourceAttr("ebhelper_asg_metrics_collection.test", "metrics"),
			},
		},
	})

	if assert.GreaterOrEqual(t, len(disableCalls), 1) {
		assert.Len(t, disableCalls[0], 18)
		assert.NotContains(t, disableCalls[0], "GroupMinSize")
		assert.NotContains(t, disableCalls[0], "GroupMaxSize")
	}
	if assert.GreaterOrEqual(t, len(enableCalls), 3) {
		assert.Nil(t, enableCalls[0])
		assert.ElementsMatch(t, []string{"GroupMinSize", "GroupMaxSize"}, enableCalls[1])
		assert.Nil(t, enableCalls[2])
	}
}

func TestASGMetricsCollection_ReadPartialDriftAndEmptyMatched(t *testing.T) {
	t.Run("all-metrics mode removes state on partial drift", func(t *testing.T) {
		mockASG := new(mocks.MockASGClient)
		mockASG.On("EnableMetricsCollection", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.EnableMetricsCollectionOutput{}, nil)
		mockASG.On("DisableMetricsCollection", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DisableMetricsCollectionOutput{}, nil)
		mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DescribeAutoScalingGroupsOutput{
				AutoScalingGroups: []asgtypes.AutoScalingGroup{{
					AutoScalingGroupName: aws.String("test-asg"),
					EnabledMetrics:       allEnabledMetrics("1Minute"),
				}},
			}, nil).Once()
		mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DescribeAutoScalingGroupsOutput{
				AutoScalingGroups: []asgtypes.AutoScalingGroup{{
					AutoScalingGroupName: aws.String("test-asg"),
					EnabledMetrics: []asgtypes.EnabledMetric{
						{Metric: aws.String("GroupMinSize"), Granularity: aws.String("1Minute")},
					},
				}},
			}, nil)

		cfg := `resource "ebhelper_asg_metrics_collection" "test" {
  asg_name = "test-asg"
}`
		tfresource.UnitTest(t, tfresource.TestCase{
			ProtoV6ProviderFactories: providerFactories(mockASG),
			Steps: []tfresource.TestStep{
				{Config: cfg},
				{
					Config:             cfg,
					PlanOnly:           true,
					ExpectNonEmptyPlan: true,
				},
			},
		})
	})

	t.Run("explicit mode removes state when all configured metrics disabled", func(t *testing.T) {
		mockASG := new(mocks.MockASGClient)
		mockASG.On("EnableMetricsCollection", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.EnableMetricsCollectionOutput{}, nil)
		mockASG.On("DisableMetricsCollection", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DisableMetricsCollectionOutput{}, nil)
		mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DescribeAutoScalingGroupsOutput{
				AutoScalingGroups: []asgtypes.AutoScalingGroup{{
					AutoScalingGroupName: aws.String("test-asg"),
					EnabledMetrics: []asgtypes.EnabledMetric{
						{Metric: aws.String("GroupMinSize"), Granularity: aws.String("1Minute")},
					},
				}},
			}, nil).Once()
		mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DescribeAutoScalingGroupsOutput{
				AutoScalingGroups: []asgtypes.AutoScalingGroup{{
					AutoScalingGroupName: aws.String("test-asg"),
					EnabledMetrics:       []asgtypes.EnabledMetric{},
				}},
			}, nil)

		cfg := `resource "ebhelper_asg_metrics_collection" "test" {
  asg_name = "test-asg"
  metrics  = ["GroupMinSize"]
}`
		tfresource.UnitTest(t, tfresource.TestCase{
			ProtoV6ProviderFactories: providerFactories(mockASG),
			Steps: []tfresource.TestStep{
				{Config: cfg},
				{
					Config:             cfg,
					PlanOnly:           true,
					ExpectNonEmptyPlan: true,
				},
			},
		})
	})
}
