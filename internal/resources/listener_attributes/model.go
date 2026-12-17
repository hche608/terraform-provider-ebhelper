package listener_attributes

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ListenerAttributesModel describes the resource data model.
type ListenerAttributesModel struct {
	ID                   types.String               `tfsdk:"id"`
	ListenerARN          types.String               `tfsdk:"listener_arn"`
	AlpnPolicy           types.String               `tfsdk:"alpn_policy"`
	MutualAuthentication *MutualAuthenticationModel `tfsdk:"mutual_authentication"`
}

// MutualAuthenticationModel describes the nested mutual_authentication block.
type MutualAuthenticationModel struct {
	Mode                          types.String `tfsdk:"mode"`
	TrustStoreARN                 types.String `tfsdk:"trust_store_arn"`
	AdvertiseTrustStoreCaNames    types.String `tfsdk:"advertise_trust_store_ca_names"`
	IgnoreClientCertificateExpiry types.Bool   `tfsdk:"ignore_client_certificate_expiry"`
}
