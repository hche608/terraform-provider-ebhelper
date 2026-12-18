package alb_attributes_test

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

func TestAccALBAttributes_basic(t *testing.T) {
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

	var tempALBName string
	var tempSGName string
	var resolvedALBARN string
	before := acctest.Snapshot{}

	if target.Existing && target.ALBARN == "" {
		// Target EB env has no ALB (e.g. NLB); provision a temporary internal ALB
		// via hashicorp/aws so ebhelper_alb_attributes runs end-to-end with 0 skips.
		vpcID, subnetIDs := acctest.ResolveVPCAndSubnets(t)
		tempALBName = acctest.EphemeralPrefix + tfacctest.RandStringFromCharSet(8, tfacctest.CharSetAlphaNum)
		tempSGName = tempALBName + "-sg"

		target.ExternalProviders = map[string]resource.ExternalProvider{
			"aws": {
				Source:            "hashicorp/aws",
				VersionConstraint: "~> 6.0",
			},
		}
		target.ConfigHeader = tempALBConfig(tempALBName, tempSGName, vpcID, subnetIDs)
		target.ALBARNExpr = "aws_lb.temp_alb.arn"
	} else if target.Existing && target.ALBARN != "" {
		resolvedALBARN = target.ALBARN
		snap, err := acctest.CaptureALBWithEB(context.Background(), clients, target.ALBARN, target.AppName, target.EnvName)
		if err != nil || snap == nil {
			t.Fatalf("failed to capture baseline ALB snapshot for %q: %v", target.ALBARN, err)
		}
		for k, v := range snap {
			before[k] = v
		}

		restoreKeys := []string{
			"idle_timeout.timeout_seconds",
			"routing.http.drop_invalid_header_fields.enabled",
			"routing.http2.enabled",
		}
		albMap, _ := before["alb"].(map[string]any)
		origAttrs, _ := albMap["Attributes"].(map[string]any)
		t.Cleanup(func() {
			var attrs []elbtypes.LoadBalancerAttribute
			for _, k := range restoreKeys {
				if v, ok := origAttrs[k].(string); ok && v != "" {
					attrs = append(attrs, elbtypes.LoadBalancerAttribute{
						Key:   aws.String(k),
						Value: aws.String(v),
					})
				}
			}
			if len(attrs) > 0 {
				if _, err := clients.ELBv2.ModifyLoadBalancerAttributes(context.Background(), &elasticloadbalancingv2.ModifyLoadBalancerAttributesInput{
					LoadBalancerArn: aws.String(target.ALBARN),
					Attributes:      attrs,
				}); err != nil {
					t.Errorf("failed to restore ALB %q baseline attributes: %v", target.ALBARN, err)
				}
			}
		})
	}

	resourceName := "ebhelper_alb_attributes.test"

	step1Attrs := map[string]string{
		"idle_timeout.timeout_seconds":                    "120",
		"routing.http.drop_invalid_header_fields.enabled": "true",
		"routing.http2.enabled":                           "true",
	}
	step2Attrs := map[string]string{
		"idle_timeout.timeout_seconds":                    "180",
		"routing.http.drop_invalid_header_fields.enabled": "false",
		"routing.http2.enabled":                           "true",
	}

	step1Patch := albPatchFromMap(step1Attrs)
	step2Patch := albPatchFromMap(step2Attrs)

	captureALB := func(ctx context.Context) (acctest.Snapshot, error) {
		albARN := resolveALBARN(t, clients, resolvedALBARN, tempALBName)
		return acctest.CaptureALBWithEB(ctx, clients, albARN, target.AppName, target.EnvName)
	}

	var steps []resource.TestStep
	if target.ALBARN == "" {
		// Create the temporary/ephemeral ALB first so we can capture its full pre-patch snapshot.
		steps = append(steps, resource.TestStep{
			Config: target.ConfigHeader,
			ConfigStateChecks: []statecheck.StateCheck{
				captureALBIntoCheck(clients, tempALBName, target, &resolvedALBARN, before),
			},
		})
	}

	steps = append(steps,
		resource.TestStep{
			Config: testAccALBAttributesConfig(target, step1Attrs),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("idle_timeout.timeout_seconds"), knownvalue.StringExact("120")),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("routing.http.drop_invalid_header_fields.enabled"), knownvalue.StringExact("true")),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("routing.http2.enabled"), knownvalue.StringExact("true")),
				acctest.StateCheckMatch(t, before, captureALB, step1Patch),
			},
		},
		resource.TestStep{
			Config: testAccALBAttributesConfig(target, step2Attrs),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("idle_timeout.timeout_seconds"), knownvalue.StringExact("180")),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("routing.http.drop_invalid_header_fields.enabled"), knownvalue.StringExact("false")),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("routing.http2.enabled"), knownvalue.StringExact("true")),
				acctest.StateCheckMatch(t, before, captureALB, step2Patch),
			},
		},
		resource.TestStep{
			ResourceName:      resourceName,
			ImportState:       true,
			ImportStateVerify: true,
			// ImportState only sets id/load_balancer_arn; Read only tracks attributes already in state.
			ImportStateVerifyIgnore: []string{"attributes"},
		},
		resource.TestStep{
			PreConfig: func() {
				albARN := resolveALBARN(t, clients, resolvedALBARN, tempALBName)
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
			Config:             testAccALBAttributesConfig(target, step2Attrs),
			PlanOnly:           true,
			ExpectNonEmptyPlan: true,
		},
		resource.TestStep{
			Config: testAccALBAttributesConfig(target, step2Attrs),
			ConfigStateChecks: []statecheck.StateCheck{
				acctest.StateCheckMatch(t, before, captureALB, step2Patch),
			},
		},
	)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        target.ExternalProviders,
		CheckDestroy:             testAccCheckALBAttributesDestroy(t, clients, target, tempALBName, tempSGName, beforeEB),
		Steps:                    steps,
	})
}

func albPatchFromMap(attrs map[string]string) acctest.Patch {
	patch := make(acctest.Patch, 0, len(attrs))
	for k, v := range attrs {
		patch = append(patch, acctest.Set(acctest.P("alb", "Attributes", k), v))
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
  description = "Temporary SG for ebhelper_alb_attributes acceptance test"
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
      drop_invalid_header_fields,
      enable_http2,
    ]
  }
}
`, acctest.Region(), sgName, vpcID, albName, strings.Join(quotedSubnets, ", "))
}

func testAccALBAttributesConfig(target acctest.EBTarget, attrs map[string]string) string {
	return fmt.Sprintf(`%s
resource "ebhelper_alb_attributes" "test" {
  load_balancer_arn = %s
  attributes = {
    "idle_timeout.timeout_seconds"                    = %q
    "routing.http.drop_invalid_header_fields.enabled" = %q
    "routing.http2.enabled"                           = %q
  }
}
`, target.ConfigHeader, target.ALBARNExpr,
		attrs["idle_timeout.timeout_seconds"],
		attrs["routing.http.drop_invalid_header_fields.enabled"],
		attrs["routing.http2.enabled"])
}

func resolveALBARN(t *testing.T, clients *awsclient.Clients, knownARN, tempALBName string) string {
	t.Helper()
	if knownARN != "" {
		return knownARN
	}
	if tempALBName == "" {
		t.Skip("ALB ARN resolution requires known ARN or temp ALB name")
	}
	out, err := clients.ELBv2.DescribeLoadBalancers(context.Background(), &elasticloadbalancingv2.DescribeLoadBalancersInput{
		Names: []string{tempALBName},
	})
	if err != nil || len(out.LoadBalancers) == 0 {
		t.Fatalf("failed to resolve temp ALB %q: %v", tempALBName, err)
	}
	return aws.ToString(out.LoadBalancers[0].LoadBalancerArn)
}

type captureALBInto struct {
	clients     *awsclient.Clients
	tempALBName string
	target      acctest.EBTarget
	resolvedARN *string
	out         acctest.Snapshot
}

func captureALBIntoCheck(clients *awsclient.Clients, tempALBName string, target acctest.EBTarget, resolvedARN *string, out acctest.Snapshot) statecheck.StateCheck {
	return captureALBInto{clients: clients, tempALBName: tempALBName, target: target, resolvedARN: resolvedARN, out: out}
}

func (c captureALBInto) CheckState(ctx context.Context, _ statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	albARN := *c.resolvedARN
	if albARN == "" && c.tempALBName != "" {
		out, err := c.clients.ELBv2.DescribeLoadBalancers(ctx, &elasticloadbalancingv2.DescribeLoadBalancersInput{
			Names: []string{c.tempALBName},
		})
		if err != nil || len(out.LoadBalancers) == 0 {
			resp.Error = fmt.Errorf("failed to resolve temp ALB %q: %w", c.tempALBName, err)
			return
		}
		albARN = aws.ToString(out.LoadBalancers[0].LoadBalancerArn)
		*c.resolvedARN = albARN
	}
	if albARN == "" {
		return
	}
	snap, err := acctest.CaptureALBWithEB(ctx, c.clients, albARN, c.target.AppName, c.target.EnvName)
	if err != nil || snap == nil {
		resp.Error = fmt.Errorf("failed to capture baseline ALB snapshot %q: %w", albARN, err)
		return
	}
	for k, v := range snap {
		c.out[k] = v
	}
}

func testAccCheckALBAttributesDestroy(t *testing.T, clients *awsclient.Clients, target acctest.EBTarget, tempALBName, tempSGName string, beforeEB acctest.Snapshot) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		_ = s
		ctx := context.Background()
		if tempALBName != "" {
			_, err := clients.ELBv2.DescribeLoadBalancers(ctx, &elasticloadbalancingv2.DescribeLoadBalancersInput{
				Names: []string{tempALBName},
			})
			if err == nil {
				return fmt.Errorf("temporary ALB %q still exists after destroy", tempALBName)
			}
			var notFound *elbtypes.LoadBalancerNotFoundException
			var apiErr smithy.APIError
			if !errors.As(err, &notFound) && !(errors.As(err, &apiErr) && apiErr.ErrorCode() == "LoadBalancerNotFound") {
				return fmt.Errorf("unexpected error checking temporary ALB %q destroy: %w", tempALBName, err)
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
