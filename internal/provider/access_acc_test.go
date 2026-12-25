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
	roleAssignmentType    = "mlflow_role_assignment"
	userPermissionType    = "mlflow_user_permission"
	roleAssignmentAddress = "mlflow_role_assignment.this"
	userPermissionAddress = "mlflow_user_permission.this"
	modelByReference      = "mlflow_registered_model.this.name"
)

// madeUser creates a user behind Terraform's back, who is no administrator
// and holds nothing, and returns its name and its password. A test gives
// such a user a role or a permission, by its name: only an administrator
// manages a user as a resource, and these tests also run as a user who is
// none. Whatever is left of the user is deleted when the test is over.
func (s site) madeUser(t *testing.T) (username, password string) {
	t.Helper()
	username, password = s.userName(t), acctest.RandomName("password")
	_, err := s.admin.CreateUser(t.Context(), username, password)
	do(t, "create a user behind Terraform's back", err)
	return username, password
}

// modelBlock renders a registered model of the site, which a permission
// names. In the default workspace it is deleted when the test is over; a
// workspace of the test's own goes with all it holds.
func (s site) modelBlock(t *testing.T, name string) string {
	t.Helper()
	if !s.named {
		cleanup := context.WithoutCancel(t.Context())
		t.Cleanup(func() {
			if err := s.admin.DeleteRegisteredModel(cleanup, name); err != nil && !client.IsNotFound(err) {
				t.Errorf("delete the registered model %q: %v", name, err)
			}
		})
	}
	return block(modelType, "this", s.lines(name)...)
}

// assignmentBlock renders the assignment of a role to a user, which a test
// has one of. The role is an expression: a number, or a reference.
func assignmentBlock(username, role string) string {
	return block(roleAssignmentType, "this", fmt.Sprintf("username = %q", username), "role_id = "+role)
}

// grantBlock renders the one permission of a single user that a test has,
// in the workspace of the site. The pattern is an expression: a text in
// quotes, or a reference.
func (s site) grantBlock(username, resourceType, pattern, permission string, more ...string) string {
	lines := []string{fmt.Sprintf("username = %q", username)}
	if s.named {
		lines = append(lines, fmt.Sprintf("workspace = %q", s.workspace))
	}
	lines = append(lines, fmt.Sprintf("resource_type = %q", resourceType), "resource_pattern = "+pattern,
		fmt.Sprintf("permission = %q", permission))
	return block(userPermissionType, "this", append(lines, more...)...)
}

// assignmentIs is a state check with two halves. The server, asked through
// the second client both ways, has to say that the user of the test holds
// the role of the state: among the roles of the user, in the workspace of
// the site, and among the holders of the role, under the id of the user.
// And the state has to say what the server says.
func (s site) assignmentIs(address, username string) statecheck.StateCheck {
	return assignmentIs{site: s, address: address, username: username}
}

type assignmentIs struct {
	site     site
	address  string
	username string
}

func (c assignmentIs) CheckState(
	ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse,
) {
	resp.Error = c.check(ctx, req.State)
}

func (c assignmentIs) check(ctx context.Context, state *tfjson.State) error {
	attributes, err := attributesOf(state, c.address)
	if err != nil {
		return err
	}
	roleID, err := numberOf(attributes["role_id"])
	if err != nil {
		return fmt.Errorf("%s: the role_id of the state: %w", c.address, err)
	}
	userID, err := numberOf(attributes["user_id"])
	if err != nil {
		return fmt.Errorf("%s: the user_id of the state: %w", c.address, err)
	}
	user, err := c.site.admin.GetUser(ctx, c.username)
	if err != nil {
		return fmt.Errorf("%s: the server does not return the user %q: %w", c.address, c.username, err)
	}
	roles, err := c.site.admin.ListUserRoles(ctx, c.username)
	if err != nil {
		return fmt.Errorf("%s: the roles of the user %q: %w", c.address, c.username, err)
	}
	index := slices.IndexFunc(roles, func(role client.Role) bool { return role.ID == roleID })
	if index < 0 {
		return fmt.Errorf("%s: the user %q does not hold the role %d of the state; it holds %+v", c.address, c.username, roleID, roles)
	}
	role := roles[index]
	holders, err := c.site.admin.ListRoleAssignments(ctx, roleID)
	if err != nil {
		return fmt.Errorf("%s: the holders of the role %d: %w", c.address, roleID, err)
	}
	var problems []string
	differ := func(what string, got, want any) {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			problems = append(problems, fmt.Sprintf("%s: %v, want %v", what, got, want))
		}
	}
	differ("username in the state", attributes["username"], c.username)
	differ("workspace of the role on the server", role.Workspace, c.site.workspace)
	differ("role_workspace in the state", attributes["role_workspace"], role.Workspace)
	differ("user_id in the state", userID, int64(user.ID))
	if !slices.ContainsFunc(holders, func(holder client.RoleAssignment) bool { return int64(holder.UserID) == userID }) {
		problems = append(problems, fmt.Sprintf("the role has no holder with the id %d of the state: %+v", userID, holders))
	}
	for _, none := range []string{"id", "workspace"} {
		if _, has := attributes[none]; has {
			problems = append(problems, "the state has the attribute "+none+", and an assignment has none")
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s:\n  %s", c.address, strings.Join(problems, "\n  "))
	}
	return nil
}

// heldGrant is what a test expects a user to hold directly for a type and
// a pattern, in the workspace of the site.
type heldGrant struct {
	username, resourceType, pattern, permission string
}

// grantIs is assignmentIs for the permission of a single user that a test
// has: the roles of the user, read through the second client, have it in
// the role of the workspace of the site that the server named after the id
// of the user, under the id of the state and with what the test expects;
// and the state says what the server says, the id of the user included.
// What the user holds in the role of another user's own permissions is
// none of its own, and is not looked at.
func (s site) grantIs(want heldGrant) statecheck.StateCheck {
	return grantIs{site: s, address: userPermissionAddress, want: want}
}

type grantIs struct {
	site    site
	address string
	want    heldGrant
}

func (c grantIs) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	resp.Error = c.check(ctx, req.State)
}

func (c grantIs) check(ctx context.Context, state *tfjson.State) error {
	attributes, err := attributesOf(state, c.address)
	if err != nil {
		return err
	}
	id, err := numberOf(attributes["id"])
	if err != nil {
		return fmt.Errorf("%s: the id of the state: %w", c.address, err)
	}
	userID, err := numberOf(attributes["user_id"])
	if err != nil {
		return fmt.Errorf("%s: the user_id of the state: %w", c.address, err)
	}
	user, err := c.site.admin.GetUser(ctx, c.want.username)
	if err != nil {
		return fmt.Errorf("%s: the server does not return the user %q: %w", c.address, c.want.username, err)
	}
	roles, err := c.site.admin.ListUserRoles(ctx, c.want.username)
	if err != nil {
		return fmt.Errorf("%s: the roles of the user %q: %w", c.address, c.want.username, err)
	}
	var onServer client.RolePermission
	found := false
	for _, role := range roles {
		if owner, named := role.DirectUser(); !named || owner != int64(user.ID) || role.Workspace != c.site.workspace {
			continue
		}
		for _, permission := range role.Permissions {
			if permission.ResourceType == c.want.resourceType && permission.ResourcePattern == c.want.pattern {
				onServer, found = permission, true
			}
		}
	}
	if !found {
		return fmt.Errorf("%s: the user %q holds no permission of its own for the %s %q in the workspace %q: %+v",
			c.address, c.want.username, c.want.resourceType, c.want.pattern, c.site.workspace, roles)
	}
	var problems []string
	differ := func(what string, got, want any) {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			problems = append(problems, fmt.Sprintf("%s: %v, want %v", what, got, want))
		}
	}
	differ("permission on the server", onServer.Permission, c.want.permission)
	differ("id in the state", id, int64(onServer.ID))
	differ("username in the state", attributes["username"], c.want.username)
	differ("user_id in the state", userID, int64(user.ID))
	differ("workspace in the state", attributes["workspace"], c.site.workspace)
	differ("resource_type in the state", attributes["resource_type"], onServer.ResourceType)
	differ("resource_pattern in the state", attributes["resource_pattern"], onServer.ResourcePattern)
	differ("permission in the state", attributes["permission"], onServer.Permission)
	if len(problems) > 0 {
		return fmt.Errorf("%s:\n  %s", c.address, strings.Join(problems, "\n  "))
	}
	return nil
}

// grantOf finds the permission that a user holds directly for a type and a
// pattern in the workspace of the site, through the second client: one of a
// role of the server's own, and of no role that the user was given.
func (s site) grantOf(ctx context.Context, username, resourceType, pattern string) (client.RolePermission, bool, error) {
	roles, err := s.admin.ListUserRoles(ctx, username)
	if err != nil {
		return client.RolePermission{}, false, fmt.Errorf("the roles of the user %q: %w", username, err)
	}
	for _, role := range roles {
		if !role.Direct() || role.Workspace != s.workspace {
			continue
		}
		for _, permission := range role.Permissions {
			if permission.ResourceType == resourceType && permission.ResourcePattern == pattern {
				return permission, true, nil
			}
		}
	}
	return client.RolePermission{}, false, nil
}

// theGrant is grantOf for a permission that has to be there.
func (s site) theGrant(t *testing.T, username, resourceType, pattern string) client.RolePermission {
	t.Helper()
	permission, found, err := s.grantOf(t.Context(), username, resourceType, pattern)
	if err != nil || !found {
		t.Fatalf("the permission of the user %q for the %s %q: found %t, %v", username, resourceType, pattern, found, err)
	}
	return permission
}

// holdsNothing is the check after a destroy: each user that is still there
// holds no role that it was given and no permission of its own. A role of
// the server's own that holds nothing is what a revoke leaves.
func (s site) holdsNothing(usernames ...string) func(*terraform.State) error {
	return func(*terraform.State) error {
		for _, username := range usernames {
			roles, err := s.admin.ListUserRoles(context.Background(), username)
			if client.IsNotFound(err) {
				continue
			}
			if err != nil {
				return fmt.Errorf("the roles of the user %q: %w", username, err)
			}
			for _, role := range roles {
				if !role.Direct() || len(role.Permissions) > 0 {
					return fmt.Errorf("the user %q still holds the role %q in the workspace %q, with %+v",
						username, role.Name, role.Workspace, role.Permissions)
				}
			}
		}
		return nil
	}
}

// holdsOnly is the check after a move of an assignment, which asks the
// server both ways: the roles of the user have the role it was given and
// not the role that was taken from it, and the holders of the first have
// the user and those of the second do not.
func (s site) holdsOnly(username string, given, taken client.Role) func(*terraform.State) error {
	return func(*terraform.State) error {
		ctx := context.Background()
		user, err := s.admin.GetUser(ctx, username)
		if err != nil {
			return fmt.Errorf("the user %q: %w", username, err)
		}
		roles, err := s.admin.ListUserRoles(ctx, username)
		if err != nil {
			return fmt.Errorf("the roles of the user %q: %w", username, err)
		}
		for _, role := range []client.Role{given, taken} {
			wanted := role.ID == given.ID
			if listed := slices.ContainsFunc(roles, func(held client.Role) bool { return held.ID == role.ID }); listed != wanted {
				return fmt.Errorf("the roles of the user %q have the role %q (%d): %t, want %t; it holds %+v",
					username, role.Name, role.ID, listed, wanted, roles)
			}
			holders, err := s.admin.ListRoleAssignments(ctx, role.ID)
			if err != nil {
				return fmt.Errorf("the holders of the role %q: %w", role.Name, err)
			}
			holds := slices.ContainsFunc(holders, func(holder client.RoleAssignment) bool { return holder.UserID == user.ID })
			if holds != wanted {
				return fmt.Errorf("the holders of the role %q (%d) have the user %q (%d): %t, want %t; they are %+v",
					role.Name, role.ID, username, int64(user.ID), holds, wanted, holders)
			}
		}
		return nil
	}
}

// givenBeforeTaken reads off the requests of the provider that a move gave
// the user the new role before it took the old one away, with one request
// each: a user who never holds less in between than before or after.
func givenBeforeTaken(requests []acctest.Request, username string, given, taken int64) func(*terraform.State) error {
	return func(*terraform.State) error {
		var order []string
		for _, request := range requests {
			_, route, isRole := strings.Cut(request.Path, "/api/3.0/mlflow/roles/")
			if !isRole || route != "assign" && route != "unassign" {
				continue
			}
			var body struct {
				Username string `json:"username"`
				RoleID   int64  `json:"role_id"`
			}
			if err := json.Unmarshal([]byte(request.Body), &body); err != nil {
				return fmt.Errorf("the body %q of a request to %s: %w", request.Body, request.Path, err)
			}
			order = append(order, fmt.Sprintf("%s %s the role %d for %s", request.Method, route, body.RoleID, body.Username))
		}
		want := []string{
			fmt.Sprintf("POST assign the role %d for %s", given, username),
			fmt.Sprintf("DELETE unassign the role %d for %s", taken, username),
		}
		if !slices.Equal(order, want) {
			return fmt.Errorf("the provider sent %q for the move of the assignment, want %q", order, want)
		}
		return nil
	}
}

// grantsSent returns the bodies of the requests that grant a permission to
// a single user.
func grantsSent(requests []acctest.Request) []string {
	var bodies []string
	for _, request := range requests {
		if strings.HasSuffix(request.Path, "/api/3.0/mlflow/users/permissions/grant") {
			bodies = append(bodies, request.Body)
		}
	}
	return bodies
}
