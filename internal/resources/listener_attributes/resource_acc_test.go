package listener_attributes_test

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

func TestAccListenerAttributes_albMutualAuth(t *testing.T) {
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
	tempLBName := acctest.EphemeralPrefix + "alb-" + suffix
	tempTGName := acctest.EphemeralPrefix + "tg-" + suffix
	tempSGName := tempLBName + "-sg"
	tempTSName := acctest.EphemeralPrefix + "ts-" + suffix
	tempBucketName := strings.ToLower(acctest.EphemeralPrefix + "mtls-" + suffix)

	extProviders := map[string]resource.ExternalProvider{
		"aws": {Source: "hashicorp/aws", VersionConstraint: "~> 6.0"},
		"tls": {Source: "hashicorp/tls", VersionConstraint: "~> 4.0"},
	}
	header := tempALBListenerConfig(tempLBName, tempTGName, tempSGName, tempTSName, tempBucketName, vpcID, subnetIDs)

	var resolvedListenerARN string
	var resolvedTrustStoreARN string
	before := acctest.Snapshot{}

	captureListener := func(ctx context.Context) (acctest.Snapshot, error) {
		lARN := resolveListenerARN(t, clients, resolvedListenerARN, tempLBName)
		return acctest.CaptureListenerWithEB(ctx, clients, lARN, target.AppName, target.EnvName)
	}

	headerWithListener := header + `
data "aws_lb_listener" "temp_https" {
  load_balancer_arn = aws_lb.temp.arn
  port              = 443
}
`

	verifyConfig := headerWithListener + `
resource "ebhelper_listener_attributes" "test" {
  listener_arn = data.aws_lb_listener.temp_https.arn
  mutual_authentication = {
    mode                             = "verify"
    trust_store_arn                  = aws_lb_trust_store.temp.arn
    advertise_trust_store_ca_names   = "on"
    ignore_client_certificate_expiry = true
  }
}
`
	passthroughConfig := headerWithListener + `
resource "ebhelper_listener_attributes" "test" {
  listener_arn = data.aws_lb_listener.temp_https.arn
  mutual_authentication = {
    mode = "passthrough"
  }
}
`

	resourceName := "ebhelper_listener_attributes.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        extProviders,
		CheckDestroy:             testAccCheckTempListenerInfraDestroy(t, clients, target, tempLBName, tempTGName, tempSGName, tempTSName, beforeEB),
		Steps: []resource.TestStep{
			{
				Config: header,
				ConfigStateChecks: []statecheck.StateCheck{
					createAndCaptureHTTPSListenerCheck(clients, tempLBName, tempTGName, tempTSName, target, &resolvedListenerARN, &resolvedTrustStoreARN, before),
				},
			},
			{
				Config: verifyConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("mutual_authentication").AtMapKey("mode"), knownvalue.StringExact("verify")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("mutual_authentication").AtMapKey("advertise_trust_store_ca_names"), knownvalue.StringExact("on")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("mutual_authentication").AtMapKey("ignore_client_certificate_expiry"), knownvalue.Bool(true)),
					verifyListenerMatchCheck{
						t:               t,
						before:          before,
						captureListener: captureListener,
						trustStoreARN:   &resolvedTrustStoreARN,
					},
				},
			},
			{
				Config: passthroughConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("mutual_authentication").AtMapKey("mode"), knownvalue.StringExact("passthrough")),
					acctest.StateCheckMatch(t, before, captureListener, acctest.Patch{
						acctest.Set(acctest.P("listener", "MutualAuthentication", "Mode"), "passthrough"),
					}),
				},
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				PreConfig: func() {
					lARN := resolveListenerARN(t, clients, resolvedListenerARN, tempLBName)
					_, err := clients.ELBv2.ModifyListener(context.Background(), &elasticloadbalancingv2.ModifyListenerInput{
						ListenerArn: aws.String(lARN),
						MutualAuthentication: &elbtypes.MutualAuthenticationAttributes{
							Mode: aws.String("off"),
						},
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band mTLS drift: %v", err)
					}
				},
				Config:             passthroughConfig,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: passthroughConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					acctest.StateCheckMatch(t, before, captureListener, acctest.Patch{
						acctest.Set(acctest.P("listener", "MutualAuthentication", "Mode"), "passthrough"),
					}),
				},
			},
			{
				// Destroy only ebhelper_listener_attributes while listener still exists to verify reset to mode="off".
				Config: headerWithListener,
				ConfigStateChecks: []statecheck.StateCheck{
					acctest.StateCheckMatch(t, before, captureListener, nil),
				},
			},
		},
	})
}

func TestAccListenerAttributes_nlbALPN(t *testing.T) {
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
	tempLBName := acctest.EphemeralPrefix + "nlb-" + suffix
	tempTGName := acctest.EphemeralPrefix + "tg-" + suffix

	extProviders := map[string]resource.ExternalProvider{
		"aws": {Source: "hashicorp/aws", VersionConstraint: "~> 6.0"},
		"tls": {Source: "hashicorp/tls", VersionConstraint: "~> 4.0"},
	}
	header := tempNLBListenerConfig(tempLBName, tempTGName, vpcID, subnetIDs)

	var resolvedListenerARN string
	before := acctest.Snapshot{}

	captureListener := func(ctx context.Context) (acctest.Snapshot, error) {
		lARN := resolveListenerARN(t, clients, resolvedListenerARN, tempLBName)
		return acctest.CaptureListenerWithEB(ctx, clients, lARN, target.AppName, target.EnvName)
	}

	step1Config := header + `
resource "ebhelper_listener_attributes" "test" {
  listener_arn = aws_lb_listener.temp_tls.arn
  alpn_policy  = "HTTP2Preferred"
}
`
	step2Config := header + `
resource "ebhelper_listener_attributes" "test" {
  listener_arn = aws_lb_listener.temp_tls.arn
  alpn_policy  = "HTTP2Optional"
}
`

	resourceName := "ebhelper_listener_attributes.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        extProviders,
		CheckDestroy:             testAccCheckTempListenerInfraDestroy(t, clients, target, tempLBName, tempTGName, "", "", beforeEB),
		Steps: []resource.TestStep{
			{
				Config: header,
				ConfigStateChecks: []statecheck.StateCheck{
					captureListenerIntoCheck(clients, tempLBName, "", target, &resolvedListenerARN, nil, before),
				},
			},
			{
				Config: step1Config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("alpn_policy"), knownvalue.StringExact("HTTP2Preferred")),
					acctest.StateCheckMatch(t, before, captureListener, acctest.Patch{
						acctest.Set(acctest.P("listener", "AlpnPolicy"), []string{"HTTP2Preferred"}),
					}),
				},
			},
			{
				Config: step2Config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("alpn_policy"), knownvalue.StringExact("HTTP2Optional")),
					acctest.StateCheckMatch(t, before, captureListener, acctest.Patch{
						acctest.Set(acctest.P("listener", "AlpnPolicy"), []string{"HTTP2Optional"}),
					}),
				},
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				PreConfig: func() {
					lARN := resolveListenerARN(t, clients, resolvedListenerARN, tempLBName)
					_, err := clients.ELBv2.ModifyListener(context.Background(), &elasticloadbalancingv2.ModifyListenerInput{
						ListenerArn: aws.String(lARN),
						AlpnPolicy:  []string{"None"},
					})
					if err != nil {
						t.Fatalf("failed to inject out-of-band ALPN drift: %v", err)
					}
				},
				Config:             step2Config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: step2Config,
				ConfigStateChecks: []statecheck.StateCheck{
					acctest.StateCheckMatch(t, before, captureListener, acctest.Patch{
						acctest.Set(acctest.P("listener", "AlpnPolicy"), []string{"HTTP2Optional"}),
					}),
				},
			},
			{
				// Destroy only ebhelper_listener_attributes while listener still exists to verify reset to "None".
				Config: header,
				ConfigStateChecks: []statecheck.StateCheck{
					acctest.StateCheckMatch(t, before, captureListener, nil),
				},
			},
		},
	})
}

func tempALBListenerConfig(lbName, tgName, sgName, tsName, bucketName, vpcID string, subnetIDs []string) string {
	quotedSubnets := make([]string, len(subnetIDs))
	for i, id := range subnetIDs {
		quotedSubnets[i] = fmt.Sprintf("%q", id)
	}
	return fmt.Sprintf(`
provider "aws" {
  region = %[1]q
}

resource "tls_private_key" "temp" {
  algorithm = "RSA"
  rsa_bits  = 2048
}

resource "tls_self_signed_cert" "temp" {
  private_key_pem   = tls_private_key.temp.private_key_pem
  is_ca_certificate = true

  subject {
    common_name  = "ebhelper-acc.example.com"
    organization = "ebhelper-acc"
  }

  validity_period_hours = 24

  allowed_uses = [
    "key_encipherment",
    "digital_signature",
    "server_auth",
    "cert_signing",
  ]
}

resource "aws_acm_certificate" "temp" {
  private_key      = tls_private_key.temp.private_key_pem
  certificate_body = tls_self_signed_cert.temp.cert_pem
}

resource "aws_s3_bucket" "temp" {
  bucket        = %[7]q
  force_destroy = true
}

resource "aws_s3_object" "ca_bundle" {
  bucket  = aws_s3_bucket.temp.id
  key     = "ca-bundle.pem"
  content = tls_self_signed_cert.temp.cert_pem
}

resource "aws_lb_trust_store" "temp" {
  name                             = %[6]q
  ca_certificates_bundle_s3_bucket = aws_s3_bucket.temp.id
  ca_certificates_bundle_s3_key    = aws_s3_object.ca_bundle.key
}

resource "aws_security_group" "temp" {
  name        = %[2]q
  description = "Temporary SG for ebhelper_listener_attributes acceptance test"
  vpc_id      = %[3]q
}

resource "aws_lb" "temp" {
  name               = %[4]q
  internal           = true
  load_balancer_type = "application"
  security_groups    = [aws_security_group.temp.id]
  subnets            = [%[5]s]
  # Ensure Terraform destroys the ALB (and its SDK-created listener) before the ACM certificate.
  tags = {
    cert = aws_acm_certificate.temp.arn
  }
}

resource "aws_lb_target_group" "temp" {
  name     = %[8]q
  port     = 80
  protocol = "HTTP"
  vpc_id   = %[3]q
}
`, acctest.Region(), sgName, vpcID, lbName, strings.Join(quotedSubnets, ", "), tsName, bucketName, tgName)
}

func tempNLBListenerConfig(lbName, tgName, vpcID string, subnetIDs []string) string {
	quotedSubnets := make([]string, len(subnetIDs))
	for i, id := range subnetIDs {
		quotedSubnets[i] = fmt.Sprintf("%q", id)
	}
	return fmt.Sprintf(`
provider "aws" {
  region = %[1]q
}

resource "tls_private_key" "temp" {
  algorithm = "RSA"
  rsa_bits  = 2048
}

resource "tls_self_signed_cert" "temp" {
  private_key_pem = tls_private_key.temp.private_key_pem

  subject {
    common_name  = "ebhelper-nlb-acc.example.com"
    organization = "ebhelper-acc"
  }

  validity_period_hours = 24

  allowed_uses = [
    "key_encipherment",
    "digital_signature",
    "server_auth",
  ]
}

resource "aws_acm_certificate" "temp" {
  private_key      = tls_private_key.temp.private_key_pem
  certificate_body = tls_self_signed_cert.temp.cert_pem
}

resource "aws_lb" "temp" {
  name               = %[3]q
  internal           = true
  load_balancer_type = "network"
  subnets            = [%[4]s]
}

resource "aws_lb_target_group" "temp" {
  name     = %[5]q
  port     = 80
  protocol = "TCP"
  vpc_id   = %[2]q
}

resource "aws_lb_listener" "temp_tls" {
  load_balancer_arn = aws_lb.temp.arn
  port              = 443
  protocol          = "TLS"
  ssl_policy        = "ELBSecurityPolicy-TLS13-1-2-2021-06"
  certificate_arn   = aws_acm_certificate.temp.arn

  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.temp.arn
  }

  lifecycle {
    ignore_changes = [alpn_policy]
  }
}
`, acctest.Region(), vpcID, lbName, strings.Join(quotedSubnets, ", "), tgName)
}

func resolveListenerARN(t *testing.T, clients *awsclient.Clients, knownARN, tempLBName string) string {
	t.Helper()
	if knownARN != "" {
		return knownARN
	}
	lbOut, err := clients.ELBv2.DescribeLoadBalancers(context.Background(), &elasticloadbalancingv2.DescribeLoadBalancersInput{
		Names: []string{tempLBName},
	})
	if err != nil || len(lbOut.LoadBalancers) == 0 {
		t.Fatalf("failed to resolve temp LB %q: %v", tempLBName, err)
	}
	lOut, err := clients.ELBv2.DescribeListeners(context.Background(), &elasticloadbalancingv2.DescribeListenersInput{
		LoadBalancerArn: lbOut.LoadBalancers[0].LoadBalancerArn,
	})
	if err != nil || len(lOut.Listeners) == 0 {
		t.Fatalf("failed to resolve listener for temp LB %q: %v", tempLBName, err)
	}
	return aws.ToString(lOut.Listeners[0].ListenerArn)
}

type captureListenerInto struct {
	clients       *awsclient.Clients
	tempLBName    string
	tempTGName    string
	tempTSName    string
	createHTTPS   bool
	target        acctest.EBTarget
	resolvedLARN  *string
	resolvedTSARN *string
	out           acctest.Snapshot
}

func captureListenerIntoCheck(clients *awsclient.Clients, tempLBName, tempTSName string, target acctest.EBTarget, resolvedLARN, resolvedTSARN *string, out acctest.Snapshot) statecheck.StateCheck {
	return captureListenerInto{
		clients:       clients,
		tempLBName:    tempLBName,
		tempTSName:    tempTSName,
		target:        target,
		resolvedLARN:  resolvedLARN,
		resolvedTSARN: resolvedTSARN,
		out:           out,
	}
}

func createAndCaptureHTTPSListenerCheck(clients *awsclient.Clients, tempLBName, tempTGName, tempTSName string, target acctest.EBTarget, resolvedLARN, resolvedTSARN *string, out acctest.Snapshot) statecheck.StateCheck {
	return captureListenerInto{
		clients:       clients,
		tempLBName:    tempLBName,
		tempTGName:    tempTGName,
		tempTSName:    tempTSName,
		createHTTPS:   true,
		target:        target,
		resolvedLARN:  resolvedLARN,
		resolvedTSARN: resolvedTSARN,
		out:           out,
	}
}

func (c captureListenerInto) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	lbOut, err := c.clients.ELBv2.DescribeLoadBalancers(ctx, &elasticloadbalancingv2.DescribeLoadBalancersInput{
		Names: []string{c.tempLBName},
	})
	if err != nil || len(lbOut.LoadBalancers) == 0 {
		resp.Error = fmt.Errorf("failed to resolve temp LB %q: %w", c.tempLBName, err)
		return
	}

	var listenerARN string
	if c.createHTTPS {
		elbClient, ok := c.clients.ELBv2.(*elasticloadbalancingv2.Client)
		if !ok {
			resp.Error = fmt.Errorf("expected *elasticloadbalancingv2.Client")
			return
		}
		tgOut, err := c.clients.ELBv2.DescribeTargetGroups(ctx, &elasticloadbalancingv2.DescribeTargetGroupsInput{
			Names: []string{c.tempTGName},
		})
		if err != nil || len(tgOut.TargetGroups) == 0 {
			resp.Error = fmt.Errorf("failed to resolve temp TG %q: %w", c.tempTGName, err)
			return
		}
		certRes, err := acctest.StateResourceAtAddress(req.State, "aws_acm_certificate.temp")
		if err != nil {
			resp.Error = fmt.Errorf("failed to read aws_acm_certificate.temp from state: %w", err)
			return
		}
		certARN, _ := certRes.AttributeValues["arn"].(string)
		if certARN == "" {
			resp.Error = fmt.Errorf("aws_acm_certificate.temp missing arn in state")
			return
		}
		created, err := elbClient.CreateListener(ctx, &elasticloadbalancingv2.CreateListenerInput{
			LoadBalancerArn: lbOut.LoadBalancers[0].LoadBalancerArn,
			Port:            aws.Int32(443),
			Protocol:        elbtypes.ProtocolEnumHttps,
			SslPolicy:       aws.String("ELBSecurityPolicy-TLS13-1-2-2021-06"),
			Certificates:    []elbtypes.Certificate{{CertificateArn: aws.String(certARN)}},
			DefaultActions: []elbtypes.Action{{
				Type:           elbtypes.ActionTypeEnumForward,
				TargetGroupArn: tgOut.TargetGroups[0].TargetGroupArn,
			}},
		})
		if err != nil || len(created.Listeners) == 0 {
			resp.Error = fmt.Errorf("failed to create temp HTTPS listener on %q: %w", c.tempLBName, err)
			return
		}
		listenerARN = aws.ToString(created.Listeners[0].ListenerArn)
	} else {
		lOut, err := c.clients.ELBv2.DescribeListeners(ctx, &elasticloadbalancingv2.DescribeListenersInput{
			LoadBalancerArn: lbOut.LoadBalancers[0].LoadBalancerArn,
		})
		if err != nil || len(lOut.Listeners) == 0 {
			resp.Error = fmt.Errorf("failed to resolve listener for temp LB %q: %w", c.tempLBName, err)
			return
		}
		listenerARN = aws.ToString(lOut.Listeners[0].ListenerArn)
	}
	*c.resolvedLARN = listenerARN

	if c.tempTSName != "" && c.resolvedTSARN != nil {
		elbClient, ok := c.clients.ELBv2.(*elasticloadbalancingv2.Client)
		if !ok {
			resp.Error = fmt.Errorf("expected *elasticloadbalancingv2.Client")
			return
		}
		tsOut, err := elbClient.DescribeTrustStores(ctx, &elasticloadbalancingv2.DescribeTrustStoresInput{
			Names: []string{c.tempTSName},
		})
		if err != nil || len(tsOut.TrustStores) == 0 {
			resp.Error = fmt.Errorf("failed to resolve temp Trust Store %q: %w", c.tempTSName, err)
			return
		}
		*c.resolvedTSARN = aws.ToString(tsOut.TrustStores[0].TrustStoreArn)
	}

	snap, err := acctest.CaptureListenerWithEB(ctx, c.clients, listenerARN, c.target.AppName, c.target.EnvName)
	if err != nil || snap == nil {
		resp.Error = fmt.Errorf("failed to capture baseline listener snapshot %q: %w", listenerARN, err)
		return
	}
	for k, v := range snap {
		c.out[k] = v
	}
}

func testAccCheckTempListenerInfraDestroy(t *testing.T, clients *awsclient.Clients, target acctest.EBTarget, tempLBName, tempTGName, tempSGName, tempTSName string, beforeEB acctest.Snapshot) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		ctx := context.Background()

		_, err := clients.ELBv2.DescribeLoadBalancers(ctx, &elasticloadbalancingv2.DescribeLoadBalancersInput{
			Names: []string{tempLBName},
		})
		if err == nil {
			return fmt.Errorf("temporary LB %q still exists after destroy", tempLBName)
		}
		var lbNotFound *elbtypes.LoadBalancerNotFoundException
		var apiErr smithy.APIError
		if !errors.As(err, &lbNotFound) && !(errors.As(err, &apiErr) && apiErr.ErrorCode() == "LoadBalancerNotFound") {
			return fmt.Errorf("unexpected error checking temporary LB %q destroy: %w", tempLBName, err)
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

		if tempTSName != "" {
			elbClient, ok := clients.ELBv2.(*elasticloadbalancingv2.Client)
			if !ok {
				return fmt.Errorf("expected *elasticloadbalancingv2.Client")
			}
			_, err := elbClient.DescribeTrustStores(ctx, &elasticloadbalancingv2.DescribeTrustStoresInput{
				Names: []string{tempTSName},
			})
			if err == nil {
				return fmt.Errorf("temporary Trust Store %q still exists after destroy", tempTSName)
			}
			var tsNotFound *elbtypes.TrustStoreNotFoundException
			if !errors.As(err, &tsNotFound) && !(errors.As(err, &apiErr) && apiErr.ErrorCode() == "TrustStoreNotFound") {
				return fmt.Errorf("unexpected error checking temporary Trust Store %q destroy: %w", tempTSName, err)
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

type verifyListenerMatchCheck struct {
	t               *testing.T
	before          acctest.Snapshot
	captureListener func(context.Context) (acctest.Snapshot, error)
	trustStoreARN   *string
}

func (c verifyListenerMatchCheck) CheckState(ctx context.Context, _ statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	after, err := c.captureListener(ctx)
	if err != nil {
		resp.Error = err
		return
	}
	patch := acctest.Patch{
		acctest.Set(acctest.P("listener", "MutualAuthentication", "Mode"), "verify"),
		acctest.Set(acctest.P("listener", "MutualAuthentication", "TrustStoreArn"), *c.trustStoreARN),
		acctest.Set(acctest.P("listener", "MutualAuthentication", "AdvertiseTrustStoreCaNames"), "on"),
		acctest.Set(acctest.P("listener", "MutualAuthentication", "IgnoreClientCertificateExpiry"), true),
		acctest.Set(acctest.P("listener", "MutualAuthentication", "TrustStoreAssociationStatus"), "active"),
	}
	acctest.AssertMatch(c.t, c.before, after, patch)
}
