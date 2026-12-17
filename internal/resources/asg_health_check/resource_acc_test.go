package asg_health_check_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hche608/terraform-provider-ebhelper/internal/acctest"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
)

func TestAccASGHealthCheck_basic(t *testing.T) {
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
			AutoScalingGroupName:   aws.String(target.ASGName),
			HealthCheckType:        orig.HealthCheckType,
			HealthCheckGracePeriod: orig.HealthCheckGracePeriod,
		})
	}

	resourceName := "ebhelper_asg_health_check.test"
	step1Patch := acctest.Patch{
		acctest.Set(acctest.P("asg", "HealthCheckType"), "ELB"),
		acctest.Set(acctest.P("asg", "HealthCheckGracePeriod"), 120),
	}
	step2Patch := acctest.Patch{
		acctest.Set(acctest.P("asg", "HealthCheckType"), "ELB"),
		acctest.Set(acctest.P("asg", "HealthCheckGracePeriod"), 240),
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        target.ExternalProviders,
		CheckDestroy:             testAccCheckASGHealthCheckDestroy(t, clients, capture, before),
		Steps: []resource.TestStep{
			{
				Config: testAccASGHealthCheckConfig(target, "ELB", 120),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("health_check_type"), knownvalue.StringExact("ELB")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("health_check_grace_period"), knownvalue.Int64Exact(120)),
					stateCheckASGHealthCheckAWS(resourceName, clients, "ELB", 120),
					acctest.StateCheckMatch(t, before, capture, step1Patch),
				},
			},
			{
				Config: testAccASGHealthCheckConfig(target, "ELB", 240),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("health_check_type"), knownvalue.StringExact("ELB")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("health_check_grace_period"), knownvalue.Int64Exact(240)),
					stateCheckASGHealthCheckAWS(resourceName, clients, "ELB", 240),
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
					asgName := target.ASGName
					if asgName == "" {
						t.Skip("drift PreConfig requires known ASG name")
					}
					_, err := clients.AutoScaling.UpdateAutoScalingGroup(context.Background(), &autoscaling.UpdateAutoScalingGroupInput{
						AutoScalingGroupName:   aws.String(asgName),
						HealthCheckType:        aws.String("EC2"),
						HealthCheckGracePeriod: aws.Int32(60),
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band drift: %v", err)
					}
				},
				Config:             testAccASGHealthCheckConfig(target, "ELB", 240),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccASGHealthCheckConfig(target, "ELB", 240),
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckASGHealthCheckAWS(resourceName, clients, "ELB", 240),
					acctest.StateCheckMatch(t, before, capture, step2Patch),
				},
			},
		},
	})
}

func testAccASGHealthCheckConfig(target acctest.EBTarget, hcType string, grace int) string {
	return fmt.Sprintf(`%s
resource "ebhelper_asg_health_check" "test" {
  asg_name                  = %s
  health_check_type         = %q
  health_check_grace_period = %d
}
`, target.ConfigHeader, target.ASGNameExpr, hcType, grace)
}

type asgHealthCheckAWS struct {
	address   string
	clients   *awsclient.Clients
	wantType  string
	wantGrace int32
}

func stateCheckASGHealthCheckAWS(address string, clients *awsclient.Clients, wantType string, wantGrace int32) statecheck.StateCheck {
	return asgHealthCheckAWS{address: address, clients: clients, wantType: wantType, wantGrace: wantGrace}
}

func (c asgHealthCheckAWS) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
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
	if got := aws.ToString(asg.HealthCheckType); got != c.wantType {
		resp.Error = fmt.Errorf("ASG %q HealthCheckType=%q, want %q", asgName, got, c.wantType)
		return
	}
	if got := aws.ToInt32(asg.HealthCheckGracePeriod); got != c.wantGrace {
		resp.Error = fmt.Errorf("ASG %q HealthCheckGracePeriod=%d, want %d", asgName, got, c.wantGrace)
	}
}

func testAccCheckASGHealthCheckDestroy(t *testing.T, clients *awsclient.Clients, capture func(context.Context) (acctest.Snapshot, error), before acctest.Snapshot) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		ctx := context.Background()
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "ebhelper_asg_health_check" {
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
				acctest.AssertMatch(t, before, after, acctest.Patch{
					acctest.Set(acctest.P("asg", "HealthCheckType"), "EC2"),
					acctest.Set(acctest.P("asg", "HealthCheckGracePeriod"), 300),
				})
			}
		}
		return nil
	}
}
