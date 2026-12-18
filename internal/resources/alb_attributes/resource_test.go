package alb_attributes_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
	"github.com/hche608/terraform-provider-ebhelper/internal/mocks"
	tfprovider "github.com/hche608/terraform-provider-ebhelper/internal/provider"
	"github.com/hche608/terraform-provider-ebhelper/internal/resources/alb_attributes"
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
	r := alb_attributes.NewResource()
	metaResp := &resource.MetadataResponse{}
	r.(resource.Resource).Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "ebhelper"}, metaResp)
	assert.Equal(t, "ebhelper_alb_attributes", metaResp.TypeName)

	cfgResp := &resource.ConfigureResponse{}
	r.(resource.ResourceWithConfigure).Configure(context.Background(), resource.ConfigureRequest{ProviderData: "wrong"}, cfgResp)
	assert.True(t, cfgResp.Diagnostics.HasError())
}

func TestALBAttributes_CRUDAndImport(t *testing.T) {
	mockELB := new(mocks.MockELBClient)
	lbARN := "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:loadbalancer/app/my-alb/1234"

	var modifyInputs []*elasticloadbalancingv2.ModifyLoadBalancerAttributesInput
	mockELB.On("ModifyLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			modifyInputs = append(modifyInputs, args.Get(1).(*elasticloadbalancingv2.ModifyLoadBalancerAttributesInput))
		}).
		Return(&elasticloadbalancingv2.ModifyLoadBalancerAttributesOutput{}, nil)

	// Step 1: create (120) + post-create refresh + pre-update refresh
	mockELB.On("DescribeLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeLoadBalancerAttributesOutput{
			Attributes: []elbv2types.LoadBalancerAttribute{
				{Key: aws.String("idle_timeout.timeout_seconds"), Value: aws.String("120")},
				{Key: aws.String("deletion_protection.enabled"), Value: aws.String("false")}, // AWS default not in config
			},
		}, nil).Times(2)

	// Step 2: update (180) + post-update refresh + Step 3 import read
	mockELB.On("DescribeLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeLoadBalancerAttributesOutput{
			Attributes: []elbv2types.LoadBalancerAttribute{
				{Key: aws.String("idle_timeout.timeout_seconds"), Value: aws.String("180")},
				{Key: aws.String("deletion_protection.enabled"), Value: aws.String("false")},
			},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockELB),
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`resource "ebhelper_alb_attributes" "test" {
  load_balancer_arn = %q
  attributes = {
    "idle_timeout.timeout_seconds" = "120"
  }
}`, lbARN),
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_alb_attributes.test", "id", lbARN),
					tfresource.TestCheckResourceAttr("ebhelper_alb_attributes.test", "attributes.idle_timeout.timeout_seconds", "120"),
					tfresource.TestCheckNoResourceAttr("ebhelper_alb_attributes.test", "attributes.deletion_protection.enabled"),
				),
			},
			{
				Config: fmt.Sprintf(`resource "ebhelper_alb_attributes" "test" {
  load_balancer_arn = %q
  attributes = {
    "idle_timeout.timeout_seconds" = "180"
  }
}`, lbARN),
				Check: tfresource.TestCheckResourceAttr("ebhelper_alb_attributes.test", "attributes.idle_timeout.timeout_seconds", "180"),
			},
			{
				ResourceName:      "ebhelper_alb_attributes.test",
				ImportState:       true,
				ImportStateId:     lbARN,
				ImportStateVerify: false, // imported attributes map is empty until config reconciles
			},
		},
	})

	if assert.Len(t, modifyInputs, 2) {
		assert.Equal(t, lbARN, aws.ToString(modifyInputs[0].LoadBalancerArn))
		assert.Equal(t, []elbv2types.LoadBalancerAttribute{{
			Key:   aws.String("idle_timeout.timeout_seconds"),
			Value: aws.String("120"),
		}}, modifyInputs[0].Attributes)
		assert.Equal(t, []elbv2types.LoadBalancerAttribute{{
			Key:   aws.String("idle_timeout.timeout_seconds"),
			Value: aws.String("180"),
		}}, modifyInputs[1].Attributes)
	}
}

func TestALBAttributes_ReadNotFoundRemovesState(t *testing.T) {
	mockELB := new(mocks.MockELBClient)
	lbARN := "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:loadbalancer/app/gone/9999"

	mockELB.On("ModifyLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.ModifyLoadBalancerAttributesOutput{}, nil)
	mockELB.On("DescribeLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, &elbv2types.LoadBalancerNotFoundException{Message: aws.String("not found")})

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockELB),
		Steps: []tfresource.TestStep{{
			Config: fmt.Sprintf(`resource "ebhelper_alb_attributes" "test" {
  load_balancer_arn = %q
  attributes = {
    "idle_timeout.timeout_seconds" = "120"
  }
}`, lbARN),
			ExpectNonEmptyPlan: true,
		}},
	})
}

func TestALBAttributes_CreateError(t *testing.T) {
	mockELB := new(mocks.MockELBClient)
	mockELB.On("ModifyLoadBalancerAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, fmt.Errorf("InvalidConfigurationRequest"))

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockELB),
		Steps: []tfresource.TestStep{{
			Config: `resource "ebhelper_alb_attributes" "test" {
  load_balancer_arn = "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:loadbalancer/app/my-alb/1234"
  attributes = {
    "bad.key" = "x"
  }
}`,
			ExpectError: regexp.MustCompile(`Failed to modify ALB attributes`),
		}},
	})
}
