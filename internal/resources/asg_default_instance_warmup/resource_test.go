package asg_default_instance_warmup_test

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
	"github.com/hche608/terraform-provider-ebhelper/internal/resources/asg_default_instance_warmup"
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
	r := asg_default_instance_warmup.NewResource()
	metaResp := &resource.MetadataResponse{}
	r.(resource.Resource).Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "ebhelper"}, metaResp)
	assert.Equal(t, "ebhelper_asg_default_instance_warmup", metaResp.TypeName)

	cfgResp := &resource.ConfigureResponse{}
	r.(resource.ResourceWithConfigure).Configure(context.Background(), resource.ConfigureRequest{ProviderData: "wrong"}, cfgResp)
	assert.True(t, cfgResp.Diagnostics.HasError())
}

func TestASGDefaultInstanceWarmup_CRUDImportAndValidation(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	var lastDeleteWarmup int32

	mockASG.On("UpdateAutoScalingGroup", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*autoscaling.UpdateAutoScalingGroupInput)
			lastDeleteWarmup = aws.ToInt32(in.DefaultInstanceWarmup)
		}).
		Return(&autoscaling.UpdateAutoScalingGroupOutput{}, nil)

	// Step 2: create (120) + post-create refresh + pre-update refresh
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName:  aws.String("test-asg"),
				DefaultInstanceWarmup: aws.Int32(120),
			}},
		}, nil).Times(2)

	// Step 3: update (-1) + post-update refresh + Step 4 import
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName:  aws.String("test-asg"),
				DefaultInstanceWarmup: aws.Int32(-1),
			}},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{
			{
				Config: `resource "ebhelper_asg_default_instance_warmup" "test" {
  asg_name       = "test-asg"
  warmup_seconds = -2
}`,
				ExpectError: regexp.MustCompile(`warmup_seconds`),
			},
			{
				Config: `resource "ebhelper_asg_default_instance_warmup" "test" {
  asg_name       = "test-asg"
  warmup_seconds = 120
}`,
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_asg_default_instance_warmup.test", "id", "test-asg"),
					tfresource.TestCheckResourceAttr("ebhelper_asg_default_instance_warmup.test", "warmup_seconds", "120"),
				),
			},
			{
				Config: `resource "ebhelper_asg_default_instance_warmup" "test" {
  asg_name       = "test-asg"
  warmup_seconds = -1
}`,
				Check: tfresource.TestCheckResourceAttr("ebhelper_asg_default_instance_warmup.test", "warmup_seconds", "-1"),
			},
			{
				ResourceName:      "ebhelper_asg_default_instance_warmup.test",
				ImportState:       true,
				ImportStateId:     "test-asg",
				ImportStateVerify: true,
			},
		},
	})

	// Delete resets to -1
	assert.Equal(t, int32(-1), lastDeleteWarmup)
}

func TestASGDefaultInstanceWarmup_APIError(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	mockASG.On("UpdateAutoScalingGroup", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, fmt.Errorf("ValidationError"))

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{{
			Config: `resource "ebhelper_asg_default_instance_warmup" "test" {
  asg_name       = "missing-asg"
  warmup_seconds = 60
}`,
			ExpectError: regexp.MustCompile(`Failed to update ASG default instance warmup`),
		}},
	})
}
