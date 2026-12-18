// Package environment_info implements the ebhelper_environment_info resource
// which discovers AWS Elastic Beanstalk environment infrastructure.
package environment_info

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk"
	ebtypes "github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk/types"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
)

var errNotFound = errors.New("not found")

// DiscoveryResult holds all data discovered from AWS APIs.
type DiscoveryResult struct {
	// EB Environment metadata
	EnvironmentID string
	EndpointURL   string
	PlatformARN   string
	HealthStatus  string
	CNAME         string

	// ASG
	ASGName     string
	ASGARN      string
	AllASGNames []string

	// Target Groups
	TargetGroupARNs  []string
	TargetGroupNames []string

	// Load Balancers
	LoadBalancerARNs []string
	LoadBalancerDNS  []string
	ListenerARNs     []string

	// Instances
	InstanceIDs      []string
	LaunchTemplateID string
}

// Discover runs the full discovery sequence with polling.
func Discover(ctx context.Context, clients *awsclient.Clients, appName, envName string, interval, timeout time.Duration) (*DiscoveryResult, error) {
	deadline := time.Now().Add(timeout)
	attempt := 0

	for {
		attempt++
		elapsed := time.Since(deadline.Add(-timeout))

		tflog.Debug(ctx, "Discovery attempt", map[string]interface{}{
			"attempt":  attempt,
			"elapsed":  elapsed.String(),
			"app_name": appName,
			"env_name": envName,
		})

		result, err := discoverOnce(ctx, clients, appName, envName)
		if err == nil {
			return result, nil
		}

		// Fail fast on non-not-found errors (e.g. AccessDenied, ExpiredToken)
		if !errors.Is(err, errNotFound) {
			return nil, fmt.Errorf("[ebhelper_environment_info] %w", err)
		}

		// Check if we've exceeded the timeout
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, fmt.Errorf("[ebhelper_environment_info] discovery timeout after %s: %w", timeout, err)
		}

		wait := min(interval, remaining)
		tflog.Info(ctx, "Discovery not yet complete, retrying", map[string]interface{}{
			"attempt":       attempt,
			"error":         err.Error(),
			"next_retry_in": wait.String(),
		})

		// Wait for next interval (bounded by deadline) or context cancellation
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("[ebhelper_environment_info] discovery cancelled: %w", ctx.Err())
		case <-time.After(wait):
		}
	}
}

// discoverOnce attempts a single discovery pass.
func discoverOnce(ctx context.Context, clients *awsclient.Clients, appName, envName string) (*DiscoveryResult, error) {
	result := &DiscoveryResult{}

	// Step 1: Resolve environment ID
	envOutput, err := clients.ElasticBeanstalk.DescribeEnvironments(ctx, &elasticbeanstalk.DescribeEnvironmentsInput{
		ApplicationName:  aws.String(appName),
		EnvironmentNames: []string{envName},
		IncludeDeleted:   aws.Bool(false),
	})
	if err != nil {
		return nil, fmt.Errorf("DescribeEnvironments failed for %q/%q: %w", appName, envName, err)
	}

	var activeEnvs []ebtypes.EnvironmentDescription
	for _, e := range envOutput.Environments {
		if e.Status != ebtypes.EnvironmentStatusTerminated {
			activeEnvs = append(activeEnvs, e)
		}
	}
	if len(activeEnvs) == 0 {
		return nil, fmt.Errorf("%w: environment %q/%q (0 active results from DescribeEnvironments)", errNotFound, appName, envName)
	}

	env := activeEnvs[0]
	result.EnvironmentID = aws.ToString(env.EnvironmentId)
	result.EndpointURL = aws.ToString(env.EndpointURL)
	result.PlatformARN = aws.ToString(env.PlatformArn)
	result.HealthStatus = string(env.HealthStatus)
	result.CNAME = aws.ToString(env.CNAME)

	// Step 2: Get environment resources
	resOutput, err := clients.ElasticBeanstalk.DescribeEnvironmentResources(ctx, &elasticbeanstalk.DescribeEnvironmentResourcesInput{
		EnvironmentId: aws.String(result.EnvironmentID),
	})
	if err != nil {
		return nil, fmt.Errorf("DescribeEnvironmentResources failed for env_id %q: %w", result.EnvironmentID, err)
	}

	resources := resOutput.EnvironmentResources
	if resources == nil {
		return nil, fmt.Errorf("%w: no environment resources returned for env_id %q", errNotFound, result.EnvironmentID)
	}

	// Extract ASG names
	if len(resources.AutoScalingGroups) == 0 {
		return nil, fmt.Errorf("%w: no ASG found for environment %q", errNotFound, envName)
	}

	// Use first ASG from EB API as the active one, then sort AllASGNames deterministically.
	activeASGName := aws.ToString(resources.AutoScalingGroups[0].Name)
	if activeASGName == "" {
		return nil, fmt.Errorf("%w: empty ASG name for environment %q", errNotFound, envName)
	}
	for _, asg := range resources.AutoScalingGroups {
		if name := aws.ToString(asg.Name); name != "" {
			result.AllASGNames = append(result.AllASGNames, name)
		}
	}
	result.ASGName = activeASGName
	slices.Sort(result.AllASGNames)

	if len(resources.AutoScalingGroups) > 1 {
		tflog.Warn(ctx, "Multiple ASGs found, using first from EB API as active", map[string]interface{}{
			"active_asg": activeASGName,
			"total_asgs": len(resources.AutoScalingGroups),
		})
	}

	// Extract launch template ID
	if len(resources.LaunchTemplates) > 0 {
		result.LaunchTemplateID = aws.ToString(resources.LaunchTemplates[0].Id)
	}

	// Extract instance IDs (sorted deterministically)
	for _, inst := range resources.Instances {
		result.InstanceIDs = append(result.InstanceIDs, aws.ToString(inst.Id))
	}
	slices.Sort(result.InstanceIDs)

	// Step 3: Get full ASG details
	asgOutput, err := clients.AutoScaling.DescribeAutoScalingGroups(ctx, &autoscaling.DescribeAutoScalingGroupsInput{
		AutoScalingGroupNames: []string{activeASGName},
	})
	if err != nil {
		return nil, fmt.Errorf("DescribeAutoScalingGroups failed for %q: %w", activeASGName, err)
	}

	if len(asgOutput.AutoScalingGroups) == 0 {
		return nil, fmt.Errorf("%w: ASG %q not found in DescribeAutoScalingGroups", errNotFound, activeASGName)
	}

	asg := asgOutput.AutoScalingGroups[0]
	result.ASGARN = aws.ToString(asg.AutoScalingGroupARN)
	for _, arn := range asg.TargetGroupARNs {
		if arn != "" {
			result.TargetGroupARNs = append(result.TargetGroupARNs, arn)
		}
	}
	slices.Sort(result.TargetGroupARNs)
	result.TargetGroupARNs = slices.Compact(result.TargetGroupARNs)

	// Step 4: Get target group details (batched by 20 ARNs + paginated)
	if len(result.TargetGroupARNs) > 0 {
		tgs, err := describeAllTargetGroups(ctx, clients.ELBv2, result.TargetGroupARNs)
		if err != nil {
			return nil, fmt.Errorf("DescribeTargetGroups failed: %w", err)
		}

		// Collect TG names aligned with sorted TargetGroupARNs and deduplicated LB ARNs
		tgNameByARN := make(map[string]string, len(tgs))
		lbArnSet := make(map[string]struct{})
		for _, tg := range tgs {
			if arn := aws.ToString(tg.TargetGroupArn); arn != "" {
				tgNameByARN[arn] = aws.ToString(tg.TargetGroupName)
			}
			for _, lbArn := range tg.LoadBalancerArns {
				lbArnSet[lbArn] = struct{}{}
			}
		}
		if len(tgNameByARN) == len(result.TargetGroupARNs) {
			for _, arn := range result.TargetGroupARNs {
				result.TargetGroupNames = append(result.TargetGroupNames, tgNameByARN[arn])
			}
		} else {
			for _, tg := range tgs {
				result.TargetGroupNames = append(result.TargetGroupNames, aws.ToString(tg.TargetGroupName))
			}
			slices.Sort(result.TargetGroupNames)
		}

		for arn := range lbArnSet {
			result.LoadBalancerARNs = append(result.LoadBalancerARNs, arn)
		}
		slices.Sort(result.LoadBalancerARNs)

		// Step 5: Get load balancer DNS names in sorted ARN order (batched by 20 ARNs + paginated)
		if len(result.LoadBalancerARNs) > 0 {
			lbs, err := describeAllLoadBalancers(ctx, clients.ELBv2, result.LoadBalancerARNs)
			if err != nil {
				return nil, fmt.Errorf("DescribeLoadBalancers failed: %w", err)
			}

			dnsByARN := make(map[string]string, len(lbs))
			for _, lb := range lbs {
				if arn := aws.ToString(lb.LoadBalancerArn); arn != "" {
					dnsByARN[arn] = aws.ToString(lb.DNSName)
				}
			}
			if len(dnsByARN) == len(result.LoadBalancerARNs) {
				for _, arn := range result.LoadBalancerARNs {
					result.LoadBalancerDNS = append(result.LoadBalancerDNS, dnsByARN[arn])
				}
			} else {
				for _, lb := range lbs {
					result.LoadBalancerDNS = append(result.LoadBalancerDNS, aws.ToString(lb.DNSName))
				}
				slices.Sort(result.LoadBalancerDNS)
			}

			// Step 6: Get listener ARNs for each LB (sorted ARN order, paginated, deduplicated)
			listenerSet := make(map[string]struct{})
			for _, lbARN := range result.LoadBalancerARNs {
				var marker *string
				for {
					lOut, err := clients.ELBv2.DescribeListeners(ctx, &elasticloadbalancingv2.DescribeListenersInput{
						LoadBalancerArn: aws.String(lbARN),
						Marker:          marker,
					})
					if err != nil {
						return nil, fmt.Errorf("DescribeListeners failed for %q: %w", lbARN, err)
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
			for arn := range listenerSet {
				result.ListenerARNs = append(result.ListenerARNs, arn)
			}
			slices.Sort(result.ListenerARNs)
		}
	}

	// Ensure nil slices are empty slices
	if result.AllASGNames == nil {
		result.AllASGNames = []string{}
	}
	if result.TargetGroupARNs == nil {
		result.TargetGroupARNs = []string{}
	}
	if result.TargetGroupNames == nil {
		result.TargetGroupNames = []string{}
	}
	if result.LoadBalancerARNs == nil {
		result.LoadBalancerARNs = []string{}
	}
	if result.LoadBalancerDNS == nil {
		result.LoadBalancerDNS = []string{}
	}
	if result.ListenerARNs == nil {
		result.ListenerARNs = []string{}
	}
	if result.InstanceIDs == nil {
		result.InstanceIDs = []string{}
	}

	return result, nil
}

const elbv2ARNBatchSize = 20

func describeAllTargetGroups(ctx context.Context, client awsclient.ELBClient, arns []string) ([]elbv2types.TargetGroup, error) {
	var out []elbv2types.TargetGroup
	for batch := range slices.Chunk(arns, elbv2ARNBatchSize) {
		var marker *string
		for {
			resp, err := client.DescribeTargetGroups(ctx, &elasticloadbalancingv2.DescribeTargetGroupsInput{
				TargetGroupArns: batch,
				Marker:          marker,
			})
			if err != nil {
				return nil, err
			}
			out = append(out, resp.TargetGroups...)
			if resp.NextMarker == nil || aws.ToString(resp.NextMarker) == "" {
				break
			}
			marker = resp.NextMarker
		}
	}
	return out, nil
}

func describeAllLoadBalancers(ctx context.Context, client awsclient.ELBClient, arns []string) ([]elbv2types.LoadBalancer, error) {
	var out []elbv2types.LoadBalancer
	for batch := range slices.Chunk(arns, elbv2ARNBatchSize) {
		var marker *string
		for {
			resp, err := client.DescribeLoadBalancers(ctx, &elasticloadbalancingv2.DescribeLoadBalancersInput{
				LoadBalancerArns: batch,
				Marker:           marker,
			})
			if err != nil {
				return nil, err
			}
			out = append(out, resp.LoadBalancers...)
			if resp.NextMarker == nil || aws.ToString(resp.NextMarker) == "" {
				break
			}
			marker = resp.NextMarker
		}
	}
	return out, nil
}
