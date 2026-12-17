// Package acctest provides shared helpers for real AWS acceptance tests (TF_ACC=1).
package acctest

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbtypes "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	tfjson "github.com/hashicorp/terraform-json"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfacctest "github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
	"github.com/hche608/terraform-provider-ebhelper/internal/provider"
)

const (
	// DefaultRegion is used when AWS_REGION and AWS_DEFAULT_REGION are unset.
	DefaultRegion = "ap-southeast-2"

	// EphemeralPrefix is the name prefix for ephemeral EB applications/environments
	// created during acceptance tests and cleaned up by sweepers.
	EphemeralPrefix = "tf-acc-ebhelper-"
)

// ProtoV6ProviderFactories provides the real ebhelper provider for acceptance tests.
var ProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"ebhelper": providerserver.NewProtocol6WithError(provider.New("test")()),
}

// Region returns the configured AWS region or DefaultRegion.
func Region() string {
	if r := os.Getenv("AWS_REGION"); r != "" {
		return r
	}
	if r := os.Getenv("AWS_DEFAULT_REGION"); r != "" {
		return r
	}
	return DefaultRegion
}

// IsExistingMode reports whether tests target an existing EB environment
// via EBHELPER_ACC_APP and EBHELPER_ACC_ENV.
func IsExistingMode() bool {
	return os.Getenv("EBHELPER_ACC_APP") != "" && os.Getenv("EBHELPER_ACC_ENV") != ""
}

// IsEphemeralMode reports whether tests should create an ephemeral EB environment.
func IsEphemeralMode() bool {
	return !IsExistingMode() && os.Getenv("EBHELPER_ACC_EPHEMERAL") == "1"
}

// PreCheck verifies TF_ACC, target mode env vars, and live AWS credentials via sts:GetCallerIdentity.
func PreCheck(t *testing.T) {
	t.Helper()

	if os.Getenv("TF_ACC") == "" {
		t.Skip("Acceptance tests skipped unless env 'TF_ACC' set")
	}

	app := os.Getenv("EBHELPER_ACC_APP")
	env := os.Getenv("EBHELPER_ACC_ENV")
	if (app == "") != (env == "") {
		t.Fatal("both EBHELPER_ACC_APP and EBHELPER_ACC_ENV must be set together")
	}

	if !IsExistingMode() && !IsEphemeralMode() {
		t.Fatal("set EBHELPER_ACC_APP and EBHELPER_ACC_ENV (existing EB mode) or EBHELPER_ACC_EPHEMERAL=1 (ephemeral EB mode)")
	}

	ctx := context.Background()
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(Region()))
	if err != nil {
		t.Fatalf("failed to load AWS config (region=%s): %v", Region(), err)
	}

	stsClient := sts.NewFromConfig(cfg)
	if _, err := stsClient.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{}); err != nil {
		t.Fatalf("AWS credentials check (sts:GetCallerIdentity) failed; check AWS_PROFILE/SSO login: %v", err)
	}
}

// NewClients builds real AWS SDK clients for the given region (or Region() if empty).
func NewClients(ctx context.Context, region string) (*awsclient.Clients, error) {
	if region == "" {
		region = Region()
	}
	return awsclient.NewClients(ctx, awsclient.Config{Region: region})
}

// NewAWSClients builds real AWS SDK clients for out-of-band verification and drift injection.
func NewAWSClients(t *testing.T) *awsclient.Clients {
	t.Helper()

	clients, err := NewClients(context.Background(), Region())
	if err != nil {
		t.Fatalf("failed to build real AWS clients: %v", err)
	}
	return clients
}

// EBTarget describes the Elastic Beanstalk environment and HCL scaffolding for a test.
type EBTarget struct {
	Existing          bool
	AppName           string
	EnvName           string
	ASGName           string
	ALBARN            string
	LBARN             string
	LBType            string
	ExternalProviders map[string]resource.ExternalProvider
	ConfigHeader      string
	ASGNameExpr       string
	ALBARNExpr        string
}

// ResolveEBTarget configures either existing-EB mode or ephemeral-EB mode for an acceptance test.
func ResolveEBTarget(t *testing.T) EBTarget {
	t.Helper()

	if IsExistingMode() {
		app := os.Getenv("EBHELPER_ACC_APP")
		env := os.Getenv("EBHELPER_ACC_ENV")
		clients := NewAWSClients(t)
		ctx := context.Background()

		resOut, err := clients.ElasticBeanstalk.DescribeEnvironmentResources(ctx, &elasticbeanstalk.DescribeEnvironmentResourcesInput{
			EnvironmentName: aws.String(env),
		})
		if err != nil {
			t.Fatalf("failed to describe EB resources for %s/%s: %v", app, env, err)
		}
		if resOut.EnvironmentResources == nil || len(resOut.EnvironmentResources.AutoScalingGroups) == 0 {
			t.Fatalf("no Auto Scaling Group found for EB environment %s/%s", app, env)
		}
		asgName := aws.ToString(resOut.EnvironmentResources.AutoScalingGroups[0].Name)

		var albARN, lbARN, lbType string
		if len(resOut.EnvironmentResources.LoadBalancers) > 0 {
			lbName := aws.ToString(resOut.EnvironmentResources.LoadBalancers[0].Name)
			if lbName != "" {
				lbOut, err := clients.ELBv2.DescribeLoadBalancers(ctx, &elasticloadbalancingv2.DescribeLoadBalancersInput{
					LoadBalancerArns: []string{lbName},
				})
				if err == nil && len(lbOut.LoadBalancers) > 0 {
					lbARN = aws.ToString(lbOut.LoadBalancers[0].LoadBalancerArn)
					lbType = string(lbOut.LoadBalancers[0].Type)
					if lbOut.LoadBalancers[0].Type == elbtypes.LoadBalancerTypeEnumApplication {
						albARN = lbARN
					}
				}
			}
		}

		return EBTarget{
			Existing:    true,
			AppName:     app,
			EnvName:     env,
			ASGName:     asgName,
			ALBARN:      albARN,
			LBARN:       lbARN,
			LBType:      lbType,
			ASGNameExpr: fmt.Sprintf("%q", asgName),
			ALBARNExpr:  fmt.Sprintf("%q", albARN),
		}
	}

	name := EphemeralPrefix + tfacctest.RandStringFromCharSet(8, tfacctest.CharSetAlphaNum)
	return EBTarget{
		Existing: false,
		AppName:  name,
		EnvName:  name,
		LBType:   string(elbtypes.LoadBalancerTypeEnumApplication),
		ExternalProviders: map[string]resource.ExternalProvider{
			"aws": {
				Source:            "hashicorp/aws",
				VersionConstraint: "~> 5.0",
			},
		},
		ConfigHeader: ephemeralEBConfig(name),
		ASGNameExpr:  "ebhelper_environment_info.test.asg_name",
		ALBARNExpr:   "ebhelper_environment_info.test.load_balancer_arns[0]",
	}
}

func ephemeralEBConfig(name string) string {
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
  polling_interval = 10
  polling_timeout  = 600
}
`, name, Region())
}

// StateResourceAtAddress finds a resource in Terraform JSON state by its address.
func StateResourceAtAddress(state *tfjson.State, address string) (*tfjson.StateResource, error) {
	if state == nil || state.Values == nil || state.Values.RootModule == nil {
		return nil, fmt.Errorf("no state available")
	}
	for _, r := range state.Values.RootModule.Resources {
		if r.Address == address {
			return r, nil
		}
	}
	return nil, fmt.Errorf("resource %q not found in state", address)
}

// GetASG fetches a single Auto Scaling Group by name. Returns (nil, nil) if not found.
func GetASG(ctx context.Context, clients *awsclient.Clients, asgName string) (*asgtypes.AutoScalingGroup, error) {
	out, err := clients.AutoScaling.DescribeAutoScalingGroups(ctx, &autoscaling.DescribeAutoScalingGroupsInput{
		AutoScalingGroupNames: []string{asgName},
	})
	if err != nil {
		return nil, err
	}
	if len(out.AutoScalingGroups) == 0 {
		return nil, nil
	}
	return &out.AutoScalingGroups[0], nil
}

// RestoreASGOnCleanup registers a t.Cleanup hook (in existing-EB mode) to restore
// pre-test ASG attributes after resource.Test and CheckDestroy complete.
func RestoreASGOnCleanup(t *testing.T, clients *awsclient.Clients, target EBTarget, input *autoscaling.UpdateAutoScalingGroupInput) {
	t.Helper()
	if !target.Existing {
		return
	}
	t.Cleanup(func() {
		if _, err := clients.AutoScaling.UpdateAutoScalingGroup(context.Background(), input); err != nil {
			t.Errorf("failed to restore ASG %q baseline: %v", aws.ToString(input.AutoScalingGroupName), err)
		}
	})
}

// NewEC2Client builds a real EC2 client for VPC/subnet discovery and SG cleanup checks.
func NewEC2Client(ctx context.Context, region string) (*ec2.Client, error) {
	if region == "" {
		region = Region()
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, err
	}
	return ec2.NewFromConfig(cfg), nil
}

// ResolveVPCAndSubnets resolves a VPC ID and at least 2 subnets in distinct Availability Zones.
// Uses EBHELPER_ACC_VPC_ID and EBHELPER_ACC_SUBNET_IDS when set; otherwise discovers
// dynamically via ec2:DescribeVpcs and ec2:DescribeSubnets.
func ResolveVPCAndSubnets(t *testing.T) (string, []string) {
	t.Helper()

	ctx := context.Background()
	ec2Client, err := NewEC2Client(ctx, Region())
	if err != nil {
		t.Fatalf("failed to create EC2 client: %v", err)
	}

	vpcID := strings.TrimSpace(os.Getenv("EBHELPER_ACC_VPC_ID"))
	if vpcID == "" {
		vpcsOut, err := ec2Client.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{})
		if err != nil {
			t.Fatalf("failed to describe VPCs: %v", err)
		}
		for _, v := range vpcsOut.Vpcs {
			if aws.ToBool(v.IsDefault) {
				vpcID = aws.ToString(v.VpcId)
				break
			}
		}
		if vpcID == "" && len(vpcsOut.Vpcs) == 1 {
			vpcID = aws.ToString(vpcsOut.Vpcs[0].VpcId)
		}
		if vpcID == "" {
			t.Fatalf("could not determine VPC automatically (found %d VPCs, none default); set EBHELPER_ACC_VPC_ID", len(vpcsOut.Vpcs))
		}
	}

	var subnetIDs []string
	if raw := strings.TrimSpace(os.Getenv("EBHELPER_ACC_SUBNET_IDS")); raw != "" {
		for _, s := range strings.Split(raw, ",") {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				subnetIDs = append(subnetIDs, trimmed)
			}
		}
	}

	if len(subnetIDs) == 0 {
		subOut, err := ec2Client.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{
			Filters: []ec2types.Filter{{
				Name:   aws.String("vpc-id"),
				Values: []string{vpcID},
			}},
		})
		if err != nil {
			t.Fatalf("failed to describe subnets for VPC %s: %v", vpcID, err)
		}

		// Sort deterministically by AZ then SubnetId, then pick 1 subnet per AZ.
		subnets := append([]ec2types.Subnet(nil), subOut.Subnets...)
		sort.Slice(subnets, func(i, j int) bool {
			azI, azJ := aws.ToString(subnets[i].AvailabilityZone), aws.ToString(subnets[j].AvailabilityZone)
			if azI != azJ {
				return azI < azJ
			}
			return aws.ToString(subnets[i].SubnetId) < aws.ToString(subnets[j].SubnetId)
		})

		seenAZ := make(map[string]bool)
		for _, s := range subnets {
			az := aws.ToString(s.AvailabilityZone)
			if seenAZ[az] {
				continue
			}
			seenAZ[az] = true
			subnetIDs = append(subnetIDs, aws.ToString(s.SubnetId))
		}
	}

	if len(subnetIDs) < 2 {
		t.Fatalf("need at least 2 subnets in distinct Availability Zones in VPC %s (found %d); set EBHELPER_ACC_SUBNET_IDS", vpcID, len(subnetIDs))
	}

	return vpcID, subnetIDs
}
