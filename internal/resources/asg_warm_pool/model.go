package asg_warm_pool

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ASGWarmPoolModel describes the resource data model.
type ASGWarmPoolModel struct {
	ID                       types.String `tfsdk:"id"`
	ASGName                  types.String `tfsdk:"asg_name"`
	PoolState                types.String `tfsdk:"pool_state"`
	MinSize                  types.Int64  `tfsdk:"min_size"`
	MaxGroupPreparedCapacity types.Int64  `tfsdk:"max_group_prepared_capacity"`
	ReuseOnScaleIn           types.Bool   `tfsdk:"reuse_on_scale_in"`
	ForceDelete              types.Bool   `tfsdk:"force_delete"`
}
