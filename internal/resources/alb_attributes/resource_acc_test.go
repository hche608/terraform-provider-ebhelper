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

	var tempALBName string
	var tempSGName string

	if target.Existing && target.ALBARN == "" {
		// Target EB env has no ALB (e.g. NLB); provision a temporary internal ALB
		// via hashicorp/aws so ebhelper_alb_attributes runs end-to-end with 0 skips.
		vpcID, subnetIDs := acctest.ResolveVPCAndSubnets(t)
		tempALBName = acctest.EphemeralPrefix + tfacctest.RandStringFromCharSet(8, tfacctest.CharSetAlphaNum)
		tempSGName = tempALBName + "-sg"

		target.ExternalProviders = map[string]resource.ExternalProvider{
			"aws": {
				Source:            "hashicorp/aws",
				VersionConstraint: "~> 5.0",
			},
		}
		target.ConfigHeader = tempALBConfig(tempALBName, tempSGName, vpcID, subnetIDs)
		target.ALBARNExpr = "aws_lb.temp_alb.arn"
	} else if target.Existing && target.ALBARN != "" {
		origOut, err := clients.ELBv2.DescribeLoadBalancerAttributes(context.Background(), &elasticloadbalancingv2.DescribeLoadBalancerAttributesInput{
			LoadBalancerArn: aws.String(target.ALBARN),
		})
		if err != nil {
			t.Fatalf("failed to capture baseline ALB attributes for %q: %v", target.ALBARN, err)
		}
		restoreKeys := map[string]string{
			"idle_timeout.timeout_seconds":                    "",
			"routing.http.drop_invalid_header_fields.enabled": "",
			"routing.http2.enabled":                           "",
		}
		for _, a := range origOut.Attributes {
			k := aws.ToString(a.Key)
			if _, ok := restoreKeys[k]; ok {
				restoreKeys[k] = aws.ToString(a.Value)
			}
		}
		t.Cleanup(func() {
			var attrs []elbtypes.LoadBalancerAttribute
			for k, v := range restoreKeys {
				if v != "" {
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

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        target.ExternalProviders,
		CheckDestroy:             testAccCheckALBAttributesDestroy(clients, tempALBName, tempSGName),
		Steps: []resource.TestStep{
			{
				Config: testAccALBAttributesConfig(target, step1Attrs),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("idle_timeout.timeout_seconds"), knownvalue.StringExact("120")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("routing.http.drop_invalid_header_fields.enabled"), knownvalue.StringExact("true")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("routing.http2.enabled"), knownvalue.StringExact("true")),
					stateCheckALBAttributesAWS(resourceName, clients, step1Attrs),
				},
			},
			{
				Config: testAccALBAttributesConfig(target, step2Attrs),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("idle_timeout.timeout_seconds"), knownvalue.StringExact("180")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("routing.http.drop_invalid_header_fields.enabled"), knownvalue.StringExact("false")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("attributes").AtMapKey("routing.http2.enabled"), knownvalue.StringExact("true")),
					stateCheckALBAttributesAWS(resourceName, clients, step2Attrs),
				},
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// ImportState only sets id/load_balancer_arn; Read only tracks attributes already in state.
				ImportStateVerifyIgnore: []string{"attributes"},
			},
			{
				PreConfig: func() {
					albARN := resolveALBARNForDrift(t, clients, target.ALBARN, tempALBName)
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
			{
				Config: testAccALBAttributesConfig(target, step2Attrs),
				ConfigStateChecks: []statecheck.StateCheck{
					stateCheckALBAttributesAWS(resourceName, clients, step2Attrs),
				},
			},
		},
	})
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

func resolveALBARNForDrift(t *testing.T, clients *awsclient.Clients, knownARN, tempALBName string) string {
	t.Helper()
	if knownARN != "" {
		return knownARN
	}
	if tempALBName == "" {
		t.Skip("drift PreConfig requires known ALB ARN or temp ALB name")
	}
	out, err := clients.ELBv2.DescribeLoadBalancers(context.Background(), &elasticloadbalancingv2.DescribeLoadBalancersInput{
		Names: []string{tempALBName},
	})
	if err != nil || len(out.LoadBalancers) == 0 {
		t.Fatalf("failed to resolve temp ALB %q for drift injection: %v", tempALBName, err)
	}
	return aws.ToString(out.LoadBalancers[0].LoadBalancerArn)
}

type albAttributesAWS struct {
	address string
	clients *awsclient.Clients
	want    map[string]string
}

func stateCheckALBAttributesAWS(address string, clients *awsclient.Clients, want map[string]string) statecheck.StateCheck {
	return albAttributesAWS{address: address, clients: clients, want: want}
}

func (c albAttributesAWS) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	r, err := acctest.StateResourceAtAddress(req.State, c.address)
	if err != nil {
		resp.Error = err
		return
	}
	lbARN, _ := r.AttributeValues["load_balancer_arn"].(string)
	out, err := c.clients.ELBv2.DescribeLoadBalancerAttributes(ctx, &elasticloadbalancingv2.DescribeLoadBalancerAttributesInput{
		LoadBalancerArn: aws.String(lbARN),
	})
	if err != nil {
		resp.Error = fmt.Errorf("failed to describe ALB attributes for %q: %w", lbARN, err)
		return
	}
	got := make(map[string]string, len(out.Attributes))
	for _, attr := range out.Attributes {
		got[aws.ToString(attr.Key)] = aws.ToString(attr.Value)
	}
	for k, wantVal := range c.want {
		if gotVal, ok := got[k]; !ok || gotVal != wantVal {
			resp.Error = fmt.Errorf("ALB %q attribute %q=%q (present=%v), want %q", lbARN, k, gotVal, ok, wantVal)
			return
		}
	}
}

func testAccCheckALBAttributesDestroy(clients *awsclient.Clients, tempALBName, tempSGName string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		_ = s
		if tempALBName == "" {
			return nil
		}

		ctx := context.Background()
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

		return nil
	}
}
