package asg_availability_zone_distribution_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hche608/terraform-provider-ebhelper/internal/acctest"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
)

func TestAccASGAvailabilityZoneDistribution_basic(t *testing.T) {
	acctest.PreCheck(t)
	target := acctest.ResolveEBTarget(t)
	clients := acctest.NewAWSClients(t)

	var before acctest.Snapshot
	capture := func(ctx context.Context) (acctest.Snapshot, error) {
		return acctest.CaptureASGWithEB(ctx, clients, target.ASGName, target.AppName, target.EnvName)
	}
	if target.Existing {
		orig, err := acctest.GetASG(context.Background(), clients, target.ASGName)
		if err != nil || orig == nil {
			t.Fatalf("failed to capture baseline ASG %q: %v", target.ASGName, err)
		}
		before, err = capture(context.Background())
		if err != nil {
			t.Fatalf("failed to capture baseline snapshot for %q: %v", target.ASGName, err)
		}
		restore := &asgtypes.AvailabilityZoneDistribution{
			CapacityDistributionStrategy: asgtypes.CapacityDistributionStrategyBalancedBestEffort,
		}
		if orig.AvailabilityZoneDistribution != nil {
			restore = orig.AvailabilityZoneDistribution
		}
		// Register exact-match check before RestoreASGOnCleanup so LIFO runs it after restore.
		t.Cleanup(func() {
			afterRestore, err := capture(context.Background())
			if err != nil {
				t.Errorf("failed to capture post-restore snapshot for %q: %v", target.ASGName, err)
				return
			}
			acctest.AssertMatch(t, before, afterRestore, nil)
		})
		acctest.RestoreASGOnCleanup(t, clients, target, &autoscaling.UpdateAutoScalingGroupInput{
			AutoScalingGroupName:         aws.String(target.ASGName),
			AvailabilityZoneDistribution: restore,
		})
	}

	resourceName := "ebhelper_asg_availability_zone_distribution.test"
	step1Patch := acctest.Patch{
		acctest.Set(acctest.P("asg", "AvailabilityZoneDistribution"), map[string]any{
			"CapacityDistributionStrategy": "balanced-only",
		}),
	}
	step2Patch := acctest.Patch{
		acctest.Set(acctest.P("asg", "AvailabilityZoneDistribution"), map[string]any{
			"CapacityDistributionStrategy": "balanced-best-effort",
		}),
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        target.ExternalProviders,
		CheckDestroy:             testAccCheckASGAvailabilityZoneDistributionDestroy(t, clients, capture, before),
		Steps: []resource.TestStep{
			{
				Config: testAccASGAvailabilityZoneDistributionConfig(target, "balanced-only"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("capacity_distribution_strategy"), knownvalue.StringExact("balanced-only")),
					stateCheckASGAvailabilityZoneDistributionAWS(resourceName, clients, "balanced-only"),
					acctest.StateCheckMatch(t, before, capture, step1Patch),
				},
			},
			{
				Config: testAccASGAvailabilityZoneDistributionConfig(target, "balanced-best-effort"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("capacity_distribution_strategy"), knownvalue.StringExact("balanced-best-effort")),
					stateCheckASGAvailabilityZoneDistributionAWS(resourceName, clients, "balanced-best-effort"),
					acctest.StateCheckMatch(t, before, capture, step2Patch),
				},
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				PreConfig: func() {
					if target.ASGName == "" {
						t.Skip("drift PreConfig requires known ASG name")
					}
					_, err := clients.AutoScaling.UpdateAutoScalingGroup(context.Background(), &autoscaling.UpdateAutoScalingGroupInput{
						AutoScalingGroupName: aws.String(target.ASGName),
						AvailabilityZoneDistribution: &asgtypes.AvailabilityZoneDistribution{
							CapacityDistributionStrategy: asgtypes.CapacityDistributionStrategyBalancedOnly,
						},
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band drift: %v", err)
					}
				},
				Config:             testAccASGAvailabilityZoneDistributionConfig(target, "balanced-best-effort"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccASGAvailabilityZoneDistributionConfig(target, "balanced-best-effort"),
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckASGAvailabilityZoneDistributionAWS(resourceName, clients, "balanced-best-effort"),
					acctest.StateCheckMatch(t, before, capture, step2Patch),
				},
			},
		},
	})
}

func testAccASGAvailabilityZoneDistributionConfig(target acctest.EBTarget, strategy string) string {
	return fmt.Sprintf(`%s
resource "ebhelper_asg_availability_zone_distribution" "test" {
  asg_name                       = %s
  capacity_distribution_strategy = %q
}
`, target.ConfigHeader, target.ASGNameExpr, strategy)
}

type asgAZDistAWS struct {
	address string
	clients *awsclient.Clients
	want    string
}

func stateCheckASGAvailabilityZoneDistributionAWS(address string, clients *awsclient.Clients, want string) statecheck.StateCheck {
	return asgAZDistAWS{address: address, clients: clients, want: want}
}

func (c asgAZDistAWS) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	r, err := acctest.StateResourceAtAddress(req.State, c.address)
	if err != nil {
		resp.Error = err
		return
	}
	asgName, _ := r.AttributeValues["asg_name"].(string)
	asg, err := acctest.GetASG(ctx, c.clients, asgName)
	if err != nil || asg == nil {
		resp.Error = fmt.Errorf("failed to describe ASG %q: %w", asgName, err)
		return
	}
	got := ""
	if asg.AvailabilityZoneDistribution != nil {
		got = string(asg.AvailabilityZoneDistribution.CapacityDistributionStrategy)
	}
	if got != c.want {
		resp.Error = fmt.Errorf("ASG %q AvailabilityZoneDistribution=%q, want %q", asgName, got, c.want)
	}
}

func testAccCheckASGAvailabilityZoneDistributionDestroy(t *testing.T, clients *awsclient.Clients, capture func(context.Context) (acctest.Snapshot, error), before acctest.Snapshot) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		ctx := context.Background()
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "ebhelper_asg_availability_zone_distribution" {
				continue
			}
			asg, err := acctest.GetASG(ctx, clients, rs.Primary.ID)
			if err != nil {
				return err
			}
			if asg == nil {
				continue
			}
			if before != nil {
				after, err := capture(ctx)
				if err != nil {
					return err
				}
				acctest.AssertMatch(t, before, after, nil)
			}
		}
		return nil
	}
}
