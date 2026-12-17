package asg_max_instance_lifetime_test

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

func TestAccASGMaxInstanceLifetime_basic(t *testing.T) {
	acctest.PreCheck(t)
	target := acctest.ResolveEBTarget(t)
	clients := acctest.NewAWSClients(t)

	if target.Existing {
		orig, err := acctest.GetASG(context.Background(), clients, target.ASGName)
		if err != nil || orig == nil {
			t.Fatalf("failed to capture baseline ASG %q: %v", target.ASGName, err)
		}
		restoreLifetime := aws.Int32(0)
		if orig.MaxInstanceLifetime != nil {
			restoreLifetime = orig.MaxInstanceLifetime
		}
		acctest.RestoreASGOnCleanup(t, clients, target, &autoscaling.UpdateAutoScalingGroupInput{
			AutoScalingGroupName: aws.String(target.ASGName),
			MaxInstanceLifetime:  restoreLifetime,
		})
	}

	resourceName := "ebhelper_asg_max_instance_lifetime.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        target.ExternalProviders,
		CheckDestroy:             testAccCheckASGMaxInstanceLifetimeDestroy(clients),
		Steps: []resource.TestStep{
			{
				Config: testAccASGMaxInstanceLifetimeConfig(target, 86400),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("max_instance_lifetime_seconds"), knownvalue.Int64Exact(86400)),
					stateCheckASGMaxLifetimeAWS(resourceName, clients, 86400),
				},
			},
			{
				Config: testAccASGMaxInstanceLifetimeConfig(target, 172800),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("max_instance_lifetime_seconds"), knownvalue.Int64Exact(172800)),
					stateCheckASGMaxLifetimeAWS(resourceName, clients, 172800),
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
						MaxInstanceLifetime:  aws.Int32(259200),
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band drift: %v", err)
					}
				},
				Config:             testAccASGMaxInstanceLifetimeConfig(target, 172800),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccASGMaxInstanceLifetimeConfig(target, 172800),
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckASGMaxLifetimeAWS(resourceName, clients, 172800),
				},
			},
		},
	})
}

func testAccASGMaxInstanceLifetimeConfig(target acctest.EBTarget, lifetime int) string {
	return fmt.Sprintf(`%s
resource "ebhelper_asg_max_instance_lifetime" "test" {
  asg_name                      = %s
  max_instance_lifetime_seconds = %d
}
`, target.ConfigHeader, target.ASGNameExpr, lifetime)
}

type asgMaxLifetimeAWS struct {
	address string
	clients *awsclient.Clients
	want    int32
}

func stateCheckASGMaxLifetimeAWS(address string, clients *awsclient.Clients, want int32) statecheck.StateCheck {
	return asgMaxLifetimeAWS{address: address, clients: clients, want: want}
}

func (c asgMaxLifetimeAWS) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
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
	if got := aws.ToInt32(asg.MaxInstanceLifetime); got != c.want {
		resp.Error = fmt.Errorf("ASG %q MaxInstanceLifetime=%d, want %d", asgName, got, c.want)
	}
}

func testAccCheckASGMaxInstanceLifetimeDestroy(clients *awsclient.Clients) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "ebhelper_asg_max_instance_lifetime" {
				continue
			}
			asg, err := acctest.GetASG(context.Background(), clients, rs.Primary.ID)
			if err != nil {
				return err
			}
			if asg == nil {
				continue
			}
			if got := aws.ToInt32(asg.MaxInstanceLifetime); got != 0 {
				return fmt.Errorf("ASG %q MaxInstanceLifetime=%d after destroy, want 0", rs.Primary.ID, got)
			}
		}
		return nil
	}
}
