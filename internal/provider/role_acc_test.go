package provider_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

const (
	roleType              = "mlflow_role"
	rolePermissionType    = "mlflow_role_permission"
	roleAddress           = "mlflow_role.this"
	rolePermissionAddress = "mlflow_role_permission.this"
)

// withRoles returns the places a role and its permissions can be managed
// in: the two servers that run the basic-auth app on SQLite. On the one
// without workspaces every role is in the workspace "default". On the one
// with them a role is managed in the default workspace and in a workspace
// of the test's own, there by the administrator and by a user who is none
// and holds the role with which the server lets a user manage a workspace.
func withRoles() map[acctest.Server][]place {
	return map[acctest.Server][]place{
		acctest.Auth: {{name: "admin", server: acctest.Auth}},
		acctest.AuthWS: {
			{name: "default-workspace", server: acctest.AuthWS},
			{name: "own-workspace", server: acctest.AuthWS, ownWorkspace: true},
			asManager(),
		},
	}
}

// asManager is the place of a user who is not an administrator and may
// manage a workspace of the test's own. The server refuses such a user to
// read a role that does not exist, so what ends with "it is gone"
// elsewhere ends with a refusal there.
func asManager() place {
	return place{name: "manager", server: acctest.AuthWS, nonAdmin: true, manager: true, ownWorkspace: true}
}

// asAdministratorOfRoles is withRoles without that user: for a test whose
// steps end with a role that is gone.
func asAdministratorOfRoles() map[acctest.Server][]place {
	places := withRoles()
	for server, onServer := range places {
		places[server] = slices.DeleteFunc(onServer, func(where place) bool { return where.nonAdmin })
	}
	return places
}

// onePlaceWithRoles is one place of withRoles, for a test of what the
// provider does and no place decides: the server with workspaces, where a
// role is in a workspace of the test's own.
func onePlaceWithRoles() map[acctest.Server][]place {
	return map[acctest.Server][]place{
		acctest.AuthWS: {{name: "own-workspace", server: acctest.AuthWS, ownWorkspace: true}},
	}
}

// roleName returns a name for a role of the test in the workspace of the
// site. Whatever the test leaves of a role of that name there is deleted
// when it is over: the servers have to serve the next run, and the default
// workspace is not removed with the test.
func (s site) roleName(t *testing.T) string {
	t.Helper()
	name := acctest.RandomName("role")
	s.rolesDeletedAfterwards(t, s.workspace, name)
	return name
}

// rolesDeletedAfterwards deletes the roles of a workspace that have one of
// the names when the test is over, and is content with a workspace and
// with roles that are gone.
func (s site) rolesDeletedAfterwards(t *testing.T, workspace string, names ...string) {
	t.Helper()
	// The context of the test is cancelled before the cleanup runs.
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		roles, err := s.admin.ListRoles(cleanup, workspace)
		if err != nil {
			t.Errorf("list the roles of the workspace %q on %q: %v", workspace, s.target.Server, err)
			return
		}
		for _, role := range roles {
			if !slices.Contains(names, role.Name) {
				continue
			}
			if err := s.admin.DeleteRole(cleanup, role.ID); err != nil && !client.IsNotFound(err) {
				t.Errorf("delete the role %q on %q: %v", role.Name, s.target.Server, err)
			}
		}
	})
}

// roleBlock renders the role of a configuration, in the workspace of the
// site.
func (s site) roleBlock(name string, more ...string) string {
	return block(roleType, "this", s.lines(name, more...)...)
}

// permissionBlock renders one permission of the role of a configuration.
// The pattern is an expression: a text in quotes, or a reference.
func permissionBlock(label, resourceType, pattern, permission string, more ...string) string {
	lines := make([]string, 0, 4+len(more))
	lines = append(lines,
		"role_id = "+roleAddress+".id",
		fmt.Sprintf("resource_type = %q", resourceType),
		"resource_pattern = "+pattern,
		fmt.Sprintf("permission = %q", permission),
	)
	return block(rolePermissionType, label, append(lines, more...)...)
}

// quote writes a text as HCL writes one.
func quote(text string) string {
	return fmt.Sprintf("%q", text)
}

// heldRole is what a test expects the server to hold for a role.
type heldRole struct {
	name string
	// description is empty for a role that has none.
	description string
}

// roleIs is a state check with two halves. The server, asked through the
// second client for the role of the state, has to hold what the test
// expects; and the state has to say what the server says.
func (s site) roleIs(address string, want heldRole) statecheck.StateCheck {
	return roleIs{site: s, address: address, want: want}
}

type roleIs struct {
	site    site
	address string
	want    heldRole
}

func (c roleIs) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	resp.Error = c.check(ctx, req.State)
}

func (c roleIs) check(ctx context.Context, state *tfjson.State) error {
	attributes, err := attributesOf(state, c.address)
	if err != nil {
		return err
	}
	id, err := numberOf(attributes["id"])
	if err != nil {
		return fmt.Errorf("%s: the id of the state: %w", c.address, err)
	}
	onServer, err := c.site.admin.GetRole(ctx, id)
	if err != nil {
		return fmt.Errorf("%s: the server does not return the role %d of the state: %w", c.address, id, err)
	}
	var problems []string
	differ := func(what string, got, want any) {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			problems = append(problems, fmt.Sprintf("%s: %v, want %v", what, got, want))
		}
	}
	// The server against what the test expects.
	differ("name on the server", onServer.Name, c.want.name)
	differ("workspace on the server", onServer.Workspace, c.site.workspace)
	differ("description on the server", onServer.Description, c.want.description)
	// The state against the server. A role without a description, or with
	// an empty one, has none in the state.
	differ("name in the state", attributes["name"], onServer.Name)
	differ("workspace in the state", attributes["workspace"], onServer.Workspace)
	var description any
	if onServer.Description != "" {
		description = onServer.Description
	}
	differ("description in the state", attributes["description"], description)
	if len(problems) > 0 {
		return fmt.Errorf("%s:\n  %s", c.address, strings.Join(problems, "\n  "))
	}
	return nil
}

// numberOf reads a number of a state, which the JSON of a state holds as a
// number of its own type.
func numberOf(value any) (int64, error) {
	var number int64
	if _, err := fmt.Sscan(fmt.Sprint(value), &number); err != nil {
		return 0, fmt.Errorf("%v is no number", value)
	}
	return number, nil
}

// heldPermission is what a test expects a role to hold for a type and a
// pattern.
type heldPermission struct {
	resourceType, pattern, permission string
}

// permissionIs is roleIs for a permission: the role of the state, read
// through the second client, has the permission of the state under its id,
// with what the test expects; and the state says what the server says, the
// workspace of the role included.
func (s site) permissionIs(address string, want heldPermission) statecheck.StateCheck {
	return permissionIs{site: s, address: address, want: want}
}

type permissionIs struct {
	site    site
	address string
	want    heldPermission
}

func (c permissionIs) CheckState(
	ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse,
) {
	resp.Error = c.check(ctx, req.State)
}

func (c permissionIs) check(ctx context.Context, state *tfjson.State) error {
	attributes, err := attributesOf(state, c.address)
	if err != nil {
		return err
	}
	roleID, err := numberOf(attributes["role_id"])
	if err != nil {
		return fmt.Errorf("%s: the role_id of the state: %w", c.address, err)
	}
	id, err := numberOf(attributes["id"])
	if err != nil {
		return fmt.Errorf("%s: the id of the state: %w", c.address, err)
	}
	role, err := c.site.admin.GetRole(ctx, roleID)
	if err != nil {
		return fmt.Errorf("%s: the server does not return the role %d of the state: %w", c.address, roleID, err)
	}
	index := slices.IndexFunc(role.Permissions, func(permission client.RolePermission) bool {
		return int64(permission.ID) == id
	})
	if index < 0 {
		return fmt.Errorf("%s: the role %q has no permission with the id %d of the state: %+v",
			c.address, role.Name, id, role.Permissions)
	}
	onServer := role.Permissions[index]
	var problems []string
	differ := func(what string, got, want any) {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			problems = append(problems, fmt.Sprintf("%s: %v, want %v", what, got, want))
		}
	}
	differ("resource_type on the server", onServer.ResourceType, c.want.resourceType)
	differ("resource_pattern on the server", onServer.ResourcePattern, c.want.pattern)
	differ("permission on the server", onServer.Permission, c.want.permission)
	differ("resource_type in the state", attributes["resource_type"], onServer.ResourceType)
	differ("resource_pattern in the state", attributes["resource_pattern"], onServer.ResourcePattern)
	differ("permission in the state", attributes["permission"], onServer.Permission)
	differ("workspace of the role on the server", role.Workspace, c.site.workspace)
	differ("role_workspace in the state", attributes["role_workspace"], role.Workspace)
	if _, has := attributes["workspace"]; has {
		problems = append(problems, "the state has a workspace, and a permission names none")
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s:\n  %s", c.address, strings.Join(problems, "\n  "))
	}
	return nil
}

// roleNamed finds the role of a workspace that has a name, through the
// second client, and reports whether there is one.
func (s site) roleNamed(ctx context.Context, workspace, name string) (client.Role, bool, error) {
	roles, err := s.admin.ListRoles(ctx, workspace)
	if err != nil {
		return client.Role{}, false, err
	}
	index := slices.IndexFunc(roles, func(role client.Role) bool { return role.Name == name })
	if index < 0 {
		return client.Role{}, false, nil
	}
	return roles[index], true, nil
}

// theRole is the role of the workspace of the site that has a name, with
// its permissions.
func (s site) theRole(t *testing.T, name string) client.Role {
	t.Helper()
	role, found, err := s.roleNamed(t.Context(), s.workspace, name)
	if err != nil || !found {
		t.Fatalf("the role %q of the workspace %q: found %t, %v", name, s.workspace, found, err)
	}
	return role
}

// rolesGone is the check after a destroy: the workspace of the site has
// none of the roles any more, and so none of their permissions.
func (s site) rolesGone(names ...*string) func(*terraform.State) error {
	return s.rolesGoneFrom(s.workspace, names...)
}

func (s site) rolesGoneFrom(workspace string, names ...*string) func(*terraform.State) error {
	return func(*terraform.State) error {
		for _, name := range names {
			switch _, found, err := s.roleNamed(context.Background(), workspace, *name); {
			case err != nil:
				return fmt.Errorf("the role %q after the destroy: %w", *name, err)
			case found:
				return fmt.Errorf("the role %q is still in the workspace %q after the destroy", *name, workspace)
			}
		}
		return nil
	}
}

// madeRole creates a role behind Terraform's back, in the workspace of the
// site, and returns it. It is deleted when the test is over.
func (s site) madeRole(t *testing.T, name string) client.Role {
	t.Helper()
	s.rolesDeletedAfterwards(t, s.workspace, name)
	role, err := s.admin.CreateRole(t.Context(), client.RoleSettings{Name: name, Workspace: s.workspace})
	do(t, "create a role behind Terraform's back", err)
	return role
}

// permissionFor is the permission a role has for a type.
func permissionFor(t *testing.T, role client.Role, resourceType string) client.RolePermission {
	t.Helper()
	index := slices.IndexFunc(role.Permissions, func(permission client.RolePermission) bool {
		return permission.ResourceType == resourceType
	})
	if index < 0 {
		t.Fatalf("the role %q has no permission for the type %s: %+v", role.Name, resourceType, role.Permissions)
	}
	return role.Permissions[index]
}

// addedBeforeRemoved reads off the requests of the provider that a move
// added a permission to its new role before it removed the one that the old
// role had, each with one request: nobody holds less in between than before
// or after. Other permissions may be added and removed beside it.
func addedBeforeRemoved(requests []acctest.Request, to int64, removed client.RolePermission) error {
	var order []string
	for _, request := range requests {
		_, route, isRole := strings.Cut(request.Path, "/api/3.0/mlflow/roles/permissions/")
		if !isRole {
			continue
		}
		var body struct {
			ID           int64  `json:"role_permission_id"`
			RoleID       int64  `json:"role_id"`
			ResourceType string `json:"resource_type"`
		}
		if err := json.Unmarshal([]byte(request.Body), &body); err != nil {
			return fmt.Errorf("the body %q of a request to %s: %w", request.Body, request.Path, err)
		}
		switch {
		case route == "add" && body.RoleID == to && body.ResourceType == removed.ResourceType:
			order = append(order, "added")
		case route == "remove" && body.ID == int64(removed.ID):
			order = append(order, "removed")
		}
	}
	if want := []string{"added", "removed"}; !slices.Equal(order, want) {
		return fmt.Errorf("for the move of the permission the provider %q, want %q", order, want)
	}
	return nil
}

// rolePermissionsSent returns the bodies of the requests that add a
// permission to a role.
func rolePermissionsSent(requests []acctest.Request) []string {
	return sentToRoles(requests, "permissions/add")
}

// sentToRoles returns the bodies of the requests that went to a route of
// the roles, such as "create".
func sentToRoles(requests []acctest.Request, route string) []string {
	var bodies []string
	for _, request := range requests {
		if strings.HasSuffix(request.Path, "/api/3.0/mlflow/roles/"+route) {
			bodies = append(bodies, request.Body)
		}
	}
	return bodies
}
