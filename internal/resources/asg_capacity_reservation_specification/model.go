package asg_capacity_reservation_specification

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ASGCapacityReservationSpecificationModel describes the resource data model.
type ASGCapacityReservationSpecificationModel struct {
	ID                                   types.String `tfsdk:"id"`
	ASGName                              types.String `tfsdk:"asg_name"`
	CapacityReservationPreference        types.String `tfsdk:"capacity_reservation_preference"`
	CapacityReservationIDs               types.Set    `tfsdk:"capacity_reservation_ids"`
	CapacityReservationResourceGroupARNs types.Set    `tfsdk:"capacity_reservation_resource_group_arns"`
}
