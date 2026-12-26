// Package capability says what an MLflow server has to be for each group of
// objects the provider manages, and which MLflow releases and CLIs the
// provider is tested against. It is the one place these facts live: the
// checks in the provider, the skips of the acceptance tests and the
// compatibility guide all read this table.
package capability

import (
	"fmt"
	"slices"
)

//go:generate go run ./guide ../../templates/guides/compatibility.md.tmpl

// SQLStore is the store type a server reports when its backend store is a
// database. The other value MLflow reports is "FileStore".
const SQLStore = "SqlStore"

// GatewaySwitch is the environment variable an MLflow server is started with
// to switch its AI Gateway on or off. A release that has the switch reports
// its position; an older one has neither and always serves the gateway.
const GatewaySwitch = "MLFLOW_ENABLE_AI_GATEWAY"

// The oldest CLI releases the provider supports. hack/testacc.sh refuses to
// run the acceptance tests with anything older, and a test holds the script,
// the workflow matrix and the docs to these two values.
const (
	OldestTerraform = "1.17.1"
	OldestOpenTofu  = "1.13.9"
)

// tested lists the MLflow releases the acceptance tests run against, oldest
// first. The first one is the oldest release the provider accepts: the
// images of earlier releases cannot start the basic-auth app, so nothing
// older could be tested.
var tested = []Version{
	{Major: 3, Minor: 14, Patch: 0},
	{Major: 3, Minor: 15, Patch: 2},
	{Major: 3, Minor: 18, Patch: 1},
}

// Tested returns the MLflow releases the acceptance tests run against,
// oldest first.
func Tested() []Version {
	return slices.Clone(tested)
}

// Oldest returns the oldest MLflow release the provider accepts.
func Oldest() Version {
	return tested[0]
}

// Newest returns the newest MLflow release the provider is tested against.
func Newest() Version {
	return tested[len(tested)-1]
}

// ServerInfo is what the provider found out about a server on first use.
type ServerInfo struct {
	// Version is zero when the server would not tell it.
	Version Version
	// StoreType is "SqlStore", "FileStore" or empty when the server reports
	// neither.
	StoreType         string
	WorkspacesEnabled bool
	GatewayEnabled    bool
	// AuthEnabled says that the server runs MLflow's basic-auth app.
	AuthEnabled bool
	// CurrentUser and IsAdmin describe the provider's own user. They are
	// empty and false without the auth app.
	CurrentUser string
	IsAdmin     bool
}

// Feature names a group of objects that share their requirements.
type Feature string

// The features of the table, in the order the guide prints them.
const (
	Tracking Feature = "tracking"
	Registry Feature = "registry"
	Webhooks Feature = "webhooks"
	// WebhookClearing is taking the description or the secret away from a
	// webhook. An older server answers such an update with a success and
	// keeps both.
	WebhookClearing Feature = "webhook_clearing"
	Gateway         Feature = "gateway"
	// GatewaySecretClearing is taking the whole auth_config away from a
	// gateway secret. An older server has no request that does it.
	GatewaySecretClearing Feature = "gateway_secret_clearing"
	GatewayBudgets        Feature = "gateway_budgets"
	// GatewayBudgetEndpointScope is a budget policy for one endpoint, and
	// GatewayBudgetUserScope one for one user of the basic-auth app. An
	// older server answers either scope as a name it does not know.
	GatewayBudgetEndpointScope Feature = "gateway_budget_endpoint_scope"
	GatewayBudgetUserScope     Feature = "gateway_budget_user_scope"
	// Workspaces is a server that runs with workspaces: what reading one
	// needs. Creating, changing and deleting one is WorkspaceWrites, which
	// also asks for an administrator.
	Workspaces      Feature = "workspaces"
	WorkspaceWrites Feature = "workspace_writes"
	// WorkspaceDoubleHyphen is a workspace whose name has two hyphens in a
	// row. An older server refuses such a name.
	WorkspaceDoubleHyphen Feature = "workspace_double_hyphen"
	// MCPServers and Skills are two kinds of object that a workspace keeps
	// and the provider does not manage. It asks for them before it deletes
	// a workspace, and only a server that has their routes.
	MCPServers Feature = "mcp_servers"
	Skills     Feature = "skills"
	// Auth is what the basic-auth app keeps for an administrator: its
	// users. Roles is what it also lets a user manage who may manage a
	// workspace: the roles of that workspace, their permissions and who
	// holds them, and the permissions that a single user holds directly.
	Auth Feature = "auth"
	// UserRead is reading one user by its name, which the app lets every
	// user do for itself and an administrator for everybody. It is what a
	// data source needs, which changes nothing: managing a user is Auth.
	UserRead Feature = "user_read"
	Roles    Feature = "roles"
	// RolePermissionParts is a permission, of a role or of a single user,
	// for the parts of an object, each as a type of its own: the runs,
	// traces, assessments, logged models and review queues of an
	// experiment, and the versions of a registered model, a prompt, a scorer
	// and an MCP server. An older server answers each of those types as one
	// it does not know.
	RolePermissionParts Feature = "role_permission_parts"
	// RolePermissionDeny is the permission, of a role or of a single user,
	// that takes away what another permission gives. An older server
	// answers the word as one it does not know.
	RolePermissionDeny Feature = "role_permission_deny"
)

// Requirement is one row of the table: what a feature needs from the server.
type Requirement struct {
	Feature Feature
	// Label names the feature in a sentence and in the guide.
	Label string
	// Since is the first MLflow release with the API. Zero means that the
	// API is older than every release the provider accepts.
	Since Version
	// SQLStore: the backend store must be a database.
	SQLStore bool
	// GatewayEnabled: the server must not have switched the AI Gateway off.
	GatewayEnabled bool
	// WorkspacesEnabled: the server must run with workspaces.
	WorkspacesEnabled bool
	// AuthApp: the server must run the basic-auth app.
	AuthApp bool
	// Admin: where the auth app runs, the provider's user must be an
	// administrator.
	Admin bool
	// NotManaged: the provider has no resource for these objects. Their row
	// is here for what it says about servers, and the guide leaves it out: a
	// page that names an object promises that it can be managed.
	NotManaged bool
}

var table = []Requirement{
	{Feature: Tracking, Label: "Experiments"},
	{Feature: Registry, Label: "Registered models and aliases", Since: Version{Major: 2, Minor: 3}, SQLStore: true},
	{Feature: Webhooks, Label: "Webhooks", Since: Version{Major: 3, Minor: 3}, SQLStore: true, Admin: true},
	{
		Feature: WebhookClearing, Label: "Removing the description or the secret of a webhook in place",
		Since: Version{Major: 3, Minor: 16}, SQLStore: true, Admin: true,
	},
	{
		Feature: Gateway, Label: "AI Gateway secrets, model definitions and endpoints",
		Since: Version{Major: 3, Minor: 8}, SQLStore: true, GatewayEnabled: true,
	},
	{
		Feature: GatewaySecretClearing, Label: "Removing the auth_config of a gateway secret in place",
		Since: Version{Major: 3, Minor: 17}, SQLStore: true, GatewayEnabled: true,
	},
	{
		Feature: GatewayBudgets, Label: "AI Gateway budget policies",
		Since: Version{Major: 3, Minor: 11, Patch: 1}, SQLStore: true, GatewayEnabled: true, Admin: true,
	},
	{
		Feature: GatewayBudgetEndpointScope, Label: "AI Gateway budget policies for one endpoint",
		Since: Version{Major: 3, Minor: 15}, SQLStore: true, GatewayEnabled: true, Admin: true,
	},
	{
		Feature: GatewayBudgetUserScope, Label: "AI Gateway budget policies for one user",
		Since: Version{Major: 3, Minor: 16}, SQLStore: true, GatewayEnabled: true, AuthApp: true, Admin: true,
	},
	{Feature: Workspaces, Label: "Workspaces", Since: Version{Major: 3, Minor: 10}, WorkspacesEnabled: true},
	{
		Feature: WorkspaceWrites, Label: "Creating, changing and deleting workspaces",
		Since: Version{Major: 3, Minor: 10}, WorkspacesEnabled: true, Admin: true,
	},
	{
		Feature: WorkspaceDoubleHyphen, Label: "Workspace names with two hyphens in a row",
		Since: Version{Major: 3, Minor: 16}, WorkspacesEnabled: true, Admin: true,
	},
	{Feature: MCPServers, Label: "MCP servers", Since: Version{Major: 3, Minor: 15}, SQLStore: true, NotManaged: true},
	{Feature: Skills, Label: "Skills", Since: Version{Major: 3, Minor: 18}, SQLStore: true, NotManaged: true},
	// The users of the basic-auth app, which only an administrator manages.
	{Feature: Auth, Label: "Users", Since: Version{Major: 3, Minor: 13}, AuthApp: true, Admin: true},
	// No administrator is asked for: every user reads itself, and the
	// server says what it refuses.
	{Feature: UserRead, Label: "Reading a user", Since: Version{Major: 3, Minor: 13}, AuthApp: true},
	// No administrator is asked for: the app lets a user who may manage a
	// workspace manage its roles, give them to users and grant a single user
	// a permission there, and the server says what it refuses.
	{
		Feature: Roles, Label: "Roles, their permissions and assignments, and the permissions of single users",
		Since: Version{Major: 3, Minor: 13}, AuthApp: true,
	},
	{
		Feature: RolePermissionParts, Label: "Permissions for runs, traces and the other parts of an object",
		Since: Version{Major: 3, Minor: 17}, AuthApp: true,
	},
	{
		Feature: RolePermissionDeny, Label: "The permission DENY",
		Since: Version{Major: 3, Minor: 17}, AuthApp: true,
	},
}

// ModelGrantsChecked returns the first release whose basic-auth app refuses
// to rename a registered model while a permission of a role names exactly
// that model: seen on 3.18.0 and not on 3.17.0. The delete of such a model
// is refused one patch release later, seen on 3.18.1 and not on 3.18.0.
// Nothing the provider sends depends on either: it is what the pages and
// the tests say a server does.
func ModelGrantsChecked() (rename, remove Version) {
	return Version{Major: 3, Minor: 18}, Version{Major: 3, Minor: 18, Patch: 1}
}

// WorkspaceAccessChecked returns the first release whose basic-auth app
// checks who reads, changes or deletes a single workspace: seen on 3.16.0
// and not on 3.15.2, where every user may do all three to every workspace.
// It is no row of the table, because nothing the provider does depends on
// it: the provider holds every release to an administrator for a write. It
// is what the guide and the tests say a user who is not one is answered.
func WorkspaceAccessChecked() Version {
	return Version{Major: 3, Minor: 16}
}

// WorkspaceReadWithARole returns the first release whose basic-auth app
// lets a user who is not an administrator read a workspace it has a role
// in: seen on 3.18.0 and not on 3.17.0. From WorkspaceAccessChecked up to
// that release the app refuses the read of a single workspace to everybody
// but an administrator, the holders of its roles included; before, it lets
// everybody read. Like the other one it is no row of the table.
func WorkspaceReadWithARole() Version {
	return Version{Major: 3, Minor: 18}
}

// WorkspaceRootChecked returns the first release that refuses a workspace
// an artifact root which is neither a URI with a scheme of more than one
// letter nor an absolute path: read in the source of 3.16.1 and 3.17.0, and
// seen on 3.18.1 and not on 3.16.0. An older release stores a relative path
// as it is. It is no row of the table, because nothing the provider sends
// depends on it: the provider holds the root of every configuration to what
// the newest tested release takes. It is what a page and the tests say of a
// workspace that an older release was given such a root.
func WorkspaceRootChecked() Version {
	return Version{Major: 3, Minor: 17}
}

// WorkspaceQuestionRefused reports whether the basic-auth app of a release
// refuses a user who is not an administrator the question whether the server
// has a workspace, for a workspace that it has. MLflow 3.16.0 does, and no
// other release: it answers every question about its version to such a user
// with a refusal, seen there and neither on 3.15.2 nor on 3.16.1. A
// workspace that the server does not have is answered as missing by all of
// them, to every user. It is no row of the table, because the provider
// decides nothing from it: it asks, and says what an answer leaves open. It
// is what the tests expect of a lane of that release.
func WorkspaceQuestionRefused(release Version) bool {
	return release == Version{Major: 3, Minor: 16}
}

// Table returns every row, in the order the guide prints those it has.
func Table() []Requirement {
	return slices.Clone(table)
}

// Lookup returns the row of a feature.
func Lookup(feature Feature) (Requirement, bool) {
	index := slices.IndexFunc(table, func(row Requirement) bool { return row.Feature == feature })
	if index < 0 {
		return Requirement{}, false
	}
	return table[index], true
}

// Check returns nil when the server has everything the feature needs, and
// otherwise one sentence that names the first missing requirement and what
// the server reported instead.
func Check(info ServerInfo, feature Feature) error {
	row, ok := Lookup(feature)
	if !ok {
		return fmt.Errorf("%q is not a feature this provider knows", feature)
	}
	for _, unmet := range []struct {
		failed           bool
		needed, reported string
	}{
		{
			failed:   !info.Version.IsZero() && info.Version.Less(row.Since),
			needed:   "MLflow " + row.Since.String() + " or newer is needed",
			reported: info.Version.String(),
		},
		{
			failed:   row.SQLStore && info.StoreType != SQLStore,
			needed:   "a database as the backend store is needed",
			reported: storeTypeText(info.StoreType),
		},
		{
			failed:   row.GatewayEnabled && !info.GatewayEnabled,
			needed:   "the AI Gateway must be switched on, which is the setting " + GatewaySwitch + " of the server",
			reported: "it switched off",
		},
		{
			failed:   row.WorkspacesEnabled && !info.WorkspacesEnabled,
			needed:   "the server must run with workspaces",
			reported: "workspaces_enabled = false",
		},
		{
			failed:   row.AuthApp && !info.AuthEnabled,
			needed:   "the server must run the basic-auth app",
			reported: "no auth app",
		},
		{
			failed:   row.Admin && info.AuthEnabled && !info.IsAdmin,
			needed:   "the provider's user must be an administrator",
			reported: userText(info.CurrentUser),
		},
	} {
		if unmet.failed {
			return fmt.Errorf("%s: %s; this server reports %s", row.Label, unmet.needed, unmet.reported)
		}
	}
	return nil
}

// userText says who the server reported as the provider's user. A server
// that checks permissions and does not answer the question leaves the name
// empty: the provider then cannot tell who it is, and is taken for a user
// who is not an administrator.
func userText(username string) string {
	if username == "" {
		return "nothing about who the provider's user is"
	}
	return fmt.Sprintf("user %q without the admin flag", username)
}

func storeTypeText(storeType string) string {
	if storeType == "" {
		return "no store type"
	}
	return storeType
}
