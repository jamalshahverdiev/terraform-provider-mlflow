package provider_test

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// Create, an empty plan after apply and after a refresh, import, update in
// place of what can change, a replacement by another name, destroy, and
// create again under the same name, this time as an administrator, which is
// a create of two requests: the life of a user that nothing interferes
// with. What the password is, is read off what it does: the user logs in
// with it after the create and after its version changed, and the server
// that checks every login refuses the one from before.
func TestAccUserResource_basic(t *testing.T) {
	t.Parallel()
	inPlaces(t, withUsers(), func(t *testing.T, s site) {
		name, renamed := s.userName(t), s.userName(t)
		one, two := acctest.RandomName("password"), acctest.RandomName("password")
		sameUser := statecheck.CompareValue(compare.ValuesSame())
		id := tfjsonpath.New("id")

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.usersGone(&name, &renamed),
			Steps: []resource.TestStep{
				{
					Config:           s.oneUser(name, withPassword(one, 1)...),
					ConfigPlanChecks: preApply(plans(userAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.userIs(userAddress, heldUser{name: name, passwordVersion: 1}),
						sameUser.AddStateValue(userAddress, id),
					},
					Check: all(s.logsIn(t, name, one, false), passwordInNoFile(t, name, one)),
				},
				{
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{
						PostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					},
				},
				{
					// The name is the import ID. The server returns no
					// password, so the import cannot know its version.
					ResourceName:            userAddress,
					ImportState:             true,
					ImportStateVerify:       true,
					ImportStateId:           name,
					ImportStateVerifyIgnore: []string{"password_wo_version"},
				},
				{
					Config:           s.oneUser(name, append(withPassword(two, 2), "is_admin = true")...),
					ConfigPlanChecks: preApply(plans(userAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.userIs(userAddress, heldUser{name: name, admin: true, passwordVersion: 2}),
						sameUser.AddStateValue(userAddress, id),
					},
					Check: all(s.logsIn(t, name, two, true), s.refuses(t, name, one), passwordInNoFile(t, name, one, two)),
				},
				{
					// Another name: the server has no rename. The new user is
					// no administrator, because its configuration does not
					// say so.
					Config:           s.oneUser(renamed, withPassword(two, 2)...),
					ConfigPlanChecks: preApply(plans(userAddress, plancheck.ResourceActionDestroyBeforeCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.userIs(userAddress, heldUser{name: renamed, passwordVersion: 2}),
					},
					Check: all(s.usersGone(&name), s.logsIn(t, renamed, two, false)),
				},
				{
					Config:  s.oneUser(renamed, withPassword(two, 2)...),
					Destroy: true,
					Check:   s.usersGone(&renamed),
				},
				{
					// The name is free again, and the user under it new: it
					// has the password of this configuration, and is the
					// administrator that the second request of its create
					// made it.
					Config:           s.oneUser(renamed, append(withPassword(one, 1), "is_admin = true")...),
					ConfigPlanChecks: preApply(plans(userAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.userIs(userAddress, heldUser{name: renamed, admin: true, passwordVersion: 1}),
					},
					Check: all(s.logsIn(t, renamed, one, true), s.refuses(t, renamed, two)),
				},
			},
		})
	})
}

// What somebody changed behind Terraform's back is put back, and a user
// that was deleted on the server is created again, with the password of the
// configuration.
//
// And a name that somebody took behind Terraform's back is no name for the
// user of the configuration: a replacement deletes before it creates, so the
// plan refuses it, and the user is the one it was afterwards, by its id.
func TestAccUserResource_drift(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceWithUsers(), func(t *testing.T, s site) {
		name, taken, password := s.userName(t), s.userName(t), acctest.RandomName("password")
		config := s.oneUser(name, withPassword(password, 1)...)
		want := heldUser{name: name, passwordVersion: 1}
		sameUser := statecheck.CompareValue(compare.ValuesSame())
		id := tfjsonpath.New("id")

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.usersGone(&name),
			Steps: []resource.TestStep{
				{
					Config:            config,
					ConfigStateChecks: []statecheck.StateCheck{s.userIs(userAddress, want)},
				},
				{
					PreConfig: func() {
						do(t, "make the user an administrator", s.admin.SetUserAdmin(t.Context(), name, true))
					},
					Config:            config,
					ConfigPlanChecks:  preApply(plans(userAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{s.userIs(userAddress, want)},
					Check:             s.logsIn(t, name, password, false),
				},
				{
					PreConfig: func() {
						do(t, "delete the user", s.admin.DeleteUser(t.Context(), name))
					},
					Config:           config,
					ConfigPlanChecks: preApply(plans(userAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.userIs(userAddress, want), sameUser.AddStateValue(userAddress, id),
					},
					Check: s.logsIn(t, name, password, false),
				},
				{
					PreConfig: func() {
						_, err := s.admin.CreateUser(t.Context(), taken, acctest.RandomName("password"))
						do(t, "create the user that holds the other name", err)
					},
					Config: s.oneUser(taken, withPassword(password, 1)...),
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("Another username replaces the user %q, which "+
						"deletes it before the user %q is created, and a user named %q already exists on the server: the create "+
						"would fail after the delete. Nothing was deleted.", name, taken, taken)),
				},
				{
					// The user of the state, and not one that was created
					// again under its name.
					Config:           config,
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.userIs(userAddress, want), sameUser.AddStateValue(userAddress, id),
					},
					Check: s.logsIn(t, name, password, false),
				},
			},
		})
	})
}

// What becomes of a password, read off the logins and off the requests of
// the provider, which go through a proxy that writes them down: another
// value under the same version is not sent, also by an update that changes
// something else of the user; a password that leaves the configuration is
// an update that sends nothing, after which the user keeps it and no plan
// differs; and a version that comes back sends the password of the
// configuration.
func TestAccUserResource_password(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceWithUsers(), func(t *testing.T, s site) {
		direct := s
		s, sent := s.through(t)
		name := direct.userName(t)
		one, two := acctest.RandomName("password"), acctest.RandomName("password")
		none := func(*terraform.State) error {
			if bodies := passwordsSent(sent()); len(bodies) > 0 {
				return fmt.Errorf("the provider sent %d requests for the password of a user that exists, want none", len(bodies))
			}
			return nil
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.usersGone(&name),
			Steps: []resource.TestStep{
				{
					Config:            s.oneUser(name, withPassword(one, 1)...),
					ConfigStateChecks: []statecheck.StateCheck{s.userIs(userAddress, heldUser{name: name, passwordVersion: 1})},
					Check:             s.logsIn(t, name, one, false),
				},
				{
					// Terraform does not see the value, and the update that
					// the rights ask for does not send it: the version is the
					// one of the state.
					Config:           s.oneUser(name, append(withPassword(two, 1), "is_admin = true")...),
					ConfigPlanChecks: preApply(plans(userAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.userIs(userAddress, heldUser{name: name, admin: true, passwordVersion: 1}),
					},
					Check: all(s.logsIn(t, name, one, true), none),
				},
				{
					// Nothing takes a password away: the version leaves the
					// state, and the plan after this apply is empty.
					Config:            s.oneUser(name),
					ConfigPlanChecks:  preApply(plans(userAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{s.userIs(userAddress, heldUser{name: name})},
					Check:             all(s.logsIn(t, name, one, false), none),
				},
				{
					Config:            s.oneUser(name, withPassword(two, 2)...),
					ConfigPlanChecks:  preApply(plans(userAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{s.userIs(userAddress, heldUser{name: name, passwordVersion: 2})},
					Check: all(s.logsIn(t, name, two, false), passwordInNoFile(t, name, one, two), func(*terraform.State) error {
						bodies := passwordsSent(sent())
						if len(bodies) != 1 || !strings.Contains(bodies[0], two) {
							return fmt.Errorf("the provider sent %d requests for the password, want one, with the password of the "+
								"configuration", len(bodies))
						}
						return nil
					}),
				},
			},
		})
	})
}

// Two accounts that were on the server before Terraform, imported in one
// apply. The one whose configuration has no password is managed without
// one: it logs in with the password it had, also after an apply that
// changed it, and no request of the provider names its password. The one
// whose configuration has a password gets that one, because the state of an
// import has no version: the password it had is refused from then on.
func TestAccUserResource_import(t *testing.T) {
	t.Parallel()
	inPlaces(t, whereEveryLoginIsChecked(), func(t *testing.T, s site) {
		direct := s
		s, sent := s.through(t)
		const keptAddress, resetAddress = "mlflow_user.kept", "mlflow_user.reset"
		// The server compares a name exactly, the case of its letters
		// included, and an import takes the name as it is.
		kept, reset := acctest.RandomName("User"), direct.userName(t)
		direct.deletedAfterwards(t, kept)
		theirs, ours := acctest.RandomName("password"), acctest.RandomName("password")
		for _, name := range []string{kept, reset} {
			_, err := direct.admin.CreateUser(t.Context(), name, theirs)
			do(t, "create the user that is there before Terraform", err)
		}
		imports := fmt.Sprintf("import {\n  to = %s\n  id = %q\n}\nimport {\n  to = %s\n  id = %q\n}\n",
			keptAddress, kept, resetAddress, reset)
		configuration := func(lines ...string) string {
			return s.provider + imports + userBlock("kept", kept, lines...) + userBlock("reset", reset, withPassword(ours, 1)...)
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.usersGone(&kept, &reset),
			Steps: []resource.TestStep{
				{
					Config: configuration(),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(keptAddress, plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction(resetAddress, plancheck.ResourceActionUpdate),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.userIs(keptAddress, heldUser{name: kept}),
						s.userIs(resetAddress, heldUser{name: reset, passwordVersion: 1}),
					},
					Check: all(s.logsIn(t, kept, theirs, false), s.logsIn(t, reset, ours, false), s.refuses(t, reset, theirs)),
				},
				{
					// An apply that changes the user that has no password in
					// its configuration.
					Config:            configuration("is_admin = true"),
					ConfigPlanChecks:  preApply(plans(keptAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{s.userIs(keptAddress, heldUser{name: kept, admin: true})},
					Check: all(s.logsIn(t, kept, theirs, true), func(*terraform.State) error {
						bodies := passwordsSent(sent())
						if len(bodies) != 1 || !strings.Contains(bodies[0], fmt.Sprintf("%q", reset)) || strings.Contains(bodies[0], kept) {
							return fmt.Errorf("the provider sent %d requests for a password, want one, for the user %q: %q",
								len(bodies), reset, bodies)
						}
						return nil
					}),
				},
			},
		})
	})
}

// The user the provider logs in as, shown with a second administrator of
// the test: it is not created, an import takes it, and as the administrator
// it is and without a password it plans nothing. A password for it, the end
// of its administrator rights and its destroy are errors of the plan, and
// nothing is sent. A `removed` block is the way out of the state.
func TestAccUserResource_ownUser(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceWithUsers(), func(t *testing.T, s site) {
		const address = "mlflow_user.me"
		me, password := s.userName(t), acctest.RandomName("password")
		_, err := s.admin.CreateUser(t.Context(), me, password)
		do(t, "create the second administrator", err)
		do(t, "make it an administrator", s.admin.SetUserAdmin(t.Context(), me, true))
		provider := s.target.ProviderConfigAs(me, password)
		managed := func(lines ...string) string { return provider + userBlock("me", me, lines...) }
		untouched := func() error {
			if got := s.theUser(t, me); !got.IsAdmin {
				return fmt.Errorf("the user the provider logs in as is no administrator any more: %+v", got)
			}
			return s.login(t, me, password)
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{
				{
					Config:   managed("is_admin = true", fmt.Sprintf("password_wo = %q", password), "password_wo_version = 1"),
					PlanOnly: true,
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("The provider logs in to the MLflow server as %q, so that user "+
						"exists and cannot be created. To manage it, import it: terraform import mlflow_user.<name> %s", me, me)),
				},
				{
					Config:            provider + fmt.Sprintf("import {\n  to = %s\n  id = %q\n}\n", address, me) + userBlock("me", me, "is_admin = true"),
					ConfigPlanChecks:  preApply(plans(address, plancheck.ResourceActionNoop)),
					ConfigStateChecks: []statecheck.StateCheck{s.userIs(address, heldUser{name: me, admin: true})},
				},
				{
					Config:   managed("is_admin = true", fmt.Sprintf("password_wo = %q", acctest.RandomName("password")), "password_wo_version = 1"),
					PlanOnly: true,
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("The provider logs in to the MLflow server as %q, and this change "+
						"would send a new password for that user.", me)),
				},
				{
					// What a configuration without the attribute means.
					Config:   managed(),
					PlanOnly: true,
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("The provider logs in to the MLflow server as %q, and is_admin = "+
						"false would take the administrator rights from that user.", me)),
				},
				{
					Config:   provider,
					PlanOnly: true,
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("The provider logs in to the MLflow server as %q, and the server "+
						"lets no user delete its own account. Nothing was sent to the server.", me)),
				},
				{
					// The way out that the error names. Nothing of the above
					// changed the user.
					PreConfig: func() { do(t, "the user after the plans that were refused", untouched()) },
					Config:    provider + "removed {\n  from = " + address + "\n  lifecycle {\n    destroy = false\n  }\n}\n",
					Check:     func(*terraform.State) error { return untouched() },
				},
			},
		})
	})
}

// A name that a user of the server has is not taken over: the error has the
// import command, and nothing of what the server said about the name, which
// on the two older tested releases ends in the statement of its database
// with the hash of the password that was sent. The account stays as it was.
// On SQLite and on PostgreSQL, whose words differ.
func TestAccUserResource_nameConflict(t *testing.T) {
	t.Parallel()
	places := onePlaceWithUsers()
	places[acctest.AuthWSPG] = whereEveryLoginIsChecked()[acctest.AuthWSPG]
	inPlaces(t, places, func(t *testing.T, s site) {
		name := s.userName(t)
		theirs, ours := acctest.RandomName("password"), acctest.RandomName("password")
		before, err := s.admin.CreateUser(t.Context(), name, theirs)
		do(t, "create the user that holds the name", err)

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{{
				Config: s.oneUser(name, append(withPassword(ours, 1), "is_admin = true")...),
				ExpectError: acctest.ErrorPatternWithoutDatabase(fmt.Sprintf(
					"A user named %q already exists on the server. The provider does not take over a user it did not create. "+
						"To manage this one, import it: terraform import mlflow_user.<name> %s", name, name)),
			}},
		})
		if got := s.theUser(t, name); got != before {
			t.Errorf("the create that was refused changed the user: %+v, want %+v", got, before)
		}
		if err := s.login(t, name, theirs); err != nil {
			t.Errorf("the user no longer logs in with the password it had: %v", err)
		}
		if err := s.refuses(t, name, ours)(nil); err != nil {
			t.Error(err)
		}
	})
}

// An account that somebody deleted and created again is another account: it
// has a password that Terraform never sent, and none of the roles of the
// one before. PostgreSQL gives no id twice, so the read sees it, and takes
// the resource out of the state; the create that the plan then shows finds
// the name taken, and nothing is taken over. SQLite gives the id of its
// newest user away, and then nothing tells the two apart: the unit tests
// say what the read does there.
func TestAccUserResource_anotherAccount(t *testing.T) {
	t.Parallel()
	inPlaces(t, whereEveryLoginIsChecked(), func(t *testing.T, s site) {
		name := s.userName(t)
		ours, theirs := acctest.RandomName("password"), acctest.RandomName("password")
		config := s.oneUser(name, withPassword(ours, 1)...)
		var first client.User

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{
				{
					Config:            config,
					ConfigStateChecks: []statecheck.StateCheck{s.userIs(userAddress, heldUser{name: name, passwordVersion: 1})},
				},
				{
					PreConfig: func() {
						first = s.theUser(t, name)
						do(t, "delete the user", s.admin.DeleteUser(t.Context(), name))
						second, err := s.admin.CreateUser(t.Context(), name, theirs)
						do(t, "create a user of the same name", err)
						if second.ID == first.ID {
							t.Fatalf("the server gave the id %d a second time, so the test shows nothing", int64(first.ID))
						}
					},
					Config: config,
					ExpectError: acctest.ErrorPatternWithoutDatabase(fmt.Sprintf(
						"A user named %q already exists on the server. The provider does not take over a user it did not create.", name)),
				},
			},
		})
		// The account of somebody else, as that somebody made it.
		if err := s.login(t, name, theirs); err != nil {
			t.Errorf("the account that was created behind Terraform's back: %v", err)
		}
		if err := s.refuses(t, name, ours)(nil); err != nil {
			t.Error(err)
		}
	})
}

// A plan that no read precedes has the user of the state to delete, and
// names it by its name. Where somebody deleted that user and created it
// again, the account of today is none of this resource's: the plan of the
// destroy says nothing of what that account holds, the destroy deletes
// nothing and says so, and the account keeps the role it was given.
//
// What must not be printed is looked for where it is printed first: the
// same plan names the role of the account of the state, while that one is
// still there. SQLite gives the id of its newest user to the next one, so a
// user that the test makes in between keeps the id of the state from going
// to the account that is created again.
func TestAccUserResource_withoutARefresh(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	t.Parallel()
	s := place{server: acctest.Auth}.open(t, target)
	name := s.userName(t)
	role := s.madeRole(t, s.roleName(t))
	cli := acctest.NewCLI(t, s.oneUser(name, withPassword(acctest.RandomName("password"), 1)...))
	cli.Run(t, "apply", "-no-color", "-auto-approve")
	first := s.theUser(t, name)
	_, err := s.admin.AssignRole(t.Context(), name, role.ID)
	do(t, "give the user a role", err)

	const whatGoes = "The roles and permissions of the user will be deleted with it"
	destroyPlan := []string{"plan", "-destroy", "-refresh=false", "-no-color"}
	prints(t, cli.Run(t, destroyPlan...), whatGoes,
		fmt.Sprintf("This plan deletes the user %q, and with it what it holds on the server: 1 role (%q).", name, role.Name))

	s.madeUser(t)
	do(t, "delete the user", s.admin.DeleteUser(t.Context(), name))
	second, err := s.admin.CreateUser(t.Context(), name, acctest.RandomName("password"))
	do(t, "create a user of the same name", err)
	if second.ID == first.ID {
		t.Fatalf("the server gave the id %d a second time, so the test shows nothing", int64(first.ID))
	}
	given, err := s.admin.AssignRole(t.Context(), name, role.ID)
	do(t, "give the new account the role", err)

	if output := cli.Run(t, destroyPlan...); acctest.ErrorPattern(whatGoes).MatchString(output) || strings.Contains(output, role.Name) {
		t.Errorf("the plan of a destroy names what another account than the one of the state holds:\n%s", output)
	}
	prints(t, cli.Run(t, "destroy", "-no-color", "-auto-approve", "-refresh=false"),
		"The user was gone already",
		fmt.Sprintf("The server has a user named %q with the id %d, and the Terraform state has the id %d for that name",
			name, int64(second.ID), int64(first.ID)),
		"Nothing was deleted: the account of today was not created by this resource, and it keeps what it holds.")
	if left := s.theUser(t, name); left != second {
		t.Errorf("after the destroy the server has the user %+v, want the account that was created again: %+v", left, second)
	}
	if holders, err := s.admin.ListRoleAssignments(t.Context(), role.ID); err != nil || !slices.Equal(holders, []client.RoleAssignment{given}) {
		t.Errorf("after the destroy the role is held by %+v, %v; want the one assignment of the new account, %+v", holders, err, given)
	}
}

// Under the basic-auth app users belong to the administrators: a user who
// is none, also with a role in a workspace, is told so by the plan, and
// nothing is sent.
func TestAccUserResource_notAnAdministrator(t *testing.T) {
	t.Parallel()
	places := asMember()
	places[acctest.Auth] = []place{{name: "non-admin", server: acctest.Auth, nonAdmin: true}}
	inPlaces(t, places, func(t *testing.T, s site) {
		name := s.userName(t)
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{{
				// The plan alone: the apply would say the same.
				Config:      s.oneUser(name, withPassword(acctest.RandomName("password"), 1)...),
				PlanOnly:    true,
				ExpectError: acctest.ErrorPattern("Users: the provider's user must be an administrator; this server reports user"),
			}},
		})
		// As the server would have it, asked directly as the same user: a
		// refusal for another user, and the same one for a user nobody has.
		if _, err := s.owner.GetUser(t.Context(), acctest.AdminUsername); !client.IsPermissionDenied(err) {
			t.Errorf("the server answers a user who is not an administrator about another user with %s, want a refusal", said(err))
		}
		if _, err := s.owner.GetUser(t.Context(), name); !client.IsPermissionDenied(err) {
			t.Errorf("the server answers a user who is not an administrator about a user nobody has with %s, want a refusal", said(err))
		}
		if _, err := s.admin.GetUser(t.Context(), name); !client.IsNotFound(err) {
			t.Errorf("the user after a create that the plan refused: %s, want none", said(err))
		}
	})
}

// A server without the basic-auth app has no users, and the plan says so in
// one sentence before any call about one.
func TestAccUserResource_withoutTheAuthApp(t *testing.T) {
	t.Parallel()
	inPlaces(t, map[acctest.Server][]place{acctest.Plain: {{name: "plain", server: acctest.Plain}}}, func(t *testing.T, s site) {
		s, sent := s.through(t)
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{{
				// The plan alone: the apply would say the same.
				Config:      s.oneUser(acctest.RandomName("user"), withPassword(acctest.RandomName("password"), 1)...),
				PlanOnly:    true,
				ExpectError: acctest.ErrorPattern("Users: the server must run the basic-auth app; this server reports no auth app"),
			}},
		})
		// The question that told the provider so, and no call about a user.
		var asked []string
		for _, request := range sent() {
			if strings.Contains(request.Path, "/users/") {
				asked = append(asked, request.Method+" "+request.Path)
			}
		}
		if len(asked) == 0 {
			t.Fatal("the proxy saw no request about users; the check of what the provider sends looks in the wrong place")
		}
		for _, request := range asked {
			if request != "GET /api/2.0/mlflow/users/current" {
				t.Errorf("the provider sent %s to a server without users", request)
			}
		}
	})
}

// The limits, on PostgreSQL, which refuses what does not fit a column: the
// longest name the provider lets through is stored, and the shortest
// password logs in, both counted in characters. One character more of the
// name, and one less of the password, the server refuses.
func TestAccUserResource_limits(t *testing.T) {
	t.Parallel()
	inPlaces(t, whereEveryLoginIsChecked(), func(t *testing.T, s site) {
		start := acctest.RandomName("user")
		name := start + strings.Repeat("ü", 255-len(start))
		// Also what the server is expected to refuse further down.
		for _, made := range []string{name, name + "n", start} {
			s.deletedAfterwards(t, made)
		}
		password := strings.Repeat("ü", 12)

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.usersGone(&name),
			Steps: []resource.TestStep{{
				Config:            s.oneUser(name, withPassword(password, 1)...),
				ConfigStateChecks: []statecheck.StateCheck{s.userIs(userAddress, heldUser{name: name, passwordVersion: 1})},
				Check:             s.logsIn(t, name, password, false),
			}},
		})

		// The newest tested release says so itself, and the older ones pass
		// on what their database said.
		if _, err := s.admin.CreateUser(t.Context(), name+"n", password); !client.IsInvalidParameter(err) && !client.IsBadRequest(err) {
			t.Errorf("a name that is one longer is answered with %s, want a refusal", said(err))
		}
		if _, err := s.admin.CreateUser(t.Context(), start, strings.Repeat("ü", 11)); !client.IsInvalidParameter(err) {
			t.Errorf("a password that is one shorter is answered with %s, want a refusal", said(err))
		}
	})
}

// The password as a user passes it, in an ephemeral variable, with the CLI
// and the provider as programs of their own and everything logged: it is in
// no state, no saved plan, no log and no output, while the logins show that
// it arrived, so the search looks for passwords that were really used.
//
// The destroy at the end is one of a user that holds two roles and two
// permissions of its own. One of each is a resource of the configuration,
// which Terraform destroys before the user: the plan of the destroy names
// all four and says so, and the warning of the destroy names the two that
// were given behind Terraform's back, which the server deleted with the
// user. What the user created stays.
func TestAccUserResource_withTheCLI(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := place{server: acctest.AuthWS}.open(t, target)
	workspace := target.Workspace(t)
	name := s.userName(t)
	one, two := acctest.RandomName("password"), acctest.RandomName("password")
	managedRole := acctest.RandomName("role")
	byReference := "username = " + userAddress + ".username"
	cli := acctest.NewCLI(t, s.oneUser(name, "password_wo = var.password", "password_wo_version = var.password_version")+
		"variable \"password\" {\n  type      = string\n  ephemeral = true\n}\n"+
		"variable \"password_version\" {\n  type = number\n}\n"+
		block(roleType, "managed", fmt.Sprintf("name = %q", managedRole), fmt.Sprintf("workspace = %q", workspace))+
		block(roleAssignmentType, "managed", byReference, "role_id = mlflow_role.managed.id")+
		block(userPermissionType, "managed", byReference, fmt.Sprintf("workspace = %q", workspace),
			`resource_type = "registered_model"`, `resource_pattern = "*"`, `permission = "READ"`))

	var printed strings.Builder
	run := func(password, version string, arguments ...string) string {
		t.Helper()
		output := cli.With("TF_VAR_password="+password, "TF_VAR_password_version="+version).Run(t, arguments...)
		printed.WriteString(output)
		return output
	}
	run(one, "1", "plan", "-no-color", "-out=first.plan")
	run(one, "1", "apply", "-no-color", "first.plan")
	if err := s.login(t, name, one); err != nil {
		t.Errorf("the user does not log in with the password it was created with: %v", err)
	}

	// A role by an assignment, and a permission of its own: the one the
	// server gives a user on what it creates.
	s.memberOf(t, name, workspace)
	experiment, err := s.as(t, name, one).InWorkspace(workspace).CreateExperiment(t.Context(), acctest.RandomName("experiment"), "", nil)
	do(t, "create an experiment as the user", err)

	run(two, "2", "plan", "-no-color", "-out=second.plan")
	run(two, "2", "show", "-json", "second.plan")
	run(two, "2", "apply", "-no-color", "second.plan")
	if err := s.login(t, name, two); err != nil {
		t.Errorf("the user does not log in with the password it was changed to: %v", err)
	}
	run(two, "2", "show", "-json")

	// The plan of the destroy says what goes with the user, while it is still
	// there, and the destroy says it once more when it is gone.
	held := fmt.Sprintf("1 role (%q in the workspace %q); 1 permission of its own (MANAGE on the experiment %q in the workspace %q).",
		client.MemberRole, workspace, experiment, workspace)
	prints(t, run(two, "2", "plan", "-destroy", "-no-color"),
		"The roles and permissions of the user will be deleted with it",
		fmt.Sprintf("This plan deletes the user %q, and with it what it holds on the server: 2 roles (", name),
		fmt.Sprintf("%q in the workspace %q", client.MemberRole, workspace),
		fmt.Sprintf("%q in the workspace %q", managedRole, workspace),
		"2 permissions of its own (",
		fmt.Sprintf("MANAGE on the experiment %q in the workspace %q", experiment, workspace),
		fmt.Sprintf("READ on the registered model %q in the workspace %q", "*", workspace),
		"What of this the same configuration manages, Terraform destroys before the user, each as a resource of its own.",
		"What the user created stays on the server.")
	if got := s.theUser(t, name); got.Username != name {
		t.Errorf("the user after the plan of its destroy: %+v", got)
	}
	prints(t, run(two, "2", "destroy", "-no-color", "-auto-approve"),
		"The roles and permissions of the user were deleted with it",
		fmt.Sprintf("The user %q is deleted, and with it what it held on the server: %s", name, held),
		"What the user created stays on the server.")
	if _, err := s.admin.GetUser(t.Context(), name); !client.IsNotFound(err) {
		t.Errorf("the destroyed user on the server: %s, want none", said(err))
	}
	if _, err := s.admin.ListUserRoles(t.Context(), name); !client.IsNotFound(err) {
		t.Errorf("the roles of the destroyed user: %s, want none, because there is no such user", said(err))
	}
	if kept, err := s.admin.InWorkspace(workspace).GetExperiment(t.Context(), experiment); err != nil || kept.LifecycleStage != client.StageActive {
		t.Errorf("the experiment that the user created, after its destroy: %+v, %s; want it as it was", kept, said(err))
	}

	// The search finds what is there: the name, in the state and the plans.
	found := cli.FilesWith(t, name)
	for _, file := range []string{"terraform.tfstate.backup", "first.plan:tfplan", "second.plan:tfstate"} {
		if !slices.Contains(found, file) {
			t.Errorf("the name of the user is in %v, and not in %s: the search does not see what it should", found, file)
		}
	}
	trace, err := os.ReadFile(cli.Dir + "/" + acctest.TraceFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, request := range []string{"/api/2.0/mlflow/users/create", "/api/2.0/mlflow/users/update-password"} {
		if !strings.Contains(string(trace), request) {
			t.Errorf("the log does not hold the request to %s, so it proves nothing about what the provider logs of it", request)
		}
	}
	for _, password := range []string{one, two} {
		if found := cli.FilesWith(t, password); len(found) > 0 {
			t.Errorf("the password is in %v", found)
		}
		if strings.Contains(printed.String(), password) {
			t.Errorf("the CLI printed the password:\n%s", printed.String())
		}
	}
}

// The example of the docs has to work as it is printed there. Its names are
// fixed, so no other test has a user of these names.
func TestAccUserResource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/resources/mlflow_user/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	target := acctest.Use(t, acctest.Auth)
	t.Parallel()
	s := place{server: acctest.Auth}.open(t, target)
	training, operations := "training-pipeline", "operations"
	s.deletedAfterwards(t, training)
	s.deletedAfterwards(t, operations)
	trainingPassword, operationsPassword := acctest.RandomName("password"), acctest.RandomName("password")

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.usersGone(&training, &operations),
		Steps: []resource.TestStep{{
			Config: s.provider + string(example),
			ConfigVariables: config.Variables{
				"training_password":   config.StringVariable(trainingPassword),
				"operations_password": config.StringVariable(operationsPassword),
			},
			ConfigStateChecks: []statecheck.StateCheck{
				s.userIs("mlflow_user.training", heldUser{name: training, passwordVersion: 1}),
				s.userIs("mlflow_user.operations", heldUser{name: operations, admin: true, passwordVersion: 1}),
			},
			Check: all(s.logsIn(t, training, trainingPassword, false), s.logsIn(t, operations, operationsPassword, true)),
		}},
	})
}
