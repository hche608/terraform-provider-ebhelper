package acctest

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/google/go-cmp/cmp"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
)

// Snapshot is a normalized JSON-equivalent nested tree of AWS resource properties.
type Snapshot map[string]any

// Path addresses a nested key inside a Snapshot without delimiter collisions
// (safe for dotted AWS keys such as "idle_timeout.timeout_seconds").
type Path []string

// P constructs a Path from key segments.
func P(segments ...string) Path {
	return Path(segments)
}

func (p Path) String() string {
	return strings.Join(p, " -> ")
}

// PatchEntry declares a single expected change at Path.
type PatchEntry struct {
	Path    Path
	Deleted bool
	Value   any
}

// Patch is the set of expected changes between before and after Snapshots.
// A nil or empty Patch asserts that before and after are completely identical.
type Patch []PatchEntry

// Set declares that Path in the after Snapshot must equal val.
func Set(path Path, val any) PatchEntry {
	return PatchEntry{Path: path, Value: val}
}

// Deleted declares that Path in the after Snapshot must be absent or nil.
func Deleted(path Path) PatchEntry {
	return PatchEntry{Path: path, Deleted: true}
}

type matchConfig struct {
	ignorePaths []Path
}

// MatchOption configures optional behavior for Match and ExplainDiff.
type MatchOption func(*matchConfig)

// IgnorePath masks an additional path from equality comparison in Match.
func IgnorePath(path Path) MatchOption {
	return func(c *matchConfig) {
		c.ignorePaths = append(c.ignorePaths, path)
	}
}

// ToNormalizedTree converts any Go value (including AWS SDK structs) into a
// normalized JSON-equivalent Snapshot via encoding/json round-trip.
func ToNormalizedTree(v any) (Snapshot, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal snapshot: %w", err)
	}
	var out Snapshot
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("unmarshal snapshot: %w", err)
	}
	return out, nil
}

func normalizeJSONValue(v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Match returns true iff:
//  1. Every entry in patch matches after at its exact nested Path.
//  2. Removing all paths in patch (plus any IgnorePath options) leaves before
//     and after 100% equal across the entire remaining nested tree.
func Match(before, after Snapshot, patch Patch, opts ...MatchOption) bool {
	return ExplainDiff(before, after, patch, opts...) == ""
}

// ExplainDiff returns "" when Match(before, after, patch, opts...) is true,
// or a human-readable description of every patch mismatch and unexpected tree diff.
func ExplainDiff(before, after Snapshot, patch Patch, opts ...MatchOption) string {
	var cfg matchConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	var problems []string

	for _, entry := range patch {
		actual, found := getAtPath(after, entry.Path)
		if entry.Deleted {
			if found && actual != nil {
				problems = append(problems, fmt.Sprintf("path %s: expected deleted/nil, got %#v", entry.Path, actual))
			}
			continue
		}
		if !found {
			problems = append(problems, fmt.Sprintf("path %s: expected %#v, but path was missing", entry.Path, entry.Value))
			continue
		}
		normExpected, err := normalizeJSONValue(entry.Value)
		if err != nil {
			problems = append(problems, fmt.Sprintf("path %s: failed to normalize expected value: %v", entry.Path, err))
			continue
		}
		if !cmp.Equal(normExpected, actual) {
			problems = append(problems, fmt.Sprintf("path %s mismatch (-want +got):\n%s", entry.Path, cmp.Diff(normExpected, actual)))
		}
	}

	clonedBefore := cloneSnapshot(before)
	clonedAfter := cloneSnapshot(after)
	for _, entry := range patch {
		deleteAtPath(clonedBefore, entry.Path)
		deleteAtPath(clonedAfter, entry.Path)
		prunePatchedEmptyAncestors(clonedBefore, clonedAfter, entry.Path)
	}
	for _, p := range cfg.ignorePaths {
		deleteAtPath(clonedBefore, p)
		deleteAtPath(clonedAfter, p)
		prunePatchedEmptyAncestors(clonedBefore, clonedAfter, p)
	}

	if diff := cmp.Diff(clonedBefore, clonedAfter); diff != "" {
		problems = append(problems, fmt.Sprintf("unexpected diff outside declared patch (-before +after):\n%s", diff))
	}

	return strings.Join(problems, "\n")
}

// AssertMatch fails t with ExplainDiff if Match(before, after, patch, opts...) is false.
func AssertMatch(t *testing.T, before, after Snapshot, patch Patch, opts ...MatchOption) {
	t.Helper()
	if !Match(before, after, patch, opts...) {
		t.Errorf("snapshot match failed:\n%s", ExplainDiff(before, after, patch, opts...))
	}
}

func getAtPath(tree Snapshot, path Path) (any, bool) {
	var cur any = map[string]any(tree)
	for _, seg := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		val, exists := m[seg]
		if !exists {
			return nil, false
		}
		cur = val
	}
	return cur, true
}

func deleteAtPath(tree Snapshot, path Path) {
	if len(path) == 0 || tree == nil {
		return
	}
	var cur any = map[string]any(tree)
	for i := 0; i < len(path)-1; i++ {
		m, ok := cur.(map[string]any)
		if !ok {
			return
		}
		cur = m[path[i]]
	}
	if m, ok := cur.(map[string]any); ok {
		delete(m, path[len(path)-1])
	}
}

func setAtPath(tree Snapshot, path Path, val any) {
	if len(path) == 0 || tree == nil {
		return
	}
	var cur any = map[string]any(tree)
	for i := 0; i < len(path)-1; i++ {
		m, ok := cur.(map[string]any)
		if !ok {
			return
		}
		cur = m[path[i]]
	}
	if m, ok := cur.(map[string]any); ok {
		m[path[len(path)-1]] = val
	}
}

// prunePatchedEmptyAncestors reconciles empty map containers left in clonedAfter
// when deleting a patched nested path whose parent was nil or absent in clonedBefore.
func prunePatchedEmptyAncestors(before, after Snapshot, path Path) {
	for depth := len(path) - 1; depth >= 1; depth-- {
		prefix := path[:depth]
		afterVal, afterFound := getAtPath(after, prefix)
		if !afterFound {
			continue
		}
		afterMap, ok := afterVal.(map[string]any)
		if !ok || len(afterMap) > 0 {
			break
		}
		beforeVal, beforeFound := getAtPath(before, prefix)
		if !beforeFound {
			deleteAtPath(after, prefix)
		} else if beforeVal == nil {
			setAtPath(after, prefix, nil)
		} else {
			break
		}
	}
}

func cloneSnapshot(s Snapshot) Snapshot {
	if s == nil {
		return nil
	}
	return cloneAny(map[string]any(s)).(map[string]any)
}

func cloneAny(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(tv))
		for k, val := range tv {
			out[k] = cloneAny(val)
		}
		return out
	case []any:
		out := make([]any, len(tv))
		for i, val := range tv {
			out[i] = cloneAny(val)
		}
		return out
	default:
		return v
	}
}

func sortSliceField(tree Snapshot, key string, keyFn func(any) string) {
	if tree == nil {
		return
	}
	raw, ok := tree[key].([]any)
	if !ok || len(raw) <= 1 {
		return
	}
	sort.Slice(raw, func(i, j int) bool {
		return keyFn(raw[i]) < keyFn(raw[j])
	})
	tree[key] = raw
}

func stringKey(v any) string {
	s, _ := v.(string)
	return s
}

func mapFieldsKey(fields ...string) func(any) string {
	return func(v any) string {
		m, ok := v.(map[string]any)
		if !ok {
			return ""
		}
		parts := make([]string, len(fields))
		for i, f := range fields {
			parts[i] = fmt.Sprint(m[f])
		}
		return strings.Join(parts, "|")
	}
}

// CaptureASGSnapshotTree captures a full normalized Snapshot of an Auto Scaling Group.
// Unordered slices are sorted deterministically; TerminationPolicies preserves order.
func CaptureASGSnapshotTree(ctx context.Context, clients *awsclient.Clients, asgName string) (Snapshot, error) {
	out, err := clients.AutoScaling.DescribeAutoScalingGroups(ctx, &autoscaling.DescribeAutoScalingGroupsInput{
		AutoScalingGroupNames: []string{asgName},
	})
	if err != nil {
		return nil, err
	}
	if len(out.AutoScalingGroups) == 0 {
		return nil, nil
	}
	tree, err := ToNormalizedTree(out.AutoScalingGroups[0])
	if err != nil {
		return nil, err
	}

	sortSliceField(tree, "AvailabilityZones", stringKey)
	sortSliceField(tree, "LoadBalancerNames", stringKey)
	sortSliceField(tree, "TargetGroupARNs", stringKey)
	sortSliceField(tree, "TrafficSources", mapFieldsKey("Type", "Identifier"))
	sortSliceField(tree, "EnabledMetrics", mapFieldsKey("Metric"))
	sortSliceField(tree, "SuspendedProcesses", mapFieldsKey("ProcessName"))
	// Strip SuspensionReason timestamp so drift/re-suspend tests compare deterministically.
	if sp, ok := tree["SuspendedProcesses"].([]any); ok {
		for _, item := range sp {
			if m, ok := item.(map[string]any); ok {
				delete(m, "SuspensionReason")
			}
		}
	}
	sortSliceField(tree, "Tags", mapFieldsKey("Key", "ResourceId", "Value"))
	sortSliceField(tree, "Instances", mapFieldsKey("InstanceId"))
	// TerminationPolicies is intentionally NOT sorted: order is semantically significant.

	wpOut, err := clients.AutoScaling.DescribeWarmPool(ctx, &autoscaling.DescribeWarmPoolInput{
		AutoScalingGroupName: aws.String(asgName),
	})
	if err != nil {
		return nil, err
	}
	if wpOut.WarmPoolConfiguration != nil {
		wpTree, err := ToNormalizedTree(wpOut.WarmPoolConfiguration)
		if err != nil {
			return nil, err
		}
		tree["WarmPoolConfiguration"] = map[string]any(wpTree)
	} else {
		tree["WarmPoolConfiguration"] = nil
	}

	return tree, nil
}

// CaptureLBSnapshotTree captures a full normalized Snapshot of an ELBv2 Load Balancer (ALB, NLB, or GWLB)
// including its metadata and Attributes map.
func CaptureLBSnapshotTree(ctx context.Context, clients *awsclient.Clients, lbARN string) (Snapshot, error) {
	lbOut, err := clients.ELBv2.DescribeLoadBalancers(ctx, &elasticloadbalancingv2.DescribeLoadBalancersInput{
		LoadBalancerArns: []string{lbARN},
	})
	if err != nil {
		return nil, err
	}
	if len(lbOut.LoadBalancers) == 0 {
		return nil, nil
	}
	tree, err := ToNormalizedTree(lbOut.LoadBalancers[0])
	if err != nil {
		return nil, err
	}

	sortSliceField(tree, "AvailabilityZones", mapFieldsKey("ZoneName", "SubnetId"))
	sortSliceField(tree, "SecurityGroups", stringKey)

	attrOut, err := clients.ELBv2.DescribeLoadBalancerAttributes(ctx, &elasticloadbalancingv2.DescribeLoadBalancerAttributesInput{
		LoadBalancerArn: aws.String(lbARN),
	})
	if err != nil {
		return nil, err
	}
	attrs := make(map[string]any, len(attrOut.Attributes))
	for _, a := range attrOut.Attributes {
		attrs[aws.ToString(a.Key)] = aws.ToString(a.Value)
	}
	tree["Attributes"] = attrs

	return tree, nil
}

// CaptureALBSnapshotTree captures a full normalized Snapshot of an ALB (metadata + Attributes map).
func CaptureALBSnapshotTree(ctx context.Context, clients *awsclient.Clients, albARN string) (Snapshot, error) {
	return CaptureLBSnapshotTree(ctx, clients, albARN)
}

// CaptureTGSnapshotTree captures a full normalized Snapshot of a Target Group (metadata + Attributes map).
func CaptureTGSnapshotTree(ctx context.Context, clients *awsclient.Clients, tgARN string) (Snapshot, error) {
	tgOut, err := clients.ELBv2.DescribeTargetGroups(ctx, &elasticloadbalancingv2.DescribeTargetGroupsInput{
		TargetGroupArns: []string{tgARN},
	})
	if err != nil {
		return nil, err
	}
	if len(tgOut.TargetGroups) == 0 {
		return nil, nil
	}
	tree, err := ToNormalizedTree(tgOut.TargetGroups[0])
	if err != nil {
		return nil, err
	}

	sortSliceField(tree, "LoadBalancerArns", stringKey)

	attrOut, err := clients.ELBv2.DescribeTargetGroupAttributes(ctx, &elasticloadbalancingv2.DescribeTargetGroupAttributesInput{
		TargetGroupArn: aws.String(tgARN),
	})
	if err != nil {
		return nil, err
	}
	attrs := make(map[string]any, len(attrOut.Attributes))
	for _, a := range attrOut.Attributes {
		attrs[aws.ToString(a.Key)] = aws.ToString(a.Value)
	}
	tree["Attributes"] = attrs

	return tree, nil
}

// CaptureListenerSnapshotTree captures a full normalized Snapshot of an ELBv2 Listener.
// Unordered slices (Certificates, ClientCertificateIdentityFilters) are sorted
// deterministically; DefaultActions preserves order.
func CaptureListenerSnapshotTree(ctx context.Context, clients *awsclient.Clients, listenerARN string) (Snapshot, error) {
	out, err := clients.ELBv2.DescribeListeners(ctx, &elasticloadbalancingv2.DescribeListenersInput{
		ListenerArns: []string{listenerARN},
	})
	if err != nil {
		return nil, err
	}
	if len(out.Listeners) == 0 {
		return nil, nil
	}
	tree, err := ToNormalizedTree(out.Listeners[0])
	if err != nil {
		return nil, err
	}

	sortSliceField(tree, "Certificates", mapFieldsKey("CertificateArn"))
	if ma, ok := tree["MutualAuthentication"].(map[string]any); ok {
		sortSliceField(ma, "ClientCertificateIdentityFilters", func(v any) string {
			b, _ := json.Marshal(v)
			return string(b)
		})
	}
	// DefaultActions is intentionally NOT sorted: rule/action order is semantically significant.

	return tree, nil
}

type ebConfigDescriber interface {
	DescribeConfigurationSettings(ctx context.Context, params *elasticbeanstalk.DescribeConfigurationSettingsInput, optFns ...func(*elasticbeanstalk.Options)) (*elasticbeanstalk.DescribeConfigurationSettingsOutput, error)
}

// CaptureEBSnapshotTree captures a full normalized Snapshot of an Elastic Beanstalk
// environment (Environment description, Resources, and sorted OptionSettings).
func CaptureEBSnapshotTree(ctx context.Context, clients *awsclient.Clients, appName, envName string) (Snapshot, error) {
	if clients == nil || clients.ElasticBeanstalk == nil {
		return nil, fmt.Errorf("CaptureEBSnapshotTree: ElasticBeanstalk client is nil")
	}
	eb := clients.ElasticBeanstalk

	envOut, err := eb.DescribeEnvironments(ctx, &elasticbeanstalk.DescribeEnvironmentsInput{
		ApplicationName:  aws.String(appName),
		EnvironmentNames: []string{envName},
		IncludeDeleted:   aws.Bool(false),
	})
	if err != nil {
		return nil, err
	}
	if len(envOut.Environments) == 0 {
		return nil, nil
	}
	envTree, err := ToNormalizedTree(envOut.Environments[0])
	if err != nil {
		return nil, err
	}
	// Strip volatile EB runtime fields so background health ticks don't cause false AssertMatch diffs.
	delete(envTree, "DateUpdated")
	delete(envTree, "Health")
	delete(envTree, "HealthStatus")

	resOut, err := eb.DescribeEnvironmentResources(ctx, &elasticbeanstalk.DescribeEnvironmentResourcesInput{
		EnvironmentName: aws.String(envName),
	})
	if err != nil {
		return nil, err
	}
	var resTree Snapshot
	if resOut.EnvironmentResources != nil {
		resTree, err = ToNormalizedTree(resOut.EnvironmentResources)
		if err != nil {
			return nil, err
		}
		sortSliceField(resTree, "AutoScalingGroups", mapFieldsKey("Name"))
		sortSliceField(resTree, "Instances", mapFieldsKey("Id"))
		sortSliceField(resTree, "LaunchConfigurations", mapFieldsKey("Name"))
		sortSliceField(resTree, "LaunchTemplates", mapFieldsKey("Id"))
		sortSliceField(resTree, "LoadBalancers", mapFieldsKey("Name"))
		sortSliceField(resTree, "Queues", mapFieldsKey("URL"))
		sortSliceField(resTree, "Triggers", mapFieldsKey("Name"))
	}

	var optionSettings []any
	if cfgClient, ok := eb.(ebConfigDescriber); ok {
		cfgOut, err := cfgClient.DescribeConfigurationSettings(ctx, &elasticbeanstalk.DescribeConfigurationSettingsInput{
			ApplicationName: aws.String(appName),
			EnvironmentName: aws.String(envName),
		})
		if err != nil {
			return nil, err
		}
		for _, cs := range cfgOut.ConfigurationSettings {
			for _, os := range cs.OptionSettings {
				norm, err := ToNormalizedTree(os)
				if err != nil {
					return nil, err
				}
				optionSettings = append(optionSettings, map[string]any(norm))
			}
		}
		sort.Slice(optionSettings, func(i, j int) bool {
			return mapFieldsKey("Namespace", "OptionName", "ResourceName")(optionSettings[i]) <
				mapFieldsKey("Namespace", "OptionName", "ResourceName")(optionSettings[j])
		})
	}

	return Snapshot{
		"Environment":    map[string]any(envTree),
		"Resources":      map[string]any(resTree),
		"OptionSettings": optionSettings,
	}, nil
}

// CaptureASGWithEB captures a composite Snapshot {"asg": ..., "eb": ...} (omitting "eb" if appName is empty).
func CaptureASGWithEB(ctx context.Context, clients *awsclient.Clients, asgName, appName, envName string) (Snapshot, error) {
	asgTree, err := CaptureASGSnapshotTree(ctx, clients, asgName)
	if err != nil {
		return nil, err
	}
	out := Snapshot{"asg": map[string]any(asgTree)}
	if appName != "" && envName != "" {
		ebTree, err := CaptureEBSnapshotTree(ctx, clients, appName, envName)
		if err != nil {
			return nil, err
		}
		out["eb"] = map[string]any(ebTree)
	}
	return out, nil
}

// CaptureLBWithEB captures a composite Snapshot {"lb": ..., "eb": ...} (omitting "eb" if appName is empty).
func CaptureLBWithEB(ctx context.Context, clients *awsclient.Clients, lbARN, appName, envName string) (Snapshot, error) {
	lbTree, err := CaptureLBSnapshotTree(ctx, clients, lbARN)
	if err != nil {
		return nil, err
	}
	out := Snapshot{"lb": map[string]any(lbTree)}
	if appName != "" && envName != "" {
		ebTree, err := CaptureEBSnapshotTree(ctx, clients, appName, envName)
		if err != nil {
			return nil, err
		}
		out["eb"] = map[string]any(ebTree)
	}
	return out, nil
}

// CaptureALBWithEB captures a composite Snapshot {"alb": ..., "eb": ...} (omitting "eb" if appName is empty).
func CaptureALBWithEB(ctx context.Context, clients *awsclient.Clients, albARN, appName, envName string) (Snapshot, error) {
	albTree, err := CaptureALBSnapshotTree(ctx, clients, albARN)
	if err != nil {
		return nil, err
	}
	out := Snapshot{"alb": map[string]any(albTree)}
	if appName != "" && envName != "" {
		ebTree, err := CaptureEBSnapshotTree(ctx, clients, appName, envName)
		if err != nil {
			return nil, err
		}
		out["eb"] = map[string]any(ebTree)
	}
	return out, nil
}

// CaptureEB captures a composite Snapshot {"eb": ...}.
func CaptureEB(ctx context.Context, clients *awsclient.Clients, appName, envName string) (Snapshot, error) {
	ebTree, err := CaptureEBSnapshotTree(ctx, clients, appName, envName)
	if err != nil {
		return nil, err
	}
	return Snapshot{"eb": map[string]any(ebTree)}, nil
}

// CaptureTGWithEB captures a composite Snapshot {"tg": ..., "eb": ...} (omitting "eb" if appName is empty).
func CaptureTGWithEB(ctx context.Context, clients *awsclient.Clients, tgARN, appName, envName string) (Snapshot, error) {
	tgTree, err := CaptureTGSnapshotTree(ctx, clients, tgARN)
	if err != nil {
		return nil, err
	}
	out := Snapshot{"tg": map[string]any(tgTree)}
	if appName != "" && envName != "" {
		ebTree, err := CaptureEBSnapshotTree(ctx, clients, appName, envName)
		if err != nil {
			return nil, err
		}
		out["eb"] = map[string]any(ebTree)
	}
	return out, nil
}

// CaptureListenerWithEB captures a composite Snapshot {"listener": ..., "eb": ...} (omitting "eb" if appName is empty).
func CaptureListenerWithEB(ctx context.Context, clients *awsclient.Clients, listenerARN, appName, envName string) (Snapshot, error) {
	listenerTree, err := CaptureListenerSnapshotTree(ctx, clients, listenerARN)
	if err != nil {
		return nil, err
	}
	out := Snapshot{"listener": map[string]any(listenerTree)}
	if appName != "" && envName != "" {
		ebTree, err := CaptureEBSnapshotTree(ctx, clients, appName, envName)
		if err != nil {
			return nil, err
		}
		out["eb"] = map[string]any(ebTree)
	}
	return out, nil
}

// StateCheckMatch returns a statecheck.StateCheck that captures an after Snapshot
// via captureFn and calls AssertMatch(t, before, after, patch, opts...). No-op if before is nil.
func StateCheckMatch(t *testing.T, before Snapshot, captureFn func(context.Context) (Snapshot, error), patch Patch, opts ...MatchOption) statecheck.StateCheck {
	return snapshotMatchCheck{
		t:         t,
		before:    before,
		captureFn: captureFn,
		patch:     patch,
		opts:      opts,
	}
}

type snapshotMatchCheck struct {
	t         *testing.T
	before    Snapshot
	captureFn func(context.Context) (Snapshot, error)
	patch     Patch
	opts      []MatchOption
}

func (c snapshotMatchCheck) CheckState(ctx context.Context, _ statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	if c.before == nil {
		return
	}
	after, err := c.captureFn(ctx)
	if err != nil {
		resp.Error = err
		return
	}
	AssertMatch(c.t, c.before, after, c.patch, c.opts...)
}
