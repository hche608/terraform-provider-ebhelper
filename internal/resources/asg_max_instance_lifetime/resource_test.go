package asg_max_instance_lifetime_test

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
	"github.com/hche608/terraform-provider-ebhelper/internal/resources/asg_max_instance_lifetime"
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
	r := asg_max_instance_lifetime.NewResource()
	metaResp := &resource.MetadataResponse{}
	r.(resource.Resource).Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "ebhelper"}, metaResp)
	assert.Equal(t, "ebhelper_asg_max_instance_lifetime", metaResp.TypeName)

	cfgResp := &resource.ConfigureResponse{}
	r.(resource.ResourceWithConfigure).Configure(context.Background(), resource.ConfigureRequest{ProviderData: "wrong"}, cfgResp)
	assert.True(t, cfgResp.Diagnostics.HasError())
}

func TestASGMaxInstanceLifetime_CRUDImportAndValidation(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	var lastDeleteLifetime int32 = -1

	mockASG.On("UpdateAutoScalingGroup", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*autoscaling.UpdateAutoScalingGroupInput)
			lastDeleteLifetime = aws.ToInt32(in.MaxInstanceLifetime)
		}).
		Return(&autoscaling.UpdateAutoScalingGroupOutput{}, nil)

	// Step 2: create (604800) + post-create refresh + pre-update refresh
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				MaxInstanceLifetime:  aws.Int32(604800),
			}},
		}, nil).Times(2)

	// Step 3: update (86400) + post-update refresh + Step 4 import
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				MaxInstanceLifetime:  aws.Int32(86400),
			}},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{
			{
				Config: `resource "ebhelper_asg_max_instance_lifetime" "test" {
  asg_name                      = "test-asg"
  max_instance_lifetime_seconds = 3600
}`,
				ExpectError: regexp.MustCompile(`max_instance_lifetime_seconds`),
			},
			{
				Config: `resource "ebhelper_asg_max_instance_lifetime" "test" {
  asg_name                      = "test-asg"
  max_instance_lifetime_seconds = 604800
}`,
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_asg_max_instance_lifetime.test", "id", "test-asg"),
					tfresource.TestCheckResourceAttr("ebhelper_asg_max_instance_lifetime.test", "max_instance_lifetime_seconds", "604800"),
				),
			},
			{
				Config: `resource "ebhelper_asg_max_instance_lifetime" "test" {
  asg_name                      = "test-asg"
  max_instance_lifetime_seconds = 86400
}`,
				Check: tfresource.TestCheckResourceAttr("ebhelper_asg_max_instance_lifetime.test", "max_instance_lifetime_seconds", "86400"),
			},
			{
				ResourceName:      "ebhelper_asg_max_instance_lifetime.test",
				ImportState:       true,
				ImportStateId:     "test-asg",
				ImportStateVerify: true,
			},
		},
	})

	// Delete resets to 0
	assert.Equal(t, int32(0), lastDeleteLifetime)
}

func TestASGMaxInstanceLifetime_APIError(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	mockASG.On("UpdateAutoScalingGroup", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, fmt.Errorf("ValidationError"))

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{{
			Config: `resource "ebhelper_asg_max_instance_lifetime" "test" {
  asg_name                      = "missing-asg"
  max_instance_lifetime_seconds = 604800
}`,
			ExpectError: regexp.MustCompile(`Failed to update ASG max instance lifetime`),
		}},
	})
}
