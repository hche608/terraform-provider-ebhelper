package target_group_attributes

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// TargetGroupAttributesModel describes the resource data model.
type TargetGroupAttributesModel struct {
	ID             types.String `tfsdk:"id"`
	TargetGroupARN types.String `tfsdk:"target_group_arn"`
	Attributes     types.Map    `tfsdk:"attributes"`
}
