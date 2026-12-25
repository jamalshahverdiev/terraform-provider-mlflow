package provider_test

import (
	"context"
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
	userType    = "mlflow_user"
	userAddress = "mlflow_user.this"
)

// withUsers returns the places a user can be managed in: the three servers
// that run the basic-auth app, with the provider as the administrator. A
// user is in no workspace, so a place of these names none.
func withUsers() map[acctest.Server][]place {
	return map[acctest.Server][]place{
		acctest.Auth:     {{name: "admin", server: acctest.Auth}},
		acctest.AuthWS:   {{name: "admin", server: acctest.AuthWS}},
		acctest.AuthWSPG: {{name: "admin", server: acctest.AuthWSPG}},
	}
}

// onePlaceWithUsers is the first of withUsers alone, for a test of what the
// provider does and neither a database nor the check of a password decides:
// the server on PostgreSQL checks every password anew, and a step there
// costs many times what it costs elsewhere.
func onePlaceWithUsers() map[acctest.Server][]place {
	return map[acctest.Server][]place{acctest.Auth: withUsers()[acctest.Auth]}
}

// whereEveryLoginIsChecked is the one of withUsers that answers credentials
// as MLflow does by default and keeps its users in PostgreSQL: the place of
// a test that rests on the refusal of a password, or on an id that no user
// gets twice.
func whereEveryLoginIsChecked() map[acctest.Server][]place {
	return map[acctest.Server][]place{acctest.AuthWSPG: withUsers()[acctest.AuthWSPG]}
}

// userName returns a name for a user of the test. Whatever the test leaves
// of a user of that name is deleted when it is over: the servers have to
// serve the next run.
func (s site) userName(t *testing.T) string {
	t.Helper()
	name := acctest.RandomName("user")
	s.deletedAfterwards(t, name)
	return name
}

// deletedAfterwards deletes a user when the test is over, and is content
// with one that is gone.
func (s site) deletedAfterwards(t *testing.T, name string) {
	t.Helper()
	// The context of the test is cancelled before the cleanup runs.
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		if err := s.admin.DeleteUser(cleanup, name); err != nil && !client.IsNotFound(err) {
			t.Errorf("delete the user %q on %q: %v", name, s.target.Server, err)
		}
	})
}

// userBlock renders one user.
func userBlock(label, username string, more ...string) string {
	return block(userType, label, append([]string{fmt.Sprintf("username = %q", username)}, more...)...)
}

// oneUser is a configuration with the provider block and one user.
func (s site) oneUser(username string, more ...string) string {
	return s.provider + userBlock("this", username, more...)
}

// withPassword is the two attributes of a password.
func withPassword(password string, version int) []string {
	return []string{fmt.Sprintf("password_wo = %q", password), fmt.Sprintf("password_wo_version = %d", version)}
}

// heldUser is what a test expects the server to hold for a user.
type heldUser struct {
	name  string
	admin bool
	// passwordVersion is what the state has to say of the password, which
	// the server says nothing of; none when it is zero.
	passwordVersion int
}

// userIs is a state check with two halves. The server, asked through the
// second client for the user of the state, has to hold what the test
// expects; and the state has to say what the server says.
func (s site) userIs(address string, want heldUser) statecheck.StateCheck {
	return userIs{site: s, address: address, want: want}
}

type userIs struct {
	site    site
	address string
	want    heldUser
}

func (c userIs) CheckState(ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse) {
	resp.Error = c.check(ctx, req.State)
}

func (c userIs) check(ctx context.Context, state *tfjson.State) error {
	attributes, err := attributesOf(state, c.address)
	if err != nil {
		return err
	}
	name := fmt.Sprint(attributes["username"])
	onServer, err := c.site.admin.GetUser(ctx, name)
	if err != nil {
		return fmt.Errorf("%s: the server does not return the user %q of the state: %w", c.address, name, err)
	}
	var problems []string
	differ := func(what string, got, want any) {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			problems = append(problems, fmt.Sprintf("%s: %v, want %v", what, got, want))
		}
	}
	// The server against what the test expects.
	differ("username on the server", onServer.Username, c.want.name)
	differ("is_admin on the server", onServer.IsAdmin, c.want.admin)
	// The state against the server.
	differ("username in the state", attributes["username"], onServer.Username)
	differ("is_admin in the state", attributes["is_admin"], onServer.IsAdmin)
	differ("id in the state", attributes["id"], int64(onServer.ID))
	var wantVersion any
	if c.want.passwordVersion != 0 {
		wantVersion = c.want.passwordVersion
	}
	differ("password_wo_version in the state", attributes["password_wo_version"], wantVersion)
	if attributes["password_wo"] != nil {
		problems = append(problems, "the state has a value for password_wo")
	}
	if _, has := attributes["workspace"]; has {
		problems = append(problems, "the state has a workspace, and a user is in none")
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s:\n  %s", c.address, strings.Join(problems, "\n  "))
	}
	return nil
}

// usersGone is the check after a destroy: the server has none of the users
// any more.
func (s site) usersGone(names ...*string) func(*terraform.State) error {
	return func(*terraform.State) error {
		for _, name := range names {
			switch _, err := s.admin.GetUser(context.Background(), *name); {
			case err == nil:
				return fmt.Errorf("the user %q is still there after the destroy", *name)
			case !client.IsNotFound(err):
				return fmt.Errorf("the user %q after the destroy: %w", *name, err)
			}
		}
		return nil
	}
}

// theUser reads a user through the second client.
func (s site) theUser(t *testing.T, name string) client.User {
	t.Helper()
	user, err := s.admin.GetUser(t.Context(), name)
	if err != nil {
		t.Fatalf("read the user %q: %v", name, err)
	}
	return user
}

// as returns a client that logs in as a user of the server.
func (s site) as(t *testing.T, username, password string) *client.Client {
	t.Helper()
	other, err := client.New(client.Config{
		TrackingURI: s.target.URL, Username: username, Password: password,
		MaxRetries: client.DefaultMaxRetries, ProviderVersion: "acctest-check",
	})
	if err != nil {
		t.Fatalf("a client for the user %q: %v", username, err)
	}
	return other
}

// login is what a password does: a client of its own logs in with it and
// asks the server who it is, which every user may ask.
func (s site) login(t *testing.T, username, password string) error {
	t.Helper()
	info, err := s.as(t, username, password).Server(t.Context())
	switch {
	case err != nil:
		return err
	case info.CurrentUser != username:
		return fmt.Errorf("the server takes the login of %q for the user %q", username, info.CurrentUser)
	}
	return nil
}

// logsIn is the check of a step that a user logs in with a password, and is
// an administrator to the server or not.
func (s site) logsIn(t *testing.T, username, password string, admin bool) func(*terraform.State) error {
	return func(*terraform.State) error {
		info, err := s.as(t, username, password).Server(t.Context())
		switch {
		case err != nil:
			return fmt.Errorf("the user %q does not log in with the password it is to have: %w", username, err)
		case info.CurrentUser != username || info.IsAdmin != admin:
			return fmt.Errorf("the server takes the login of %q for the user %q, an administrator: %t; want an administrator: %t",
				username, info.CurrentUser, info.IsAdmin, admin)
		}
		return nil
	}
}

// refuses is the check of a step that the server no longer takes a
// password. It is made where the server checks every login: the other
// servers keep a password they have checked for a minute, and a refusal
// there would be about that and not about the provider.
func (s site) refuses(t *testing.T, username, password string) func(*terraform.State) error {
	return func(*terraform.State) error {
		if !s.target.Server.ChecksEveryLogin() {
			return nil
		}
		if err := s.login(t, username, password); !client.IsUnauthenticated(err) {
			return fmt.Errorf("the user %q with a password it is no longer to have: %s, want the login refused", username, said(err))
		}
		return nil
	}
}

// passwordInNoFile is the check of a step that no file Terraform wrote for
// this test holds a password, and that the search looks where it should:
// the state holds the name of the user.
func passwordInNoFile(t *testing.T, name string, passwords ...string) func(*terraform.State) error {
	return func(*terraform.State) error {
		if found := acctest.FilesOfTestWith(t, name, name); !slices.Contains(found, "terraform.tfstate") {
			return fmt.Errorf("the search for passwords does not see the state: the name of the user is in %v", found)
		}
		for _, password := range passwords {
			if found := acctest.FilesOfTestWith(t, name, password); len(found) > 0 {
				return fmt.Errorf("the password %q is in %v", password, found)
			}
		}
		return nil
	}
}

// passwordsSent returns the bodies of the requests that set the password of
// a user that exists.
func passwordsSent(requests []acctest.Request) []string {
	var bodies []string
	for _, request := range requests {
		if strings.HasSuffix(request.Path, "/api/2.0/mlflow/users/update-password") {
			bodies = append(bodies, request.Body)
		}
	}
	return bodies
}

// memberOf gives a user the role of a member in a workspace that the
// server created.
func (s site) memberOf(t *testing.T, username, workspace string) {
	t.Helper()
	roles, err := s.admin.ListRoles(t.Context(), workspace)
	do(t, "list the roles of the workspace", err)
	for _, role := range roles {
		if role.Name == client.MemberRole {
			_, err := s.admin.AssignRole(t.Context(), username, role.ID)
			do(t, "give the user the role", err)
			return
		}
	}
	t.Fatalf("the workspace %q has no role %q: %+v", workspace, client.MemberRole, roles)
}
