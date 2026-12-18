package asg_default_instance_warmup_test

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

func TestAccASGDefaultInstanceWarmup_basic(t *testing.T) {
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
		restoreWarmup := aws.Int32(-1)
		if orig.DefaultInstanceWarmup != nil {
			restoreWarmup = orig.DefaultInstanceWarmup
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
			AutoScalingGroupName:  aws.String(target.ASGName),
			DefaultInstanceWarmup: restoreWarmup,
		})
	}

	resourceName := "ebhelper_asg_default_instance_warmup.test"
	step1Patch := acctest.Patch{acctest.Set(acctest.P("asg", "DefaultInstanceWarmup"), 120)}
	step2Patch := acctest.Patch{acctest.Set(acctest.P("asg", "DefaultInstanceWarmup"), 180)}
	stepZeroPatch := acctest.Patch{acctest.Set(acctest.P("asg", "DefaultInstanceWarmup"), 0)}
	stepUnsetPatch := acctest.Patch{acctest.Set(acctest.P("asg", "DefaultInstanceWarmup"), nil)}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        target.ExternalProviders,
		CheckDestroy:             testAccCheckASGDefaultInstanceWarmupDestroy(t, clients, capture, before),
		Steps: []resource.TestStep{
			{
				Config: testAccASGDefaultInstanceWarmupConfig(target, 120),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("warmup_seconds"), knownvalue.Int64Exact(120)),
					stateCheckASGWarmupAWS(resourceName, clients, 120),
					acctest.StateCheckMatch(t, before, capture, step1Patch),
				},
			},
			{
				Config: testAccASGDefaultInstanceWarmupConfig(target, 180),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("warmup_seconds"), knownvalue.Int64Exact(180)),
					stateCheckASGWarmupAWS(resourceName, clients, 180),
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
						AutoScalingGroupName:  aws.String(target.ASGName),
						DefaultInstanceWarmup: aws.Int32(60),
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band drift: %v", err)
					}
				},
				Config:             testAccASGDefaultInstanceWarmupConfig(target, 180),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccASGDefaultInstanceWarmupConfig(target, 180),
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckASGWarmupAWS(resourceName, clients, 180),
					acctest.StateCheckMatch(t, before, capture, step2Patch),
				},
			},
			{
				Config: testAccASGDefaultInstanceWarmupConfig(target, 0),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("warmup_seconds"), knownvalue.Int64Exact(0)),
					stateCheckASGWarmupAWS(resourceName, clients, 0),
					acctest.StateCheckMatch(t, before, capture, stepZeroPatch),
				},
			},
			{
				Config: testAccASGDefaultInstanceWarmupConfig(target, -1),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("warmup_seconds"), knownvalue.Int64Exact(-1)),
					stateCheckASGWarmupAWS(resourceName, clients, -1),
					acctest.StateCheckMatch(t, before, capture, stepUnsetPatch),
				},
			},
		},
	})
}

func testAccASGDefaultInstanceWarmupConfig(target acctest.EBTarget, warmup int) string {
	return fmt.Sprintf(`%s
resource "ebhelper_asg_default_instance_warmup" "test" {
  asg_name       = %s
  warmup_seconds = %d
}
`, target.ConfigHeader, target.ASGNameExpr, warmup)
}

type asgWarmupAWS struct {
	address string
	clients *awsclient.Clients
	want    int32
}

func stateCheckASGWarmupAWS(address string, clients *awsclient.Clients, want int32) statecheck.StateCheck {
	return asgWarmupAWS{address: address, clients: clients, want: want}
}

func (c asgWarmupAWS) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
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
	got := int32(-1)
	if asg.DefaultInstanceWarmup != nil {
		got = *asg.DefaultInstanceWarmup
	}
	if got != c.want {
		resp.Error = fmt.Errorf("ASG %q DefaultInstanceWarmup=%d, want %d", asgName, got, c.want)
	}
}

func testAccCheckASGDefaultInstanceWarmupDestroy(t *testing.T, clients *awsclient.Clients, capture func(context.Context) (acctest.Snapshot, error), before acctest.Snapshot) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		ctx := context.Background()
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "ebhelper_asg_default_instance_warmup" {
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
