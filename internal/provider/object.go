package provider

import (
	"fmt"
	"strings"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// kind is what a resource or data source manages, in the words the
// sentences that are the same for all of them need.
type kind struct {
	// typeName is the type of the resource, as an import command names it.
	typeName string
	// noun names one object in a sentence, without an article.
	noun string
	// keeper and keepers name, with an article and in the plural, what
	// lives in a workspace and has an owner under the basic-auth app: the
	// object itself, or for an alias its registered model.
	keeper, keepers string
	// moved is what a sentence about a workspace says may have been moved
	// out of it.
	moved string
	// adminOnly says that the basic-auth app lets nobody but an
	// administrator manage objects of this kind, so that nobody owns one.
	adminOnly bool
	// readByAll says that the basic-auth app lets every user read objects
	// of a kind that is adminOnly, and refuses the rest.
	readByAll bool
	// ofManagers says that the objects of this kind belong to a workspace
	// and not to who created them: the basic-auth app lets an
	// administrator manage them, and whoever may manage their workspace.
	ofManagers bool
}

// aRole and severalRoles are what a role, a permission of one and an assignment
// of one are all kept by.
const (
	aRole        = "a role"
	severalRoles = "roles"
)

// The kinds of objects the provider manages.
var (
	experimentKind = kind{
		typeName: "mlflow_experiment", noun: "experiment",
		keeper: "an experiment", keepers: "experiments", moved: "the experiment",
	}
	registeredModelKind = kind{
		typeName: "mlflow_registered_model", noun: "registered model",
		keeper: "a registered model", keepers: "registered models", moved: "the registered model",
	}
	aliasKind = kind{
		typeName: "mlflow_registered_model_alias", noun: "alias",
		keeper: "a registered model", keepers: "registered models", moved: "its registered model",
	}
	webhookKind = kind{
		typeName: "mlflow_webhook", noun: "webhook",
		keeper: "a webhook", keepers: "webhooks", moved: "the webhook", adminOnly: true,
	}
	gatewaySecretKind = kind{
		typeName: "mlflow_gateway_secret", noun: "gateway secret",
		keeper: "a gateway secret", keepers: "gateway secrets", moved: "the gateway secret",
	}
	gatewayModelDefinitionKind = kind{
		typeName: "mlflow_gateway_model_definition", noun: "model definition",
		keeper: "a model definition", keepers: "model definitions", moved: "the model definition",
	}
	gatewayEndpointKind = kind{
		typeName: "mlflow_gateway_endpoint", noun: "endpoint",
		keeper: "an endpoint", keepers: "endpoints", moved: "the endpoint",
	}
	budgetPolicyKind = kind{
		typeName: "mlflow_gateway_budget_policy", noun: "budget policy",
		keeper: "a budget policy", keepers: "budget policies", moved: "the budget policy",
		adminOnly: true, readByAll: true,
	}
	// A workspace is in no workspace itself: nothing about it is explained
	// by where a request went. Only an administrator writes one, and who
	// may read one depends on the release: see workspaceFailure.
	workspaceKind = kind{
		typeName: "mlflow_workspace", noun: "workspace",
		keeper: "a workspace", keepers: "workspaces", moved: "the workspace", adminOnly: true,
	}
	// A user is in no workspace either. Only an administrator manages one,
	// and the app lets every other user read itself alone: see userFailure.
	userKind = kind{
		typeName: "mlflow_user", noun: "user",
		keeper: "a user", keepers: "users", moved: "the user", adminOnly: true,
	}
	// A role is in a workspace, which its own answers name and no header
	// selects. Nobody owns one: see ofManagers.
	roleKind = kind{
		typeName: "mlflow_role", noun: "role",
		keeper: aRole, keepers: severalRoles, moved: "the role", ofManagers: true,
	}
	// A permission of a role is in the workspace of its role and is managed
	// by whoever manages the role.
	rolePermissionKind = kind{
		typeName: "mlflow_role_permission", noun: "role permission",
		keeper: aRole, keepers: severalRoles, moved: "its role", ofManagers: true,
	}
	// The assignment of a role to a user is in the workspace of its role too.
	// What the app refuses of it has a sentence of its own, because it is
	// about two objects: see assignmentFailure.
	roleAssignmentKind = kind{
		typeName: "mlflow_role_assignment", noun: "role assignment",
		keeper: aRole, keepers: severalRoles, moved: "its role", ofManagers: true,
	}
	// A permission that a single user holds directly is in a workspace,
	// which the header of its requests selects. Who may grant one and who
	// may read one are two things: see userPermissionFailure.
	userPermissionKind = kind{
		typeName: "mlflow_user_permission", noun: "user permission",
		keeper: "a user", keepers: "users", moved: "what it is for", ofManagers: true,
	}
)

// administered names what the basic-auth app keeps for an administrator, for
// a kind that is adminOnly.
func (k kind) administered() string {
	if k.readByAll {
		return "create, change or delete"
	}
	return "read, create, change or delete"
}

// importCommand is the command that puts an existing object under a
// resource of this kind. The provider is not told the address of the
// resource it works on, so the command names the type and leaves the name
// to the reader.
func (k kind) importCommand(importID string) string {
	return fmt.Sprintf("terraform import %s.<name> %s", k.typeName, importID)
}

// importCommandNote follows the command in every error that prints it. The
// provider cannot tell which of the two CLIs runs it, so it names the
// command of the other one too.
const importCommandNote = "<name> is the name of this resource block. With OpenTofu the command is " +
	"`tofu import`, with the same arguments."

// taintedNote ends the error of a create that left its object on the server
// and in the state.
const taintedNote = "Terraform marks a resource whose creation ended with an error as tainted and plans to " +
	"replace it; `terraform untaint` keeps it instead."

// sentence ends a text with one period, so that what follows starts a new
// sentence. A message of the server comes with a period of its own or
// without one.
func sentence(text string) string {
	return strings.TrimSuffix(text, ".") + "."
}

// explain adds, to an error of the server, what a user of the provider
// needs to know to act on it. The message of the server inside it has
// already been cut by the client before any SQL statement. origin is where
// the workspace of the request came from.
//
// A refusal says more about a resource that is in the state. On a server
// with workspaces the basic-auth app refuses a user who is not an
// administrator to read what does not exist, so a resource whose object is
// gone fails every plan there, the refresh of a destroy included, and the
// only way on is out of the state.
func (k kind) explain(err error, origin workspaceOrigin) string {
	switch {
	case client.IsWorkspaceMissing(err):
		return sentence(err.Error()) + "\n\n" + k.originText(origin)
	case client.IsPermissionDenied(err) && k.adminOnly:
		return sentence(err.Error()) + "\n\nThe server refuses this to the provider's user. MLflow's basic-auth app " +
			"lets only an administrator " + k.administered() + " " + k.keepers + "."
	case client.IsPermissionDenied(err) && k.ofManagers:
		text := sentence(err.Error()) + "\n\nThe server refuses this to the provider's user. MLflow's basic-auth app " +
			"lets an administrator manage every role and its permissions, and a user who holds MANAGE on a workspace " +
			"through a role those of that workspace. A user with another role in a workspace reads its roles and " +
			"changes none, and the app answers in the same words for a role that does not exist."
		if origin == workspaceOfState {
			text += " If " + k.moved + " is gone, the plans of this resource keep failing with this refusal: take " +
				"the resource out of the state with `terraform state rm <address>`, and create or import it again."
		}
		return text
	case client.IsPermissionDenied(err):
		text := sentence(err.Error()) + "\n\nThe server refuses this to the provider's user. Under MLflow's " +
			"basic-auth app a user who is not an administrator can change only the " + k.keepers + " it created or " +
			"was granted access to, and the app answers in the same words for " + k.keeper + " that no longer exists."
		if origin == workspaceOfState {
			text += " On a server with workspaces it also refuses such a user to read " + k.keeper + " that no " +
				"longer exists. If " + k.moved + " is gone, the plans of this resource keep failing with this " +
				"refusal: take the resource out of the state with `terraform state rm <address>`, and create or " +
				"import it again."
		}
		return text
	default:
		return err.Error()
	}
}
