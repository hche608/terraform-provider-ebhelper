package acctest

import (
	"context"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk"
	ebtypes "github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk/types"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
	"github.com/hche608/terraform-provider-ebhelper/internal/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestToNormalizedTree_DropsNoSerdeAndPreservesFields(t *testing.T) {
	g := asgtypes.AutoScalingGroup{
		AutoScalingGroupName: aws.String("test-asg"),
		DefaultCooldown:      aws.Int32(360),
		LaunchTemplate: &asgtypes.LaunchTemplateSpecification{
			LaunchTemplateId: aws.String("lt-123"),
			Version:          aws.String("1"),
		},
		TerminationPolicies: []string{"OldestInstance", "Default"},
	}

	tree, err := ToNormalizedTree(g)
	require.NoError(t, err)
	assert.Equal(t, "test-asg", tree["AutoScalingGroupName"])
	assert.Equal(t, float64(360), tree["DefaultCooldown"])
}

func TestMatch_NestedPatchAndUnchangedTree(t *testing.T) {
	before := Snapshot{
		"asg": map[string]any{
			"AutoScalingGroupName": "test-asg",
			"DefaultCooldown":      float64(360),
			"LaunchTemplate": map[string]any{
				"LaunchTemplateId": "lt-123",
				"Version":          "1",
			},
			"TerminationPolicies": []any{"OldestInstance", "Default"},
		},
		"eb": map[string]any{
			"OptionSettings": []any{
				map[string]any{"Namespace": "aws:autoscaling:asg", "OptionName": "MinSize", "Value": "1"},
			},
		},
	}

	// 1. True when only the patched nested path changes to expected value.
	afterGood := cloneSnapshot(before)
	afterGood["asg"].(map[string]any)["DefaultCooldown"] = float64(180)
	assert.True(t, Match(before, afterGood, Patch{Set(P("asg", "DefaultCooldown"), 180)}))

	// 2. False when patched field has wrong value.
	assert.False(t, Match(before, afterGood, Patch{Set(P("asg", "DefaultCooldown"), 240)}))

	// 3. False when ANY unrelated nested field changes (e.g. eb.OptionSettings or asg.LaunchTemplate).
	afterEBDrift := cloneSnapshot(afterGood)
	afterEBDrift["eb"].(map[string]any)["OptionSettings"].([]any)[0].(map[string]any)["Value"] = "2"
	assert.False(t, Match(before, afterEBDrift, Patch{Set(P("asg", "DefaultCooldown"), 180)}))

	afterLTDrift := cloneSnapshot(afterGood)
	afterLTDrift["asg"].(map[string]any)["LaunchTemplate"].(map[string]any)["Version"] = "2"
	assert.False(t, Match(before, afterLTDrift, Patch{Set(P("asg", "DefaultCooldown"), 180)}))

	// 4. False when ordered TerminationPolicies order changes.
	afterOrderDrift := cloneSnapshot(before)
	afterOrderDrift["asg"].(map[string]any)["TerminationPolicies"] = []any{"Default", "OldestInstance"}
	assert.False(t, Match(before, afterOrderDrift, nil))
}

func TestMatch_DottedALBKeys(t *testing.T) {
	before := Snapshot{
		"alb": map[string]any{
			"LoadBalancerName": "tf-acc-ebhelper-abc",
			"Attributes": map[string]any{
				"idle_timeout.timeout_seconds":                    "60",
				"routing.http.drop_invalid_header_fields.enabled": "false",
				"routing.http2.enabled":                           "true",
			},
		},
	}

	after := cloneSnapshot(before)
	after["alb"].(map[string]any)["Attributes"].(map[string]any)["idle_timeout.timeout_seconds"] = "120"

	assert.True(t, Match(before, after, Patch{
		Set(P("alb", "Attributes", "idle_timeout.timeout_seconds"), "120"),
	}))
	assert.False(t, Match(before, after, Patch{
		Set(P("alb", "Attributes", "idle_timeout.timeout_seconds"), "180"),
	}))

	// Untouched attribute drift must return false.
	after["alb"].(map[string]any)["Attributes"].(map[string]any)["routing.http2.enabled"] = "false"
	assert.False(t, Match(before, after, Patch{
		Set(P("alb", "Attributes", "idle_timeout.timeout_seconds"), "120"),
	}))
}

func TestMatch_DottedTGKeys(t *testing.T) {
	before := Snapshot{
		"tg": map[string]any{
			"TargetGroupName": "tf-acc-ebhelper-tg",
			"Attributes": map[string]any{
				"slow_start.duration_seconds":          "0",
				"load_balancing.algorithm.type":        "round_robin",
				"deregistration_delay.timeout_seconds": "300",
			},
		},
	}

	after := cloneSnapshot(before)
	after["tg"].(map[string]any)["Attributes"].(map[string]any)["slow_start.duration_seconds"] = "30"

	assert.True(t, Match(before, after, Patch{
		Set(P("tg", "Attributes", "slow_start.duration_seconds"), "30"),
	}))
	assert.False(t, Match(before, after, Patch{
		Set(P("tg", "Attributes", "slow_start.duration_seconds"), "60"),
	}))

	// Untouched attribute drift must return false.
	after["tg"].(map[string]any)["Attributes"].(map[string]any)["load_balancing.algorithm.type"] = "least_outstanding_requests"
	assert.False(t, Match(before, after, Patch{
		Set(P("tg", "Attributes", "slow_start.duration_seconds"), "30"),
	}))
}

func TestMatch_DeletedAndEmptyPatch(t *testing.T) {
	withPolicy := Snapshot{
		"asg": map[string]any{
			"AutoScalingGroupName": "test-asg",
			"InstanceMaintenancePolicy": map[string]any{
				"MinHealthyPercentage": float64(90),
				"MaxHealthyPercentage": float64(110),
			},
		},
	}
	withoutPolicy := Snapshot{
		"asg": map[string]any{
			"AutoScalingGroupName":      "test-asg",
			"InstanceMaintenancePolicy": nil,
		},
	}

	// Deleted/nil reset matches when InstanceMaintenancePolicy is nil/absent.
	assert.True(t, Match(withPolicy, withoutPolicy, Patch{Deleted(P("asg", "InstanceMaintenancePolicy"))}))
	assert.False(t, Match(withoutPolicy, withPolicy, Patch{Deleted(P("asg", "InstanceMaintenancePolicy"))}))

	// Empty patch (nil) requires exact match.
	assert.True(t, Match(withoutPolicy, cloneSnapshot(withoutPolicy), nil))
	assert.False(t, Match(withPolicy, withoutPolicy, nil))
}

func TestMatch_ListenerAttributesAndNonClobber(t *testing.T) {
	before := Snapshot{
		"listener": map[string]any{
			"ListenerArn": "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:listener/app/alb/1/2",
			"Port":        float64(443),
			"Protocol":    "HTTPS",
			"SslPolicy":   "ELBSecurityPolicy-TLS13-1-2-2021-06",
			"AlpnPolicy":  []any{"None"},
			"Certificates": []any{
				map[string]any{"CertificateArn": "arn:aws:acm:ap-southeast-2:123456789012:certificate/abc"},
			},
			"DefaultActions": []any{
				map[string]any{"Type": "forward", "TargetGroupArn": "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:targetgroup/tg/1"},
			},
			"MutualAuthentication": map[string]any{
				"Mode": "off",
			},
		},
	}

	after := cloneSnapshot(before)
	after["listener"].(map[string]any)["AlpnPolicy"] = []any{"HTTP2Preferred"}
	after["listener"].(map[string]any)["MutualAuthentication"] = map[string]any{
		"Mode":                          "verify",
		"TrustStoreArn":                 "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:truststore/ts/1",
		"AdvertiseTrustStoreCaNames":    "on",
		"IgnoreClientCertificateExpiry": true,
	}

	patch := Patch{
		Set(P("listener", "AlpnPolicy"), []string{"HTTP2Preferred"}),
		Set(P("listener", "MutualAuthentication", "Mode"), "verify"),
		Set(P("listener", "MutualAuthentication", "TrustStoreArn"), "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:truststore/ts/1"),
		Set(P("listener", "MutualAuthentication", "AdvertiseTrustStoreCaNames"), "on"),
		Set(P("listener", "MutualAuthentication", "IgnoreClientCertificateExpiry"), true),
	}
	assert.True(t, Match(before, after, patch))

	// Certificates drift must return false.
	afterCertDrift := cloneSnapshot(after)
	afterCertDrift["listener"].(map[string]any)["Certificates"] = []any{
		map[string]any{"CertificateArn": "arn:aws:acm:ap-southeast-2:123456789012:certificate/other"},
	}
	assert.False(t, Match(before, afterCertDrift, patch))

	// DefaultActions drift must return false.
	afterActionDrift := cloneSnapshot(after)
	afterActionDrift["listener"].(map[string]any)["DefaultActions"] = []any{
		map[string]any{"Type": "fixed-response"},
	}
	assert.False(t, Match(before, afterActionDrift, patch))
}

func TestMatch_IgnorePathAndNestedSetOverNilOrMissingParent(t *testing.T) {
	before := Snapshot{
		"asg": map[string]any{
			"WarmPoolConfiguration": nil,
			"Cooldown":              float64(360),
		},
	}
	after := Snapshot{
		"asg": map[string]any{
			"WarmPoolConfiguration": map[string]any{
				"MinSize":   float64(1),
				"PoolState": "Stopped",
			},
			"Cooldown": float64(120),
		},
	}
	patch := Patch{
		Set(P("asg", "WarmPoolConfiguration", "MinSize"), 1),
		Set(P("asg", "WarmPoolConfiguration", "PoolState"), "Stopped"),
	}

	assert.False(t, Match(before, after, patch))
	assert.True(t, Match(before, after, patch, IgnorePath(P("asg", "Cooldown"))))

	// Also verify missing parent in before (absent key) is pruned cleanly
	beforeMissing := Snapshot{"asg": map[string]any{"Cooldown": float64(360)}}
	assert.True(t, Match(beforeMissing, after, patch, IgnorePath(P("asg", "Cooldown"))))
}

func TestCaptureEBSnapshotTree_StripsVolatileFields(t *testing.T) {
	ctx := context.Background()
	mockEB := new(mocks.MockEBClient)
	now := time.Now().UTC()

	mockEB.On("DescribeEnvironments", ctx, mock.AnythingOfType("*elasticbeanstalk.DescribeEnvironmentsInput"), mock.Anything).
		Return(&elasticbeanstalk.DescribeEnvironmentsOutput{
			Environments: []ebtypes.EnvironmentDescription{{
				EnvironmentId:   aws.String("e-123"),
				EnvironmentName: aws.String("test-env"),
				DateUpdated:     &now,
				Health:          ebtypes.EnvironmentHealthGreen,
				HealthStatus:    ebtypes.EnvironmentHealthStatusOk,
			}},
		}, nil)
	mockEB.On("DescribeEnvironmentResources", ctx, mock.AnythingOfType("*elasticbeanstalk.DescribeEnvironmentResourcesInput"), mock.Anything).
		Return(&elasticbeanstalk.DescribeEnvironmentResourcesOutput{
			EnvironmentResources: &ebtypes.EnvironmentResourceDescription{},
		}, nil)

	tree, err := CaptureEBSnapshotTree(ctx, &awsclient.Clients{ElasticBeanstalk: mockEB}, "test-app", "test-env")
	require.NoError(t, err)
	envMap := tree["Environment"].(map[string]any)
	assert.NotContains(t, envMap, "DateUpdated")
	assert.NotContains(t, envMap, "Health")
	assert.NotContains(t, envMap, "HealthStatus")
	assert.Equal(t, "e-123", envMap["EnvironmentId"])
}
