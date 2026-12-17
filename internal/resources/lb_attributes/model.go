package lb_attributes

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// LBAttributesModel describes the resource data model.
type LBAttributesModel struct {
	ID              types.String `tfsdk:"id"`
	LoadBalancerARN types.String `tfsdk:"load_balancer_arn"`
	Attributes      types.Map    `tfsdk:"attributes"`
}
