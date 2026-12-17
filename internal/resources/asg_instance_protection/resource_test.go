package asg_instance_protection_test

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
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
	"github.com/hche608/terraform-provider-ebhelper/internal/mocks"
	tfprovider "github.com/hche608/terraform-provider-ebhelper/internal/provider"
	"github.com/hche608/terraform-provider-ebhelper/internal/resources/asg_instance_protection"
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
	r := asg_instance_protection.NewResource()
	metaResp := &resource.MetadataResponse{}
	r.(resource.Resource).Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "ebhelper"}, metaResp)
	assert.Equal(t, "ebhelper_asg_instance_protection", metaResp.TypeName)

	cfgResp := &resource.ConfigureResponse{}
	r.(resource.ResourceWithConfigure).Configure(context.Background(), resource.ConfigureRequest{ProviderData: "wrong"}, cfgResp)
	assert.True(t, cfgResp.Diagnostics.HasError())
}

func TestASGInstanceProtection_CRUDAndImport(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	var lastProtect *bool

	mockASG.On("UpdateAutoScalingGroup", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*autoscaling.UpdateAutoScalingGroupInput)
			lastProtect = in.NewInstancesProtectedFromScaleIn
		}).
		Return(&autoscaling.UpdateAutoScalingGroupOutput{}, nil)

	// Step 1: create (true) + post-create refresh + pre-update refresh
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName:             aws.String("test-asg"),
				NewInstancesProtectedFromScaleIn: aws.Bool(true),
			}},
		}, nil).Times(2)

	// Step 2: update (false) + post-update refresh + Step 3 import
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName:             aws.String("test-asg"),
				NewInstancesProtectedFromScaleIn: aws.Bool(false),
			}},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{
			{
				Config: `resource "ebhelper_asg_instance_protection" "test" {
  asg_name              = "test-asg"
  protect_from_scale_in = true
}`,
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_asg_instance_protection.test", "id", "test-asg"),
					tfresource.TestCheckResourceAttr("ebhelper_asg_instance_protection.test", "protect_from_scale_in", "true"),
				),
			},
			{
				Config: `resource "ebhelper_asg_instance_protection" "test" {
  asg_name              = "test-asg"
  protect_from_scale_in = false
}`,
				Check: tfresource.TestCheckResourceAttr("ebhelper_asg_instance_protection.test", "protect_from_scale_in", "false"),
			},
			{
				ResourceName:      "ebhelper_asg_instance_protection.test",
				ImportState:       true,
				ImportStateId:     "test-asg",
				ImportStateVerify: true,
			},
		},
	})

	if assert.NotNil(t, lastProtect) {
		assert.False(t, *lastProtect)
	}
}

func TestASGInstanceProtection_MissingASGRemovesState(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	mockASG.On("UpdateAutoScalingGroup", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.UpdateAutoScalingGroupOutput{}, nil)

	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName:             aws.String("test-asg"),
				NewInstancesProtectedFromScaleIn: aws.Bool(true),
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
				Config: `resource "ebhelper_asg_instance_protection" "test" {
  asg_name              = "test-asg"
  protect_from_scale_in = true
}`,
			},
			{
				Config: `resource "ebhelper_asg_instance_protection" "test" {
  asg_name              = "test-asg"
  protect_from_scale_in = true
}`,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestASGInstanceProtection_APIError(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	mockASG.On("UpdateAutoScalingGroup", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, fmt.Errorf("ValidationError"))

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{{
			Config: `resource "ebhelper_asg_instance_protection" "test" {
  asg_name              = "missing-asg"
  protect_from_scale_in = true
}`,
			ExpectError: regexp.MustCompile(`Failed to update ASG instance protection`),
		}},
	})
}
