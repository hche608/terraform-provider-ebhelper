package asg_metrics_collection

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ASGMetricsCollectionModel describes the resource data model.
type ASGMetricsCollectionModel struct {
	ID          types.String `tfsdk:"id"`
	ASGName     types.String `tfsdk:"asg_name"`
	Granularity types.String `tfsdk:"granularity"`
	Metrics     types.Set    `tfsdk:"metrics"`
}
