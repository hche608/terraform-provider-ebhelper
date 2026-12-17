package asg_capacity_reservation_specification_test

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
	"github.com/hche608/terraform-provider-ebhelper/internal/resources/asg_capacity_reservation_specification"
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
	r := asg_capacity_reservation_specification.NewResource()
	metaResp := &resource.MetadataResponse{}
	r.(resource.Resource).Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "ebhelper"}, metaResp)
	assert.Equal(t, "ebhelper_asg_capacity_reservation_specification", metaResp.TypeName)

	cfgResp := &resource.ConfigureResponse{}
	r.(resource.ResourceWithConfigure).Configure(context.Background(), resource.ConfigureRequest{ProviderData: "wrong"}, cfgResp)
	assert.True(t, cfgResp.Diagnostics.HasError())
}

func TestASGCapacityReservationSpecification_CRUDImportAndValidation(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	var lastSpec *asgtypes.CapacityReservationSpecification

	mockASG.On("UpdateAutoScalingGroup", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*autoscaling.UpdateAutoScalingGroupInput)
			lastSpec = in.CapacityReservationSpecification
		}).
		Return(&autoscaling.UpdateAutoScalingGroupOutput{}, nil)

	// Step 3: create ("none") + post-create refresh + pre-update refresh
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				CapacityReservationSpecification: &asgtypes.CapacityReservationSpecification{
					CapacityReservationPreference: asgtypes.CapacityReservationPreferenceNone,
				},
			}},
		}, nil).Times(2)

	// Step 4: update ("capacity-reservations-first" with IDs) + post-update refresh + Step 5 import
	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				CapacityReservationSpecification: &asgtypes.CapacityReservationSpecification{
					CapacityReservationPreference: asgtypes.CapacityReservationPreferenceCapacityReservationsFirst,
					CapacityReservationTarget: &asgtypes.CapacityReservationTarget{
						CapacityReservationIds: []string{"cr-0123456789abcdef0"},
					},
				},
			}},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{
			{
				Config: `resource "ebhelper_asg_capacity_reservation_specification" "test" {
  asg_name                        = "test-asg"
  capacity_reservation_preference = "none"
  capacity_reservation_ids        = ["cr-0123456789abcdef0"]
}`,
				ExpectError: regexp.MustCompile(`Invalid Capacity Reservation target`),
			},
			{
				Config: `resource "ebhelper_asg_capacity_reservation_specification" "test" {
  asg_name                                 = "test-asg"
  capacity_reservation_preference          = "default"
  capacity_reservation_resource_group_arns = ["arn:aws:resource-groups:ap-southeast-2:123456789012:group/my-group"]
}`,
				ExpectError: regexp.MustCompile(`Invalid Capacity Reservation target`),
			},
			{
				Config: `resource "ebhelper_asg_capacity_reservation_specification" "test" {
  asg_name                        = "test-asg"
  capacity_reservation_preference = "none"
}`,
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_asg_capacity_reservation_specification.test", "id", "test-asg"),
					tfresource.TestCheckResourceAttr("ebhelper_asg_capacity_reservation_specification.test", "capacity_reservation_preference", "none"),
				),
			},
			{
				Config: `resource "ebhelper_asg_capacity_reservation_specification" "test" {
  asg_name                        = "test-asg"
  capacity_reservation_preference = "capacity-reservations-first"
  capacity_reservation_ids        = ["cr-0123456789abcdef0"]
}`,
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_asg_capacity_reservation_specification.test", "capacity_reservation_preference", "capacity-reservations-first"),
					tfresource.TestCheckTypeSetElemAttr("ebhelper_asg_capacity_reservation_specification.test", "capacity_reservation_ids.*", "cr-0123456789abcdef0"),
				),
			},
			{
				ResourceName:      "ebhelper_asg_capacity_reservation_specification.test",
				ImportState:       true,
				ImportStateId:     "test-asg",
				ImportStateVerify: true,
			},
		},
	})

	if assert.NotNil(t, lastSpec) {
		assert.Equal(t, asgtypes.CapacityReservationPreferenceDefault, lastSpec.CapacityReservationPreference)
		assert.Nil(t, lastSpec.CapacityReservationTarget)
	}
}

func TestASGCapacityReservationSpecification_MissingASGRemovesState(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	mockASG.On("UpdateAutoScalingGroup", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.UpdateAutoScalingGroupOutput{}, nil)

	mockASG.On("DescribeAutoScalingGroups", mock.Anything, mock.Anything, mock.Anything).
		Return(&autoscaling.DescribeAutoScalingGroupsOutput{
			AutoScalingGroups: []asgtypes.AutoScalingGroup{{
				AutoScalingGroupName: aws.String("test-asg"),
				CapacityReservationSpecification: &asgtypes.CapacityReservationSpecification{
					CapacityReservationPreference: asgtypes.CapacityReservationPreferenceNone,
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
				Config: `resource "ebhelper_asg_capacity_reservation_specification" "test" {
  asg_name                        = "test-asg"
  capacity_reservation_preference = "none"
}`,
			},
			{
				Config: `resource "ebhelper_asg_capacity_reservation_specification" "test" {
  asg_name                        = "test-asg"
  capacity_reservation_preference = "none"
}`,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestASGCapacityReservationSpecification_APIError(t *testing.T) {
	mockASG := new(mocks.MockASGClient)
	mockASG.On("UpdateAutoScalingGroup", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, fmt.Errorf("ValidationError"))

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockASG),
		Steps: []tfresource.TestStep{{
			Config: `resource "ebhelper_asg_capacity_reservation_specification" "test" {
  asg_name                        = "missing-asg"
  capacity_reservation_preference = "none"
}`,
			ExpectError: regexp.MustCompile(`Failed to update ASG capacity reservation specification`),
		}},
	})
}
