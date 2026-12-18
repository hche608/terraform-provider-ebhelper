package environment_info_test

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hche608/terraform-provider-ebhelper/internal/acctest"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
)

func TestAccEnvironmentInfo_basic(t *testing.T) {
	acctest.PreCheck(t)
	target := acctest.ResolveEBTarget(t)
	clients := acctest.NewAWSClients(t)

	var beforeEB acctest.Snapshot
	if target.Existing {
		var err error
		beforeEB, err = acctest.CaptureEB(context.Background(), clients, target.AppName, target.EnvName)
		if err != nil {
			t.Fatalf("failed to capture baseline EB snapshot for %s/%s: %v", target.AppName, target.EnvName, err)
		}
	}

	captureEB := func(ctx context.Context) (acctest.Snapshot, error) {
		return acctest.CaptureEB(ctx, clients, target.AppName, target.EnvName)
	}

	resourceName := "ebhelper_environment_info.test"
	importID := fmt.Sprintf("%s/%s", target.AppName, target.EnvName)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		ExternalProviders:        target.ExternalProviders,
		CheckDestroy: func(_ *terraform.State) error {
			if beforeEB != nil {
				afterEB, err := captureEB(context.Background())
				if err != nil {
					return err
				}
				acctest.AssertMatch(t, beforeEB, afterEB, nil)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: testAccEnvironmentInfoConfig(target, 5, 300),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("application_name"), knownvalue.StringExact(target.AppName)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("environment_name"), knownvalue.StringExact(target.EnvName)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("polling_interval"), knownvalue.Int64Exact(5)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("polling_timeout"), knownvalue.Int64Exact(300)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("environment_id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("asg_name"), knownvalue.NotNull()),
					stateCheckEnvironmentInfoMatchesAWS(resourceName, clients, target.EnvName),
					acctest.StateCheckMatch(t, beforeEB, captureEB, nil),
				},
			},
			{
				Config: testAccEnvironmentInfoConfig(target, 15, 180),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("polling_interval"), knownvalue.Int64Exact(15)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("polling_timeout"), knownvalue.Int64Exact(180)),
					stateCheckEnvironmentInfoMatchesAWS(resourceName, clients, target.EnvName),
					acctest.StateCheckMatch(t, beforeEB, captureEB, nil),
				},
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateId:     importID,
				ImportStateVerify: true,
				// ImportState sets default polling_interval (10) and polling_timeout (300).
				ImportStateVerifyIgnore: []string{"polling_interval", "polling_timeout"},
			},
		},
	})
}

func testAccEnvironmentInfoConfig(target acctest.EBTarget, interval, timeout int) string {
	if !target.Existing {
		// Ephemeral mode already declares ebhelper_environment_info.test in ConfigHeader;
		// replace its polling values by rendering the ephemeral header with custom polling.
		return fmt.Sprintf(`
provider "aws" {
  region = %[2]q
}

data "aws_elastic_beanstalk_solution_stack" "corretto" {
  most_recent = true
  name_regex  = "^64bit Amazon Linux 2023 .* running Corretto 21$"
}

resource "aws_iam_role" "eb_ec2" {
  name = "%[1]s-ec2-role"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Action    = "sts:AssumeRole"
      Effect    = "Allow"
      Principal = { Service = "ec2.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy_attachment" "eb_web" {
  role       = aws_iam_role.eb_ec2.name
  policy_arn = "arn:aws:iam::aws:policy/AWSElasticBeanstalkWebTier"
}

resource "aws_iam_instance_profile" "eb_ec2" {
  name = "%[1]s-ec2-profile"
  role = aws_iam_role.eb_ec2.name
}

resource "aws_elastic_beanstalk_application" "test" {
  name = %[1]q
}

resource "aws_elastic_beanstalk_environment" "test" {
  name                = %[1]q
  application         = aws_elastic_beanstalk_application.test.name
  solution_stack_name = data.aws_elastic_beanstalk_solution_stack.corretto.name

  setting {
    namespace = "aws:autoscaling:launchconfiguration"
    name      = "IamInstanceProfile"
    value     = aws_iam_instance_profile.eb_ec2.name
  }

  setting {
    namespace = "aws:elasticbeanstalk:environment"
    name      = "LoadBalancerType"
    value     = "application"
  }
}

resource "ebhelper_environment_info" "test" {
  application_name = aws_elastic_beanstalk_application.test.name
  environment_name = aws_elastic_beanstalk_environment.test.name
  polling_interval = %[3]d
  polling_timeout  = %[4]d
}
`, target.AppName, acctest.Region(), interval, timeout)
	}

	return fmt.Sprintf(`
resource "ebhelper_environment_info" "test" {
  application_name = %[1]q
  environment_name = %[2]q
  polling_interval = %[3]d
  polling_timeout  = %[4]d
}
`, target.AppName, target.EnvName, interval, timeout)
}

type environmentInfoAWSCheck struct {
	resourceAddress string
	clients         *awsclient.Clients
	envName         string
}

func stateCheckEnvironmentInfoMatchesAWS(address string, clients *awsclient.Clients, envName string) statecheck.StateCheck {
	return environmentInfoAWSCheck{
		resourceAddress: address,
		clients:         clients,
		envName:         envName,
	}
}

func (c environmentInfoAWSCheck) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	r, err := acctest.StateResourceAtAddress(req.State, c.resourceAddress)
	if err != nil {
		resp.Error = err
		return
	}

	envOut, err := c.clients.ElasticBeanstalk.DescribeEnvironments(ctx, &elasticbeanstalk.DescribeEnvironmentsInput{
		EnvironmentNames: []string{c.envName},
		IncludeDeleted:   aws.Bool(false),
	})
	if err != nil || len(envOut.Environments) == 0 {
		resp.Error = fmt.Errorf("failed to describe EB environment %q: %w", c.envName, err)
		return
	}
	wantEnvID := aws.ToString(envOut.Environments[0].EnvironmentId)
	if got := r.AttributeValues["environment_id"]; got != wantEnvID {
		resp.Error = fmt.Errorf("environment_id mismatch: state=%v, aws=%s", got, wantEnvID)
		return
	}

	resOut, err := c.clients.ElasticBeanstalk.DescribeEnvironmentResources(ctx, &elasticbeanstalk.DescribeEnvironmentResourcesInput{
		EnvironmentName: aws.String(c.envName),
	})
	if err != nil || resOut.EnvironmentResources == nil || len(resOut.EnvironmentResources.AutoScalingGroups) == 0 {
		resp.Error = fmt.Errorf("failed to describe EB environment resources for %q: %w", c.envName, err)
		return
	}
	wantASG := aws.ToString(resOut.EnvironmentResources.AutoScalingGroups[0].Name)
	if got := r.AttributeValues["asg_name"]; got != wantASG {
		resp.Error = fmt.Errorf("asg_name mismatch: state=%v, aws=%s", got, wantASG)
		return
	}

	asgOut, err := c.clients.AutoScaling.DescribeAutoScalingGroups(ctx, &autoscaling.DescribeAutoScalingGroupsInput{
		AutoScalingGroupNames: []string{wantASG},
	})
	if err != nil || len(asgOut.AutoScalingGroups) == 0 {
		resp.Error = fmt.Errorf("failed to describe ASG %q: %w", wantASG, err)
		return
	}

	wantTGs := append([]string(nil), asgOut.AutoScalingGroups[0].TargetGroupARNs...)
	gotTGs := toStringSlice(r.AttributeValues["target_group_arns"])
	sort.Strings(wantTGs)
	sort.Strings(gotTGs)
	if !reflect.DeepEqual(gotTGs, wantTGs) {
		resp.Error = fmt.Errorf("target_group_arns mismatch: state=%v, aws=%v", gotTGs, wantTGs)
		return
	}

	var wantLBs []string
	var wantLBDNS []string
	if len(wantTGs) > 0 {
		tgOut, err := c.clients.ELBv2.DescribeTargetGroups(ctx, &elasticloadbalancingv2.DescribeTargetGroupsInput{
			TargetGroupArns: wantTGs,
		})
		if err != nil {
			resp.Error = fmt.Errorf("failed to describe target groups: %w", err)
			return
		}
		seen := make(map[string]bool)
		for _, tg := range tgOut.TargetGroups {
			for _, lbARN := range tg.LoadBalancerArns {
				if !seen[lbARN] {
					seen[lbARN] = true
					wantLBs = append(wantLBs, lbARN)
				}
			}
		}
		if len(wantLBs) > 0 {
			lbOut, err := c.clients.ELBv2.DescribeLoadBalancers(ctx, &elasticloadbalancingv2.DescribeLoadBalancersInput{
				LoadBalancerArns: wantLBs,
			})
			if err != nil {
				resp.Error = fmt.Errorf("failed to describe load balancers: %w", err)
				return
			}
			for _, lb := range lbOut.LoadBalancers {
				if lb.DNSName != nil {
					wantLBDNS = append(wantLBDNS, aws.ToString(lb.DNSName))
				}
			}
		}
	}

	gotLBs := toStringSlice(r.AttributeValues["load_balancer_arns"])
	sort.Strings(wantLBs)
	sort.Strings(gotLBs)
	if !reflect.DeepEqual(gotLBs, wantLBs) {
		resp.Error = fmt.Errorf("load_balancer_arns mismatch: state=%v, aws=%v", gotLBs, wantLBs)
		return
	}

	gotLBDNS := toStringSlice(r.AttributeValues["load_balancer_dns_names"])
	sort.Strings(wantLBDNS)
	sort.Strings(gotLBDNS)
	if !reflect.DeepEqual(gotLBDNS, wantLBDNS) {
		resp.Error = fmt.Errorf("load_balancer_dns_names mismatch: state=%v, aws=%v", gotLBDNS, wantLBDNS)
		return
	}

	listenerSet := make(map[string]struct{})
	for _, lbARN := range wantLBs {
		var marker *string
		for {
			lOut, err := c.clients.ELBv2.DescribeListeners(ctx, &elasticloadbalancingv2.DescribeListenersInput{
				LoadBalancerArn: aws.String(lbARN),
				Marker:          marker,
			})
			if err != nil {
				resp.Error = fmt.Errorf("failed to describe listeners for %q: %w", lbARN, err)
				return
			}
			for _, l := range lOut.Listeners {
				if arn := aws.ToString(l.ListenerArn); arn != "" {
					listenerSet[arn] = struct{}{}
				}
			}
			if lOut.NextMarker == nil || aws.ToString(lOut.NextMarker) == "" {
				break
			}
			marker = lOut.NextMarker
		}
	}
	wantListeners := make([]string, 0, len(listenerSet))
	for arn := range listenerSet {
		wantListeners = append(wantListeners, arn)
	}
	sort.Strings(wantListeners)
	gotListeners := toStringSlice(r.AttributeValues["listener_arns"])
	if gotListeners == nil {
		gotListeners = []string{}
	}
	if !reflect.DeepEqual(gotListeners, wantListeners) {
		resp.Error = fmt.Errorf("listener_arns mismatch: state=%v, aws=%v", gotListeners, wantListeners)
		return
	}
}

func toStringSlice(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
