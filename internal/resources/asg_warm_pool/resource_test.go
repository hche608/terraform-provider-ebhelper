package asg_warm_pool_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/smithy-go"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
	"github.com/hche608/terraform-provider-ebhelper/internal/mocks"
	tfprovider "github.com/hche608/terraform-provider-ebhelper/internal/provider"
	"github.com/hche608/terraform-provider-ebhelper/internal/resources/asg_warm_pool"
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
	r := asg_warm_pool.NewResource()
	metaResp := &resource.MetadataResponse{}
	r.(resource.Resource).Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "ebhelper"}, metaResp)
	assert.Equal(t, "ebhelper_asg_warm_pool", metaResp.TypeName)

	cfgResp := &resource.ConfigureResponse{}
	r.(resource.ResourceWithConfigure).Configure(context.Background(), resource.ConfigureRequest{ProviderData: "wrong"}, cfgResp)
	assert.True(t, cfgResp.Diagnostics.HasError())
}

func TestASGWarmPool_CRUDImportAndValidation(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	var putInputs []*autoscaling.PutWarmPoolInput
	var deleteCalled bool

	mockASG.On("PutWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			putInputs = append(putInputs, args.Get(1).(*autoscaling.PutWarmPoolInput))
		}).
		Return(&autoscaling.PutWarmPoolOutput{}, nil)

	mockASG.On("DeleteWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			deleteCalled = true
		}).
		Return(&autoscaling.DeleteWarmPoolOutput{}, nil)

	// Step 2 pre-create check: no existing warm pool
	mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeWarmPoolOutput{}, nil).Once()

	// Step 2 post-create refresh + pre-update refresh
	mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeWarmPoolOutput{
			WarmPoolConfiguration: &asgtypes.WarmPoolConfiguration{
				PoolState:                asgtypes.WarmPoolStateStopped,
				MinSize:                  aws.Int32(0),
				MaxGroupPreparedCapacity: aws.Int32(0),
				InstanceReusePolicy:      &asgtypes.InstanceReusePolicy{ReuseOnScaleIn: aws.Bool(false)},
			},
		}, nil).Times(2)

	// Step 3 post-update refresh + Step 4 import
	mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeWarmPoolOutput{
			WarmPoolConfiguration: &asgtypes.WarmPoolConfiguration{
				PoolState:                asgtypes.WarmPoolStateStopped,
				MinSize:                  aws.Int32(0),
				MaxGroupPreparedCapacity: aws.Int32(0),
				InstanceReusePolicy:      &asgtypes.InstanceReusePolicy{ReuseOnScaleIn: aws.Bool(true)},
			},
		}, nil).Times(2)

	// Delete poll: warm pool is gone
	mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeWarmPoolOutput{}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{
			{
				Config: `resource "ebhelper_asg_warm_pool" "test" {
  asg_name   = "test-asg"
  pool_state = "Invalid"
}`,
				ExpectError: regexp.MustCompile(`pool_state`),
			},
			{
				Config: `resource "ebhelper_asg_warm_pool" "test" {
  asg_name                    = "test-asg"
  pool_state                  = "Stopped"
  min_size                    = 0
  max_group_prepared_capacity = 0
}`,
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_asg_warm_pool.test", "id", "test-asg"),
					tfresource.TestCheckResourceAttr("ebhelper_asg_warm_pool.test", "pool_state", "Stopped"),
					tfresource.TestCheckResourceAttr("ebhelper_asg_warm_pool.test", "min_size", "0"),
					tfresource.TestCheckResourceAttr("ebhelper_asg_warm_pool.test", "max_group_prepared_capacity", "0"),
					tfresource.TestCheckResourceAttr("ebhelper_asg_warm_pool.test", "reuse_on_scale_in", "false"),
					tfresource.TestCheckResourceAttr("ebhelper_asg_warm_pool.test", "force_delete", "true"),
				),
			},
			{
				Config: `resource "ebhelper_asg_warm_pool" "test" {
  asg_name                    = "test-asg"
  pool_state                  = "Stopped"
  min_size                    = 0
  max_group_prepared_capacity = 0
  reuse_on_scale_in           = true
}`,
				Check: tfresource.TestCheckResourceAttr("ebhelper_asg_warm_pool.test", "reuse_on_scale_in", "true"),
			},
			{
				ResourceName:      "ebhelper_asg_warm_pool.test",
				ImportState:       true,
				ImportStateId:     "test-asg",
				ImportStateVerify: true,
			},
		},
	})

	assert.True(t, deleteCalled)
	assert.Len(t, putInputs, 2)
}

func TestASGWarmPool_PendingDeleteRemovesState(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	mockASG.On("PutWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.PutWarmPoolOutput{}, nil)
	mockASG.On("DeleteWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DeleteWarmPoolOutput{}, nil)

	// Pre-create check: none
	mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeWarmPoolOutput{}, nil).Once()

	// Post-create refresh: active
	mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeWarmPoolOutput{
			WarmPoolConfiguration: &asgtypes.WarmPoolConfiguration{
				PoolState: asgtypes.WarmPoolStateStopped,
				MinSize:   aws.Int32(0),
			},
		}, nil).Once()

	// Subsequent refresh: PendingDelete -> removes state
	mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeWarmPoolOutput{
			WarmPoolConfiguration: &asgtypes.WarmPoolConfiguration{
				Status: asgtypes.WarmPoolStatusPendingDelete,
			},
		}, nil).Once()

	// Delete poll
	mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeWarmPoolOutput{}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{
			{
				Config: `resource "ebhelper_asg_warm_pool" "test" {
  asg_name = "test-asg"
}`,
			},
			{
				Config: `resource "ebhelper_asg_warm_pool" "test" {
  asg_name = "test-asg"
}`,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestASGWarmPool_APIError(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeWarmPoolOutput{}, nil)
	mockASG.On("PutWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, fmt.Errorf("ValidationError"))

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{{
			Config: `resource "ebhelper_asg_warm_pool" "test" {
  asg_name = "missing-asg"
}`,
			ExpectError: regexp.MustCompile(`Failed to create ASG warm pool`),
		}},
	})
}

func TestASGWarmPool_ClearMaxCapacityWithMinusOne(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	mockASG.On("PutWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.PutWarmPoolOutput{}, nil)
	mockASG.On("DeleteWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DeleteWarmPoolOutput{}, nil)

	// Pre-create check: none
	mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeWarmPoolOutput{}, nil).Once()

	// Post-create refresh + pre-plan refresh: AWS returns nil MaxGroupPreparedCapacity after -1
	mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeWarmPoolOutput{
			WarmPoolConfiguration: &asgtypes.WarmPoolConfiguration{
				PoolState:                asgtypes.WarmPoolStateStopped,
				MinSize:                  aws.Int32(0),
				MaxGroupPreparedCapacity: nil,
				InstanceReusePolicy:      &asgtypes.InstanceReusePolicy{ReuseOnScaleIn: aws.Bool(false)},
			},
		}, nil).Times(2)

	// Delete poll
	mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeWarmPoolOutput{}, nil)

	cfg := `resource "ebhelper_asg_warm_pool" "test" {
  asg_name                    = "test-asg"
  max_group_prepared_capacity = -1
}`

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{
			{
				Config: cfg,
				Check:  tfresource.TestCheckResourceAttr("ebhelper_asg_warm_pool.test", "max_group_prepared_capacity", "-1"),
			},
			{
				Config:   cfg,
				PlanOnly: true,
			},
		},
	})
}

func TestASGWarmPool_DeleteMissingASGAndPendingDeletePolling(t *testing.T) {
	t.Run("delete ignores missing ASG", func(t *testing.T) {
		mockASG := new(mocks.MockASGClient)
		mockASG.On("DeleteWarmPool", mock.Anything, mock.Anything, mock.Anything).
			Return(nil, fmt.Errorf("ValidationError: AutoScalingGroup name not found"))

		ctx := context.Background()
		r := asg_warm_pool.NewResource()
		r.(resource.ResourceWithConfigure).Configure(ctx, resource.ConfigureRequest{
			ProviderData: &awsclient.Clients{AutoScaling: mockASG},
		}, &resource.ConfigureResponse{})

		schemaResp := &resource.SchemaResponse{}
		r.Schema(ctx, resource.SchemaRequest{}, schemaResp)

		state := tfsdk.State{Schema: schemaResp.Schema}
		diags := state.Set(ctx, asg_warm_pool.ASGWarmPoolModel{
			ID:          types.StringValue("missing-asg"),
			ASGName:     types.StringValue("missing-asg"),
			PoolState:   types.StringValue("Stopped"),
			MinSize:     types.Int64Value(0),
			ForceDelete: types.BoolValue(true),
		})
		assert.False(t, diags.HasError())

		delResp := &resource.DeleteResponse{}
		r.Delete(ctx, resource.DeleteRequest{State: state}, delResp)
		assert.False(t, delResp.Diagnostics.HasError())
	})

	t.Run("delete surfaces API error", func(t *testing.T) {
		mockASG := new(mocks.MockASGClient)
		mockASG.On("DeleteWarmPool", mock.Anything, mock.Anything, mock.Anything).
			Return(nil, fmt.Errorf("AccessDenied"))

		ctx := context.Background()
		r := asg_warm_pool.NewResource()
		r.(resource.ResourceWithConfigure).Configure(ctx, resource.ConfigureRequest{
			ProviderData: &awsclient.Clients{AutoScaling: mockASG},
		}, &resource.ConfigureResponse{})

		schemaResp := &resource.SchemaResponse{}
		r.Schema(ctx, resource.SchemaRequest{}, schemaResp)

		state := tfsdk.State{Schema: schemaResp.Schema}
		diags := state.Set(ctx, asg_warm_pool.ASGWarmPoolModel{
			ID:          types.StringValue("test-asg"),
			ASGName:     types.StringValue("test-asg"),
			PoolState:   types.StringValue("Stopped"),
			MinSize:     types.Int64Value(0),
			ForceDelete: types.BoolValue(true),
		})
		assert.False(t, diags.HasError())

		delResp := &resource.DeleteResponse{}
		r.Delete(ctx, resource.DeleteRequest{State: state}, delResp)
		assert.True(t, delResp.Diagnostics.HasError())
		assert.Contains(t, delResp.Diagnostics.Errors()[0].Detail(), "AccessDenied")
	})

	t.Run("delete polls PendingDelete until gone", func(t *testing.T) {
		mockASG := new(mocks.MockASGClient)
		mockASG.On("PutWarmPool", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.PutWarmPoolOutput{}, nil)
		mockASG.On("DeleteWarmPool", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DeleteWarmPoolOutput{}, nil)
		mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DescribeWarmPoolOutput{}, nil).Once()
		mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DescribeWarmPoolOutput{
				WarmPoolConfiguration: &asgtypes.WarmPoolConfiguration{
					PoolState: asgtypes.WarmPoolStateStopped,
					MinSize:   aws.Int32(0),
				},
			}, nil).Once()
		mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DescribeWarmPoolOutput{
				WarmPoolConfiguration: &asgtypes.WarmPoolConfiguration{
					Status: asgtypes.WarmPoolStatusPendingDelete,
				},
			}, nil).Once()
		mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DescribeWarmPoolOutput{}, nil)

		tfresource.UnitTest(t, tfresource.TestCase{
			ProtoV6ProviderFactories: providerFactories(mockASG),
			Steps: []tfresource.TestStep{{
				Config: `resource "ebhelper_asg_warm_pool" "test" {
  asg_name = "test-asg"
}`,
			}},
		})
	})

	t.Run("create surfaces non-NotFound DescribeWarmPool error", func(t *testing.T) {
		mockASG := new(mocks.MockASGClient)
		mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
			Return(nil, &smithy.GenericAPIError{Code: "AccessDenied", Message: "denied"})

		tfresource.UnitTest(t, tfresource.TestCase{
			ProtoV6ProviderFactories: providerFactories(mockASG),
			Steps: []tfresource.TestStep{{
				Config: `resource "ebhelper_asg_warm_pool" "test" {
  asg_name = "test-asg"
}`,
				ExpectError: regexp.MustCompile(`AccessDenied`),
			}},
		})
	})

	t.Run("delete poll retries transient throttling error", func(t *testing.T) {
		mockASG := new(mocks.MockASGClient)
		mockASG.On("PutWarmPool", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.PutWarmPoolOutput{}, nil)
		mockASG.On("DeleteWarmPool", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DeleteWarmPoolOutput{}, nil)
		mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DescribeWarmPoolOutput{}, nil).Once()
		mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DescribeWarmPoolOutput{
				WarmPoolConfiguration: &asgtypes.WarmPoolConfiguration{
					PoolState: asgtypes.WarmPoolStateStopped,
					MinSize:   aws.Int32(0),
				},
			}, nil).Once()
		mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
			Return(nil, &smithy.GenericAPIError{Code: "Throttling", Message: "rate exceeded"}).Once()
		mockASG.On("DescribeWarmPool", mock.Anything, mock.Anything, mock.Anything).
			Return(&autoscaling.DescribeWarmPoolOutput{}, nil)

		tfresource.UnitTest(t, tfresource.TestCase{
			ProtoV6ProviderFactories: providerFactories(mockASG),
			Steps: []tfresource.TestStep{{
				Config: `resource "ebhelper_asg_warm_pool" "test" {
  asg_name = "test-asg"
}`,
			}},
		})
	})
}

func TestASGWarmPool_Int32BoundsValidation(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{
			{
				Config: `resource "ebhelper_asg_warm_pool" "test" {
  asg_name = "test-asg"
  min_size = 2147483648
}`,
				ExpectError: regexp.MustCompile(`Attribute min_size value must be at most 2147483647`),
			},
			{
				Config: `resource "ebhelper_asg_warm_pool" "test" {
  asg_name                    = "test-asg"
  max_group_prepared_capacity = 2147483648
}`,
				ExpectError: regexp.MustCompile(`Attribute max_group_prepared_capacity value must be at most 2147483647`),
			},
		},
	})
}
