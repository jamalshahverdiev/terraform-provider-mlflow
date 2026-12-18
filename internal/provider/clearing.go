package provider

import (
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

// clearable is an attribute whose value only a server that is new enough
// takes away in an update, as the state and the plan have it.
type clearable struct {
	name          string
	held, planned attr.Value
}

// planReplacementToClear plans a replacement for each attribute that has a
// value in the state and none in the plan, on a server that cannot take the
// value away: an update would be answered with a success, or not be
// possible at all, and the value would stay. A row of the capability table
// says from which release on a server can, and the caller has asked it.
//
// The attributes that are returned have a value in the state and one in the
// plan that is not known yet, and so may turn out to be null.
func planReplacementToClear(resp *resource.ModifyPlanResponse, attributes ...clearable) (open []string) {
	for _, attribute := range attributes {
		switch {
		case attribute.held.IsNull():
		case attribute.planned.IsNull():
			resp.RequiresReplace = append(resp.RequiresReplace, path.Root(attribute.name))
		case attribute.planned.IsUnknown():
			open = append(open, attribute.name)
		}
	}
	return open
}

// warnOfOpenReplacement says how the apply ends when an attribute turns
// out to be null on a server that cannot take its value away. Terraform
// lets no apply turn an update into a replacement, and blames the provider
// for the attempt. The plan cannot avoid that: a replacement that it plans
// in advance is refused in the same way when there is a value after all.
// feature is the row of the capability table that says which server can.
func warnOfOpenReplacement(
	what kind, feature capability.Feature, open []string, resp *resource.ModifyPlanResponse,
) {
	clearing, _ := capability.Lookup(feature)
	for _, name := range open {
		resp.Diagnostics.AddAttributeWarning(path.Root(name), "The apply may need another plan",
			fmt.Sprintf("The value of %s is known only during the apply. If it turns out to be null, the %s has "+
				"to be replaced, because a server older than MLflow %s cannot remove it, and an apply cannot turn the "+
				"update of this plan into a replacement. It then fails with \"Provider produced inconsistent final "+
				"plan\" and leaves the %s as it is.\n\nIn that case plan again if the value is known by then, or "+
				"else plan the replacement yourself, with the -replace option.",
				name, what.noun, clearing.Since, what.noun))
	}
}
