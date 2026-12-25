package capability

import (
	"strings"
	"testing"
)

func TestParseVersion(t *testing.T) {
	t.Parallel()
	tests := []struct {
		text    string
		want    Version
		wantErr bool
	}{
		{text: "3.18.1", want: Version{3, 18, 1}},
		{text: "3.14.0", want: Version{3, 14, 0}},
		{text: "v3.15.2", want: Version{3, 15, 2}},
		{text: "3.19.0.dev0", want: Version{3, 19, 0}},
		{text: "3.19.0rc1", want: Version{3, 19, 0}},
		{text: "3.19.0+local", want: Version{3, 19, 0}},
		{text: "10.0.12", want: Version{10, 0, 12}},
		{text: "", wantErr: true},
		{text: "3.18", wantErr: true},
		{text: "3", wantErr: true},
		{text: "three.one.two", wantErr: true},
		{text: "<!doctype html>", wantErr: true},
		{text: "3.18.1 or so", wantErr: true},
		{text: " 3.18.1", wantErr: true},
		{text: "3.18.x", wantErr: true},
		{text: "99999999999999999999.1.1", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.text, func(t *testing.T) {
			t.Parallel()
			got, err := ParseVersion(tc.text)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ParseVersion(%q) error = %v, want an error: %t", tc.text, err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("ParseVersion(%q) = %+v, want %+v", tc.text, got, tc.want)
			}
		})
	}
}

func TestVersionOrder(t *testing.T) {
	t.Parallel()
	ascending := []Version{{}, {2, 22, 4}, {3, 2, 10}, {3, 10, 0}, {3, 10, 1}, {3, 14, 0}, {4, 0, 0}}
	for i, older := range ascending {
		for j, newer := range ascending {
			if got, want := older.Less(newer), i < j; got != want {
				t.Errorf("%+v.Less(%+v) = %t, want %t", older, newer, got, want)
			}
			if got, want := older.Compare(newer) == 0, i == j; got != want {
				t.Errorf("%+v.Compare(%+v) == 0 is %t, want %t", older, newer, got, want)
			}
		}
	}
}

func TestVersionString(t *testing.T) {
	t.Parallel()
	if got := (Version{3, 18, 1}).String(); got != "3.18.1" {
		t.Errorf("String() = %q, want 3.18.1", got)
	}
	if got := (Version{}).String(); got != "" {
		t.Errorf("String() of an unknown version = %q, want nothing", got)
	}
	if !(Version{}).IsZero() || (Version{0, 0, 1}).IsZero() {
		t.Error("IsZero must be true for the zero version only")
	}
}

func TestTestedVersions(t *testing.T) {
	t.Parallel()
	versions := Tested()
	if len(versions) == 0 {
		t.Fatal("the list of tested MLflow releases is empty")
	}
	for i := 1; i < len(versions); i++ {
		if !versions[i-1].Less(versions[i]) {
			t.Errorf("tested releases must ascend: %s stands before %s", versions[i-1], versions[i])
		}
	}
	if Oldest() != versions[0] || Newest() != versions[len(versions)-1] {
		t.Errorf("Oldest() = %s and Newest() = %s do not frame %v", Oldest(), Newest(), versions)
	}
	versions[0] = Version{}
	if Oldest().IsZero() {
		t.Error("Tested() must return a copy; changing it changed the table")
	}
}

// full is a server that meets every requirement of the table.
func full() ServerInfo {
	return ServerInfo{
		Version:           Newest(),
		StoreType:         SQLStore,
		WorkspacesEnabled: true,
		GatewayEnabled:    true,
		AuthEnabled:       true,
		CurrentUser:       "admin",
		IsAdmin:           true,
	}
}

func TestCheckPassesOnAServerWithEverything(t *testing.T) {
	t.Parallel()
	for _, row := range Table() {
		if err := Check(full(), row.Feature); err != nil {
			t.Errorf("Check(%s) on a server with everything: %v", row.Feature, err)
		}
	}
}

func TestCheck(t *testing.T) {
	t.Parallel()
	change := func(edit func(*ServerInfo)) ServerInfo {
		info := full()
		edit(&info)
		return info
	}
	noAuth := change(func(i *ServerInfo) { i.AuthEnabled, i.CurrentUser, i.IsAdmin = false, "", false })
	nonAdmin := change(func(i *ServerInfo) { i.CurrentUser, i.IsAdmin = "reader", false })
	fileStore := change(func(i *ServerInfo) { i.StoreType = "FileStore" })
	noStore := change(func(i *ServerInfo) { i.StoreType = "" })
	noGateway := change(func(i *ServerInfo) { i.GatewayEnabled = false })
	noWorkspaces := change(func(i *ServerInfo) { i.WorkspacesEnabled = false })
	at := func(version Version) ServerInfo { return change(func(i *ServerInfo) { i.Version = version }) }

	tests := []struct {
		name    string
		info    ServerInfo
		feature Feature
		want    string // empty: the check passes
	}{
		{name: "tracking needs nothing", info: ServerInfo{}, feature: Tracking},
		{name: "tracking on a file store", info: fileStore, feature: Tracking},
		{name: "tracking as a non-admin", info: nonAdmin, feature: Tracking},

		{
			name: "registry on a file store", info: fileStore, feature: Registry,
			want: "Registered models and aliases: a database as the backend store is needed; this server reports FileStore",
		},
		{
			name: "registry without a store type", info: noStore, feature: Registry,
			want: "Registered models and aliases: a database as the backend store is needed; this server reports no store type",
		},
		{name: "registry as a non-admin", info: nonAdmin, feature: Registry},
		{name: "registry without the auth app", info: noAuth, feature: Registry},
		{
			name: "registry before aliases", info: at(Version{2, 2, 9}), feature: Registry,
			want: "Registered models and aliases: MLflow 2.3.0 or newer is needed; this server reports 2.2.9",
		},

		{
			name: "webhooks as a non-admin", info: nonAdmin, feature: Webhooks,
			want: `Webhooks: the provider's user must be an administrator; this server reports user "reader" without the admin flag`,
		},
		{name: "webhooks without the auth app need no admin", info: noAuth, feature: Webhooks},
		{
			name: "webhooks on an old server", info: at(Version{3, 2, 4}), feature: Webhooks,
			want: "Webhooks: MLflow 3.3.0 or newer is needed; this server reports 3.2.4",
		},
		{name: "webhooks on the first release with them", info: at(Version{3, 3, 0}), feature: Webhooks},
		{
			name: "removing a webhook's secret on the last release that cannot", info: at(Version{3, 15, 2}), feature: WebhookClearing,
			want: "Removing the description or the secret of a webhook in place: MLflow 3.16.0 or newer is needed; this server reports 3.15.2",
		},
		{name: "removing a webhook's secret on the first release that can", info: at(Version{3, 16, 0}), feature: WebhookClearing},
		{
			name: "webhooks on a file store", info: fileStore, feature: Webhooks,
			want: "Webhooks: a database as the backend store is needed; this server reports FileStore",
		},

		{
			name: "gateway switched off", info: noGateway, feature: Gateway,
			want: "AI Gateway secrets, model definitions and endpoints: the AI Gateway must be switched on, which is the setting " +
				"MLFLOW_ENABLE_AI_GATEWAY of the server; this server reports it switched off",
		},
		{
			name: "gateway on a file store", info: fileStore, feature: Gateway,
			want: "AI Gateway secrets, model definitions and endpoints: a database as the backend store is needed; this server reports FileStore",
		},
		{
			name: "gateway on an old server", info: at(Version{3, 7, 9}), feature: Gateway,
			want: "AI Gateway secrets, model definitions and endpoints: MLflow 3.8.0 or newer is needed; this server reports 3.7.9",
		},
		{name: "gateway as a non-admin", info: nonAdmin, feature: Gateway},
		{
			name: "removing a secret's auth_config on the last release that cannot", info: at(Version{3, 16, 1}),
			feature: GatewaySecretClearing,
			want:    "Removing the auth_config of a gateway secret in place: MLflow 3.17.0 or newer is needed; this server reports 3.16.1",
		},
		{
			name: "removing a secret's auth_config on the first release that can", info: at(Version{3, 17, 0}),
			feature: GatewaySecretClearing,
		},

		{
			name: "budgets one patch too old", info: at(Version{3, 11, 0}), feature: GatewayBudgets,
			want: "AI Gateway budget policies: MLflow 3.11.1 or newer is needed; this server reports 3.11.0",
		},
		{name: "budgets on the first release with them", info: at(Version{3, 11, 1}), feature: GatewayBudgets},
		{
			name: "budgets with the gateway off", info: noGateway, feature: GatewayBudgets,
			want: "AI Gateway budget policies: the AI Gateway must be switched on, which is the setting " +
				"MLFLOW_ENABLE_AI_GATEWAY of the server; this server reports it switched off",
		},
		{
			name: "budgets as a non-admin", info: nonAdmin, feature: GatewayBudgets,
			want: `AI Gateway budget policies: the provider's user must be an administrator; this server reports user "reader" without the admin flag`,
		},
		{name: "budgets without the auth app need no admin", info: noAuth, feature: GatewayBudgets},
		{
			name: "a budget for an endpoint on the last release without that scope", info: at(Version{3, 14, 0}),
			feature: GatewayBudgetEndpointScope,
			want:    "AI Gateway budget policies for one endpoint: MLflow 3.15.0 or newer is needed; this server reports 3.14.0",
		},
		{name: "a budget for an endpoint on the first release with that scope", info: at(Version{3, 15, 0}), feature: GatewayBudgetEndpointScope},
		{name: "a budget for an endpoint needs no auth app", info: noAuth, feature: GatewayBudgetEndpointScope},
		{
			name: "a budget for a user on the last release without that scope", info: at(Version{3, 15, 2}),
			feature: GatewayBudgetUserScope,
			want:    "AI Gateway budget policies for one user: MLflow 3.16.0 or newer is needed; this server reports 3.15.2",
		},
		{name: "a budget for a user on the first release with that scope", info: at(Version{3, 16, 0}), feature: GatewayBudgetUserScope},
		{
			name: "a budget for a user without the auth app", info: noAuth, feature: GatewayBudgetUserScope,
			want: "AI Gateway budget policies for one user: the server must run the basic-auth app; this server reports no auth app",
		},

		{
			name: "workspaces not enabled", info: noWorkspaces, feature: Workspaces,
			want: "Workspaces: the server must run with workspaces; this server reports workspaces_enabled = false",
		},
		{
			name: "workspaces on an old server", info: at(Version{3, 9, 0}), feature: Workspaces,
			want: "Workspaces: MLflow 3.10.0 or newer is needed; this server reports 3.9.0",
		},
		{name: "workspaces without the auth app", info: noAuth, feature: Workspaces},
		// Reading a workspace is not kept for an administrator; every write is.
		{name: "reading a workspace as a non-admin", info: nonAdmin, feature: Workspaces},
		{
			name: "writing a workspace as a non-admin", info: nonAdmin, feature: WorkspaceWrites,
			want: `Creating, changing and deleting workspaces: the provider's user must be an administrator; this server ` +
				`reports user "reader" without the admin flag`,
		},
		{name: "writing a workspace without the auth app", info: noAuth, feature: WorkspaceWrites},
		{
			name: "writing a workspace on a server without workspaces", info: noWorkspaces, feature: WorkspaceWrites,
			want: "Creating, changing and deleting workspaces: the server must run with workspaces; this server reports " +
				"workspaces_enabled = false",
		},
		{
			name: "two hyphens in a row before the release that takes them", info: at(Version{3, 15, 2}),
			feature: WorkspaceDoubleHyphen,
			want:    "Workspace names with two hyphens in a row: MLflow 3.16.0 or newer is needed; this server reports 3.15.2",
		},
		{name: "two hyphens in a row on the first release that takes them", info: at(Version{3, 16, 0}), feature: WorkspaceDoubleHyphen},
		// Left to a server that does not tell its release.
		{name: "two hyphens in a row on a server of an unknown release", info: at(Version{}), feature: WorkspaceDoubleHyphen},
		// What a workspace keeps besides: asked for from the release that
		// has the routes.
		{
			name: "MCP servers before the release that has them", info: at(Version{3, 14, 0}), feature: MCPServers,
			want: "MCP servers: MLflow 3.15.0 or newer is needed; this server reports 3.14.0",
		},
		{name: "MCP servers on the first release that has them", info: at(Version{3, 15, 0}), feature: MCPServers},
		{
			name: "skills before the release that has them", info: at(Version{3, 17, 2}), feature: Skills,
			want: "Skills: MLflow 3.18.0 or newer is needed; this server reports 3.17.2",
		},
		{name: "skills on the first release that has them", info: at(Version{3, 18, 0}), feature: Skills},

		{
			name: "auth without the auth app", info: noAuth, feature: Auth,
			want: "Users: the server must run the basic-auth app; this server reports no auth app",
		},
		{
			name: "auth as a non-admin", info: nonAdmin, feature: Auth,
			want: `Users: the provider's user must be an administrator; this server reports user "reader" without the admin flag`,
		},
		{
			// An auth app that does not say who the provider's user is: the
			// provider cannot tell, and is no administrator to itself.
			name: "auth for a user the server does not name", feature: Auth,
			info: change(func(i *ServerInfo) { i.CurrentUser, i.IsAdmin = "", false }),
			want: "Users: the provider's user must be an administrator; this server reports nothing about who the " +
				"provider's user is",
		},
		{
			name: "auth on an old server", info: at(Version{3, 12, 0}), feature: Auth,
			want: "Users: MLflow 3.13.0 or newer is needed; this server reports 3.12.0",
		},

		// A user reads itself, so the read of a user asks for the app and for
		// no administrator.
		{name: "reading a user as a non-admin", info: nonAdmin, feature: UserRead},
		{
			name: "reading a user without the auth app", info: noAuth, feature: UserRead,
			want: "Reading a user: the server must run the basic-auth app; this server reports no auth app",
		},

		// Roles are for whoever the server lets, so no administrator is
		// asked for.
		{name: "roles as a non-admin", info: nonAdmin, feature: Roles},
		{
			name: "roles without the auth app", info: noAuth, feature: Roles,
			want: "Roles, their permissions and assignments, and the permissions of single users: the server must run the basic-auth app; this server reports no auth app",
		},
		{
			name: "DENY before the release that has it", info: at(Version{3, 16, 1}), feature: RolePermissionDeny,
			want: "The permission DENY: MLflow 3.17.0 or newer is needed; this server reports 3.16.1",
		},
		{name: "DENY on the first release that has it", info: at(Version{3, 17, 0}), feature: RolePermissionDeny},
		{name: "DENY for a server that does not tell its release", info: at(Version{}), feature: RolePermissionDeny},

		{
			name: "an unknown version passes the version requirement", info: at(Version{}), feature: Auth,
		},
		{
			name: "an unknown version does not hide the other requirements",
			info: change(func(i *ServerInfo) { i.Version, i.WorkspacesEnabled = Version{}, false }), feature: Workspaces,
			want: "Workspaces: the server must run with workspaces; this server reports workspaces_enabled = false",
		},
		{
			name: "the version is named before anything else that is missing",
			info: ServerInfo{Version: Version{3, 0, 0}}, feature: Auth,
			want: "Users: MLflow 3.13.0 or newer is needed; this server reports 3.0.0",
		},
		{
			name: "a feature that is not in the table", info: full(), feature: Feature("prompts"),
			want: `"prompts" is not a feature this provider knows`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := Check(tc.info, tc.feature)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("Check() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Check() = nil, want %q", tc.want)
			}
			if err.Error() != tc.want {
				t.Errorf("Check() = %q\nwant      %q", err.Error(), tc.want)
			}
		})
	}
}

func TestTableRows(t *testing.T) {
	t.Parallel()
	want := []Feature{
		Tracking, Registry, Webhooks, WebhookClearing, Gateway, GatewaySecretClearing, GatewayBudgets,
		GatewayBudgetEndpointScope, GatewayBudgetUserScope, Workspaces, WorkspaceWrites, WorkspaceDoubleHyphen,
		MCPServers, Skills, Auth, UserRead, Roles, RolePermissionParts, RolePermissionDeny,
	}
	rows := Table()
	if len(rows) != len(want) {
		t.Fatalf("the table has %d rows, want %d", len(rows), len(want))
	}
	for i, row := range rows {
		if row.Feature != want[i] {
			t.Errorf("row %d is %q, want %q", i, row.Feature, want[i])
		}
		if row.Label == "" {
			t.Errorf("row %q has no label", row.Feature)
		}
		if found, ok := Lookup(row.Feature); !ok || found != row {
			t.Errorf("Lookup(%q) = %+v, %t; want the row", row.Feature, found, ok)
		}
	}
	if _, ok := Lookup("prompts"); ok {
		t.Error(`Lookup("prompts") found a row`)
	}
}

func TestGuide(t *testing.T) {
	t.Parallel()
	guide := Guide()
	for _, version := range Tested() {
		if !strings.Contains(guide, "- MLflow "+version.String()+"\n") {
			t.Errorf("the guide does not list the tested release %s", version)
		}
	}
	for _, want := range []string{
		"The provider needs MLflow " + Oldest().String() + " or newer.",
		"| Terraform | " + OldestTerraform + " |",
		"| OpenTofu | " + OldestOpenTofu + " |",
		"| Experiments | every supported release | nothing more |",
		"| Registered models and aliases | every supported release | a database as the backend store |",
		"| Webhooks | every supported release | a database as the backend store; " +
			"an administrator as the provider's user where the basic-auth app runs |",
		"| Removing the description or the secret of a webhook in place | 3.16.0 or newer | a database as the backend store; " +
			"an administrator as the provider's user where the basic-auth app runs |",
		"| AI Gateway secrets, model definitions and endpoints | every supported release | a database as the backend store; " +
			"the AI Gateway switched on |",
		"| Removing the auth_config of a gateway secret in place | 3.17.0 or newer | a database as the backend store; " +
			"the AI Gateway switched on |",
		"| AI Gateway budget policies | every supported release | a database as the backend store; " +
			"the AI Gateway switched on; an administrator as the provider's user where the basic-auth app runs |",
		"| AI Gateway budget policies for one endpoint | 3.15.0 or newer | a database as the backend store; " +
			"the AI Gateway switched on; an administrator as the provider's user where the basic-auth app runs |",
		"| AI Gateway budget policies for one user | 3.16.0 or newer | a database as the backend store; " +
			"the AI Gateway switched on; the basic-auth app, with an administrator as the provider's user |",
		"| Workspaces | every supported release | workspaces switched on |",
		"| Creating, changing and deleting workspaces | every supported release | workspaces switched on; " +
			"an administrator as the provider's user where the basic-auth app runs |",
		"| Workspace names with two hyphens in a row | 3.16.0 or newer | workspaces switched on; " +
			"an administrator as the provider's user where the basic-auth app runs |",
		"| Users | every supported release | the basic-auth app, with an administrator as the provider's user |",
		"| Reading a user | every supported release | the basic-auth app |",
		"The row about reading a user is for the\n[`mlflow_user`](../data-sources/user.md) data source",
		"Webhooks and budget policies need an administrator on both",
		"A workspace itself is created, changed and deleted by an administrator alone.",
		"unless the server was started with\n`MLFLOW_ENABLE_AI_GATEWAY=false`.",
		"MLflow " + Newest().String() + " holds gateway secrets to this as well",
		"**A server newer than " + Newest().String() + "** is used as if it were " + Newest().String() + ":",
	} {
		if !strings.Contains(guide, want) {
			t.Errorf("the guide lacks the line %q", want)
		}
	}
	// A guide that lists what the provider does not manage sends its reader
	// looking for a resource that is not there.
	for _, row := range Table() {
		if listed := strings.Contains(guide, "| "+row.Label+" |"); listed == row.NotManaged {
			t.Errorf("the guide lists %q: %t, and the provider manages it: %t", row.Label, listed, !row.NotManaged)
		}
	}
	if !strings.HasPrefix(guide, "---\npage_title: \"Compatibility\"\n") {
		t.Error("the guide must start with the front matter the registry reads")
	}
	if strings.Contains(guide, "{{") {
		t.Error("the guide goes through the docs generator's templates and must not contain {{")
	}
}

// One release refuses the question about a workspace to a user who is not an
// administrator. No tested release does: a lane of one of them expects the
// answer.
func TestWorkspaceQuestionRefused(t *testing.T) {
	for _, tc := range []struct {
		release Version
		want    bool
	}{
		{release: Version{Major: 3, Minor: 15, Patch: 2}},
		{release: Version{Major: 3, Minor: 16}, want: true},
		{release: Version{Major: 3, Minor: 16, Patch: 1}},
		{release: Version{Major: 3, Minor: 17}},
	} {
		if got := WorkspaceQuestionRefused(tc.release); got != tc.want {
			t.Errorf("WorkspaceQuestionRefused(%s) = %t, want %t", tc.release, got, tc.want)
		}
	}
	for _, release := range Tested() {
		if WorkspaceQuestionRefused(release) {
			t.Errorf("the tested release %s refuses the question about a workspace", release)
		}
	}
}
