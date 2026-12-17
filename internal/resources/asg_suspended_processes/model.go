package asg_suspended_processes

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ASGSuspendedProcessesModel describes the resource data model.
type ASGSuspendedProcessesModel struct {
	ID        types.String `tfsdk:"id"`
	ASGName   types.String `tfsdk:"asg_name"`
	Processes types.Set    `tfsdk:"processes"`
}
