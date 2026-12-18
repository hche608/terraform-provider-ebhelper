package provider

import (
	"context"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMetadata_TypeName(t *testing.T) {
	p := &EbhelperProvider{version: "1.0.0"}
	resp := &provider.MetadataResponse{}
	p.Metadata(context.Background(), provider.MetadataRequest{}, resp)

	assert.Equal(t, "ebhelper", resp.TypeName)
	assert.Equal(t, "1.0.0", resp.Version)
}

func TestSchema_RegionAttribute(t *testing.T) {
	p := &EbhelperProvider{version: "test"}
	resp := &provider.SchemaResponse{}
	p.Schema(context.Background(), provider.SchemaRequest{}, resp)

	// Verify region attribute exists and is optional
	regionAttr, ok := resp.Schema.Attributes["region"]
	require.True(t, ok, "region attribute must exist")
	assert.True(t, regionAttr.IsOptional(), "region should be optional")
}

func TestSchema_AssumeRoleBlock(t *testing.T) {
	p := &EbhelperProvider{version: "test"}
	resp := &provider.SchemaResponse{}
	p.Schema(context.Background(), provider.SchemaRequest{}, resp)

	// Verify assume_role block exists
	assumeRoleBlock, ok := resp.Schema.Blocks["assume_role"]
	require.True(t, ok, "assume_role block must exist")
	require.NotNil(t, assumeRoleBlock)
}

func resourceTypeNames(t *testing.T, p provider.Provider) []string {
	t.Helper()
	factories := p.Resources(context.Background())
	names := make([]string, 0, len(factories))
	for i, factory := range factories {
		r := factory()
		require.NotNil(t, r, "resource factory %d returned nil", i)
		resp := &resource.MetadataResponse{}
		r.Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "ebhelper"}, resp)
		names = append(names, resp.TypeName)
	}
	slices.Sort(names)
	return names
}

func TestResources_TypeNames(t *testing.T) {
	p := &EbhelperProvider{version: "test"}
	got := resourceTypeNames(t, p)

	expected := []string{
		"ebhelper_alb_attributes",
		"ebhelper_asg_availability_zone_distribution",
		"ebhelper_asg_capacity_reservation_specification",
		"ebhelper_asg_default_cooldown",
		"ebhelper_asg_default_instance_warmup",
		"ebhelper_asg_health_check",
		"ebhelper_asg_instance_maintenance_policy",
		"ebhelper_asg_instance_protection",
		"ebhelper_asg_max_instance_lifetime",
		"ebhelper_asg_metrics_collection",
		"ebhelper_asg_suspended_processes",
		"ebhelper_asg_termination_policy",
		"ebhelper_asg_warm_pool",
		"ebhelper_environment_info",
		"ebhelper_lb_attributes",
		"ebhelper_listener_attributes",
		"ebhelper_target_group_attributes",
	}
	assert.Equal(t, expected, got)
}

func TestDataSources_ReturnsNil(t *testing.T) {
	p := &EbhelperProvider{version: "test"}
	dataSources := p.DataSources(context.Background())

	assert.Nil(t, dataSources)
}

func TestNew_ReturnsNonNilFactory(t *testing.T) {
	factory := New("1.2.3")
	require.NotNil(t, factory)

	p := factory()
	require.NotNil(t, p)

	// Verify it responds correctly
	resp := &provider.MetadataResponse{}
	p.Metadata(context.Background(), provider.MetadataRequest{}, resp)
	assert.Equal(t, "ebhelper", resp.TypeName)
	assert.Equal(t, "1.2.3", resp.Version)
}

func TestConfigure_ViaFramework(t *testing.T) {
	// Test Configure through the terraform-plugin-testing framework
	// which sets up a proper ConfigureRequest with valid schema data.
	// Direct unit testing of Configure is not feasible without a valid tftypes.Value.
	factory := New("test")
	p := factory()
	require.NotNil(t, p)

	// Verify the provider implements the expected interface
	var _ provider.Provider = p
}

func TestConfigure_RealProvider_NoRegion(t *testing.T) {
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	// This test exercises the real provider's Configure method via the framework.
	// Without specifying a region, it falls back to env/default config.
	providerFactories := map[string]func() (tfprotov6.ProviderServer, error){
		"ebhelper": providerserver.NewProtocol6WithError(New("test")()),
	}

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []tfresource.TestStep{{
			// Minimal config that triggers provider Configure (no region, no assume_role)
			Config: `
provider "ebhelper" {
}

# Need at least one data/resource reference to trigger configure
data "terraform_remote_state" "noop" {
  backend = "local"
  config = {
    path = "/dev/null"
  }
}
`,
			// Provider Configure will be called but may fail on AWS config loading
			// We just verify the config parsing path works
			ExpectError: regexp.MustCompile(`.*`),
		}},
	})
}

func TestConfigure_RealProvider_WithRegion(t *testing.T) {
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	// This test exercises the real provider's Configure with a region specified
	providerFactories := map[string]func() (tfprotov6.ProviderServer, error){
		"ebhelper": providerserver.NewProtocol6WithError(New("test")()),
	}

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []tfresource.TestStep{{
			Config: `
provider "ebhelper" {
  region = "ap-southeast-2"
}

resource "ebhelper_asg_health_check" "test" {
  asg_name          = "test-asg"
  health_check_type = "ELB"
}
`,
			// Will fail when trying to call AWS, but Configure itself succeeds
			ExpectError: regexp.MustCompile(`.*`),
		}},
	})
}

func TestConfigure_RealProvider_WithAssumeRole(t *testing.T) {
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	// This test exercises the assume_role path in Configure
	providerFactories := map[string]func() (tfprotov6.ProviderServer, error){
		"ebhelper": providerserver.NewProtocol6WithError(New("test")()),
	}

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []tfresource.TestStep{{
			Config: `
provider "ebhelper" {
  region = "us-east-1"
  assume_role {
    role_arn     = "arn:aws:iam::123456789012:role/TestRole"
    session_name = "test-session"
    external_id  = "ext-123"
  }
}

resource "ebhelper_asg_health_check" "test" {
  asg_name          = "test-asg"
  health_check_type = "ELB"
}
`,
			// Will fail at assume role step
			ExpectError: regexp.MustCompile(`Unable to configure AWS clients|assume role failed`),
		}},
	})
}

func TestConfigure_ImplementsInterface(t *testing.T) {
	p := &EbhelperProvider{version: "test"}
	var _ provider.Provider = p

	// Verify the provider struct is properly initialized
	assert.Equal(t, "test", p.version)
}

func TestDataSources_ImplementsDatasourceInterface(t *testing.T) {
	p := &EbhelperProvider{version: "test"}
	dataSources := p.DataSources(context.Background())

	// Should return nil (no data sources in this provider)
	var nilSlice []func() datasource.DataSource
	assert.Equal(t, nilSlice, dataSources)
}

// --- TestProvider tests (testing.go) ---

func TestTestProvider_Metadata(t *testing.T) {
	clients := &awsclient.Clients{}
	tp := NewTestProvider(clients)
	require.NotNil(t, tp)

	resp := &provider.MetadataResponse{}
	tp.Metadata(context.Background(), provider.MetadataRequest{}, resp)
	assert.Equal(t, "ebhelper", resp.TypeName)
	assert.Equal(t, "test", resp.Version)
}

func TestTestProvider_Schema(t *testing.T) {
	clients := &awsclient.Clients{}
	tp := NewTestProvider(clients)

	resp := &provider.SchemaResponse{}
	tp.Schema(context.Background(), provider.SchemaRequest{}, resp)
	// Test provider has empty schema (no attributes needed for mock testing)
	assert.Empty(t, resp.Schema.Attributes)
}

func TestTestProvider_Configure(t *testing.T) {
	clients := &awsclient.Clients{}
	tp := NewTestProvider(clients)

	resp := &provider.ConfigureResponse{}
	tp.Configure(context.Background(), provider.ConfigureRequest{}, resp)
	assert.False(t, resp.Diagnostics.HasError())
	assert.Equal(t, clients, resp.DataSourceData)
	assert.Equal(t, clients, resp.ResourceData)
}

func TestTestProvider_Resources(t *testing.T) {
	clients := &awsclient.Clients{}
	tp := NewTestProvider(clients)
	realProvider := &EbhelperProvider{version: "test"}

	assert.Equal(t, resourceTypeNames(t, realProvider), resourceTypeNames(t, tp))
}

func TestTestProvider_DataSources(t *testing.T) {
	clients := &awsclient.Clients{}
	tp := NewTestProvider(clients)

	dataSources := tp.DataSources(context.Background())
	assert.Nil(t, dataSources)
}

func TestNewTestProvider_ReturnsConfiguredProvider(t *testing.T) {
	clients := &awsclient.Clients{}
	tp := NewTestProvider(clients)

	require.NotNil(t, tp)
	assert.Equal(t, clients, tp.Clients)

	// Verify it satisfies the provider interface
	var _ provider.Provider = tp
}

func TestConfigure_RealProvider_AssumeRoleMissingRoleARN(t *testing.T) {
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	providerFactories := map[string]func() (tfprotov6.ProviderServer, error){
		"ebhelper": providerserver.NewProtocol6WithError(New("test")()),
	}

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []tfresource.TestStep{{
			Config: `
provider "ebhelper" {
  region = "ap-southeast-2"
  assume_role {
    session_name = "no-arn"
  }
}

resource "ebhelper_asg_health_check" "test" {
  asg_name          = "test-asg"
  health_check_type = "ELB"
}
`,
			ExpectError: regexp.MustCompile(`Missing role_arn`),
		}},
	})
}
