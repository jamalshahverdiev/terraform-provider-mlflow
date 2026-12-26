package acctest

import "maps"

// Proof is one of the nine things the acceptance tests of every resource
// have to show on a real server, each compared with what the server holds
// through the second client and not only with the state.
type Proof string

// The nine proofs.
const (
	// ProofCreate: an apply creates the object.
	ProofCreate Proof = "create"
	// ProofIdempotent: the plan is empty after the apply, and after a
	// refresh.
	ProofIdempotent Proof = "idempotent"
	// ProofImport: an import gives the state the apply gave, and plans
	// nothing.
	ProofImport Proof = "import"
	// ProofUpdate: a change of an attribute that can change is an update in
	// place, and the object keeps its id.
	ProofUpdate Proof = "update"
	// ProofReplace: a change of an attribute that cannot change is a
	// replacement.
	ProofReplace Proof = "replace"
	// ProofDriftChanged: a change behind Terraform's back shows in the plan,
	// and the apply undoes it.
	ProofDriftChanged Proof = "drift, changed"
	// ProofDriftDeleted: an object deleted behind Terraform's back is
	// planned to be there again, and the apply brings it back.
	ProofDriftDeleted Proof = "drift, deleted"
	// ProofDestroy: a destroy removes the object from the server, or leaves
	// what the resource says it leaves.
	ProofDestroy Proof = "destroy"
	// ProofRecreate: after a destroy, the same configuration creates the
	// object again, under the same name.
	ProofRecreate Proof = "re-create"
)

// Proofs returns the nine proofs in the order they are numbered.
func Proofs() []Proof {
	return []Proof{
		ProofCreate, ProofIdempotent, ProofImport, ProofUpdate, ProofReplace,
		ProofDriftChanged, ProofDriftDeleted, ProofDestroy, ProofRecreate,
	}
}

// proofs names, for every resource, the acceptance test of
// internal/provider that holds each proof. One test may hold several.
//
// A test of the repository reads the table: every resource the provider
// registers has a row, every proof of the row names a test that exists,
// and the test uses what the proof cannot be made without. That the tests
// ran and passed is what hack/testacc.sh counts.
var proofs = map[string]map[Proof]string{
	"mlflow_experiment": {
		ProofCreate:       experimentBasic,
		ProofIdempotent:   experimentBasic,
		ProofImport:       experimentBasic,
		ProofUpdate:       experimentBasic,
		ProofReplace:      "TestAccExperimentResource_replace",
		ProofDriftChanged: experimentDrift,
		ProofDriftDeleted: experimentDrift,
		ProofDestroy:      experimentBasic,
		ProofRecreate:     "TestAccExperimentResource_recreate",
	},
	"mlflow_registered_model": {
		ProofCreate:     modelBasic,
		ProofIdempotent: modelBasic,
		ProofImport:     modelBasic,
		ProofUpdate:     modelBasic,
		// The workspace is the one attribute that cannot change; a new
		// name is an update.
		ProofReplace:      "TestAccRegisteredModelResource_replace",
		ProofDriftChanged: modelDrift,
		ProofDriftDeleted: modelDrift,
		ProofDestroy:      modelBasic,
		ProofRecreate:     modelBasic,
	},
	"mlflow_registered_model_alias": {
		ProofCreate:       aliasBasic,
		ProofIdempotent:   aliasBasic,
		ProofImport:       aliasBasic,
		ProofUpdate:       aliasBasic,
		ProofReplace:      "TestAccRegisteredModelAliasResource_replace",
		ProofDriftChanged: aliasDrift,
		ProofDriftDeleted: aliasDrift,
		ProofDestroy:      aliasBasic,
		ProofRecreate:     aliasBasic,
	},
	"mlflow_webhook": {
		ProofCreate:     webhookBasic,
		ProofIdempotent: webhookBasic,
		ProofImport:     webhookBasic,
		ProofUpdate:     webhookBasic,
		// The workspace is the one attribute that cannot change, so the
		// proof is made on the server with workspaces. Without them nothing
		// replaces a webhook on a release that can clear its description
		// and its secret; on an older one TestAccWebhookResource_clearing
		// sees the replacement on every server.
		ProofReplace:      "TestAccWebhookResource_replace",
		ProofDriftChanged: webhookDrift,
		ProofDriftDeleted: webhookDrift,
		ProofDestroy:      webhookBasic,
		ProofRecreate:     webhookBasic,
	},
	// A gateway secret and a model definition that uses it go through their
	// lives in one test, each step with its checks for both: the servers
	// with the auth app are what a run waits for.
	"mlflow_gateway_secret": {
		ProofCreate:     gatewayBasic,
		ProofIdempotent: gatewayBasic,
		// The import gives the state of the apply but for the version of
		// the value, which no server returns. So the plan after an import
		// is never empty: it sends the value of the configuration, which
		// TestAccGatewaySecretResource_afterImport shows.
		ProofImport:       gatewayBasic,
		ProofUpdate:       gatewayBasic,
		ProofReplace:      "TestAccGatewaySecretResource_replace",
		ProofDriftChanged: gatewayDrift,
		ProofDriftDeleted: gatewayDrift,
		ProofDestroy:      gatewayBasic,
		ProofRecreate:     gatewayBasic,
	},
	"mlflow_gateway_model_definition": {
		ProofCreate:     gatewayBasic,
		ProofIdempotent: gatewayBasic,
		ProofImport:     gatewayBasic,
		ProofUpdate:     gatewayBasic,
		// All four arguments change in place. The workspace is the one
		// attribute that cannot, so the proof is made on the server with
		// workspaces.
		ProofReplace:      gatewayReplace,
		ProofDriftChanged: gatewayDrift,
		ProofDriftDeleted: gatewayDrift,
		ProofDestroy:      gatewayBasic,
		ProofRecreate:     gatewayBasic,
	},
	// An endpoint and the budget policies of a server go through their lives
	// in one test too, with the data sources of the gateway.
	"mlflow_gateway_endpoint": {
		ProofCreate:     endpointsBasic,
		ProofIdempotent: endpointsBasic,
		ProofImport:     endpointsBasic,
		ProofUpdate:     endpointsBasic,
		// An endpoint is replaced for what no update takes away from it: its
		// experiment, here, and its routing strategy. The test of the
		// workspaces replaces it for the third reason.
		ProofReplace:      "TestAccGatewayEndpointResource_usageTracking",
		ProofDriftChanged: endpointsDrift,
		ProofDriftDeleted: endpointsDrift,
		ProofDestroy:      endpointsBasic,
		ProofRecreate:     endpointsBasic,
	},
	"mlflow_gateway_budget_policy": {
		ProofCreate:     endpointsBasic,
		ProofIdempotent: endpointsBasic,
		ProofImport:     endpointsBasic,
		ProofUpdate:     endpointsBasic,
		// The unit of a budget is the one attribute besides the workspace
		// that cannot change, and the tested releases know one unit: no
		// server of a lane can be asked for another. So the proof is made
		// with the workspace, and a unit test holds the plan for the unit.
		ProofReplace:      gatewayReplace,
		ProofDriftChanged: endpointsDrift,
		ProofDriftDeleted: endpointsDrift,
		ProofDestroy:      endpointsBasic,
		ProofRecreate:     endpointsBasic,
	},
	"mlflow_workspace": {
		ProofCreate:       workspaceBasic,
		ProofIdempotent:   workspaceBasic,
		ProofImport:       workspaceBasic,
		ProofUpdate:       workspaceBasic,
		ProofReplace:      workspaceBasic,
		ProofDriftChanged: workspaceDrift,
		ProofDriftDeleted: workspaceDrift,
		ProofDestroy:      workspaceBasic,
		ProofRecreate:     workspaceBasic,
	},
	"mlflow_user": {
		ProofCreate:     userBasic,
		ProofIdempotent: userBasic,
		// The import gives the state of the apply but for the version of the
		// password, which no server returns. An import that plans nothing
		// is the one of a user whose configuration has no password, which
		// TestAccUserResource_import shows.
		ProofImport:       userBasic,
		ProofUpdate:       userBasic,
		ProofReplace:      userBasic,
		ProofDriftChanged: userDrift,
		ProofDriftDeleted: userDrift,
		ProofDestroy:      userBasic,
		ProofRecreate:     userBasic,
	},
	// A role and its permissions go through their lives in one test, each
	// step with its checks for both. The import is a step of its own for
	// each, and the test of the repository counts them.
	"mlflow_role": {
		ProofCreate:     rolesBasic,
		ProofIdempotent: rolesBasic,
		ProofImport:     rolesBasic,
		ProofUpdate:     rolesBasic,
		// The workspace is the one attribute that cannot change; a new name
		// is an update. So the proof is made on the server with workspaces.
		ProofReplace:      "TestAccRoleResources_replace",
		ProofDriftChanged: rolesDrift,
		ProofDriftDeleted: rolesDrift,
		ProofDestroy:      rolesBasic,
		ProofRecreate:     rolesBasic,
	},
	"mlflow_role_permission": {
		ProofCreate:     rolesBasic,
		ProofIdempotent: rolesBasic,
		ProofImport:     rolesBasic,
		// Of what a permission lets, which keeps its id, and of its role,
		// which gives it another: the permission is added to the new role
		// before it is removed from the old one.
		ProofUpdate: rolesBasic,
		// By another pattern.
		ProofReplace:      rolesBasic,
		ProofDriftChanged: rolesDrift,
		ProofDriftDeleted: rolesDrift,
		ProofDestroy:      rolesBasic,
		ProofRecreate:     rolesBasic,
	},
	// The assignment of a role to a user and a permission that the user
	// holds directly go through their lives in one test too, each step with
	// its checks for both, and with an import step for each.
	"mlflow_role_assignment": {
		ProofCreate:     accessBasic,
		ProofIdempotent: accessBasic,
		ProofImport:     accessBasic,
		// By another role: the user is given the new one before the old one
		// is taken from it. An assignment has no id to keep, so what shows
		// the update is the plan, the order of the two requests, and what
		// the server says of both roles.
		ProofUpdate: accessBasic,
		// By another user.
		ProofReplace: accessBasic,
		// All that somebody can change of an assignment behind Terraform's
		// back is whether it is there: the drift that is undone is that of a
		// role that was taken from the user.
		ProofDriftChanged: accessDrift,
		ProofDriftDeleted: accessDrift,
		ProofDestroy:      accessBasic,
		ProofRecreate:     accessBasic,
	},
	"mlflow_user_permission": {
		ProofCreate:       accessBasic,
		ProofIdempotent:   accessBasic,
		ProofImport:       accessBasic,
		ProofUpdate:       accessBasic,
		ProofReplace:      accessBasic,
		ProofDriftChanged: accessDrift,
		ProofDriftDeleted: accessDrift,
		ProofDestroy:      accessBasic,
		ProofRecreate:     accessBasic,
	},
}

// The tests that hold more than one proof.
const (
	experimentBasic = "TestAccExperimentResource_basic"
	experimentDrift = "TestAccExperimentResource_drift"
	modelBasic      = "TestAccRegisteredModelResource_basic"
	modelDrift      = "TestAccRegisteredModelResource_drift"
	aliasBasic      = "TestAccRegisteredModelAliasResource_basic"
	aliasDrift      = "TestAccRegisteredModelAliasResource_drift"
	webhookBasic    = "TestAccWebhookResource_basic"
	webhookDrift    = "TestAccWebhookResource_drift"
	gatewayBasic    = "TestAccGatewayResources_basic"
	gatewayDrift    = "TestAccGatewayResources_drift"
	gatewayReplace  = "TestAccGatewayResources_replace"
	endpointsBasic  = "TestAccGatewayEndpoints_basic"
	endpointsDrift  = "TestAccGatewayEndpoints_drift"
	workspaceBasic  = "TestAccWorkspaceResource_basic"
	workspaceDrift  = "TestAccWorkspaceResource_drift"
	userBasic       = "TestAccUserResource_basic"
	userDrift       = "TestAccUserResource_drift"
	rolesBasic      = "TestAccRoleResources_basic"
	rolesDrift      = "TestAccRoleResources_drift"
	accessBasic     = "TestAccUserAccess_basic"
	accessDrift     = "TestAccUserAccess_drift"
)

// ProofsOf returns the tests that hold the proofs of a resource, by proof.
// A resource without a row has none.
func ProofsOf(resource string) map[Proof]string {
	return maps.Clone(proofs[resource])
}
