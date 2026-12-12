package provider

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// tombstoneSuffix is what the name of an experiment ends with once the
// provider has deleted it.
const tombstoneSuffix = "-deleted-"

// tombstoneName is the name an experiment gets before it is deleted. MLflow
// deletes softly: the experiment stays, keeps its name and cannot be
// renamed any more, so the name would be taken for ever. Renamed first, the
// experiment leaves its name free for the next one, which is what makes
// destroying and creating again, and every replacement, possible.
//
// The id makes the name unique. The original name is cut so that the whole
// stays within what the database column holds: PostgreSQL refuses a longer
// one, and the experiment could then never be destroyed.
func tombstoneName(name, id string) string {
	suffix := tombstoneSuffix + id
	if room := maxExperimentNameLength - utf8.RuneCountInString(suffix); utf8.RuneCountInString(name) > room {
		name = string([]rune(name)[:max(room, 0)])
	}
	return name + suffix
}

// isTombstone reports whether an experiment already carries the name the
// provider gives it before deleting it: a destroy that renamed it and then
// failed must not rename it a second time.
func isTombstone(name, id string) bool {
	return strings.HasSuffix(name, tombstoneSuffix+id)
}

// experimentImportID is the id `terraform import` takes for an experiment:
// with the workspace in front on a server that has workspaces, so that the
// command works whatever workspace the provider is configured for.
func experimentImportID(info capability.ServerInfo, experiment client.Experiment) string {
	if info.WorkspacesEnabled && experiment.Workspace != "" {
		return experiment.Workspace + "/" + experiment.ID
	}
	return experiment.ID
}

// plansActive is the plan modifier of lifecycle_stage: the stage an
// experiment under management is planned to have is always "active". For
// an experiment that somebody deleted on the server the plan then shows
// the stage going from "deleted" to "active", an update in place, and the
// apply restores it.
type plansActive struct{}

func (plansActive) Description(context.Context) string {
	return "An experiment that was deleted on the server is planned to be restored."
}

func (m plansActive) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (plansActive) PlanModifyString(
	_ context.Context, _ planmodifier.StringRequest, resp *planmodifier.StringResponse,
) {
	resp.PlanValue = types.StringValue(client.StageActive)
}
