package asg_instance_protection

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ASGInstanceProtectionModel describes the resource data model.
type ASGInstanceProtectionModel struct {
	ID                 types.String `tfsdk:"id"`
	ASGName            types.String `tfsdk:"asg_name"`
	ProtectFromScaleIn types.Bool   `tfsdk:"protect_from_scale_in"`
}
