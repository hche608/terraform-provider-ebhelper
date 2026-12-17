package asg_termination_policy_test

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
	"github.com/hche608/terraform-provider-ebhelper/internal/resources/asg_termination_policy"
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
	r := asg_termination_policy.NewResource()
	metaResp := &resource.MetadataResponse{}
	r.(resource.Resource).Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "ebhelper"}, metaResp)
	assert.Equal(t, "ebhelper_asg_termination_policy", metaResp.TypeName)

	cfgResp := &resource.ConfigureResponse{}
	r.(resource.ResourceWithConfigure).Configure(context.Background(), resource.ConfigureRequest{ProviderData: "wrong"}, cfgResp)
	assert.True(t, cfgResp.Diagnostics.HasError())
}

func TestASGTerminationPolicy_CRUDImportAndValidation(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	var lastDeletePolicies []string

	mockASG.On("UpdateAutoScalingGroup", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*autoscaling.UpdateAutoScalingGroupInput)
			lastDeletePolicies = in.TerminationPolicies
		}).
		Return(&autoscaling.UpdateAutoScalingGroupOutput{}, nil)

	// Step 2: create (["OldestInstance", "Default"]) + post-create refresh + pre-update refresh
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				TerminationPolicies:  []string{"OldestInstance", "Default"},
			}},
		}, nil).Times(2)

	// Step 3: update (Lambda ARN) + post-update refresh + Step 4 import
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				TerminationPolicies:  []string{"arn:aws:lambda:ap-southeast-2:123456789012:function:custom-term"},
			}},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{
			{
				Config: `resource "ebhelper_asg_termination_policy" "test" {
  asg_name             = "test-asg"
  termination_policies = ["InvalidPolicy"]
}`,
				ExpectError: regexp.MustCompile(`termination_policies`),
			},
			{
				Config: `resource "ebhelper_asg_termination_policy" "test" {
  asg_name             = "test-asg"
  termination_policies = ["OldestInstance", "Default"]
}`,
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_asg_termination_policy.test", "id", "test-asg"),
					tfresource.TestCheckResourceAttr("ebhelper_asg_termination_policy.test", "termination_policies.#", "2"),
					tfresource.TestCheckResourceAttr("ebhelper_asg_termination_policy.test", "termination_policies.0", "OldestInstance"),
				),
			},
			{
				Config: `resource "ebhelper_asg_termination_policy" "test" {
  asg_name             = "test-asg"
  termination_policies = ["arn:aws:lambda:ap-southeast-2:123456789012:function:custom-term"]
}`,
				Check: tfresource.TestCheckResourceAttr("ebhelper_asg_termination_policy.test", "termination_policies.0", "arn:aws:lambda:ap-southeast-2:123456789012:function:custom-term"),
			},
			{
				ResourceName:      "ebhelper_asg_termination_policy.test",
				ImportState:       true,
				ImportStateId:     "test-asg",
				ImportStateVerify: true,
			},
		},
	})

	// Delete resets to ["Default"]
	assert.Equal(t, []string{"Default"}, lastDeletePolicies)
}

func TestASGTerminationPolicy_APIError(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	mockASG.On("UpdateAutoScalingGroup", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, fmt.Errorf("ValidationError"))

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{{
			Config: `resource "ebhelper_asg_termination_policy" "test" {
  asg_name             = "missing-asg"
  termination_policies = ["OldestInstance"]
}`,
			ExpectError: regexp.MustCompile(`Failed to update ASG termination policies`),
		}},
	})
}
