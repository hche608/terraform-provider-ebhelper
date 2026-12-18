package lb_attributes_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/aws/smithy-go"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
	"github.com/hche608/terraform-provider-ebhelper/internal/mocks"
	tfprovider "github.com/hche608/terraform-provider-ebhelper/internal/provider"
	"github.com/hche608/terraform-provider-ebhelper/internal/resources/lb_attributes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func providerFactories(mockELB *mocks.MockELBClient) map[string]func() (tfprotov6.ProviderServer, error) {
	clients := &awsclient.Clients{ELBv2: mockELB}
	return map[string]func() (tfprotov6.ProviderServer, error){
		"ebhelper": providerserver.NewProtocol6WithError(tfprovider.NewTestProvider(clients)),
	}
}

func TestMetadataAndConfigure(t *testing.T) {
	r := lb_attributes.NewResource()
	metaResp := &resource.MetadataResponse{}
	r.(resource.Resource).Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "ebhelper"}, metaResp)
	assert.Equal(t, "ebhelper_lb_attributes", metaResp.TypeName)

	cfgResp := &resource.ConfigureResponse{}
	r.(resource.ResourceWithConfigure).Configure(context.Background(), resource.ConfigureRequest{ProviderData: "wrong"}, cfgResp)
	assert.True(t, cfgResp.Diagnostics.HasError())
}

func TestLBAttributes_CRUDDriftAndImport(t *testing.T) {
	mockELB := new(mocks.MockELBClient)
	nlbARN := "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:loadbalancer/net/my-nlb/1234"

	var modifyInputs []*elasticloadbalancingv2.ModifyLoadBalancerAttributesInput
	mockELB.On("ModifyLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			modifyInputs = append(modifyInputs, args.Get(1).(*elasticloadbalancingv2.ModifyLoadBalancerAttributesInput))
		}).
		Return(&elasticloadbalancingv2.ModifyLoadBalancerAttributesOutput{}, nil).Twice()

	// Step 1: create ("false") + post-create refresh + pre-update refresh
	mockELB.On("DescribeLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeLoadBalancerAttributesOutput{
			Attributes: []elbv2types.LoadBalancerAttribute{
				{Key: aws.String("load_balancing.cross_zone.enabled"), Value: aws.String("false")},
				{Key: aws.String("deletion_protection.enabled"), Value: aws.String("false")}, // AWS default not in config
			},
		}, nil).Times(2)

	// Step 2: update ("true") + post-update refresh + Step 3 import read
	mockELB.On("DescribeLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeLoadBalancerAttributesOutput{
			Attributes: []elbv2types.LoadBalancerAttribute{
				{Key: aws.String("load_balancing.cross_zone.enabled"), Value: aws.String("true")},
				{Key: aws.String("deletion_protection.enabled"), Value: aws.String("false")},
			},
		}, nil).Times(2)

	// Step 4: drift detection (AWS drifted to "false" while state has "true")
	mockELB.On("DescribeLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeLoadBalancerAttributesOutput{
			Attributes: []elbv2types.LoadBalancerAttribute{
				{Key: aws.String("load_balancing.cross_zone.enabled"), Value: aws.String("false")},
				{Key: aws.String("deletion_protection.enabled"), Value: aws.String("false")},
			},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockELB),
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`resource "ebhelper_lb_attributes" "test" {
  load_balancer_arn = %q
  attributes = {
    "load_balancing.cross_zone.enabled" = "false"
  }
}`, nlbARN),
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_lb_attributes.test", "id", nlbARN),
					tfresource.TestCheckResourceAttr("ebhelper_lb_attributes.test", "attributes.load_balancing.cross_zone.enabled", "false"),
					tfresource.TestCheckNoResourceAttr("ebhelper_lb_attributes.test", "attributes.deletion_protection.enabled"),
				),
			},
			{
				Config: fmt.Sprintf(`resource "ebhelper_lb_attributes" "test" {
  load_balancer_arn = %q
  attributes = {
    "load_balancing.cross_zone.enabled" = "true"
  }
}`, nlbARN),
				Check: tfresource.TestCheckResourceAttr("ebhelper_lb_attributes.test", "attributes.load_balancing.cross_zone.enabled", "true"),
			},
			{
				ResourceName:      "ebhelper_lb_attributes.test",
				ImportState:       true,
				ImportStateId:     nlbARN,
				ImportStateVerify: false, // imported attributes map is empty until config reconciles
			},
			{
				Config: fmt.Sprintf(`resource "ebhelper_lb_attributes" "test" {
  load_balancer_arn = %q
  attributes = {
    "load_balancing.cross_zone.enabled" = "true"
  }
}`, nlbARN),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})

	// Delete is a no-op, so ModifyLoadBalancerAttributes was only called on Create + Update (Twice).
	mockELB.AssertExpectations(t)
	if assert.Len(t, modifyInputs, 2) {
		assert.Equal(t, nlbARN, aws.ToString(modifyInputs[0].LoadBalancerArn))
		assert.Equal(t, []elbv2types.LoadBalancerAttribute{{
			Key:   aws.String("load_balancing.cross_zone.enabled"),
			Value: aws.String("false"),
		}}, modifyInputs[0].Attributes)
		assert.Equal(t, []elbv2types.LoadBalancerAttribute{{
			Key:   aws.String("load_balancing.cross_zone.enabled"),
			Value: aws.String("true"),
		}}, modifyInputs[1].Attributes)
	}
}

func TestLBAttributes_ReadNotFoundRemovesState(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{
			name: "typed_exception",
			err:  &elbv2types.LoadBalancerNotFoundException{Message: aws.String("not found")},
		},
		{
			name: "smithy_api_error",
			err:  &smithy.GenericAPIError{Code: "LoadBalancerNotFound", Message: "not found"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockELB := new(mocks.MockELBClient)
			nlbARN := "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:loadbalancer/net/gone/9999"

			mockELB.On("ModifyLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
				Return(&elasticloadbalancingv2.ModifyLoadBalancerAttributesOutput{}, nil)
			mockELB.On("DescribeLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
				Return(nil, tc.err)

			tfresource.UnitTest(t, tfresource.TestCase{
				ProtoV6ProviderFactories: providerFactories(mockELB),
				Steps: []tfresource.TestStep{{
					Config: fmt.Sprintf(`resource "ebhelper_lb_attributes" "test" {
  load_balancer_arn = %q
  attributes = {
    "load_balancing.cross_zone.enabled" = "true"
  }
}`, nlbARN),
					ExpectNonEmptyPlan: true,
				}},
			})
		})
	}
}

func TestLBAttributes_APIErrors(t *testing.T) {
	t.Run("create_error", func(t *testing.T) {
		mockELB := new(mocks.MockELBClient)
		mockELB.On("ModifyLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
			Return(nil, fmt.Errorf("InvalidConfigurationRequest"))

		tfresource.UnitTest(t, tfresource.TestCase{
			ProtoV6ProviderFactories: providerFactories(mockELB),
			Steps: []tfresource.TestStep{{
				Config: `resource "ebhelper_lb_attributes" "test" {
  load_balancer_arn = "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:loadbalancer/net/my-nlb/1234"
  attributes = {
    "bad.key" = "x"
  }
}`,
				ExpectError: regexp.MustCompile(`Failed to modify load balancer attributes`),
			}},
		})
	})

	t.Run("read_error", func(t *testing.T) {
		mockELB := new(mocks.MockELBClient)
		mockELB.On("ModifyLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
			Return(&elasticloadbalancingv2.ModifyLoadBalancerAttributesOutput{}, nil)
		mockELB.On("DescribeLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
			Return(nil, fmt.Errorf("AccessDenied"))

		tfresource.UnitTest(t, tfresource.TestCase{
			ProtoV6ProviderFactories: providerFactories(mockELB),
			Steps: []tfresource.TestStep{{
				Config: `resource "ebhelper_lb_attributes" "test" {
  load_balancer_arn = "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:loadbalancer/net/my-nlb/1234"
  attributes = {
    "load_balancing.cross_zone.enabled" = "true"
  }
}`,
				ExpectError: regexp.MustCompile(`Failed to read load balancer attributes`),
			}},
		})
	})

	t.Run("update_error", func(t *testing.T) {
		mockELB := new(mocks.MockELBClient)
		nlbARN := "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:loadbalancer/net/my-nlb/1234"

		mockELB.On("ModifyLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
			Return(&elasticloadbalancingv2.ModifyLoadBalancerAttributesOutput{}, nil).Once()
		mockELB.On("DescribeLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
			Return(&elasticloadbalancingv2.DescribeLoadBalancerAttributesOutput{
				Attributes: []elbv2types.LoadBalancerAttribute{
					{Key: aws.String("load_balancing.cross_zone.enabled"), Value: aws.String("false")},
				},
			}, nil)
		mockELB.On("ModifyLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
			Return(nil, fmt.Errorf("InvalidConfigurationRequest")).Once()

		tfresource.UnitTest(t, tfresource.TestCase{
			ProtoV6ProviderFactories: providerFactories(mockELB),
			Steps: []tfresource.TestStep{
				{
					Config: fmt.Sprintf(`resource "ebhelper_lb_attributes" "test" {
  load_balancer_arn = %q
  attributes = {
    "load_balancing.cross_zone.enabled" = "false"
  }
}`, nlbARN),
				},
				{
					Config: fmt.Sprintf(`resource "ebhelper_lb_attributes" "test" {
  load_balancer_arn = %q
  attributes = {
    "load_balancing.cross_zone.enabled" = "true"
  }
}`, nlbARN),
					ExpectError: regexp.MustCompile(`Failed to modify load balancer attributes`),
				},
			},
		})
	})
}
