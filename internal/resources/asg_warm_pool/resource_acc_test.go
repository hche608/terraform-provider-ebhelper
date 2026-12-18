package asg_warm_pool_test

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

func TestAccASGWarmPool_basic(t *testing.T) {
	acctest.PreCheck(t)
	target := acctest.ResolveEBTarget(t)
	clients := acctest.NewAWSClients(t)

	var before acctest.Snapshot
	capture := func(ctx context.Context) (acctest.Snapshot, error) {
		return acctest.CaptureASGWithEB(ctx, clients, target.ASGName, target.AppName, target.EnvName)
	}
	if target.Existing {
		var err error
		before, err = capture(context.Background())
		if err != nil {
			t.Fatalf("failed to capture baseline snapshot for %q: %v", target.ASGName, err)
		}
		// Register exact-match check before restore cleanup so LIFO runs it after restore.
		t.Cleanup(func() {
			afterRestore, err := capture(context.Background())
			if err != nil {
				t.Errorf("failed to capture post-restore snapshot for %q: %v", target.ASGName, err)
				return
			}
			acctest.AssertMatch(t, before, afterRestore, nil)
		})
		t.Cleanup(func() {
			wpOut, err := clients.AutoScaling.DescribeWarmPool(context.Background(), &autoscaling.DescribeWarmPoolInput{
				AutoScalingGroupName: aws.String(target.ASGName),
			})
			if err == nil && wpOut.WarmPoolConfiguration != nil {
				_, _ = clients.AutoScaling.DeleteWarmPool(context.Background(), &autoscaling.DeleteWarmPoolInput{
					AutoScalingGroupName: aws.String(target.ASGName),
					ForceDelete:          aws.Bool(true),
				})
			}
		})
	}

	resourceName := "ebhelper_asg_warm_pool.test"
	step1Patch := acctest.Patch{
		acctest.Set(acctest.P("asg", "WarmPoolSize"), 0),
		acctest.Set(acctest.P("asg", "WarmPoolConfiguration"), map[string]any{
			"MinSize":                  0,
			"MaxGroupPreparedCapacity": 0,
			"PoolState":                "Stopped",
			"Status":                   "",
			"InstanceReusePolicy": map[string]any{
				"ReuseOnScaleIn": false,
			},
		}),
	}
	step2Patch := acctest.Patch{
		acctest.Set(acctest.P("asg", "WarmPoolSize"), 0),
		acctest.Set(acctest.P("asg", "WarmPoolConfiguration"), map[string]any{
			"MinSize":                  0,
			"MaxGroupPreparedCapacity": 0,
			"PoolState":                "Stopped",
			"Status":                   "",
			"InstanceReusePolicy": map[string]any{
				"ReuseOnScaleIn": true,
			},
		}),
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        target.ExternalProviders,
		CheckDestroy:             testAccCheckASGWarmPoolDestroy(t, clients, capture, before),
		Steps: []resource.TestStep{
			{
				Config: testAccASGWarmPoolConfig(target, false),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("pool_state"), knownvalue.StringExact("Stopped")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("min_size"), knownvalue.Int64Exact(0)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("max_group_prepared_capacity"), knownvalue.Int64Exact(0)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("reuse_on_scale_in"), knownvalue.Bool(false)),
					stateCheckASGWarmPoolAWS(resourceName, clients, false),
					acctest.StateCheckMatch(t, before, capture, step1Patch),
				},
			},
			{
				Config: testAccASGWarmPoolConfig(target, true),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("reuse_on_scale_in"), knownvalue.Bool(true)),
					stateCheckASGWarmPoolAWS(resourceName, clients, true),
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
					_, err := clients.AutoScaling.PutWarmPool(context.Background(), &autoscaling.PutWarmPoolInput{
						AutoScalingGroupName:     aws.String(target.ASGName),
						PoolState:                asgtypes.WarmPoolStateStopped,
						MinSize:                  aws.Int32(0),
						MaxGroupPreparedCapacity: aws.Int32(0),
						InstanceReusePolicy:      &asgtypes.InstanceReusePolicy{ReuseOnScaleIn: aws.Bool(false)},
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band drift: %v", err)
					}
				},
				Config:             testAccASGWarmPoolConfig(target, true),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccASGWarmPoolConfig(target, true),
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckASGWarmPoolAWS(resourceName, clients, true),
					acctest.StateCheckMatch(t, before, capture, step2Patch),
				},
			},
		},
	})
}

func testAccASGWarmPoolConfig(target acctest.EBTarget, reuseOnScaleIn bool) string {
	return fmt.Sprintf(`%s
resource "ebhelper_asg_warm_pool" "test" {
  asg_name                    = %s
  pool_state                  = "Stopped"
  min_size                    = 0
  max_group_prepared_capacity = 0
  reuse_on_scale_in           = %t
}
`, target.ConfigHeader, target.ASGNameExpr, reuseOnScaleIn)
}

type asgWarmPoolAWS struct {
	address   string
	clients   *awsclient.Clients
	wantReuse bool
}

func stateCheckASGWarmPoolAWS(address string, clients *awsclient.Clients, wantReuse bool) statecheck.StateCheck {
	return asgWarmPoolAWS{address: address, clients: clients, wantReuse: wantReuse}
}

func (c asgWarmPoolAWS) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	r, err := acctest.StateResourceAtAddress(req.State, c.address)
	if err != nil {
		resp.Error = err
		return
	}
	asgName, _ := r.AttributeValues["asg_name"].(string)
	out, err := c.clients.AutoScaling.DescribeWarmPool(ctx, &autoscaling.DescribeWarmPoolInput{
		AutoScalingGroupName: aws.String(asgName),
	})
	if err != nil || out.WarmPoolConfiguration == nil {
		resp.Error = fmt.Errorf("failed to describe warm pool for ASG %q: %w", asgName, err)
		return
	}
	gotReuse := out.WarmPoolConfiguration.InstanceReusePolicy != nil && aws.ToBool(out.WarmPoolConfiguration.InstanceReusePolicy.ReuseOnScaleIn)
	if gotReuse != c.wantReuse {
		resp.Error = fmt.Errorf("ASG %q WarmPool ReuseOnScaleIn=%t, want %t", asgName, gotReuse, c.wantReuse)
	}
}

func testAccCheckASGWarmPoolDestroy(t *testing.T, clients *awsclient.Clients, capture func(context.Context) (acctest.Snapshot, error), before acctest.Snapshot) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		ctx := context.Background()
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "ebhelper_asg_warm_pool" {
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
