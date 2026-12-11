package provider

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// systemTagPrefix starts the keys MLflow and its UI write themselves, such
// as mlflow.note.content for the description shown in the UI.
const systemTagPrefix = "mlflow."

// managedTags picks, from the tags an experiment has on the server, the
// ones Terraform answers for: every tag outside the "mlflow." namespace,
// and inside it only the keys the configuration declares. The server and
// its UI write tags of that namespace on their own, and those must neither
// show as drift nor be removed.
//
// declared is what the configuration or the last state holds. It also
// decides between null and an empty map when no tag is left, so that
// `tags = {}` and no tags attribute both read back as they were written.
func managedTags(ctx context.Context, onServer map[string]string, declared types.Map) (types.Map, diag.Diagnostics) {
	known := map[string]string{}
	var diags diag.Diagnostics
	if !declared.IsNull() && !declared.IsUnknown() {
		diags.Append(declared.ElementsAs(ctx, &known, false)...)
	}
	managed := map[string]string{}
	for key, value := range onServer {
		if _, isDeclared := known[key]; isDeclared || !strings.HasPrefix(key, systemTagPrefix) {
			managed[key] = value
		}
	}
	if len(managed) == 0 && (declared.IsNull() || declared.IsUnknown()) {
		return types.MapNull(types.StringType), diags
	}
	value, mapDiags := types.MapValueFrom(ctx, types.StringType, managed)
	diags.Append(mapDiags...)
	return value, diags
}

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

// inWorkspace returns the client for the workspace an object lives in. On a
// server without workspaces there is nothing to select, and the header
// that selects one would fail every request. A workspace that is not known
// leaves the choice to the provider's configuration.
func inWorkspace(mlflow *client.Client, info capability.ServerInfo, workspace types.String) *client.Client {
	if !info.WorkspacesEnabled || workspace.IsNull() || workspace.IsUnknown() {
		return mlflow
	}
	return mlflow.InWorkspace(workspace.ValueString())
}

// effectiveWorkspace is the workspace the provider's own configuration
// selects on a server with workspaces.
func effectiveWorkspace(mlflow *client.Client) string {
	if workspace := mlflow.Workspace(); workspace != "" {
		return workspace
	}
	return client.DefaultWorkspace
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

// importCommand is the command that puts an existing experiment under this
// resource. The provider is not told the address of the resource it works
// on, so the command names the type and leaves the name to the reader.
func importCommand(importID string) string {
	return fmt.Sprintf("terraform import mlflow_experiment.<name> %s", importID)
}

// importCommandNote follows the command in every error that prints it. The
// provider cannot tell which of the two CLIs runs it, so it names the
// command of the other one too.
const importCommandNote = "<name> is the name of this resource block. With OpenTofu the command is " +
	"`tofu import`, with the same arguments."

// workspaceOrigin is what an error about a workspace the server does not
// have says after the error itself: where the name of that workspace came
// from, and so what there is to correct.
type workspaceOrigin string

const (
	// workspaceOfState is for a resource that is in the state: it is read,
	// changed and destroyed in the workspace the state keeps for it.
	workspaceOfState workspaceOrigin = "The experiment is kept in the Terraform state. If the workspace was " +
		"renamed or deleted, or the experiment was moved to another one, remove the resource from the state " +
		"with `terraform state rm` and import it from where it is now."
	workspaceOfResource workspaceOrigin = "The workspace is the one the workspace attribute of this resource " +
		"names. Correct the name, or create the workspace first."
	workspaceOfDataSource workspaceOrigin = "The workspace is the one the workspace attribute of this data " +
		"source names. Correct the name."
	workspaceOfImportID workspaceOrigin = "The workspace is the one the import ID names, in front of the " +
		"slash. Correct the name."
	workspaceOfProvider workspaceOrigin = "The workspace is the one of the provider configuration: its " +
		"workspace attribute, or the MLFLOW_WORKSPACE environment variable. Correct the name, or create the " +
		"workspace first."
)

// namedOrProvider is the origin of the workspace of a request that is not
// about a resource in the state: the object's own setting when it has one,
// the provider's otherwise.
func namedOrProvider(own types.String, named workspaceOrigin) workspaceOrigin {
	if isSet(own) {
		return named
	}
	return workspaceOfProvider
}

// explain adds, to an error of the server, what a user of the provider
// needs to know to act on it. The message of the server inside it has
// already been cut by the client before any SQL statement. origin is where
// the workspace of the request came from.
func explain(err error, origin workspaceOrigin) string {
	switch {
	case client.IsWorkspaceMissing(err):
		return err.Error() + ".\n\n" + string(origin)
	case client.IsPermissionDenied(err):
		return err.Error() + ".\n\nThe server refuses this to the provider's user. Under MLflow's basic-auth " +
			"app a user who is not an administrator can change only the experiments it created or was granted " +
			"access to, and the app answers in the same words for an experiment that no longer exists."
	default:
		return err.Error()
	}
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
