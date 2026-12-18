package asg_instance_maintenance_policy_test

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

func TestAccASGInstanceMaintenancePolicy_basic(t *testing.T) {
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
		restorePolicy := &asgtypes.InstanceMaintenancePolicy{
			MinHealthyPercentage: aws.Int32(-1),
			MaxHealthyPercentage: aws.Int32(-1),
		}
		if orig.InstanceMaintenancePolicy != nil {
			restorePolicy = orig.InstanceMaintenancePolicy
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
			AutoScalingGroupName:      aws.String(target.ASGName),
			InstanceMaintenancePolicy: restorePolicy,
		})
	}

	resourceName := "ebhelper_asg_instance_maintenance_policy.test"
	step1Patch := acctest.Patch{
		acctest.Set(acctest.P("asg", "InstanceMaintenancePolicy"), map[string]any{
			"MinHealthyPercentage": 90,
			"MaxHealthyPercentage": 110,
		}),
	}
	step2Patch := acctest.Patch{
		acctest.Set(acctest.P("asg", "InstanceMaintenancePolicy"), map[string]any{
			"MinHealthyPercentage": 100,
			"MaxHealthyPercentage": 120,
		}),
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        target.ExternalProviders,
		CheckDestroy:             testAccCheckASGMaintenancePolicyDestroy(t, clients, capture, before),
		Steps: []resource.TestStep{
			{
				Config: testAccASGMaintenancePolicyConfig(target, 90, 110),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("min_healthy_percentage"), knownvalue.Int64Exact(90)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("max_healthy_percentage"), knownvalue.Int64Exact(110)),
					stateCheckASGMaintenancePolicyAWS(resourceName, clients, 90, 110),
					acctest.StateCheckMatch(t, before, capture, step1Patch),
				},
			},
			{
				Config: testAccASGMaintenancePolicyConfig(target, 100, 120),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("min_healthy_percentage"), knownvalue.Int64Exact(100)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("max_healthy_percentage"), knownvalue.Int64Exact(120)),
					stateCheckASGMaintenancePolicyAWS(resourceName, clients, 100, 120),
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
						InstanceMaintenancePolicy: &asgtypes.InstanceMaintenancePolicy{
							MinHealthyPercentage: aws.Int32(80),
							MaxHealthyPercentage: aws.Int32(110),
						},
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band drift: %v", err)
					}
				},
				Config:             testAccASGMaintenancePolicyConfig(target, 100, 120),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccASGMaintenancePolicyConfig(target, 100, 120),
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckASGMaintenancePolicyAWS(resourceName, clients, 100, 120),
					acctest.StateCheckMatch(t, before, capture, step2Patch),
				},
			},
		},
	})
}

func testAccASGMaintenancePolicyConfig(target acctest.EBTarget, minHealthy, maxHealthy int) string {
	return fmt.Sprintf(`%s
resource "ebhelper_asg_instance_maintenance_policy" "test" {
  asg_name               = %s
  min_healthy_percentage = %d
  max_healthy_percentage = %d
}
`, target.ConfigHeader, target.ASGNameExpr, minHealthy, maxHealthy)
}

type asgMaintenancePolicyAWS struct {
	address string
	clients *awsclient.Clients
	wantMin int32
	wantMax int32
}

func stateCheckASGMaintenancePolicyAWS(address string, clients *awsclient.Clients, wantMin, wantMax int32) statecheck.StateCheck {
	return asgMaintenancePolicyAWS{address: address, clients: clients, wantMin: wantMin, wantMax: wantMax}
}

func (c asgMaintenancePolicyAWS) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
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
	if asg.InstanceMaintenancePolicy == nil {
		resp.Error = fmt.Errorf("ASG %q InstanceMaintenancePolicy is nil, want (%d, %d)", asgName, c.wantMin, c.wantMax)
		return
	}
	if got := aws.ToInt32(asg.InstanceMaintenancePolicy.MinHealthyPercentage); got != c.wantMin {
		resp.Error = fmt.Errorf("ASG %q MinHealthyPercentage=%d, want %d", asgName, got, c.wantMin)
		return
	}
	if got := aws.ToInt32(asg.InstanceMaintenancePolicy.MaxHealthyPercentage); got != c.wantMax {
		resp.Error = fmt.Errorf("ASG %q MaxHealthyPercentage=%d, want %d", asgName, got, c.wantMax)
	}
}

func testAccCheckASGMaintenancePolicyDestroy(t *testing.T, clients *awsclient.Clients, capture func(context.Context) (acctest.Snapshot, error), before acctest.Snapshot) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		ctx := context.Background()
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "ebhelper_asg_instance_maintenance_policy" {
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
