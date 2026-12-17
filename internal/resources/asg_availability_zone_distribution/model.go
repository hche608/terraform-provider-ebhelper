package asg_availability_zone_distribution

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ASGAvailabilityZoneDistributionModel describes the resource data model.
type ASGAvailabilityZoneDistributionModel struct {
	ID                           types.String `tfsdk:"id"`
	ASGName                      types.String `tfsdk:"asg_name"`
	CapacityDistributionStrategy types.String `tfsdk:"capacity_distribution_strategy"`
}
