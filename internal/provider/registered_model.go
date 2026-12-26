package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// aliasImportID is the id `terraform import` takes for an alias: the name
// of its model and its own, behind the workspace on a server that has
// workspaces.
func aliasImportID(info capability.ServerInfo, workspace, name, alias string) string {
	return importIDIn(info, workspace, name) + "/" + alias
}

// inTheWorkspace ends a sentence about where something was looked for. A
// server without workspaces has no place to name.
func inTheWorkspace(scoped *client.Client, info capability.ServerInfo) string {
	if !info.WorkspacesEnabled {
		return ""
	}
	return fmt.Sprintf(" in the workspace %q", effectiveWorkspace(scoped))
}

// promptsShareNames says, in every error about a prompt, why a resource
// for registered models meets one at all.
const promptsShareNames = "MLflow keeps its prompts in the model registry, where a prompt is a registered model " +
	"that carries the tag `" + client.PromptTag + "`, and prompts and registered models share their names. " +
	"This provider manages registered models and leaves prompts alone."

// grantsBlock is what follows the server's refusal to rename or delete a
// registered model as invalid. With the names the provider sends there are
// two things left for the basic-auth app to refuse. The newest tested
// release does not rename or delete a model while a role holds a
// permission on exactly its name, because the permission would then apply
// to whatever takes the name next. And it does not rename a model to a name
// that a user holds a permission for directly, because that one would start
// to apply to the model. The server's message names the role or the user.
//
// The model cannot tell whether that permission is a resource of the same
// configuration, so the text says when such a one is out of the way in
// time: both CLIs destroy a permission that is replaced before they update
// the model its pattern refers to, and create it again afterwards. With
// create_before_destroy on the permission, or without the reference, the
// permission for the old name is still there when the rename arrives,
// because the new permission waits for the new name. For a permission of a
// role that is what the server refuses. One of a single user stands
// against no rename of its own model: the server moves it to the new name,
// and the create that follows is told that the user holds one. The second
// refusal is for a name that a user was granted before the model had it,
// which no order of a configuration leads to.
//
// One permission with a reference is not out of the way: that of a role
// whose role_id changes in the same apply. role_id changes in place, an
// update is no destroy, and no CLI sends it before the destroy of what the
// permission refers to. So a model that is destroyed or replaced under the
// name it has is deleted while the role from before may have the permission.
//
// Where that role is an mlflow_role that the same apply replaces, as both
// are with another name of their workspace, nothing orders the two
// destroys. The role goes with its permissions, so the model is deleted
// when the delete of the role was answered first, and refused otherwise. A
// depends_on on the model in the role has both CLIs destroy the role first.
// The role is gone after such a refusal, and a second apply completes the
// change. The text does not say so: the model cannot tell that case from
// those in which every apply is refused. The role from before stays, and
// the update of the permission waits for the new model. Or it has
// create_before_destroy, and is destroyed after that update. Or it is a
// role that the server made with the workspace and a data source looks up,
// which goes with the workspace, after the model. What gets through in each
// of them is the replacement of the permission, asked for with -replace,
// which is a destroy and goes first: the text names that one without a
// condition.
//
// The plan is left as it is. A replacement that the provider planned for
// such a permission could not tell a role that is replaced from a role_id
// that a data source reads late, and would take the permission away for
// both.
const grantsBlock = "MLflow's basic-auth app refuses to rename or delete a registered model while a role holds a " +
	"permission on exactly its name, and to rename one to a name that a user holds a permission for directly: the " +
	"permission would otherwise come to apply to another model. The message above names the role or the user. That " +
	"permission has to be removed, or changed to one that does not name this model, before the model can be renamed " +
	"or destroyed. The registered model was not changed.\n\nWhere the permission is an mlflow_role_permission or an " +
	"mlflow_user_permission of this configuration, Terraform takes it away before it renames or destroys the " +
	"model, and gives it to the new name afterwards, when its resource_pattern is a reference to the name of this " +
	"resource and not the name written out, and when the permission has no create_before_destroy in its " +
	"lifecycle block. An mlflow_role_permission whose role_id changes in the apply that destroys or replaces the " +
	"model is the exception: it is updated in place, and not taken away first. Apply with " +
	"-replace=mlflow_role_permission.<name>, with the name of the permission, which takes it away first. Where " +
	"the role it had is an mlflow_role that the same apply replaces, depends_on = " +
	"[mlflow_registered_model.<name>] in that role, with the name of this resource, has the role destroyed " +
	"before the model."

// aliasOfPrompt is the error for an alias that a resource is to take under
// its care and that belongs to a prompt. Prompts have aliases as models
// have them, and the server would set one; the provider keeps to
// registered models in this resource as in the other.
func aliasOfPrompt(scoped *client.Client, info capability.ServerInfo, name, verb string) string {
	return fmt.Sprintf("%q is a prompt%s, and the alias of a prompt cannot be %s as the alias of a registered "+
		"model. %s", name, inTheWorkspace(scoped, info), verb, promptsShareNames)
}

// modelRefusal turns the error of a rename or a delete into the text of a
// diagnostic, with what stands against the change when the server says
// that something does.
func modelRefusal(info capability.ServerInfo, err error, origin workspaceOrigin) string {
	text := registeredModelKind.explain(err, origin)
	if info.AuthEnabled && client.IsInvalidParameter(err) {
		text = sentence(text) + "\n\n" + grantsBlock
	}
	return text
}

// aliasFinding is what a read of the server says about one alias.
type aliasFinding struct {
	// modelExists is false when no registered model has the name.
	modelExists bool
	// created is the creation timestamp of the model, which tells it from
	// another that took its name.
	created int64
	// prompt says that the server takes the model for a prompt.
	prompt bool
	// version is the version the alias points to, zero when the model has
	// no such alias or the alias points to a version that is gone.
	version int64
	// dangling is the version of an alias that the server still lists
	// although the version was deleted, zero otherwise.
	dangling int64
	// latest is the highest version the model has, zero without versions.
	latest int64
}

// findAlias asks the server where an alias of a model points. It reads
// the model, never the alias itself: the route for one alias answers a
// missing alias as an invalid request.
//
// An alias that is listed is checked against its version. The newest
// tested release removes the aliases of a version that is deleted; the two
// older ones keep them, pointing at nothing. Such an alias reads as gone
// on every release, so that the same configuration plans the same on all
// of them.
func findAlias(ctx context.Context, scoped *client.Client, name, alias string) (aliasFinding, error) {
	model, err := scoped.GetRegisteredModel(ctx, name)
	switch {
	case client.IsNotFound(err):
		return aliasFinding{}, nil
	case err != nil:
		return aliasFinding{}, err
	}
	found := aliasFinding{
		modelExists: true, created: model.CreationTimestamp, prompt: model.IsPrompt(), latest: model.LatestVersion,
	}
	version, listed := model.Aliases[alias]
	if !listed {
		return found, nil
	}
	_, err = scoped.GetModelVersion(ctx, name, version)
	switch {
	case client.IsNotFound(err):
		found.dangling = version
	case err != nil:
		return aliasFinding{}, err
	default:
		found.version = version
	}
	return found, nil
}

// splitImportID cuts an import ID at its slashes and reports whether it
// has between least and most parts, none of them empty.
func splitImportID(id string, least, most int) ([]string, bool) {
	parts := strings.Split(id, "/")
	if len(parts) < least || len(parts) > most {
		return nil, false
	}
	if slices.Contains(parts, "") {
		return nil, false
	}
	return parts, true
}
