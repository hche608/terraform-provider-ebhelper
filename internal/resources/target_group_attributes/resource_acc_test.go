package target_group_attributes_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbtypes "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/aws/smithy-go"
	tfacctest "github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hche608/terraform-provider-ebhelper/internal/acctest"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
)

func TestAccTargetGroupAttributes_existingNLB(t *testing.T) {
	acctest.PreCheck(t)
	target := acctest.ResolveEBTarget(t)
	if !target.Existing || target.LBType != "network" {
		t.Skipf("existing NLB EB environment required for TestAccTargetGroupAttributes_existingNLB (existing=%v, lb_type=%q)", target.Existing, target.LBType)
	}

	clients := acctest.NewAWSClients(t)
	ctx := context.Background()

	asgOut, err := clients.AutoScaling.DescribeAutoScalingGroups(ctx, &autoscaling.DescribeAutoScalingGroupsInput{
		AutoScalingGroupNames: []string{target.ASGName},
	})
	if err != nil || len(asgOut.AutoScalingGroups) == 0 || len(asgOut.AutoScalingGroups[0].TargetGroupARNs) == 0 {
		t.Fatalf("failed to discover Target Group ARN for ASG %q: %v", target.ASGName, err)
	}
	tgARN := asgOut.AutoScalingGroups[0].TargetGroupARNs[0]

	before, err := acctest.CaptureTGWithEB(ctx, clients, tgARN, target.AppName, target.EnvName)
	if err != nil || before == nil {
		t.Fatalf("failed to capture baseline TG snapshot for %q: %v", tgARN, err)
	}

	restoreKeys := []string{
		"deregistration_delay.timeout_seconds",
		"deregistration_delay.connection_termination.enabled",
		"load_balancing.cross_zone.enabled",
	}
	tgMap, _ := before["tg"].(map[string]any)
	origAttrs, _ := tgMap["Attributes"].(map[string]any)
	t.Cleanup(func() {
		var attrs []elbtypes.TargetGroupAttribute
		for _, k := range restoreKeys {
			if v, ok := origAttrs[k].(string); ok && v != "" {
				attrs = append(attrs, elbtypes.TargetGroupAttribute{
					Key:   aws.String(k),
					Value: aws.String(v),
				})
			}
		}
		if len(attrs) > 0 {
			if _, err := clients.ELBv2.ModifyTargetGroupAttributes(context.Background(), &elasticloadbalancingv2.ModifyTargetGroupAttributesInput{
				TargetGroupArn: aws.String(tgARN),
				Attributes:     attrs,
			}); err != nil {
				t.Errorf("failed to restore TG %q baseline attributes: %v", tgARN, err)
			}
		}
		afterRestore, err := acctest.CaptureTGWithEB(context.Background(), clients, tgARN, target.AppName, target.EnvName)
		if err != nil {
			t.Errorf("failed to capture TG %q after restore: %v", tgARN, err)
			return
		}
		acctest.AssertMatch(t, before, afterRestore, nil)
	})

	resourceName := "ebhelper_target_group_attributes.test"

	step1Attrs := map[string]string{
		"deregistration_delay.timeout_seconds":                "45",
		"deregistration_delay.connection_termination.enabled": "true",
		"load_balancing.cross_zone.enabled":                   "true",
	}
	step2Attrs := map[string]string{
		"deregistration_delay.timeout_seconds":                "30",
		"deregistration_delay.connection_termination.enabled": "false",
		"load_balancing.cross_zone.enabled":                   "use_load_balancer_configuration",
	}
	step1Patch := tgPatchFromMap(step1Attrs)
	step2Patch := tgPatchFromMap(step2Attrs)

	captureTG := func(ctx context.Context) (acctest.Snapshot, error) {
		return acctest.CaptureTGWithEB(ctx, clients, tgARN, target.AppName, target.EnvName)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccTGAttributesConfig(fmt.Sprintf("%q", tgARN), step1Attrs),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("deregistration_delay.timeout_seconds"), knownvalue.StringExact("45")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("deregistration_delay.connection_termination.enabled"), knownvalue.StringExact("true")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("load_balancing.cross_zone.enabled"), knownvalue.StringExact("true")),
					acctest.StateCheckMatch(t, before, captureTG, step1Patch),
				},
			},
			{
				Config: testAccTGAttributesConfig(fmt.Sprintf("%q", tgARN), step2Attrs),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("deregistration_delay.timeout_seconds"), knownvalue.StringExact("30")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("deregistration_delay.connection_termination.enabled"), knownvalue.StringExact("false")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("load_balancing.cross_zone.enabled"), knownvalue.StringExact("use_load_balancer_configuration")),
					acctest.StateCheckMatch(t, before, captureTG, step2Patch),
				},
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"attributes"},
			},
			{
				PreConfig: func() {
					_, err := clients.ELBv2.ModifyTargetGroupAttributes(context.Background(), &elasticloadbalancingv2.ModifyTargetGroupAttributesInput{
						TargetGroupArn: aws.String(tgARN),
						Attributes: []elbtypes.TargetGroupAttribute{{
							Key:   aws.String("deregistration_delay.timeout_seconds"),
							Value: aws.String("60"),
						}},
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band TG drift: %v", err)
					}
				},
				Config:             testAccTGAttributesConfig(fmt.Sprintf("%q", tgARN), step2Attrs),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccTGAttributesConfig(fmt.Sprintf("%q", tgARN), step2Attrs),
				ConfigStateChecks: []statecheck.StateCheck{
					acctest.StateCheckMatch(t, before, captureTG, step2Patch),
				},
			},
		},
	})
}

func TestAccTargetGroupAttributes_ephemeralALB(t *testing.T) {
	acctest.PreCheck(t)
	target := acctest.ResolveEBTarget(t)
	clients := acctest.NewAWSClients(t)

	var beforeEB acctest.Snapshot
	if target.Existing {
		var err error
		beforeEB, err = acctest.CaptureEB(context.Background(), clients, target.AppName, target.EnvName)
		if err != nil {
			t.Fatalf("failed to capture baseline EB %s/%s: %v", target.AppName, target.EnvName, err)
		}
	}

	vpcID, subnetIDs := acctest.ResolveVPCAndSubnets(t)
	suffix := tfacctest.RandStringFromCharSet(8, tfacctest.CharSetAlphaNum)
	tempALBName := acctest.EphemeralPrefix + suffix
	tempTGName := acctest.EphemeralPrefix + "tg-" + suffix
	tempSGName := tempALBName + "-sg"

	extProviders := map[string]resource.ExternalProvider{
		"aws": {
			Source:            "hashicorp/aws",
			VersionConstraint: "~> 6.0",
		},
	}
	header := tempALBTGConfig(tempALBName, tempTGName, tempSGName, vpcID, subnetIDs)

	var resolvedTGARN string
	before := acctest.Snapshot{}

	step1Attrs := map[string]string{
		"slow_start.duration_seconds":   "30",
		"load_balancing.algorithm.type": "round_robin",
	}
	step2Attrs := map[string]string{
		"slow_start.duration_seconds":   "0",
		"load_balancing.algorithm.type": "least_outstanding_requests",
	}
	step1Patch := tgPatchFromMap(step1Attrs)
	step2Patch := tgPatchFromMap(step2Attrs)

	captureTG := func(ctx context.Context) (acctest.Snapshot, error) {
		tgARN := resolveTGARN(t, clients, resolvedTGARN, tempTGName)
		return acctest.CaptureTGWithEB(ctx, clients, tgARN, target.AppName, target.EnvName)
	}

	resourceName := "ebhelper_target_group_attributes.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        extProviders,
		CheckDestroy:             testAccCheckTempALBTGDestroy(t, clients, target, tempALBName, tempTGName, tempSGName, beforeEB),
		Steps: []resource.TestStep{
			{
				Config: header,
				ConfigStateChecks: []statecheck.StateCheck{
					captureTGIntoCheck(clients, tempTGName, target, &resolvedTGARN, before),
				},
			},
			{
				Config: header + testAccTGAttributesConfig("aws_lb_target_group.temp_tg.arn", step1Attrs),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("slow_start.duration_seconds"), knownvalue.StringExact("30")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("load_balancing.algorithm.type"), knownvalue.StringExact("round_robin")),
					acctest.StateCheckMatch(t, before, captureTG, step1Patch),
				},
			},
			{
				Config: header + testAccTGAttributesConfig("aws_lb_target_group.temp_tg.arn", step2Attrs),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("slow_start.duration_seconds"), knownvalue.StringExact("0")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("load_balancing.algorithm.type"), knownvalue.StringExact("least_outstanding_requests")),
					acctest.StateCheckMatch(t, before, captureTG, step2Patch),
				},
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"attributes"},
			},
			{
				PreConfig: func() {
					tgARN := resolveTGARN(t, clients, resolvedTGARN, tempTGName)
					_, err := clients.ELBv2.ModifyTargetGroupAttributes(context.Background(), &elasticloadbalancingv2.ModifyTargetGroupAttributesInput{
						TargetGroupArn: aws.String(tgARN),
						Attributes: []elbtypes.TargetGroupAttribute{{
							Key:   aws.String("load_balancing.algorithm.type"),
							Value: aws.String("round_robin"),
						}},
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band TG drift: %v", err)
					}
				},
				Config:             header + testAccTGAttributesConfig("aws_lb_target_group.temp_tg.arn", step2Attrs),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: header + testAccTGAttributesConfig("aws_lb_target_group.temp_tg.arn", step2Attrs),
				ConfigStateChecks: []statecheck.StateCheck{
					acctest.StateCheckMatch(t, before, captureTG, step2Patch),
				},
			},
		},
	})
}

func tgPatchFromMap(attrs map[string]string) acctest.Patch {
	patch := make(acctest.Patch, 0, len(attrs))
	for k, v := range attrs {
		patch = append(patch, acctest.Set(acctest.P("tg", "Attributes", k), v))
	}
	return patch
}

func testAccTGAttributesConfig(tgARNExpr string, attrs map[string]string) string {
	var entries []string
	for k, v := range attrs {
		entries = append(entries, fmt.Sprintf("    %q = %q", k, v))
	}
	return fmt.Sprintf(`
resource "ebhelper_target_group_attributes" "test" {
  target_group_arn = %s
  attributes = {
%s
  }
}
`, tgARNExpr, strings.Join(entries, "\n"))
}

func tempALBTGConfig(albName, tgName, sgName, vpcID string, subnetIDs []string) string {
	quotedSubnets := make([]string, len(subnetIDs))
	for i, id := range subnetIDs {
		quotedSubnets[i] = fmt.Sprintf("%q", id)
	}
	return fmt.Sprintf(`
provider "aws" {
  region = %[1]q
}

resource "aws_security_group" "temp_alb" {
  name        = %[2]q
  description = "Temporary SG for ebhelper_target_group_attributes acceptance test"
  vpc_id      = %[3]q
}

resource "aws_lb" "temp_alb" {
  name               = %[4]q
  internal           = true
  load_balancer_type = "application"
  security_groups    = [aws_security_group.temp_alb.id]
  subnets            = [%[5]s]
}

resource "aws_lb_target_group" "temp_tg" {
  name     = %[6]q
  port     = 80
  protocol = "HTTP"
  vpc_id   = %[3]q

  lifecycle {
    ignore_changes = [
      slow_start,
      load_balancing_algorithm_type,
    ]
  }
}

resource "aws_lb_listener" "temp_http" {
  load_balancer_arn = aws_lb.temp_alb.arn
  port              = 80
  protocol          = "HTTP"

  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.temp_tg.arn
  }
}
`, acctest.Region(), sgName, vpcID, albName, strings.Join(quotedSubnets, ", "), tgName)
}

func resolveTGARN(t *testing.T, clients *awsclient.Clients, knownARN, tempTGName string) string {
	t.Helper()
	if knownARN != "" {
		return knownARN
	}
	out, err := clients.ELBv2.DescribeTargetGroups(context.Background(), &elasticloadbalancingv2.DescribeTargetGroupsInput{
		Names: []string{tempTGName},
	})
	if err != nil || len(out.TargetGroups) == 0 {
		t.Fatalf("failed to resolve temp TG %q: %v", tempTGName, err)
	}
	return aws.ToString(out.TargetGroups[0].TargetGroupArn)
}

type captureTGInto struct {
	clients     *awsclient.Clients
	tempTGName  string
	target      acctest.EBTarget
	resolvedARN *string
	out         acctest.Snapshot
}

func captureTGIntoCheck(clients *awsclient.Clients, tempTGName string, target acctest.EBTarget, resolvedARN *string, out acctest.Snapshot) statecheck.StateCheck {
	return captureTGInto{clients: clients, tempTGName: tempTGName, target: target, resolvedARN: resolvedARN, out: out}
}

func (c captureTGInto) CheckState(ctx context.Context, _ statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	out, err := c.clients.ELBv2.DescribeTargetGroups(ctx, &elasticloadbalancingv2.DescribeTargetGroupsInput{
		Names: []string{c.tempTGName},
	})
	if err != nil || len(out.TargetGroups) == 0 {
		resp.Error = fmt.Errorf("failed to resolve temp TG %q: %w", c.tempTGName, err)
		return
	}
	tgARN := aws.ToString(out.TargetGroups[0].TargetGroupArn)
	*c.resolvedARN = tgARN

	snap, err := acctest.CaptureTGWithEB(ctx, c.clients, tgARN, c.target.AppName, c.target.EnvName)
	if err != nil || snap == nil {
		resp.Error = fmt.Errorf("failed to capture baseline TG snapshot %q: %w", tgARN, err)
		return
	}
	for k, v := range snap {
		c.out[k] = v
	}
}

func testAccCheckTempALBTGDestroy(t *testing.T, clients *awsclient.Clients, target acctest.EBTarget, tempALBName, tempTGName, tempSGName string, beforeEB acctest.Snapshot) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		ctx := context.Background()

		_, err := clients.ELBv2.DescribeLoadBalancers(ctx, &elasticloadbalancingv2.DescribeLoadBalancersInput{
			Names: []string{tempALBName},
		})
		if err == nil {
			return fmt.Errorf("temporary ALB %q still exists after destroy", tempALBName)
		}
		var lbNotFound *elbtypes.LoadBalancerNotFoundException
		var apiErr smithy.APIError
		if !errors.As(err, &lbNotFound) && !(errors.As(err, &apiErr) && apiErr.ErrorCode() == "LoadBalancerNotFound") {
			return fmt.Errorf("unexpected error checking temporary ALB %q destroy: %w", tempALBName, err)
		}

		_, err = clients.ELBv2.DescribeTargetGroups(ctx, &elasticloadbalancingv2.DescribeTargetGroupsInput{
			Names: []string{tempTGName},
		})
		if err == nil {
			return fmt.Errorf("temporary TG %q still exists after destroy", tempTGName)
		}
		var tgNotFound *elbtypes.TargetGroupNotFoundException
		if !errors.As(err, &tgNotFound) && !(errors.As(err, &apiErr) && apiErr.ErrorCode() == "TargetGroupNotFound") {
			return fmt.Errorf("unexpected error checking temporary TG %q destroy: %w", tempTGName, err)
		}

		ec2Client, err := acctest.NewEC2Client(ctx, acctest.Region())
		if err != nil {
			return fmt.Errorf("creating EC2 client for destroy check: %w", err)
		}
		sgOut, err := ec2Client.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{
			Filters: []ec2types.Filter{{
				Name:   aws.String("group-name"),
				Values: []string{tempSGName},
			}},
		})
		if err != nil {
			return fmt.Errorf("describing temporary SG %q: %w", tempSGName, err)
		}
		if len(sgOut.SecurityGroups) > 0 {
			return fmt.Errorf("temporary SG %q still exists after destroy", tempSGName)
		}

		if beforeEB != nil {
			afterEB, err := acctest.CaptureEB(ctx, clients, target.AppName, target.EnvName)
			if err != nil {
				return err
			}
			acctest.AssertMatch(t, beforeEB, afterEB, nil)
		}

		return nil
	}
}
