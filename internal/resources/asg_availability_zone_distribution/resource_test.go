package asg_availability_zone_distribution_test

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
	"github.com/hche608/terraform-provider-ebhelper/internal/resources/asg_availability_zone_distribution"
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
	r := asg_availability_zone_distribution.NewResource()
	metaResp := &resource.MetadataResponse{}
	r.(resource.Resource).Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "ebhelper"}, metaResp)
	assert.Equal(t, "ebhelper_asg_availability_zone_distribution", metaResp.TypeName)

	cfgResp := &resource.ConfigureResponse{}
	r.(resource.ResourceWithConfigure).Configure(context.Background(), resource.ConfigureRequest{ProviderData: "wrong"}, cfgResp)
	assert.True(t, cfgResp.Diagnostics.HasError())
}

func TestASGAvailabilityZoneDistribution_CRUDImportAndValidation(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	var lastStrategy asgtypes.CapacityDistributionStrategy

	mockASG.On("UpdateAutoScalingGroup", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*autoscaling.UpdateAutoScalingGroupInput)
			if in.AvailabilityZoneDistribution != nil {
				lastStrategy = in.AvailabilityZoneDistribution.CapacityDistributionStrategy
			}
		}).
		Return(&autoscaling.UpdateAutoScalingGroupOutput{}, nil)

	// Step 2: create + post-create refresh + pre-update refresh
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				AvailabilityZoneDistribution: &asgtypes.AvailabilityZoneDistribution{
					CapacityDistributionStrategy: asgtypes.CapacityDistributionStrategyBalancedOnly,
				},
			}},
		}, nil).Times(2)

	// Step 3: update + post-update refresh + Step 4 import
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				AvailabilityZoneDistribution: &asgtypes.AvailabilityZoneDistribution{
					CapacityDistributionStrategy: asgtypes.CapacityDistributionStrategyReservationsThenBalanced,
				},
			}},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{
			{
				Config: `resource "ebhelper_asg_availability_zone_distribution" "test" {
  asg_name                       = "test-asg"
  capacity_distribution_strategy = "invalid"
}`,
				ExpectError: regexp.MustCompile(`capacity_distribution_strategy`),
			},
			{
				Config: `resource "ebhelper_asg_availability_zone_distribution" "test" {
  asg_name                       = "test-asg"
  capacity_distribution_strategy = "balanced-only"
}`,
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_asg_availability_zone_distribution.test", "id", "test-asg"),
					tfresource.TestCheckResourceAttr("ebhelper_asg_availability_zone_distribution.test", "capacity_distribution_strategy", "balanced-only"),
				),
			},
			{
				Config: `resource "ebhelper_asg_availability_zone_distribution" "test" {
  asg_name                       = "test-asg"
  capacity_distribution_strategy = "reservations-then-balanced"
}`,
				Check: tfresource.TestCheckResourceAttr("ebhelper_asg_availability_zone_distribution.test", "capacity_distribution_strategy", "reservations-then-balanced"),
			},
			{
				ResourceName:      "ebhelper_asg_availability_zone_distribution.test",
				ImportState:       true,
				ImportStateId:     "test-asg",
				ImportStateVerify: true,
			},
		},
	})

	assert.Equal(t, asgtypes.CapacityDistributionStrategyBalancedBestEffort, lastStrategy)
}

func TestASGAvailabilityZoneDistribution_MissingASGRemovesState(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	mockASG.On("UpdateAutoScalingGroup", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.UpdateAutoScalingGroupOutput{}, nil)

	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				AvailabilityZoneDistribution: &asgtypes.AvailabilityZoneDistribution{
					CapacityDistributionStrategy: asgtypes.CapacityDistributionStrategyBalancedOnly,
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
				Config: `resource "ebhelper_asg_availability_zone_distribution" "test" {
  asg_name                       = "test-asg"
  capacity_distribution_strategy = "balanced-only"
}`,
			},
			{
				Config: `resource "ebhelper_asg_availability_zone_distribution" "test" {
  asg_name                       = "test-asg"
  capacity_distribution_strategy = "balanced-only"
}`,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestASGAvailabilityZoneDistribution_APIError(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	mockASG.On("UpdateAutoScalingGroup", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, fmt.Errorf("ValidationError"))

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{{
			Config: `resource "ebhelper_asg_availability_zone_distribution" "test" {
  asg_name                       = "missing-asg"
  capacity_distribution_strategy = "balanced-only"
}`,
			ExpectError: regexp.MustCompile(`Failed to update ASG availability zone distribution`),
		}},
	})
}
