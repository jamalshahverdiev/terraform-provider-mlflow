package provider_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

const workspacesType = "mlflow_workspaces"

// dataCheck is a state check of a data source: what the state has for it is
// handed to a function that asks the server through the second client.
type dataCheck struct {
	address string
	check   func(ctx context.Context, attributes map[string]any) []string
}

func (c dataCheck) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	attributes, err := attributesOf(req.State, c.address)
	if err != nil {
		resp.Error = err
		return
	}
	if problems := c.check(ctx, attributes); len(problems) > 0 {
		resp.Error = fmt.Errorf("%s:\n  %s", c.address, strings.Join(problems, "\n  "))
	}
}

// orNull is what a state has for a text of the server: null for none.
func orNull(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// differing collects what differs between two things, each rendered as a
// text.
type differing []string

func (d *differing) differ(what string, got, want any) {
	if fmt.Sprint(got) != fmt.Sprint(want) {
		*d = append(*d, fmt.Sprintf("%s: %v, want %v", what, got, want))
	}
}

// me is the user the provider of the site is, as the server names it.
func (s site) me(t *testing.T) string {
	t.Helper()
	info, err := s.owner.Server(t.Context())
	do(t, "ask the server who the provider's user is", err)
	return info.CurrentUser
}

// roleDataBlock renders the lookup of a role in the workspace of the site.
func (s site) roleDataBlock(label, name string) string {
	return s.dataBlock(roleType, label, fmt.Sprintf("name = %q", name))
}

// lookedUpRole is what a test expects the data source to say of a role.
type lookedUpRole struct {
	name, description string
	// permissions is what the role lets, each as permissionText renders it,
	// in the order the data source promises: by the type, then the pattern.
	permissions []string
}

func permissionText(permission, resourceType, pattern any) string {
	return fmt.Sprintf("%v on %v %v", permission, resourceType, pattern)
}

// roleDataIs is a state check with two halves. The server, asked through
// the second client for the role under the id of the state, has to hold what
// the test expects; and the state has to say what the server says, each
// permission under the id the server has for it.
func (s site) roleDataIs(address string, want lookedUpRole) statecheck.StateCheck {
	return dataCheck{address: address, check: func(ctx context.Context, attributes map[string]any) []string {
		id, err := numberOf(attributes["id"])
		if err != nil {
			return []string{"the id of the state: " + err.Error()}
		}
		onServer, err := s.admin.GetRole(ctx, id)
		if err != nil {
			return []string{fmt.Sprintf("the server does not return the role %d of the state: %v", id, err)}
		}
		var problems differing
		// The server against what the test expects.
		problems.differ("name on the server", onServer.Name, want.name)
		problems.differ("workspace on the server", onServer.Workspace, s.workspace)
		problems.differ("description on the server", onServer.Description, want.description)
		ids := map[string]int64{}
		for _, permission := range onServer.Permissions {
			ids[permissionText(permission.Permission, permission.ResourceType, permission.ResourcePattern)] = int64(permission.ID)
		}
		problems.differ("the number of permissions on the server", len(ids), len(want.permissions))
		// The state against the server, and its order against the promise.
		problems.differ("name in the state", attributes["name"], onServer.Name)
		problems.differ("workspace in the state", attributes["workspace"], onServer.Workspace)
		problems.differ("description in the state", attributes["description"], orNull(onServer.Description))
		listed, isList := attributes["permissions"].([]any)
		if !isList {
			return append(problems, fmt.Sprintf("permissions in the state is %v, want a list, also for a role that has none",
				attributes["permissions"]))
		}
		got := make([]string, 0, len(listed))
		for _, entry := range listed {
			permission, _ := entry.(map[string]any)
			text := permissionText(permission["permission"], permission["resource_type"], permission["resource_pattern"])
			got = append(got, text)
			problems.differ("the id of "+text+" in the state", permission["id"], ids[text])
		}
		problems.differ("permissions in the state", got, want.permissions)
		return problems
	}}
}

// madeRoleWith creates a role with a description and permissions behind
// Terraform's back, as the administrator, in the workspace of the site. The
// permissions are added in the order given, each as a type, a pattern and a
// permission.
func (s site) madeRoleWith(t *testing.T, description string, permissions ...[3]string) client.Role {
	t.Helper()
	name := s.roleName(t)
	role, err := s.admin.CreateRole(t.Context(), client.RoleSettings{Name: name, Workspace: s.workspace, Description: description})
	do(t, "create a role behind Terraform's back", err)
	for _, permission := range permissions {
		_, err := s.admin.AddRolePermission(t.Context(), role.ID, permission[0], permission[1], permission[2])
		do(t, "give the role a permission", err)
	}
	return role
}

// A role is found by its workspace and its name by everybody the server
// shows the roles of a workspace: an administrator, a user who manages the
// workspace and a user with any other role in it. Everything the data source
// says is what the server holds: a role with a description and permissions,
// which are listed by their type and their pattern whatever order they were
// added in, a role with neither, and in a workspace that the server created
// the role it made for the members.
func TestAccRoleDataSource(t *testing.T) {
	t.Parallel()
	places := withRoles()
	places[acctest.AuthWS] = append(places[acctest.AuthWS], asMember()[acctest.AuthWS]...)
	inPlaces(t, places, func(t *testing.T, s site) {
		model := acctest.RandomName("model")
		full := s.madeRoleWith(t, "Looked up by its name.",
			[3]string{"registered_model", model, "READ"}, [3]string{"workspace", "*", "USE"},
			[3]string{"experiment", "*", "READ"}, [3]string{"registered_model", "*", "EDIT"})
		bare := s.madeRole(t, s.roleName(t))
		config := s.provider + s.roleDataBlock("full", full.Name) + s.roleDataBlock("bare", bare.Name)
		checks := []statecheck.StateCheck{
			s.roleDataIs("data.mlflow_role.full", lookedUpRole{
				name: full.Name, description: "Looked up by its name.",
				permissions: []string{
					"READ on experiment *", "EDIT on registered_model *", "READ on registered_model " + model, "USE on workspace *",
				},
			}),
			statecheck.ExpectKnownValue("data.mlflow_role.full", tfjsonpath.New("id"), knownvalue.Int64Exact(full.ID)),
			// Null and an empty list, which a configuration can count.
			s.roleDataIs("data.mlflow_role.bare", lookedUpRole{name: bare.Name, permissions: []string{}}),
			statecheck.ExpectKnownValue("data.mlflow_role.bare", tfjsonpath.New("description"), knownvalue.Null()),
			statecheck.ExpectKnownValue("data.mlflow_role.bare", tfjsonpath.New("permissions"), knownvalue.ListExact(nil)),
		}
		if s.named {
			// The role the server made with the workspace, which is what the
			// data source is for: nothing else tells its id.
			seeded := s.theRole(t, client.MemberRole)
			config += s.roleDataBlock("member", client.MemberRole)
			checks = append(checks,
				s.roleDataIs("data.mlflow_role.member", lookedUpRole{
					name: client.MemberRole, description: seeded.Description, permissions: []string{"USE on workspace *"},
				}),
				statecheck.ExpectKnownValue("data.mlflow_role.member", tfjsonpath.New("id"), knownvalue.Int64Exact(seeded.ID)),
			)
		}
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps:                    []resource.TestStep{{Config: config, ConfigStateChecks: checks}},
		})
		// As the server would have it, asked directly as the provider's user.
		if _, err := s.owner.ListRoles(t.Context(), s.workspace); err != nil {
			t.Errorf("the server refuses the provider's user the roles of the workspace %q: %v", s.workspace, err)
		}
	})
}

// A role that is not there is an error, and never an empty result: no role
// of that name in a workspace the server has, a workspace the server does not
// have, which an administrator is answered for with an empty list, and a
// name of the server's own roles, which is refused before anything is asked.
func TestAccRoleDataSource_notFound(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceWithRoles(), func(t *testing.T, s site) {
		nobody, nowhere := acctest.RandomName("role"), acctest.WorkspaceName()
		missing := fmt.Sprintf("data %q \"nowhere\" {\n  name      = %q\n  workspace = %q\n}\n", roleType, client.ManagerRole, nowhere)
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{
				{
					Config: s.provider + s.roleDataBlock("nobody", nobody) + missing,
					ExpectError: inAnyOrder(
						acctest.ErrorPattern(fmt.Sprintf("The MLflow server at %s has no role named %q in the workspace %q.",
							s.target.URL, nobody, s.workspace)).String(),
						acctest.ErrorPattern(fmt.Sprintf("The MLflow server at %s has no workspace %q, so it has no role named %q there.",
							s.target.URL, nowhere, client.ManagerRole)).String(),
					),
				},
				{
					Config: s.provider + s.roleDataBlock("own", client.DirectPermissionsPrefix+"1__"),
					ExpectError: acctest.ErrorPattern("is not read as a role. What it holds are `mlflow_user_permission` " +
						"resources"),
				},
			},
		})
		// The answer that the first error was made of.
		if roles, err := s.admin.ListRoles(t.Context(), nowhere); err != nil || len(roles) != 0 {
			t.Errorf("the server answers its administrator for the roles of a workspace it does not have with %+v, %v; "+
				"want no roles and no error", roles, err)
		}
	})
}

// What a user is told whom the server shows no roles. On a server with
// workspaces that is a user without a role in the workspace: the server
// refuses in the same words for a workspace it does not have, and the error
// says which of the two it is. On a server without workspaces it is a user
// without a role in the workspace "default".
func TestAccRoleDataSource_notShown(t *testing.T) {
	t.Parallel()
	inPlaces(t, map[acctest.Server][]place{
		acctest.Auth:   {{name: "non-admin", server: acctest.Auth, nonAdmin: true}},
		acctest.AuthWS: {{name: "no-role", server: acctest.AuthWS, ownWorkspace: true}},
	}, func(t *testing.T, s site) {
		const notShown = "The roles of the workspace are not shown to the provider's user"
		if !s.target.Server.HasWorkspaces() {
			held := s.madeRole(t, s.roleName(t))
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				Steps: []resource.TestStep{{
					Config: s.provider + s.roleDataBlock("held", held.Name),
					ExpectError: inAnyOrder(notShown, acctest.ErrorPattern(fmt.Sprintf("A server without workspaces keeps its roles "+
						"in the workspace %q, where the provider's user %q holds none.", client.DefaultWorkspace, s.me(t))).String()),
				}},
			})
			return
		}
		stranger, password := s.target.User(t)
		nowhere := acctest.WorkspaceName()
		missing := fmt.Sprintf("data %q \"nowhere\" {\n  name      = %q\n  workspace = %q\n}\n", roleType, client.ManagerRole, nowhere)
		// The question that tells the two apart is one that every release
		// but one answers to such a user. On that one the error has both
		// readings for a workspace that is there; one that is not there is
		// answered as missing by every release.
		thereAndNoRole := fmt.Sprintf("The server has the workspace %q, so the provider's user %q holds no role in it.",
			s.workspace, stranger)
		if capability.WorkspaceQuestionRefused(s.target.Declared.Version) {
			thereAndNoRole = fmt.Sprintf("So the server has no workspace %q, or the provider's user %q holds no role in it. The "+
				"provider asked the server which of the two it is, and that failed", s.workspace, stranger)
		}
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{{
				Config: s.target.ProviderConfigAs(stranger, password) + s.roleDataBlock("member", client.MemberRole) + missing,
				ExpectError: inAnyOrder(
					notShown,
					acctest.ErrorPattern(thereAndNoRole).String(),
					acctest.ErrorPattern(fmt.Sprintf("The MLflow server at %s has no workspace %q.", s.target.URL, nowhere)).String(),
				),
			}},
		})
		// As the server would have it: the same refusal for both.
		asStranger := s.as(t, stranger, password)
		for _, workspace := range []string{s.workspace, nowhere} {
			if _, err := asStranger.ListRoles(t.Context(), workspace); !client.IsPermissionDenied(err) {
				t.Errorf("the roles of the workspace %q, asked for as a user without a role: %s, want a refusal", workspace, said(err))
			}
		}
	})
}

// userDataBlock renders the lookup of a user.
func userDataBlock(label, username string) string {
	return fmt.Sprintf("data %q %q {\n  username = %q\n}\n", userType, label, username)
}

// userDataIs is a state check with two halves. The server, asked through
// the second client for the user the state names, has to say that it is an
// administrator or not, as the test expects; and the state has to say what
// the server says, and nothing of a password.
func (s site) userDataIs(address string, admin bool) statecheck.StateCheck {
	return dataCheck{address: address, check: func(ctx context.Context, attributes map[string]any) []string {
		name := fmt.Sprint(attributes["username"])
		onServer, err := s.admin.GetUser(ctx, name)
		if err != nil {
			return []string{fmt.Sprintf("the server does not return the user %q of the state: %v", name, err)}
		}
		var problems differing
		problems.differ("is_admin on the server", onServer.IsAdmin, admin)
		problems.differ("username in the state", attributes["username"], onServer.Username)
		problems.differ("id in the state", attributes["id"], int64(onServer.ID))
		problems.differ("is_admin in the state", attributes["is_admin"], onServer.IsAdmin)
		for attribute := range attributes {
			if !slices.Contains([]string{"id", "username", "is_admin"}, attribute) {
				problems = append(problems, "the state has the attribute "+attribute+", and the data source says nothing else of a user")
			}
		}
		return problems
	}}
}

// An administrator reads every user: one of the test, who is none, and the
// administrator of the server itself, which is a read and changes nothing.
func TestAccUserDataSource(t *testing.T) {
	t.Parallel()
	inPlaces(t, withUsers(), func(t *testing.T, s site) {
		name := s.userName(t)
		created, err := s.admin.CreateUser(t.Context(), name, acctest.RandomName("password"))
		do(t, "create a user behind Terraform's back", err)
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{{
				Config: s.provider + userDataBlock("this", name) + userDataBlock("administrator", acctest.AdminUsername),
				ConfigStateChecks: []statecheck.StateCheck{
					s.userDataIs("data.mlflow_user.this", false),
					statecheck.ExpectKnownValue("data.mlflow_user.this", tfjsonpath.New("id"), knownvalue.Int64Exact(int64(created.ID))),
					statecheck.ExpectKnownValue("data.mlflow_user.this", tfjsonpath.New("username"), knownvalue.StringExact(name)),
					s.userDataIs("data.mlflow_user.administrator", true),
				},
			}},
		})
	})
}

// A user that is not there is an error, and never an empty result.
func TestAccUserDataSource_notFound(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceWithUsers(), func(t *testing.T, s site) {
		nobody := acctest.RandomName("user")
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{{
				Config: s.provider + userDataBlock("nobody", nobody),
				ExpectError: acctest.ErrorPattern(fmt.Sprintf("The MLflow server at %s has no user named %q.",
					s.target.URL, nobody)),
			}},
		})
	})
}

// A user who is not an administrator reads itself, whatever it holds: with
// no role on a server without workspaces, and as a member and as the manager
// of a workspace on a server with them. Every other name is refused in the
// same words, whether a user has it or not, and the error says so.
func TestAccUserDataSource_ownUser(t *testing.T) {
	t.Parallel()
	inPlaces(t, map[acctest.Server][]place{
		acctest.Auth:   {{name: "non-admin", server: acctest.Auth, nonAdmin: true}},
		acctest.AuthWS: {asMember()[acctest.AuthWS][0], asManager()},
	}, func(t *testing.T, s site) {
		me := s.me(t)
		other, _ := s.madeUser(t)
		refusal := acctest.ErrorPattern(fmt.Sprintf("The server refuses this to the provider's user %q. MLflow's basic-auth app "+
			"shows every user to an administrator and every other user itself alone, and it refuses in the same words for a "+
			"user that does not exist.", me)).String()
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{
				{
					Config: s.provider + userDataBlock("me", me),
					ConfigStateChecks: []statecheck.StateCheck{
						s.userDataIs("data.mlflow_user.me", false),
						statecheck.ExpectKnownValue("data.mlflow_user.me", tfjsonpath.New("username"), knownvalue.StringExact(me)),
					},
				},
				{
					Config: s.provider + userDataBlock("other", other) + userDataBlock("nobody", acctest.RandomName("user")),
					ExpectError: inAnyOrder(
						acctest.ErrorPattern("with data.mlflow_user.other").String(),
						acctest.ErrorPattern("with data.mlflow_user.nobody").String(), refusal,
					),
				},
			},
		})
	})
}

// workspaceDataBlock renders the lookup of a workspace.
func workspaceDataBlock(label, name string) string {
	return fmt.Sprintf("data %q %q {\n  name = %q\n}\n", workspaceType, label, name)
}

// workspaceDataIs is a state check with two halves. The server, asked
// through the second client for the workspace the state names, has to hold
// what the test expects; and the state has to say what the server says, and
// nothing of a delete mode, which is a setting of the resource.
func (s site) workspaceDataIs(address string, want heldWorkspace) statecheck.StateCheck {
	return dataCheck{address: address, check: func(ctx context.Context, attributes map[string]any) []string {
		name := fmt.Sprint(attributes["name"])
		onServer, err := s.admin.GetWorkspace(ctx, name)
		if err != nil {
			return []string{fmt.Sprintf("the server does not return the workspace %q of the state: %v", name, err)}
		}
		var problems differing
		problems.differ("name on the server", onServer.Name, want.name)
		problems.differ("description on the server", onServer.Description, want.description)
		problems.differ("default_artifact_root on the server", onServer.DefaultArtifactRoot, want.root)
		problems.differ("description in the state", attributes["description"], orNull(onServer.Description))
		problems.differ("default_artifact_root in the state", attributes["default_artifact_root"], orNull(onServer.DefaultArtifactRoot))
		for attribute := range attributes {
			if !slices.Contains([]string{"name", "description", "default_artifact_root"}, attribute) {
				problems = append(problems, "the state has the attribute "+attribute+", and the data source says nothing else of a workspace")
			}
		}
		return problems
	}}
}

// listedWorkspace renders one workspace of a list for a comparison: its
// name, its description and its artifact root, with null for none.
func listedWorkspace(name, description, root any) string {
	return fmt.Sprintf("%v (description: %v, default_artifact_root: %v)", name, description, root)
}

// workspacesListed is the state check of the list of the workspaces. The
// names of the state have to be sorted, and each workspace the test expects
// has to be in the list as the server holds it, asked through the second
// client. Where the provider's user is no administrator the list has to be
// those workspaces and no other, which is also what the server lists for that
// user when it is asked directly.
func (s site) workspacesListed(t *testing.T, address string, exactly bool, names ...string) statecheck.StateCheck {
	return dataCheck{address: address, check: func(ctx context.Context, attributes map[string]any) []string {
		listed, isList := attributes["workspaces"].([]any)
		if !isList {
			return []string{fmt.Sprintf("workspaces in the state is %v, want a list", attributes["workspaces"])}
		}
		var problems differing
		got, gotNames := make([]string, 0, len(listed)), make([]string, 0, len(listed))
		for _, entry := range listed {
			workspace, _ := entry.(map[string]any)
			got = append(got, listedWorkspace(workspace["name"], workspace["description"], workspace["default_artifact_root"]))
			gotNames = append(gotNames, fmt.Sprint(workspace["name"]))
		}
		if !slices.IsSorted(gotNames) {
			problems = append(problems, fmt.Sprintf("the workspaces of the state are not sorted by name: %v", gotNames))
		}
		want := make([]string, 0, len(names))
		for _, name := range slices.Sorted(slices.Values(names)) {
			onServer, err := s.admin.GetWorkspace(ctx, name)
			if err != nil {
				return append(problems, fmt.Sprintf("the server does not return the workspace %q: %v", name, err))
			}
			held := listedWorkspace(onServer.Name, orNull(onServer.Description), orNull(onServer.DefaultArtifactRoot))
			want = append(want, held)
			if !slices.Contains(got, held) {
				problems = append(problems, fmt.Sprintf("the state does not list %s; it lists %v", held, got))
			}
		}
		if !exactly {
			return problems
		}
		problems.differ("the workspaces of the state", got, want)
		shown, err := s.owner.ListWorkspaces(ctx)
		if err != nil {
			return append(problems, "list the workspaces as the provider's user: "+err.Error())
		}
		direct := make([]string, 0, len(shown))
		for _, workspace := range shown {
			direct = append(direct, listedWorkspace(workspace.Name, orNull(workspace.Description), orNull(workspace.DefaultArtifactRoot)))
		}
		problems.differ("what the server lists for the provider's user "+s.me(t), direct, want)
		return problems
	}}
}

// A workspace is found by its name, and the list has the workspaces, for
// everybody the server shows them: all of them for an administrator, on
// SQLite and on PostgreSQL, and for a member and a manager the workspaces
// they were given a role in. One workspace has a description and an artifact
// root and one has neither, which is null in both data sources. The default
// workspace is read like any other, by an administrator: nobody else has a
// role there.
func TestAccWorkspaceDataSources(t *testing.T) {
	t.Parallel()
	places := withWorkspaces()
	places[acctest.AuthWS] = append(places[acctest.AuthWS], asMember()[acctest.AuthWS][0], asManager())
	inPlaces(t, places, func(t *testing.T, s site) {
		full := s.workspaceName(t)
		root := "s3://tfacc-artifacts/" + full
		_, err := s.admin.CreateWorkspace(t.Context(), client.WorkspaceSettings{
			Name: full, Description: "Looked up by its name.", DefaultArtifactRoot: root,
		})
		do(t, "create a workspace behind Terraform's back", err)
		// The workspace with nothing: the one of the site, where the
		// provider's user has its role, or one more for an administrator.
		bare := s.workspace
		if s.nonAdmin {
			s.memberOf(t, s.me(t), full)
		} else {
			bare = s.workspaceName(t)
			_, err := s.admin.CreateWorkspace(t.Context(), client.WorkspaceSettings{Name: bare})
			do(t, "create a workspace behind Terraform's back", err)
		}
		config := s.provider + workspaceDataBlock("full", full) + workspaceDataBlock("bare", bare) +
			fmt.Sprintf("data %q \"shown\" {}\n", workspacesType)
		checks := []statecheck.StateCheck{
			s.workspaceDataIs("data.mlflow_workspace.full", heldWorkspace{name: full, description: "Looked up by its name.", root: root}),
			s.workspaceDataIs("data.mlflow_workspace.bare", heldWorkspace{name: bare}),
			statecheck.ExpectKnownValue("data.mlflow_workspace.bare", tfjsonpath.New("description"), knownvalue.Null()),
			statecheck.ExpectKnownValue("data.mlflow_workspace.bare", tfjsonpath.New("default_artifact_root"), knownvalue.Null()),
		}
		if s.nonAdmin {
			checks = append(checks, s.workspacesListed(t, "data.mlflow_workspaces.shown", true, full, bare))
		} else {
			// The tests beside this one have workspaces of their own, which
			// an administrator is listed as well.
			defaults := s.theWorkspace(t, client.DefaultWorkspace)
			config += workspaceDataBlock("default", client.DefaultWorkspace)
			checks = append(checks,
				s.workspacesListed(t, "data.mlflow_workspaces.shown", false, full, bare, client.DefaultWorkspace),
				s.workspaceDataIs("data.mlflow_workspace.default", heldWorkspace{
					name: client.DefaultWorkspace, description: defaults.Description, root: defaults.DefaultArtifactRoot,
				}),
			)
		}
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps:                    []resource.TestStep{{Config: config, ConfigStateChecks: checks}},
		})
	})
}

// What a user is told whom the server shows no workspace: the list is empty,
// which is no error, and a workspace that is not in it is one, which says
// whether the server has the workspace. The server itself answers the read of
// a single workspace by such a user in another way on each side of the
// release that began to check who reads one, which is why the data source
// goes by the list. An administrator is listed every workspace, so one that
// is missing there does not exist.
func TestAccWorkspaceDataSources_notShown(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := place{server: acctest.AuthWS, ownWorkspace: true}.open(t, target)
	stranger, password := target.User(t)
	asStranger := target.ProviderConfigAs(stranger, password)
	nowhere := acctest.WorkspaceName()
	noSuch := acctest.ErrorPattern(fmt.Sprintf("The MLflow server at %s has no workspace named %q.", target.URL, nowhere)).String()
	// Whether a workspace that is not listed is there, the server tells such
	// a user on every release but one, where the error has both readings.
	notListed := fmt.Sprintf("The MLflow server at %s has a workspace named %q and does not list it for the provider's user %q.",
		target.URL, s.workspace, stranger)
	if capability.WorkspaceQuestionRefused(target.Declared.Version) {
		notListed = fmt.Sprintf("The MLflow server at %s lists no workspace named %q for the provider's user %q.",
			target.URL, s.workspace, stranger)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: asStranger + fmt.Sprintf("data %q \"shown\" {}\n", workspacesType),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("data.mlflow_workspaces.shown", tfjsonpath.New("workspaces"), knownvalue.ListExact(nil)),
				},
			},
			{
				Config:      asStranger + workspaceDataBlock("theirs", s.workspace) + workspaceDataBlock("nowhere", nowhere),
				ExpectError: inAnyOrder(acctest.ErrorPattern(notListed).String(), noSuch),
			},
			{
				Config:      s.provider + workspaceDataBlock("nowhere", nowhere),
				ExpectError: inAnyOrder("No such workspace", noSuch),
			},
		},
	})
	// As the server would have it, asked directly as that user.
	direct := s.as(t, stranger, password)
	if shown, err := direct.ListWorkspaces(t.Context()); err != nil || len(shown) != 0 {
		t.Errorf("the server lists %+v for a user without a role, %v; want no workspace and no error", shown, err)
	}
	checked := !target.Declared.Version.Less(capability.WorkspaceAccessChecked())
	if _, err := direct.GetWorkspace(t.Context(), s.workspace); client.IsPermissionDenied(err) != checked || (!checked && err != nil) {
		t.Errorf("the read of the workspace by a user without a role: %s; want it refused: %t, from MLflow %s on",
			said(err), checked, capability.WorkspaceAccessChecked())
	}
}

// What a server says that has not what the data sources need: one without
// the basic-auth app has neither users nor roles, and neither that one nor
// the one with the app runs with workspaces. Each is the sentence of the
// capability check, before anything is asked for.
func TestAccAccessDataSources_serverWithout(t *testing.T) {
	t.Parallel()
	const withoutWorkspaces = "Workspaces: the server must run with workspaces; this server reports workspaces_enabled = false"
	ofWorkspaces := workspaceDataBlock("this", client.DefaultWorkspace) + fmt.Sprintf("data %q \"shown\" {}\n", workspacesType)
	inPlaces(t, map[acctest.Server][]place{
		acctest.Plain: {{name: "plain", server: acctest.Plain}},
		acctest.Auth:  {{name: "admin", server: acctest.Auth}},
	}, func(t *testing.T, s site) {
		// Once for each of the two data sources of workspaces.
		sentence := acctest.ErrorPattern(withoutWorkspaces).String()
		config, sentences := s.provider+ofWorkspaces, []string{sentence, sentence}
		if !s.target.Server.HasAuth() {
			config += s.roleDataBlock("this", client.ManagerRole) + userDataBlock("this", "somebody")
			sentences = append(sentences,
				acctest.ErrorPattern("Roles, their permissions and assignments, and the permissions of single users: the server "+
					"must run the basic-auth app; this server reports no auth app").String(),
				acctest.ErrorPattern("Reading a user: the server must run the basic-auth app; this server reports no auth app").String(),
			)
		}
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps:                    []resource.TestStep{{Config: config, ExpectError: inAnyOrder(sentences...)}},
		})
	})
}

// The examples of the pages of mlflow_role, mlflow_user and mlflow_workspace
// have to work as they are printed there. They look up what another
// configuration made, which the test makes behind Terraform's back, under
// the fixed names of the pages: no other test has a workspace, a user or an
// experiment of these names.
func TestAccAccessDataSources_examples(t *testing.T) {
	var examples string
	for _, name := range []string{roleType, userType, workspaceType} {
		example, err := os.ReadFile("../../examples/data-sources/" + name + "/data-source.tf")
		if err != nil {
			t.Fatal(err)
		}
		examples += string(example)
	}
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := place{server: acctest.AuthWS}.open(t, target)
	const workspace, member, auditor, root = "pricing", "noor", "audit-bot", "s3://example-artifacts/pricing"
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		if err := acctest.RemoveWorkspace(cleanup, s.admin, workspace); err != nil {
			t.Errorf("delete the workspace %q: %v", workspace, err)
		}
	})
	_, err := s.admin.CreateWorkspace(t.Context(), client.WorkspaceSettings{Name: workspace, DefaultArtifactRoot: root})
	do(t, "create the workspace of the examples", err)
	for _, username := range []string{member, auditor} {
		s.deletedAfterwards(t, username)
		_, err := s.admin.CreateUser(t.Context(), username, acctest.RandomName("password"))
		do(t, "create a user of the examples", err)
	}
	inWorkspace := s
	inWorkspace.workspace = workspace

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.holdsNothing(member, auditor),
		Steps: []resource.TestStep{{
			Config: s.provider + examples,
			ConfigStateChecks: []statecheck.StateCheck{
				inWorkspace.assignmentIs("mlflow_role_assignment.noor_member", member),
				statecheck.ExpectKnownOutputValue("member_permissions",
					knownvalue.ListExact([]knownvalue.Check{knownvalue.StringExact("USE on workspace *")})),
				statecheck.ExpectKnownOutputValue("auditor_is_admin", knownvalue.Bool(false)),
				statecheck.ExpectKnownOutputValue("pricing_artifact_root", knownvalue.StringExact(root)),
			},
			Check: func(state *terraform.State) error {
				claims := state.RootModule().Resources["mlflow_experiment.claims"].Primary.ID
				if granted, found, err := s.grantOf(t.Context(), auditor, "experiment", claims); err != nil || !found ||
					granted.Permission != "READ" {
					return fmt.Errorf("the user of the example holds %+v for the experiment %s, found %t, %s; want READ",
						granted, claims, found, said(err))
				}
				elasticity, err := s.admin.InWorkspace(workspace).GetExperimentByName(t.Context(), "price-elasticity")
				if err != nil || elasticity.Workspace != workspace {
					return fmt.Errorf("the experiment of the example in the workspace it looked up: %+v, %s", elasticity, said(err))
				}
				return nil
			},
		}},
	})
}

// The example of the page of mlflow_workspaces has to work as it is printed
// there: one experiment in each workspace the server shows. The provider is
// a user who is not an administrator, with a role in two workspaces of the
// test, so that the list is those two and no workspace of a test beside this
// one gets an experiment. The CLI runs it itself: the steps of the framework
// do not read a state whose resources have a for_each.
func TestAccWorkspacesDataSource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/data-sources/" + workspacesType + "/data-source.tf")
	if err != nil {
		t.Fatal(err)
	}
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := asMember()[acctest.AuthWS][0].open(t, target)
	second := target.Workspace(t)
	s.memberOf(t, s.me(t), second)
	names := slices.Sorted(slices.Values([]string{s.workspace, second}))
	sandboxes := func(wanted string) {
		t.Helper()
		for _, workspace := range names {
			experiments, err := s.admin.InWorkspace(workspace).SearchExperiments(t.Context())
			do(t, "list the experiments of the workspace "+workspace, err)
			found := make([]string, 0, len(experiments))
			for _, experiment := range experiments {
				found = append(found, experiment.Name+" ("+experiment.LifecycleStage+")")
			}
			if len(found) != 1 || !strings.HasPrefix(found[0], "sandbox") || !strings.HasSuffix(found[0], "("+wanted+")") {
				t.Errorf("the workspace %q has the experiments %v, want the one of the example, %s", workspace, found, wanted)
			}
		}
	}
	// What the server lists for the provider's user, asked directly.
	shown, err := s.owner.ListWorkspaces(t.Context())
	do(t, "list the workspaces as the provider's user", err)
	listed := make([]string, 0, len(shown))
	for _, workspace := range shown {
		listed = append(listed, workspace.Name)
	}
	if !slices.Equal(listed, names) {
		t.Fatalf("the server lists the workspaces %v for the provider's user, want the two of the test, %v", listed, names)
	}

	cli := acctest.NewCLI(t, s.provider+string(example))
	prints(t, cli.Run(t, "apply", "-no-color", "-auto-approve"), "Resources: 2 added, 0 changed, 0 destroyed.")
	want := fmt.Sprintf("[%q,%q]", names[0], names[1])
	if got := strings.TrimSpace(cli.Run(t, "output", "-json", "workspace_names")); got != want {
		t.Errorf("the output of the example is %s, want %s", got, want)
	}
	sandboxes(client.StageActive)
	plansNothing(t, cli)
	prints(t, cli.Run(t, "destroy", "-no-color", "-auto-approve"), "Resources: 2 destroyed.")
	sandboxes(client.StageDeleted)
}
