package target_group_attributes_test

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
	"github.com/hche608/terraform-provider-ebhelper/internal/resources/target_group_attributes"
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
	r := target_group_attributes.NewResource()
	metaResp := &resource.MetadataResponse{}
	r.(resource.Resource).Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "ebhelper"}, metaResp)
	assert.Equal(t, "ebhelper_target_group_attributes", metaResp.TypeName)

	cfgResp := &resource.ConfigureResponse{}
	r.(resource.ResourceWithConfigure).Configure(context.Background(), resource.ConfigureRequest{ProviderData: "wrong"}, cfgResp)
	assert.True(t, cfgResp.Diagnostics.HasError())
}

func TestTargetGroupAttributes_CRUDAndImport(t *testing.T) {
	mockELB := new(mocks.MockELBClient)
	tgARN := "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:targetgroup/my-tg/1234567890abcdef"

	var modifyInputs []*elasticloadbalancingv2.ModifyTargetGroupAttributesInput
	mockELB.On("ModifyTargetGroupAttributes", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			modifyInputs = append(modifyInputs, args.Get(1).(*elasticloadbalancingv2.ModifyTargetGroupAttributesInput))
		}).
		Return(&elasticloadbalancingv2.ModifyTargetGroupAttributesOutput{}, nil)

	// Step 1: post-create refresh + pre-update refresh
	mockELB.On("DescribeTargetGroupAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeTargetGroupAttributesOutput{
			Attributes: []elbv2types.TargetGroupAttribute{
				{Key: aws.String("deregistration_delay.timeout_seconds"), Value: aws.String("45")},
				{Key: aws.String("stickiness.enabled"), Value: aws.String("false")}, // AWS default not in config
			},
		}, nil).Times(2)

	// Step 2: post-update refresh + Step 3 import read
	mockELB.On("DescribeTargetGroupAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeTargetGroupAttributesOutput{
			Attributes: []elbv2types.TargetGroupAttribute{
				{Key: aws.String("deregistration_delay.timeout_seconds"), Value: aws.String("30")},
				{Key: aws.String("stickiness.enabled"), Value: aws.String("false")},
			},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockELB),
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`resource "ebhelper_target_group_attributes" "test" {
  target_group_arn = %q
  attributes = {
    "deregistration_delay.timeout_seconds" = "45"
  }
}`, tgARN),
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_target_group_attributes.test", "id", tgARN),
					tfresource.TestCheckResourceAttr("ebhelper_target_group_attributes.test", "target_group_arn", tgARN),
					tfresource.TestCheckResourceAttr("ebhelper_target_group_attributes.test", "attributes.deregistration_delay.timeout_seconds", "45"),
					tfresource.TestCheckNoResourceAttr("ebhelper_target_group_attributes.test", "attributes.stickiness.enabled"),
				),
			},
			{
				Config: fmt.Sprintf(`resource "ebhelper_target_group_attributes" "test" {
  target_group_arn = %q
  attributes = {
    "deregistration_delay.timeout_seconds" = "30"
  }
}`, tgARN),
				Check: tfresource.TestCheckResourceAttr("ebhelper_target_group_attributes.test", "attributes.deregistration_delay.timeout_seconds", "30"),
			},
			{
				ResourceName:      "ebhelper_target_group_attributes.test",
				ImportState:       true,
				ImportStateId:     tgARN,
				ImportStateVerify: false, // imported attributes map is empty until config reconciles
			},
		},
	})

	if assert.Len(t, modifyInputs, 2) {
		assert.Equal(t, tgARN, aws.ToString(modifyInputs[0].TargetGroupArn))
		assert.Equal(t, []elbv2types.TargetGroupAttribute{{
			Key:   aws.String("deregistration_delay.timeout_seconds"),
			Value: aws.String("45"),
		}}, modifyInputs[0].Attributes)
		assert.Equal(t, []elbv2types.TargetGroupAttribute{{
			Key:   aws.String("deregistration_delay.timeout_seconds"),
			Value: aws.String("30"),
		}}, modifyInputs[1].Attributes)
	}
}

func TestTargetGroupAttributes_ReadNotFoundRemovesState(t *testing.T) {
	mockELB := new(mocks.MockELBClient)
	tgARN := "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:targetgroup/gone/9999"

	mockELB.On("ModifyTargetGroupAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.ModifyTargetGroupAttributesOutput{}, nil)
	mockELB.On("DescribeTargetGroupAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, &elbv2types.TargetGroupNotFoundException{Message: aws.String("not found")})

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockELB),
		Steps: []tfresource.TestStep{{
			Config: fmt.Sprintf(`resource "ebhelper_target_group_attributes" "test" {
  target_group_arn = %q
  attributes = {
    "deregistration_delay.timeout_seconds" = "45"
  }
}`, tgARN),
			ExpectNonEmptyPlan: true,
		}},
	})
}

func TestTargetGroupAttributes_CreateError(t *testing.T) {
	mockELB := new(mocks.MockELBClient)
	mockELB.On("ModifyTargetGroupAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, fmt.Errorf("InvalidConfigurationRequest"))

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockELB),
		Steps: []tfresource.TestStep{{
			Config: `resource "ebhelper_target_group_attributes" "test" {
  target_group_arn = "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:targetgroup/my-tg/1234"
  attributes = {
    "bad.key" = "x"
  }
}`,
			ExpectError: regexp.MustCompile(`Failed to modify Target Group attributes`),
		}},
	})
}

func TestTargetGroupAttributes_ReadAPIErrorFailsAndPreservesState(t *testing.T) {
	mockELB := new(mocks.MockELBClient)
	tgARN := "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:targetgroup/my-tg/1234"

	mockELB.On("ModifyTargetGroupAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.ModifyTargetGroupAttributesOutput{}, nil)
	mockELB.On("DescribeTargetGroupAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeTargetGroupAttributesOutput{
			Attributes: []elbv2types.TargetGroupAttribute{
				{Key: aws.String("deregistration_delay.timeout_seconds"), Value: aws.String("45")},
			},
		}, nil).Once()
	mockELB.On("DescribeTargetGroupAttributes", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, fmt.Errorf("AccessDenied"))

	cfg := fmt.Sprintf(`resource "ebhelper_target_group_attributes" "test" {
  target_group_arn = %q
  attributes = {
    "deregistration_delay.timeout_seconds" = "45"
  }
}`, tgARN)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockELB),
		Steps: []tfresource.TestStep{
			{Config: cfg},
			{
				Config:      cfg,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Failed to read Target Group attributes`),
			},
		},
	})
}
