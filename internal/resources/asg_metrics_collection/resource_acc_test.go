package asg_metrics_collection_test

import (
	"context"
	"fmt"
	"sort"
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

func TestAccASGMetricsCollection_basic(t *testing.T) {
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
			if _, err := clients.AutoScaling.DisableMetricsCollection(context.Background(), &autoscaling.DisableMetricsCollectionInput{
				AutoScalingGroupName: aws.String(target.ASGName),
			}); err != nil {
				t.Errorf("failed to disable ASG %q metrics collection: %v", target.ASGName, err)
				return
			}
			if len(orig.EnabledMetrics) > 0 {
				byGran := map[string][]string{}
				for _, m := range orig.EnabledMetrics {
					if m.Metric != nil {
						gran := aws.ToString(m.Granularity)
						if gran == "" {
							gran = "1Minute"
						}
						byGran[gran] = append(byGran[gran], *m.Metric)
					}
				}
				for gran, metrics := range byGran {
					if _, err := clients.AutoScaling.EnableMetricsCollection(context.Background(), &autoscaling.EnableMetricsCollectionInput{
						AutoScalingGroupName: aws.String(target.ASGName),
						Granularity:          aws.String(gran),
						Metrics:              metrics,
					}); err != nil {
						t.Errorf("failed to restore ASG %q metrics collection: %v", target.ASGName, err)
					}
				}
			}
		})
	}

	resourceName := "ebhelper_asg_metrics_collection.test"
	step1Patch := acctest.Patch{
		acctest.Set(acctest.P("asg", "EnabledMetrics"), []map[string]any{
			{"Granularity": "1Minute", "Metric": "GroupMaxSize"},
			{"Granularity": "1Minute", "Metric": "GroupMinSize"},
		}),
	}
	step2Patch := acctest.Patch{
		acctest.Set(acctest.P("asg", "EnabledMetrics"), []map[string]any{
			{"Granularity": "1Minute", "Metric": "GroupMinSize"},
			{"Granularity": "1Minute", "Metric": "GroupTotalInstances"},
		}),
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        target.ExternalProviders,
		CheckDestroy:             testAccCheckASGMetricsCollectionDestroy(t, clients, capture, before),
		Steps: []resource.TestStep{
			{
				Config: testAccASGMetricsCollectionConfig(target, `"GroupMinSize", "GroupMaxSize"`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("granularity"), knownvalue.StringExact("1Minute")),
					stateCheckASGMetricsCollectionAWS(resourceName, clients, []string{"GroupMaxSize", "GroupMinSize"}),
					acctest.StateCheckMatch(t, before, capture, step1Patch),
				},
			},
			{
				Config: testAccASGMetricsCollectionConfig(target, `"GroupMinSize", "GroupTotalInstances"`),
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckASGMetricsCollectionAWS(resourceName, clients, []string{"GroupMinSize", "GroupTotalInstances"}),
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
					_, err := clients.AutoScaling.DisableMetricsCollection(context.Background(), &autoscaling.DisableMetricsCollectionInput{
						AutoScalingGroupName: aws.String(target.ASGName),
						Metrics:              []string{"GroupTotalInstances"},
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band drift: %v", err)
					}
				},
				Config:             testAccASGMetricsCollectionConfig(target, `"GroupMinSize", "GroupTotalInstances"`),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccASGMetricsCollectionConfig(target, `"GroupMinSize", "GroupTotalInstances"`),
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckASGMetricsCollectionAWS(resourceName, clients, []string{"GroupMinSize", "GroupTotalInstances"}),
					acctest.StateCheckMatch(t, before, capture, step2Patch),
				},
			},
		},
	})
}

func testAccASGMetricsCollectionConfig(target acctest.EBTarget, metricsHCL string) string {
	return fmt.Sprintf(`%s
resource "ebhelper_asg_metrics_collection" "test" {
  asg_name    = %s
  granularity = "1Minute"
  metrics     = [%s]
}
`, target.ConfigHeader, target.ASGNameExpr, metricsHCL)
}

type asgMetricsCollectionAWS struct {
	address string
	clients *awsclient.Clients
	want    []string
}

func stateCheckASGMetricsCollectionAWS(address string, clients *awsclient.Clients, want []string) statecheck.StateCheck {
	return asgMetricsCollectionAWS{address: address, clients: clients, want: want}
}

func (c asgMetricsCollectionAWS) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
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
	var got []string
	for _, m := range asg.EnabledMetrics {
		got = append(got, aws.ToString(m.Metric))
	}
	sort.Strings(got)
	want := append([]string(nil), c.want...)
	sort.Strings(want)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		resp.Error = fmt.Errorf("ASG %q EnabledMetrics=%v, want %v", asgName, got, want)
	}
}

func testAccCheckASGMetricsCollectionDestroy(t *testing.T, clients *awsclient.Clients, capture func(context.Context) (acctest.Snapshot, error), before acctest.Snapshot) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		ctx := context.Background()
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "ebhelper_asg_metrics_collection" {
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
