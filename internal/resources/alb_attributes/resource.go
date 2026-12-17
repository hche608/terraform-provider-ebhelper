// Package alb_attributes implements the ebhelper_alb_attributes resource
// which configures attributes on an ALB managed by Elastic Beanstalk.
package alb_attributes

import (
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hche608/terraform-provider-ebhelper/internal/resources/lb_attributes"
)

// NewResource returns the ebhelper_alb_attributes resource, backed by the
// shared lb_attributes implementation for backward compatibility.
func NewResource() resource.Resource {
	return lb_attributes.NewALBResource()
}
