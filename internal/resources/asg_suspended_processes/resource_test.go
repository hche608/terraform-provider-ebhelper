package asg_suspended_processes_test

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
	"github.com/hche608/terraform-provider-ebhelper/internal/resources/asg_suspended_processes"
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
	r := asg_suspended_processes.NewResource()
	metaResp := &resource.MetadataResponse{}
	r.(resource.Resource).Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "ebhelper"}, metaResp)
	assert.Equal(t, "ebhelper_asg_suspended_processes", metaResp.TypeName)

	cfgResp := &resource.ConfigureResponse{}
	r.(resource.ResourceWithConfigure).Configure(context.Background(), resource.ConfigureRequest{ProviderData: "wrong"}, cfgResp)
	assert.True(t, cfgResp.Diagnostics.HasError())
}

func TestASGSuspendedProcesses_CRUDImportAndValidation(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	var suspendCalls [][]string
	var resumeCalls [][]string

	mockASG.On("SuspendProcesses", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*autoscaling.SuspendProcessesInput)
			suspendCalls = append(suspendCalls, append([]string(nil), in.ScalingProcesses...))
		}).
		Return(&autoscaling.SuspendProcessesOutput{}, nil)

	mockASG.On("ResumeProcesses", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*autoscaling.ResumeProcessesInput)
			resumeCalls = append(resumeCalls, append([]string(nil), in.ScalingProcesses...))
		}).
		Return(&autoscaling.ResumeProcessesOutput{}, nil)

	// Step 2: create + post-create refresh + pre-update refresh
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				SuspendedProcesses: []asgtypes.SuspendedProcess{
					{ProcessName: aws.String("AlarmNotification")},
				},
			}},
		}, nil).Times(2)

	// Step 3: update + post-update refresh + Step 4 import
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				SuspendedProcesses: []asgtypes.SuspendedProcess{
					{ProcessName: aws.String("ScheduledActions")},
				},
			}},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{
			{
				Config: `resource "ebhelper_asg_suspended_processes" "test" {
  asg_name  = "test-asg"
  processes = ["InvalidProcess"]
}`,
				ExpectError: regexp.MustCompile(`processes`),
			},
			{
				Config: `resource "ebhelper_asg_suspended_processes" "test" {
  asg_name  = "test-asg"
  processes = ["AlarmNotification"]
}`,
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_asg_suspended_processes.test", "id", "test-asg"),
					tfresource.TestCheckResourceAttr("ebhelper_asg_suspended_processes.test", "processes.#", "1"),
					tfresource.TestCheckTypeSetElemAttr("ebhelper_asg_suspended_processes.test", "processes.*", "AlarmNotification"),
				),
			},
			{
				Config: `resource "ebhelper_asg_suspended_processes" "test" {
  asg_name  = "test-asg"
  processes = ["ScheduledActions"]
}`,
				Check: tfresource.TestCheckTypeSetElemAttr("ebhelper_asg_suspended_processes.test", "processes.*", "ScheduledActions"),
			},
			{
				ResourceName:      "ebhelper_asg_suspended_processes.test",
				ImportState:       true,
				ImportStateId:     "test-asg",
				ImportStateVerify: true,
			},
		},
	})

	assert.Equal(t, [][]string{{"AlarmNotification"}, {"ScheduledActions"}}, suspendCalls)
	assert.Equal(t, [][]string{{"AlarmNotification"}, {"ScheduledActions"}}, resumeCalls)
}

func TestASGSuspendedProcesses_MissingASGRemovesState(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	mockASG.On("SuspendProcesses", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.SuspendProcessesOutput{}, nil)
	mockASG.On("ResumeProcesses", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.ResumeProcessesOutput{}, nil)

	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				SuspendedProcesses: []asgtypes.SuspendedProcess{
					{ProcessName: aws.String("AlarmNotification")},
				},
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
				Config: `resource "ebhelper_asg_suspended_processes" "test" {
  asg_name  = "test-asg"
  processes = ["AlarmNotification"]
}`,
			},
			{
				Config: `resource "ebhelper_asg_suspended_processes" "test" {
  asg_name  = "test-asg"
  processes = ["AlarmNotification"]
}`,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestASGSuspendedProcesses_APIError(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	mockASG.On("SuspendProcesses", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, fmt.Errorf("ValidationError"))

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{{
			Config: `resource "ebhelper_asg_suspended_processes" "test" {
  asg_name  = "missing-asg"
  processes = ["AlarmNotification"]
}`,
			ExpectError: regexp.MustCompile(`Failed to suspend ASG processes`),
		}},
	})
}
