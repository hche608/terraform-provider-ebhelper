package asg_instance_protection_test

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

func TestAccASGInstanceProtection_basic(t *testing.T) {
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
			AutoScalingGroupName:             aws.String(target.ASGName),
			NewInstancesProtectedFromScaleIn: orig.NewInstancesProtectedFromScaleIn,
		})
	}

	resourceName := "ebhelper_asg_instance_protection.test"
	step1Patch := acctest.Patch{acctest.Set(acctest.P("asg", "NewInstancesProtectedFromScaleIn"), true)}
	step2Patch := acctest.Patch{acctest.Set(acctest.P("asg", "NewInstancesProtectedFromScaleIn"), false)}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        target.ExternalProviders,
		CheckDestroy:             testAccCheckASGInstanceProtectionDestroy(t, clients, capture, before),
		Steps: []resource.TestStep{
			{
				Config: testAccASGInstanceProtectionConfig(target, true),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("protect_from_scale_in"), knownvalue.Bool(true)),
					stateCheckASGInstanceProtectionAWS(resourceName, clients, true),
					acctest.StateCheckMatch(t, before, capture, step1Patch),
				},
			},
			{
				Config: testAccASGInstanceProtectionConfig(target, false),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("protect_from_scale_in"), knownvalue.Bool(false)),
					stateCheckASGInstanceProtectionAWS(resourceName, clients, false),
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
						AutoScalingGroupName:             aws.String(target.ASGName),
						NewInstancesProtectedFromScaleIn: aws.Bool(true),
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band drift: %v", err)
					}
				},
				Config:             testAccASGInstanceProtectionConfig(target, false),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccASGInstanceProtectionConfig(target, false),
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckASGInstanceProtectionAWS(resourceName, clients, false),
					acctest.StateCheckMatch(t, before, capture, step2Patch),
				},
			},
		},
	})
}

func testAccASGInstanceProtectionConfig(target acctest.EBTarget, protect bool) string {
	return fmt.Sprintf(`%s
resource "ebhelper_asg_instance_protection" "test" {
  asg_name              = %s
  protect_from_scale_in = %t
}
`, target.ConfigHeader, target.ASGNameExpr, protect)
}

type asgInstanceProtectionAWS struct {
	address string
	clients *awsclient.Clients
	want    bool
}

func stateCheckASGInstanceProtectionAWS(address string, clients *awsclient.Clients, want bool) statecheck.StateCheck {
	return asgInstanceProtectionAWS{address: address, clients: clients, want: want}
}

func (c asgInstanceProtectionAWS) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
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
	if got := aws.ToBool(asg.NewInstancesProtectedFromScaleIn); got != c.want {
		resp.Error = fmt.Errorf("ASG %q NewInstancesProtectedFromScaleIn=%t, want %t", asgName, got, c.want)
	}
}

func testAccCheckASGInstanceProtectionDestroy(t *testing.T, clients *awsclient.Clients, capture func(context.Context) (acctest.Snapshot, error), before acctest.Snapshot) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		ctx := context.Background()
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "ebhelper_asg_instance_protection" {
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
