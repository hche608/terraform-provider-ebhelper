package listener_attributes_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/aws/smithy-go"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hche608/terraform-provider-ebhelper/internal/awsclient"
	"github.com/hche608/terraform-provider-ebhelper/internal/mocks"
	tfprovider "github.com/hche608/terraform-provider-ebhelper/internal/provider"
	"github.com/hche608/terraform-provider-ebhelper/internal/resources/listener_attributes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

const testListenerARN = "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:listener/app/my-alb/1234567890abcdef/fedcba0987654321"
const testTrustStoreARN = "arn:aws:elasticloadbalancing:ap-southeast-2:123456789012:truststore/my-ts/1234567890abcdef"

func providerFactories(mockELB *mocks.MockELBClient) map[string]func() (tfprotov6.ProviderServer, error) {
	clients := &awsclient.Clients{ELBv2: mockELB}
	return map[string]func() (tfprotov6.ProviderServer, error){
		"ebhelper": providerserver.NewProtocol6WithError(tfprovider.NewTestProvider(clients)),
	}
}

func assertNonClobbering(t *testing.T, input *elasticloadbalancingv2.ModifyListenerInput) {
	t.Helper()
	assert.Nil(t, input.Certificates, "Certificates must never be set")
	assert.Nil(t, input.SslPolicy, "SslPolicy must never be set")
	assert.Nil(t, input.DefaultActions, "DefaultActions must never be set")
	assert.Nil(t, input.Port, "Port must never be set")
	assert.Empty(t, input.Protocol, "Protocol must never be set")
}

func TestMetadataAndConfigure(t *testing.T) {
	r := listener_attributes.NewResource()
	metaResp := &resource.MetadataResponse{}
	r.(resource.Resource).Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "ebhelper"}, metaResp)
	assert.Equal(t, "ebhelper_listener_attributes", metaResp.TypeName)

	cfgResp := &resource.ConfigureResponse{}
	r.(resource.ResourceWithConfigure).Configure(context.Background(), resource.ConfigureRequest{ProviderData: "wrong"}, cfgResp)
	assert.True(t, cfgResp.Diagnostics.HasError())
}

func TestListenerAttributes_ValidationErrors(t *testing.T) {
	cases := []struct {
		name   string
		config string
		errRe  string
	}{
		{
			name: "missing both alpn_policy and mutual_authentication",
			config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
}`, testListenerARN),
			errRe: `Missing listener attribute`,
		},
		{
			name: "invalid alpn_policy",
			config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  alpn_policy  = "HTTP3Only"
}`, testListenerARN),
			errRe: `Invalid Attribute Value Match`,
		},
		{
			name: "verify without trust_store_arn",
			config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  mutual_authentication = {
    mode = "verify"
  }
}`, testListenerARN),
			errRe: `trust_store_arn must be non-empty`,
		},
		{
			name: "verify with empty trust_store_arn",
			config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  mutual_authentication = {
    mode            = "verify"
    trust_store_arn = ""
  }
}`, testListenerARN),
			errRe: `trust_store_arn must be non-empty`,
		},
		{
			name: "passthrough with trust_store_arn",
			config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  mutual_authentication = {
    mode            = "passthrough"
    trust_store_arn = %q
  }
}`, testListenerARN, testTrustStoreARN),
			errRe: `trust_store_arn cannot be set`,
		},
		{
			name: "off with advertise_trust_store_ca_names",
			config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  mutual_authentication = {
    mode                           = "off"
    advertise_trust_store_ca_names = "on"
  }
}`, testListenerARN),
			errRe: `advertise_trust_store_ca_names cannot be set`,
		},
		{
			name: "passthrough with ignore_client_certificate_expiry",
			config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  mutual_authentication = {
    mode                             = "passthrough"
    ignore_client_certificate_expiry = true
  }
}`, testListenerARN),
			errRe: `ignore_client_certificate_expiry cannot be set`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mockELB := new(mocks.MockELBClient)
			tfresource.UnitTest(t, tfresource.TestCase{
				ProtoV6ProviderFactories: providerFactories(mockELB),
				Steps: []tfresource.TestStep{{
					Config:      tc.config,
					ExpectError: regexp.MustCompile(tc.errRe),
				}},
			})
		})
	}
}

func TestListenerAttributes_ALPN_CRUDAndImport(t *testing.T) {
	mockELB := new(mocks.MockELBClient)
	var recordedInputs []*elasticloadbalancingv2.ModifyListenerInput

	mockELB.On("ModifyListener", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*elasticloadbalancingv2.ModifyListenerInput)
			assertNonClobbering(t, in)
			recordedInputs = append(recordedInputs, in)
		}).
		Return(&elasticloadbalancingv2.ModifyListenerOutput{}, nil)

	// Step 1: post-create refresh + pre-update refresh
	mockELB.On("DescribeListeners", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeListenersOutput{
			Listeners: []elbv2types.Listener{{
				ListenerArn: aws.String(testListenerARN),
				AlpnPolicy:  []string{"HTTP2Preferred"},
			}},
		}, nil).Times(2)

	// Step 2: post-update refresh + Step 3 import read (AWS returns default Mode="off" on TLS listeners)
	mockELB.On("DescribeListeners", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeListenersOutput{
			Listeners: []elbv2types.Listener{{
				ListenerArn:          aws.String(testListenerARN),
				AlpnPolicy:           []string{"HTTP2Optional"},
				MutualAuthentication: &elbv2types.MutualAuthenticationAttributes{Mode: aws.String("off")},
			}},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockELB),
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  alpn_policy  = "HTTP2Preferred"
}`, testListenerARN),
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_listener_attributes.test", "id", testListenerARN),
					tfresource.TestCheckResourceAttr("ebhelper_listener_attributes.test", "listener_arn", testListenerARN),
					tfresource.TestCheckResourceAttr("ebhelper_listener_attributes.test", "alpn_policy", "HTTP2Preferred"),
				),
			},
			{
				Config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  alpn_policy  = "HTTP2Optional"
}`, testListenerARN),
				Check: tfresource.TestCheckResourceAttr("ebhelper_listener_attributes.test", "alpn_policy", "HTTP2Optional"),
			},
			{
				ResourceName:      "ebhelper_listener_attributes.test",
				ImportState:       true,
				ImportStateId:     testListenerARN,
				ImportStateVerify: true,
			},
		},
	})

	// Create, Update, Delete
	if assert.Len(t, recordedInputs, 3) {
		assert.Equal(t, []string{"HTTP2Preferred"}, recordedInputs[0].AlpnPolicy)
		assert.Nil(t, recordedInputs[0].MutualAuthentication)
		assert.Equal(t, []string{"HTTP2Optional"}, recordedInputs[1].AlpnPolicy)
		assert.Nil(t, recordedInputs[1].MutualAuthentication)
		assert.Equal(t, []string{"None"}, recordedInputs[2].AlpnPolicy)
		assert.Nil(t, recordedInputs[2].MutualAuthentication)
	}
}

func TestListenerAttributes_MutualAuth_CRUDAndImport(t *testing.T) {
	mockELB := new(mocks.MockELBClient)
	var recordedInputs []*elasticloadbalancingv2.ModifyListenerInput

	mockELB.On("ModifyListener", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*elasticloadbalancingv2.ModifyListenerInput)
			assertNonClobbering(t, in)
			recordedInputs = append(recordedInputs, in)
		}).
		Return(&elasticloadbalancingv2.ModifyListenerOutput{}, nil)

	// Step 1: post-create refresh + pre-update refresh
	mockELB.On("DescribeListeners", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeListenersOutput{
			Listeners: []elbv2types.Listener{{
				ListenerArn: aws.String(testListenerARN),
				MutualAuthentication: &elbv2types.MutualAuthenticationAttributes{
					Mode:                          aws.String("verify"),
					TrustStoreArn:                 aws.String(testTrustStoreARN),
					AdvertiseTrustStoreCaNames:    elbv2types.AdvertiseTrustStoreCaNamesEnumOn,
					IgnoreClientCertificateExpiry: aws.Bool(true),
				},
			}},
		}, nil).Times(2)

	// Step 2: post-update refresh + Step 3 import read (AWS returns default AlpnPolicy=["None"])
	mockELB.On("DescribeListeners", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeListenersOutput{
			Listeners: []elbv2types.Listener{{
				ListenerArn: aws.String(testListenerARN),
				AlpnPolicy:  []string{"None"},
				MutualAuthentication: &elbv2types.MutualAuthenticationAttributes{
					Mode: aws.String("passthrough"),
				},
			}},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockELB),
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  mutual_authentication = {
    mode                             = "verify"
    trust_store_arn                  = %q
    advertise_trust_store_ca_names   = "on"
    ignore_client_certificate_expiry = true
  }
}`, testListenerARN, testTrustStoreARN),
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_listener_attributes.test", "mutual_authentication.mode", "verify"),
					tfresource.TestCheckResourceAttr("ebhelper_listener_attributes.test", "mutual_authentication.trust_store_arn", testTrustStoreARN),
					tfresource.TestCheckResourceAttr("ebhelper_listener_attributes.test", "mutual_authentication.advertise_trust_store_ca_names", "on"),
					tfresource.TestCheckResourceAttr("ebhelper_listener_attributes.test", "mutual_authentication.ignore_client_certificate_expiry", "true"),
				),
			},
			{
				Config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  mutual_authentication = {
    mode = "passthrough"
  }
}`, testListenerARN),
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("ebhelper_listener_attributes.test", "mutual_authentication.mode", "passthrough"),
					tfresource.TestCheckNoResourceAttr("ebhelper_listener_attributes.test", "mutual_authentication.trust_store_arn"),
				),
			},
			{
				ResourceName:      "ebhelper_listener_attributes.test",
				ImportState:       true,
				ImportStateId:     testListenerARN,
				ImportStateVerify: true,
			},
		},
	})

	// Create, Update, Delete
	if assert.Len(t, recordedInputs, 3) {
		assert.Nil(t, recordedInputs[0].AlpnPolicy)
		assert.Equal(t, "verify", aws.ToString(recordedInputs[0].MutualAuthentication.Mode))
		assert.Equal(t, testTrustStoreARN, aws.ToString(recordedInputs[0].MutualAuthentication.TrustStoreArn))
		assert.Equal(t, "passthrough", aws.ToString(recordedInputs[1].MutualAuthentication.Mode))
		assert.Nil(t, recordedInputs[1].MutualAuthentication.TrustStoreArn)
		assert.Equal(t, "off", aws.ToString(recordedInputs[2].MutualAuthentication.Mode))
		assert.Nil(t, recordedInputs[2].AlpnPolicy)
	}
}

func TestListenerAttributes_MutualAuth_OmittedOptionalFieldsNoDiff(t *testing.T) {
	mockELB := new(mocks.MockELBClient)
	mockELB.On("ModifyListener", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.ModifyListenerOutput{}, nil)
	mockELB.On("DescribeListeners", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeListenersOutput{
			Listeners: []elbv2types.Listener{{
				ListenerArn: aws.String(testListenerARN),
				MutualAuthentication: &elbv2types.MutualAuthenticationAttributes{
					Mode:                          aws.String("verify"),
					TrustStoreArn:                 aws.String(testTrustStoreARN),
					AdvertiseTrustStoreCaNames:    elbv2types.AdvertiseTrustStoreCaNamesEnumOff,
					IgnoreClientCertificateExpiry: aws.Bool(false),
				},
			}},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockELB),
		Steps: []tfresource.TestStep{{
			Config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  mutual_authentication = {
    mode            = "verify"
    trust_store_arn = %q
  }
}`, testListenerARN, testTrustStoreARN),
			Check: tfresource.ComposeTestCheckFunc(
				tfresource.TestCheckResourceAttr("ebhelper_listener_attributes.test", "mutual_authentication.mode", "verify"),
				tfresource.TestCheckResourceAttr("ebhelper_listener_attributes.test", "mutual_authentication.trust_store_arn", testTrustStoreARN),
				tfresource.TestCheckNoResourceAttr("ebhelper_listener_attributes.test", "mutual_authentication.advertise_trust_store_ca_names"),
				tfresource.TestCheckNoResourceAttr("ebhelper_listener_attributes.test", "mutual_authentication.ignore_client_certificate_expiry"),
			),
		}},
	})
}

func TestListenerAttributes_ReadNotFoundRemovesState(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{
			name: "typed ListenerNotFoundException",
			err:  &elbv2types.ListenerNotFoundException{Message: aws.String("not found")},
		},
		{
			name: "smithy ListenerNotFound",
			err:  &smithy.GenericAPIError{Code: "ListenerNotFound", Message: "not found"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mockELB := new(mocks.MockELBClient)
			mockELB.On("ModifyListener", mock.Anything, mock.Anything, mock.Anything).
				Return(&elasticloadbalancingv2.ModifyListenerOutput{}, nil)
			mockELB.On("DescribeListeners", mock.Anything, mock.Anything, mock.Anything).
				Return(nil, tc.err)

			tfresource.UnitTest(t, tfresource.TestCase{
				ProtoV6ProviderFactories: providerFactories(mockELB),
				Steps: []tfresource.TestStep{{
					Config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  alpn_policy  = "HTTP2Preferred"
}`, testListenerARN),
					ExpectNonEmptyPlan: true,
				}},
			})
		})
	}
}

func TestListenerAttributes_CreateError(t *testing.T) {
	mockELB := new(mocks.MockELBClient)
	mockELB.On("ModifyListener", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, fmt.Errorf("InvalidConfigurationRequest"))

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockELB),
		Steps: []tfresource.TestStep{{
			Config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  alpn_policy  = "HTTP2Preferred"
}`, testListenerARN),
			ExpectError: regexp.MustCompile(`Failed to modify Listener`),
		}},
	})
}

func TestListenerAttributes_ReadAPIErrorFailsAndPreservesState(t *testing.T) {
	mockELB := new(mocks.MockELBClient)
	mockELB.On("ModifyListener", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.ModifyListenerOutput{}, nil)
	mockELB.On("DescribeListeners", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeListenersOutput{
			Listeners: []elbv2types.Listener{{
				ListenerArn: aws.String(testListenerARN),
				AlpnPolicy:  []string{"HTTP2Preferred"},
			}},
		}, nil).Once()
	mockELB.On("DescribeListeners", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, fmt.Errorf("AccessDenied"))

	cfg := fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  alpn_policy  = "HTTP2Preferred"
}`, testListenerARN)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockELB),
		Steps: []tfresource.TestStep{
			{Config: cfg},
			{
				Config:      cfg,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Failed to read Listener`),
			},
		},
	})
}

func TestListenerAttributes_ValidateConfig_UnknownVarNoFalseError(t *testing.T) {
	mockELB := new(mocks.MockELBClient)
	mockELB.On("ModifyListener", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.ModifyListenerOutput{}, nil)
	mockELB.On("DescribeListeners", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeListenersOutput{
			Listeners: []elbv2types.Listener{{
				ListenerArn:          aws.String(testListenerARN),
				MutualAuthentication: &elbv2types.MutualAuthenticationAttributes{Mode: aws.String("off")},
			}},
		}, nil)

	ctx := context.Background()
	r := listener_attributes.NewResource()
	schemaResp := &resource.SchemaResponse{}
	r.Schema(ctx, resource.SchemaRequest{}, schemaResp)

	// Simulate an unknown variable passed to optional mutual_authentication fields when mode="off"
	state := tfsdk.State{Schema: schemaResp.Schema}
	diags := state.Set(ctx, listener_attributes.ListenerAttributesModel{
		ListenerARN: types.StringValue(testListenerARN),
		MutualAuthentication: &listener_attributes.MutualAuthenticationModel{
			Mode:                          types.StringValue("off"),
			TrustStoreARN:                 types.StringUnknown(),
			AdvertiseTrustStoreCaNames:    types.StringUnknown(),
			IgnoreClientCertificateExpiry: types.BoolUnknown(),
		},
	})
	assert.False(t, diags.HasError())
	cfg := tfsdk.Config{Schema: schemaResp.Schema, Raw: state.Raw}

	valResp := &resource.ValidateConfigResponse{}
	r.(resource.ResourceWithValidateConfig).ValidateConfig(ctx, resource.ValidateConfigRequest{Config: cfg}, valResp)
	assert.False(t, valResp.Diagnostics.HasError())
}

func TestListenerAttributes_MutualAuth_VerifyImportOmitsDefaults(t *testing.T) {
	mockELB := new(mocks.MockELBClient)
	mockELB.On("ModifyListener", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.ModifyListenerOutput{}, nil)
	mockELB.On("DescribeListeners", mock.Anything, mock.Anything, mock.Anything).
		Return(&elasticloadbalancingv2.DescribeListenersOutput{
			Listeners: []elbv2types.Listener{{
				ListenerArn: aws.String(testListenerARN),
				MutualAuthentication: &elbv2types.MutualAuthenticationAttributes{
					Mode:                          aws.String("verify"),
					TrustStoreArn:                 aws.String(testTrustStoreARN),
					AdvertiseTrustStoreCaNames:    elbv2types.AdvertiseTrustStoreCaNamesEnumOff,
					IgnoreClientCertificateExpiry: aws.Bool(false),
				},
			}},
		}, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockELB),
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  mutual_authentication = {
    mode            = "verify"
    trust_store_arn = %q
  }
}`, testListenerARN, testTrustStoreARN),
			},
			{
				ResourceName:      "ebhelper_listener_attributes.test",
				ImportState:       true,
				ImportStateId:     testListenerARN,
				ImportStateVerify: true,
			},
		},
	})
}

func TestListenerAttributes_ValidateConfig_UnknownMutualAuthObjectNoFalseError(t *testing.T) {
	ctx := context.Background()
	r := listener_attributes.NewResource()
	schemaResp := &resource.SchemaResponse{}
	r.Schema(ctx, resource.SchemaRequest{}, schemaResp)

	maType := schemaResp.Schema.Attributes["mutual_authentication"].GetType().(attr.TypeWithAttributeTypes)
	state := tfsdk.State{Schema: schemaResp.Schema}
	diags := state.Set(ctx, listener_attributes.ListenerAttributesModel{
		ListenerARN: types.StringValue(testListenerARN),
	})
	assert.False(t, diags.HasError())
	diags = state.SetAttribute(ctx, path.Root("mutual_authentication"), types.ObjectUnknown(maType.AttributeTypes()))
	assert.False(t, diags.HasError())

	cfg := tfsdk.Config{Schema: schemaResp.Schema, Raw: state.Raw}
	valResp := &resource.ValidateConfigResponse{}
	r.(resource.ResourceWithValidateConfig).ValidateConfig(ctx, resource.ValidateConfigRequest{Config: cfg}, valResp)
	assert.False(t, valResp.Diagnostics.HasError())
}

func TestListenerAttributes_Update_VerifyClearSubfieldsAndClearAttributes(t *testing.T) {
	mockELB := new(mocks.MockELBClient)

	var modifyInputs []*elasticloadbalancingv2.ModifyListenerInput
	descOut := &elasticloadbalancingv2.DescribeListenersOutput{
		Listeners: []elbv2types.Listener{{
			ListenerArn: aws.String(testListenerARN),
			AlpnPolicy:  []string{"HTTP2Preferred"},
			MutualAuthentication: &elbv2types.MutualAuthenticationAttributes{
				Mode:                          aws.String("verify"),
				TrustStoreArn:                 aws.String(testTrustStoreARN),
				AdvertiseTrustStoreCaNames:    elbv2types.AdvertiseTrustStoreCaNamesEnumOn,
				IgnoreClientCertificateExpiry: aws.Bool(true),
			},
		}},
	}

	mockELB.On("ModifyListener", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			in := args.Get(1).(*elasticloadbalancingv2.ModifyListenerInput)
			modifyInputs = append(modifyInputs, in)
			if len(in.AlpnPolicy) > 0 {
				descOut.Listeners[0].AlpnPolicy = in.AlpnPolicy
			}
			if in.MutualAuthentication != nil {
				descOut.Listeners[0].MutualAuthentication = in.MutualAuthentication
			}
		}).
		Return(&elasticloadbalancingv2.ModifyListenerOutput{}, nil)

	mockELB.On("DescribeListeners", mock.Anything, mock.Anything, mock.Anything).
		Return(descOut, nil)

	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: providerFactories(mockELB),
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  alpn_policy  = "HTTP2Preferred"
  mutual_authentication = {
    mode                             = "verify"
    trust_store_arn                  = %q
    advertise_trust_store_ca_names   = "on"
    ignore_client_certificate_expiry = true
  }
}`, testListenerARN, testTrustStoreARN),
			},
			{
				// Remove optional sub-fields in verify mode -> must explicitly send "off" / false, and remove alpn_policy -> "None"
				Config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  mutual_authentication = {
    mode            = "verify"
    trust_store_arn = %q
  }
}`, testListenerARN, testTrustStoreARN),
			},
			{
				// Remove mutual_authentication completely while setting alpn_policy -> must send mode="off"
				Config: fmt.Sprintf(`resource "ebhelper_listener_attributes" "test" {
  listener_arn = %q
  alpn_policy  = "HTTP2Only"
}`, testListenerARN),
			},
		},
	})

	if assert.GreaterOrEqual(t, len(modifyInputs), 3) {
		step2 := modifyInputs[1]
		assert.Equal(t, []string{"None"}, step2.AlpnPolicy)
		if assert.NotNil(t, step2.MutualAuthentication) {
			assert.Equal(t, elbv2types.AdvertiseTrustStoreCaNamesEnumOff, step2.MutualAuthentication.AdvertiseTrustStoreCaNames)
			if assert.NotNil(t, step2.MutualAuthentication.IgnoreClientCertificateExpiry) {
				assert.False(t, *step2.MutualAuthentication.IgnoreClientCertificateExpiry)
			}
		}

		step3 := modifyInputs[2]
		assert.Equal(t, []string{"HTTP2Only"}, step3.AlpnPolicy)
		if assert.NotNil(t, step3.MutualAuthentication) {
			assert.Equal(t, "off", aws.ToString(step3.MutualAuthentication.Mode))
		}
	}
}
