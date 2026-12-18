package lb_attributes_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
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

func TestAccLBAttributes_existingNLB(t *testing.T) {
	acctest.PreCheck(t)
	target := acctest.ResolveEBTarget(t)
	if !target.Existing || target.LBARN == "" || target.LBType != "network" {
		t.Skipf("existing NLB EB environment required for TestAccLBAttributes_existingNLB (existing=%v, lb_type=%q)", target.Existing, target.LBType)
	}

	clients := acctest.NewAWSClients(t)
	ctx := context.Background()

	before, err := acctest.CaptureLBWithEB(ctx, clients, target.LBARN, target.AppName, target.EnvName)
	if err != nil || before == nil {
		t.Fatalf("failed to capture baseline LB snapshot for %q: %v", target.LBARN, err)
	}

	lbMap, _ := before["lb"].(map[string]any)
	origAttrs, _ := lbMap["Attributes"].(map[string]any)
	origCrossZone, _ := origAttrs["load_balancing.cross_zone.enabled"].(string)
	if origCrossZone == "" {
		t.Fatalf("baseline load_balancing.cross_zone.enabled missing for LB %q", target.LBARN)
	}

	toggledCrossZone := "false"
	if origCrossZone == "false" {
		toggledCrossZone = "true"
	}

	t.Cleanup(func() {
		if _, err := clients.ELBv2.ModifyLoadBalancerAttributes(context.Background(), &elasticloadbalancingv2.ModifyLoadBalancerAttributesInput{
			LoadBalancerArn: aws.String(target.LBARN),
			Attributes: []elbtypes.LoadBalancerAttribute{{
				Key:   aws.String("load_balancing.cross_zone.enabled"),
				Value: aws.String(origCrossZone),
			}},
		}); err != nil {
			t.Errorf("failed to restore LB %q baseline load_balancing.cross_zone.enabled=%q: %v", target.LBARN, origCrossZone, err)
			return
		}
		afterRestore, err := acctest.CaptureLBWithEB(context.Background(), clients, target.LBARN, target.AppName, target.EnvName)
		if err != nil {
			t.Errorf("failed to capture LB %q after restore: %v", target.LBARN, err)
			return
		}
		acctest.AssertMatch(t, before, afterRestore, nil)
	})

	resourceName := "ebhelper_lb_attributes.test"
	step1Attrs := map[string]string{
		"load_balancing.cross_zone.enabled": toggledCrossZone,
	}
	step2Attrs := map[string]string{
		"load_balancing.cross_zone.enabled": origCrossZone,
	}
	step1Patch := lbPatchFromMap(step1Attrs)
	step2Patch := lbPatchFromMap(step2Attrs)

	captureLB := func(ctx context.Context) (acctest.Snapshot, error) {
		return acctest.CaptureLBWithEB(ctx, clients, target.LBARN, target.AppName, target.EnvName)
	}

	var beforeEB acctest.Snapshot
	if ebTree, ok := before["eb"].(map[string]any); ok {
		beforeEB = acctest.Snapshot{"eb": ebTree}
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckLBAttributesDestroy(t, clients, target, "", "", beforeEB),
		Steps: []resource.TestStep{
			{
				Config: testAccLBAttributesConfig("", fmt.Sprintf("%q", target.LBARN), step1Attrs),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("load_balancing.cross_zone.enabled"), knownvalue.StringExact(toggledCrossZone)),
					acctest.StateCheckMatch(t, before, captureLB, step1Patch),
				},
			},
			{
				Config: testAccLBAttributesConfig("", fmt.Sprintf("%q", target.LBARN), step2Attrs),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("load_balancing.cross_zone.enabled"), knownvalue.StringExact(origCrossZone)),
					acctest.StateCheckMatch(t, before, captureLB, step2Patch),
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
					_, err := clients.ELBv2.ModifyLoadBalancerAttributes(context.Background(), &elasticloadbalancingv2.ModifyLoadBalancerAttributesInput{
						LoadBalancerArn: aws.String(target.LBARN),
						Attributes: []elbtypes.LoadBalancerAttribute{{
							Key:   aws.String("load_balancing.cross_zone.enabled"),
							Value: aws.String(toggledCrossZone),
						}},
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band NLB drift: %v", err)
					}
				},
				Config:             testAccLBAttributesConfig("", fmt.Sprintf("%q", target.LBARN), step2Attrs),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccLBAttributesConfig("", fmt.Sprintf("%q", target.LBARN), step2Attrs),
				ConfigStateChecks: []statecheck.StateCheck{
					acctest.StateCheckMatch(t, before, captureLB, step2Patch),
				},
			},
		},
	})
}

func TestAccLBAttributes_ephemeralALB(t *testing.T) {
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
	tempALBName := acctest.EphemeralPrefix + tfacctest.RandStringFromCharSet(8, tfacctest.CharSetAlphaNum)
	tempSGName := tempALBName + "-sg"

	extProviders := map[string]resource.ExternalProvider{
		"aws": {
			Source:            "hashicorp/aws",
			VersionConstraint: "~> 6.0",
		},
	}
	header := tempALBConfig(tempALBName, tempSGName, vpcID, subnetIDs)

	var resolvedALBARN string
	before := acctest.Snapshot{}

	step1Attrs := map[string]string{
		"idle_timeout.timeout_seconds": "120",
		"routing.http2.enabled":        "true",
	}
	step2Attrs := map[string]string{
		"idle_timeout.timeout_seconds": "180",
		"routing.http2.enabled":        "true",
	}
	step1Patch := lbPatchFromMap(step1Attrs)
	step2Patch := lbPatchFromMap(step2Attrs)

	captureLB := func(ctx context.Context) (acctest.Snapshot, error) {
		albARN := resolveLBARN(t, clients, resolvedALBARN, tempALBName)
		return acctest.CaptureLBWithEB(ctx, clients, albARN, target.AppName, target.EnvName)
	}

	resourceName := "ebhelper_lb_attributes.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        extProviders,
		CheckDestroy:             testAccCheckLBAttributesDestroy(t, clients, target, tempALBName, tempSGName, beforeEB),
		Steps: []resource.TestStep{
			{
				Config: header,
				ConfigStateChecks: []statecheck.StateCheck{
					captureLBIntoCheck(clients, tempALBName, target, &resolvedALBARN, before),
				},
			},
			{
				Config: testAccLBAttributesConfig(header, "aws_lb.temp_alb.arn", step1Attrs),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("idle_timeout.timeout_seconds"), knownvalue.StringExact("120")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("routing.http2.enabled"), knownvalue.StringExact("true")),
					acctest.StateCheckMatch(t, before, captureLB, step1Patch),
				},
			},
			{
				Config: testAccLBAttributesConfig(header, "aws_lb.temp_alb.arn", step2Attrs),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("idle_timeout.timeout_seconds"), knownvalue.StringExact("180")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("routing.http2.enabled"), knownvalue.StringExact("true")),
					acctest.StateCheckMatch(t, before, captureLB, step2Patch),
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
					albARN := resolveLBARN(t, clients, resolvedALBARN, tempALBName)
					_, err := clients.ELBv2.ModifyLoadBalancerAttributes(context.Background(), &elasticloadbalancingv2.ModifyLoadBalancerAttributesInput{
						LoadBalancerArn: aws.String(albARN),
						Attributes: []elbtypes.LoadBalancerAttribute{{
							Key:   aws.String("idle_timeout.timeout_seconds"),
							Value: aws.String("60"),
						}},
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band ALB drift: %v", err)
					}
				},
				Config:             testAccLBAttributesConfig(header, "aws_lb.temp_alb.arn", step2Attrs),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: testAccLBAttributesConfig(header, "aws_lb.temp_alb.arn", step2Attrs),
				ConfigStateChecks: []statecheck.StateCheck{
					acctest.StateCheckMatch(t, before, captureLB, step2Patch),
				},
			},
		},
	})
}

func lbPatchFromMap(attrs map[string]string) acctest.Patch {
	patch := make(acctest.Patch, 0, len(attrs))
	for k, v := range attrs {
		patch = append(patch, acctest.Set(acctest.P("lb", "Attributes", k), v))
	}
	return patch
}

func tempALBConfig(albName, sgName, vpcID string, subnetIDs []string) string {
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
  description = "Temporary SG for ebhelper_lb_attributes acceptance test"
  vpc_id      = %[3]q
}

resource "aws_lb" "temp_alb" {
  name               = %[4]q
  internal           = true
  load_balancer_type = "application"
  security_groups    = [aws_security_group.temp_alb.id]
  subnets            = [%[5]s]

  lifecycle {
    ignore_changes = [
      idle_timeout,
      enable_http2,
    ]
  }
}
`, acctest.Region(), sgName, vpcID, albName, strings.Join(quotedSubnets, ", "))
}

func testAccLBAttributesConfig(header, lbARNExpr string, attrs map[string]string) string {
	var entries []string
	for k, v := range attrs {
		entries = append(entries, fmt.Sprintf("    %q = %q", k, v))
	}
	return fmt.Sprintf(`%s
resource "ebhelper_lb_attributes" "test" {
  load_balancer_arn = %s
  attributes = {
%s
  }
}
`, header, lbARNExpr, strings.Join(entries, "\n"))
}

func resolveLBARN(t *testing.T, clients *awsclient.Clients, knownARN, tempLBName string) string {
	t.Helper()
	if knownARN != "" {
		return knownARN
	}
	out, err := clients.ELBv2.DescribeLoadBalancers(context.Background(), &elasticloadbalancingv2.DescribeLoadBalancersInput{
		Names: []string{tempLBName},
	})
	if err != nil || len(out.LoadBalancers) == 0 {
		t.Fatalf("failed to resolve temp LB %q: %v", tempLBName, err)
	}
	return aws.ToString(out.LoadBalancers[0].LoadBalancerArn)
}

type captureLBInto struct {
	clients     *awsclient.Clients
	tempLBName  string
	target      acctest.EBTarget
	resolvedARN *string
	out         acctest.Snapshot
}

func captureLBIntoCheck(clients *awsclient.Clients, tempLBName string, target acctest.EBTarget, resolvedARN *string, out acctest.Snapshot) statecheck.StateCheck {
	return captureLBInto{clients: clients, tempLBName: tempLBName, target: target, resolvedARN: resolvedARN, out: out}
}

func (c captureLBInto) CheckState(ctx context.Context, _ statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	lbARN := *c.resolvedARN
	if lbARN == "" && c.tempLBName != "" {
		out, err := c.clients.ELBv2.DescribeLoadBalancers(ctx, &elasticloadbalancingv2.DescribeLoadBalancersInput{
			Names: []string{c.tempLBName},
		})
		if err != nil || len(out.LoadBalancers) == 0 {
			resp.Error = fmt.Errorf("failed to resolve temp LB %q: %w", c.tempLBName, err)
			return
		}
		lbARN = aws.ToString(out.LoadBalancers[0].LoadBalancerArn)
		*c.resolvedARN = lbARN
	}
	if lbARN == "" {
		return
	}
	snap, err := acctest.CaptureLBWithEB(ctx, c.clients, lbARN, c.target.AppName, c.target.EnvName)
	if err != nil || snap == nil {
		resp.Error = fmt.Errorf("failed to capture baseline LB snapshot %q: %w", lbARN, err)
		return
	}
	for k, v := range snap {
		c.out[k] = v
	}
}

func testAccCheckLBAttributesDestroy(t *testing.T, clients *awsclient.Clients, target acctest.EBTarget, tempLBName, tempSGName string, beforeEB acctest.Snapshot) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		_ = s
		ctx := context.Background()
		if tempLBName != "" {
			_, err := clients.ELBv2.DescribeLoadBalancers(ctx, &elasticloadbalancingv2.DescribeLoadBalancersInput{
				Names: []string{tempLBName},
			})
			if err == nil {
				return fmt.Errorf("temporary LB %q still exists after destroy", tempLBName)
			}
			var notFound *elbtypes.LoadBalancerNotFoundException
			var apiErr smithy.APIError
			if !errors.As(err, &notFound) && !(errors.As(err, &apiErr) && apiErr.ErrorCode() == "LoadBalancerNotFound") {
				return fmt.Errorf("unexpected error checking temporary LB %q destroy: %w", tempLBName, err)
			}

			if tempSGName != "" {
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
			}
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
