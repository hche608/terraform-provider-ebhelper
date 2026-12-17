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

	if target.Existing {
		orig, err := acctest.GetASG(context.Background(), clients, target.ASGName)
		if err != nil || orig == nil {
			t.Fatalf("failed to capture baseline ASG %q: %v", target.ASGName, err)
		}
		restoreWarmup := aws.Int32(-1)
		if orig.DefaultInstanceWarmup != nil {
			restoreWarmup = orig.DefaultInstanceWarmup
		}
		acctest.RestoreASGOnCleanup(t, clients, target, &autoscaling.UpdateAutoScalingGroupInput{
			AutoScalingGroupName:  aws.String(target.ASGName),
			DefaultInstanceWarmup: restoreWarmup,
		})
	}

	resourceName := "ebhelper_asg_default_instance_warmup.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        target.ExternalProviders,
		CheckDestroy:             testAccCheckASGDefaultInstanceWarmupDestroy(clients),
		Steps: []resource.TestStep{
			{
				Config: testAccASGDefaultInstanceWarmupConfig(target, 120),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("warmup_seconds"), knownvalue.Int64Exact(120)),
					stateCheckASGWarmupAWS(resourceName, clients, 120),
				},
			},
			{
				Config: testAccASGDefaultInstanceWarmupConfig(target, 180),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("warmup_seconds"), knownvalue.Int64Exact(180)),
					stateCheckASGWarmupAWS(resourceName, clients, 180),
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
	if got := aws.ToInt32(asg.DefaultInstanceWarmup); got != c.want {
		resp.Error = fmt.Errorf("ASG %q DefaultInstanceWarmup=%d, want %d", asgName, got, c.want)
	}
}

func testAccCheckASGDefaultInstanceWarmupDestroy(clients *awsclient.Clients) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "ebhelper_asg_default_instance_warmup" {
				continue
			}
			asg, err := acctest.GetASG(context.Background(), clients, rs.Primary.ID)
			if err != nil {
				return err
			}
			if asg == nil {
				continue
			}
			if asg.DefaultInstanceWarmup != nil && aws.ToInt32(asg.DefaultInstanceWarmup) != -1 {
				return fmt.Errorf("ASG %q DefaultInstanceWarmup=%d after destroy, want nil/-1", rs.Primary.ID, aws.ToInt32(asg.DefaultInstanceWarmup))
			}
		}
		return nil
	}
}
