package asg_suspended_processes_test

import (
	"context"
	"fmt"
	"sort"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hche608/terraform-provider-ebhelper/internal/acctest"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
)

func TestAccASGSuspendedProcesses_basic(t *testing.T) {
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
			origSet := map[string]bool{}
			var origNames []string
			for _, sp := range orig.SuspendedProcesses {
				if sp.ProcessName != nil {
					origSet[*sp.ProcessName] = true
					origNames = append(origNames, *sp.ProcessName)
				}
			}
			var toResume []string
			for _, name := range []string{"AlarmNotification", "ScheduledActions"} {
				if !origSet[name] {
					toResume = append(toResume, name)
				}
			}
			if len(toResume) > 0 {
				if _, err := clients.AutoScaling.ResumeProcesses(context.Background(), &autoscaling.ResumeProcessesInput{
					AutoScalingGroupName: aws.String(target.ASGName),
					ScalingProcesses:     toResume,
				}); err != nil {
					t.Errorf("failed to resume ASG %q processes: %v", target.ASGName, err)
				}
			}
			if len(origNames) > 0 {
				if _, err := clients.AutoScaling.SuspendProcesses(context.Background(), &autoscaling.SuspendProcessesInput{
					AutoScalingGroupName: aws.String(target.ASGName),
					ScalingProcesses:     origNames,
				}); err != nil {
					t.Errorf("failed to restore ASG %q suspended processes: %v", target.ASGName, err)
				}
			}
		})
	}

	resourceName := "ebhelper_asg_suspended_processes.test"
	step1Patch := acctest.Patch{
		acctest.Set(acctest.P("asg", "SuspendedProcesses"), []map[string]any{
			{"ProcessName": "AlarmNotification"},
		}),
	}
	step2Patch := acctest.Patch{
		acctest.Set(acctest.P("asg", "SuspendedProcesses"), []map[string]any{
			{"ProcessName": "AlarmNotification"},
			{"ProcessName": "ScheduledActions"},
		}),
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        target.ExternalProviders,
		CheckDestroy:             testAccCheckASGSuspendedProcessesDestroy(t, clients, capture, before),
		Steps: []resource.TestStep{
			{
				Config: testAccASGSuspendedProcessesConfig(target, `"AlarmNotification"`),
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckASGSuspendedProcessesAWS(resourceName, clients, []string{"AlarmNotification"}),
					acctest.StateCheckMatch(t, before, capture, step1Patch),
				},
			},
			{
				Config: testAccASGSuspendedProcessesConfig(target, `"AlarmNotification", "ScheduledActions"`),
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckASGSuspendedProcessesAWS(resourceName, clients, []string{"AlarmNotification", "ScheduledActions"}),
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
					_, err := clients.AutoScaling.ResumeProcesses(context.Background(), &autoscaling.ResumeProcessesInput{
						AutoScalingGroupName: aws.String(target.ASGName),
						ScalingProcesses:     []string{"ScheduledActions"},
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band drift: %v", err)
					}
				},
				Config:             testAccASGSuspendedProcessesConfig(target, `"AlarmNotification", "ScheduledActions"`),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccASGSuspendedProcessesConfig(target, `"AlarmNotification", "ScheduledActions"`),
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckASGSuspendedProcessesAWS(resourceName, clients, []string{"AlarmNotification", "ScheduledActions"}),
					acctest.StateCheckMatch(t, before, capture, step2Patch),
				},
			},
		},
	})
}

func testAccASGSuspendedProcessesConfig(target acctest.EBTarget, procsHCL string) string {
	return fmt.Sprintf(`%s
resource "ebhelper_asg_suspended_processes" "test" {
  asg_name  = %s
  processes = [%s]
}
`, target.ConfigHeader, target.ASGNameExpr, procsHCL)
}

type asgSuspendedProcessesAWS struct {
	address string
	clients *awsclient.Clients
	want    []string
}

func stateCheckASGSuspendedProcessesAWS(address string, clients *awsclient.Clients, want []string) statecheck.StateCheck {
	return asgSuspendedProcessesAWS{address: address, clients: clients, want: want}
}

func (c asgSuspendedProcessesAWS) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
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
	for _, p := range asg.SuspendedProcesses {
		got = append(got, aws.ToString(p.ProcessName))
	}
	sort.Strings(got)
	want := append([]string(nil), c.want...)
	sort.Strings(want)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		resp.Error = fmt.Errorf("ASG %q SuspendedProcesses=%v, want %v", asgName, got, want)
	}
}

func testAccCheckASGSuspendedProcessesDestroy(t *testing.T, clients *awsclient.Clients, capture func(context.Context) (acctest.Snapshot, error), before acctest.Snapshot) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		ctx := context.Background()
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "ebhelper_asg_suspended_processes" {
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
