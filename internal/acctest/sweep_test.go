package acctest

import (
	"context"
	"fmt"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestMain(m *testing.M) {
	resource.TestMain(m)
}

func init() {
	resource.AddTestSweepers("ebhelper_ephemeral_eb", &resource.Sweeper{
		Name: "ebhelper_ephemeral_eb",
		F:    sweepEphemeralEBApplications,
	})
	resource.AddTestSweepers("ebhelper_temp_alb", &resource.Sweeper{
		Name: "ebhelper_temp_alb",
		F:    sweepTempALBs,
	})
	resource.AddTestSweepers("ebhelper_temp_tg", &resource.Sweeper{
		Name:         "ebhelper_temp_tg",
		Dependencies: []string{"ebhelper_temp_alb"},
		F:            sweepTempTargetGroups,
	})
	resource.AddTestSweepers("ebhelper_temp_sg", &resource.Sweeper{
		Name:         "ebhelper_temp_sg",
		Dependencies: []string{"ebhelper_temp_alb"},
		F:            sweepTempSecurityGroups,
	})
	resource.AddTestSweepers("ebhelper_temp_trust_store", &resource.Sweeper{
		Name:         "ebhelper_temp_trust_store",
		Dependencies: []string{"ebhelper_temp_alb"},
		F:            sweepTempTrustStores,
	})
}

func sweepEphemeralEBApplications(region string) error {
	if region == "" {
		region = Region()
	}
	ctx := context.Background()
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return fmt.Errorf("loading AWS config for region %q: %w", region, err)
	}
	eb := elasticbeanstalk.NewFromConfig(cfg)

	out, err := eb.DescribeApplications(ctx, &elasticbeanstalk.DescribeApplicationsInput{})
	if err != nil {
		return fmt.Errorf("describing EB applications: %w", err)
	}

	for _, app := range out.Applications {
		name := aws.ToString(app.ApplicationName)
		if !strings.HasPrefix(name, EphemeralPrefix) {
			continue
		}

		log.Printf("[INFO] Sweeping ephemeral EB application %q", name)
		_, err := eb.DeleteApplication(ctx, &elasticbeanstalk.DeleteApplicationInput{
			ApplicationName:     aws.String(name),
			TerminateEnvByForce: aws.Bool(true),
		})
		if err != nil {
			log.Printf("[WARN] Failed to delete ephemeral EB application %q: %v", name, err)
		}
	}

	return nil
}

func sweepTempALBs(region string) error {
	if region == "" {
		region = Region()
	}
	ctx := context.Background()
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return fmt.Errorf("loading AWS config for region %q: %w", region, err)
	}
	elb := elasticloadbalancingv2.NewFromConfig(cfg)

	var deleted bool
	p := elasticloadbalancingv2.NewDescribeLoadBalancersPaginator(elb, &elasticloadbalancingv2.DescribeLoadBalancersInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("describing load balancers: %w", err)
		}
		for _, lb := range page.LoadBalancers {
			name := aws.ToString(lb.LoadBalancerName)
			if !strings.HasPrefix(name, EphemeralPrefix) {
				continue
			}
			log.Printf("[INFO] Sweeping temporary ALB %q (%s)", name, aws.ToString(lb.LoadBalancerArn))
			if _, err := elb.DeleteLoadBalancer(ctx, &elasticloadbalancingv2.DeleteLoadBalancerInput{
				LoadBalancerArn: lb.LoadBalancerArn,
			}); err != nil {
				log.Printf("[WARN] Failed to delete temporary ALB %q: %v", name, err)
			} else {
				deleted = true
			}
		}
	}

	if deleted {
		// Allow ENI detachment before sweeping attached security groups.
		time.Sleep(15 * time.Second)
	}

	return nil
}

func sweepTempTargetGroups(region string) error {
	if region == "" {
		region = Region()
	}
	ctx := context.Background()
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return fmt.Errorf("loading AWS config for region %q: %w", region, err)
	}
	elb := elasticloadbalancingv2.NewFromConfig(cfg)

	p := elasticloadbalancingv2.NewDescribeTargetGroupsPaginator(elb, &elasticloadbalancingv2.DescribeTargetGroupsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("describing target groups: %w", err)
		}
		for _, tg := range page.TargetGroups {
			name := aws.ToString(tg.TargetGroupName)
			if !strings.HasPrefix(name, EphemeralPrefix) {
				continue
			}
			log.Printf("[INFO] Sweeping temporary Target Group %q (%s)", name, aws.ToString(tg.TargetGroupArn))
			if _, err := elb.DeleteTargetGroup(ctx, &elasticloadbalancingv2.DeleteTargetGroupInput{
				TargetGroupArn: tg.TargetGroupArn,
			}); err != nil {
				log.Printf("[WARN] Failed to delete temporary Target Group %q: %v", name, err)
			}
		}
	}

	return nil
}

func sweepTempSecurityGroups(region string) error {
	if region == "" {
		region = Region()
	}
	ctx := context.Background()
	ec2Client, err := NewEC2Client(ctx, region)
	if err != nil {
		return fmt.Errorf("creating EC2 client for region %q: %w", region, err)
	}

	p := ec2.NewDescribeSecurityGroupsPaginator(ec2Client, &ec2.DescribeSecurityGroupsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("describing security groups: %w", err)
		}
		for _, sg := range page.SecurityGroups {
			name := aws.ToString(sg.GroupName)
			if !strings.HasPrefix(name, EphemeralPrefix) {
				continue
			}
			log.Printf("[INFO] Sweeping temporary security group %q (%s)", name, aws.ToString(sg.GroupId))
			if _, err := ec2Client.DeleteSecurityGroup(ctx, &ec2.DeleteSecurityGroupInput{
				GroupId: sg.GroupId,
			}); err != nil {
				log.Printf("[WARN] Failed to delete temporary security group %q: %v", name, err)
			}
		}
	}

	return nil
}

func sweepTempTrustStores(region string) error {
	if region == "" {
		region = Region()
	}
	ctx := context.Background()
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return fmt.Errorf("loading AWS config for region %q: %w", region, err)
	}
	elb := elasticloadbalancingv2.NewFromConfig(cfg)

	p := elasticloadbalancingv2.NewDescribeTrustStoresPaginator(elb, &elasticloadbalancingv2.DescribeTrustStoresInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("describing trust stores: %w", err)
		}
		for _, ts := range page.TrustStores {
			name := aws.ToString(ts.Name)
			if !strings.HasPrefix(name, EphemeralPrefix) {
				continue
			}
			log.Printf("[INFO] Sweeping temporary Trust Store %q (%s)", name, aws.ToString(ts.TrustStoreArn))
			if _, err := elb.DeleteTrustStore(ctx, &elasticloadbalancingv2.DeleteTrustStoreInput{
				TrustStoreArn: ts.TrustStoreArn,
			}); err != nil {
				log.Printf("[WARN] Failed to delete temporary Trust Store %q: %v", name, err)
			}
		}
	}

	return nil
}
