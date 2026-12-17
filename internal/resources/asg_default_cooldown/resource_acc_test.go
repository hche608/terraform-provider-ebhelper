package asg_default_cooldown_test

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

func TestAccASGDefaultCooldown_basic(t *testing.T) {
	acctest.PreCheck(t)
	target := acctest.ResolveEBTarget(t)
	clients := acctest.NewAWSClients(t)

	if target.Existing {
		orig, err := acctest.GetASG(context.Background(), clients, target.ASGName)
		if err != nil || orig == nil {
			t.Fatalf("failed to capture baseline ASG %q: %v", target.ASGName, err)
		}
		acctest.RestoreASGOnCleanup(t, clients, target, &autoscaling.UpdateAutoScalingGroupInput{
			AutoScalingGroupName: aws.String(target.ASGName),
			DefaultCooldown:      orig.DefaultCooldown,
		})
	}

	resourceName := "ebhelper_asg_default_cooldown.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        target.ExternalProviders,
		CheckDestroy:             testAccCheckASGDefaultCooldownDestroy(clients),
		Steps: []resource.TestStep{
			{
				Config: testAccASGDefaultCooldownConfig(target, 180),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("cooldown_seconds"), knownvalue.Int64Exact(180)),
					stateCheckASGDefaultCooldownAWS(resourceName, clients, 180),
				},
			},
			{
				Config: testAccASGDefaultCooldownConfig(target, 240),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("cooldown_seconds"), knownvalue.Int64Exact(240)),
					stateCheckASGDefaultCooldownAWS(resourceName, clients, 240),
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
						DefaultCooldown:      aws.Int32(90),
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band drift: %v", err)
					}
				},
				Config:             testAccASGDefaultCooldownConfig(target, 240),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccASGDefaultCooldownConfig(target, 240),
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckASGDefaultCooldownAWS(resourceName, clients, 240),
				},
			},
		},
	})
}

func testAccASGDefaultCooldownConfig(target acctest.EBTarget, cooldown int) string {
	return fmt.Sprintf(`%s
resource "ebhelper_asg_default_cooldown" "test" {
  asg_name         = %s
  cooldown_seconds = %d
}
`, target.ConfigHeader, target.ASGNameExpr, cooldown)
}

type asgCooldownAWS struct {
	address string
	clients *awsclient.Clients
	want    int32
}

func stateCheckASGDefaultCooldownAWS(address string, clients *awsclient.Clients, want int32) statecheck.StateCheck {
	return asgCooldownAWS{address: address, clients: clients, want: want}
}

func (c asgCooldownAWS) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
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
	if got := aws.ToInt32(asg.DefaultCooldown); got != c.want {
		resp.Error = fmt.Errorf("ASG %q DefaultCooldown=%d, want %d", asgName, got, c.want)
	}
}

func testAccCheckASGDefaultCooldownDestroy(clients *awsclient.Clients) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "ebhelper_asg_default_cooldown" {
				continue
			}
			asg, err := acctest.GetASG(context.Background(), clients, rs.Primary.ID)
			if err != nil {
				return err
			}
			if asg == nil {
				continue
			}
			if got := aws.ToInt32(asg.DefaultCooldown); got != 300 {
				return fmt.Errorf("ASG %q DefaultCooldown=%d after destroy, want 300", rs.Primary.ID, got)
			}
		}
		return nil
	}
}
