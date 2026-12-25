package meta

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
)

// writesToAUser are the functions through which an acceptance test changes
// a user of a test server: the calls of the second client that write, and
// the helpers that put a user into a configuration or have one deleted
// when the test is over. What a user holds is a part of it: a role that is
// given or taken, and a permission that is granted or revoked, by a call of
// the client or by a block of a configuration. The last one gives the
// configuration of the test of the released state its users.
var writesToAUser = []string{
	"CreateUser", "SetUserPassword", "SetUserAdmin", "DeleteUser", "userBlock", "oneUser", "deletedAfterwards",
	"AssignRole", "UnassignRole", "GrantUserPermission", "RevokeUserPermission", "madeUser", "assignmentBlock", "grantBlock",
	"withNames",
}

// namesAUserFreely are the calls that may name the administrator in a
// function that writes to a user, because they change nothing: the reads of
// the second client, the two that log in, and the helper that renders the
// data source of a user, which looks a user up and manages nothing.
var namesAUserFreely = []string{"GetUser", "ListUserRoles", "ProviderConfigAs", "SetBasicAuth", "userDataBlock"}

// userResourceTypes are the types of the resources that write to a user or
// to what a user holds, as a configuration written by hand names them, each
// with the constant the acceptance tests have for it. A text that has the
// permission of a single user has the first one in it.
var userResourceTypes = map[string]string{
	"mlflow_user":            "userType",
	"mlflow_user_permission": "userPermissionType",
	"mlflow_role_assignment": "roleAssignmentType",
}

// TestNoTestChangesTheAdministratorOfATestServer: every acceptance test of
// a lane logs in as the administrator that the test servers are started
// with, and they run side by side. A test that gave that user another
// password, took its rights away or put it under a resource would fail the
// tests beside it, and every run after it. So no function that writes to a
// user names the administrator, but to read it or to log in as it: what the
// provider does for the user it logs in as is shown with a second
// administrator that the test creates.
func TestNoTestChangesTheAdministratorOfATestServer(t *testing.T) {
	t.Parallel()
	checked := 0
	for _, file := range slices.Concat(glob(t, "internal/provider/*_test.go"), glob(t, "internal/acctest/*.go")) {
		files := token.NewFileSet()
		parsed, err := parser.ParseFile(files, file, read(t, file), 0)
		if err != nil {
			t.Fatal(err)
		}
		// The unit tests of the provider run against a server of their own
		// making, which is in the provider's package.
		if strings.HasSuffix(file, "_test.go") && !strings.HasSuffix(parsed.Name.Name, "_test") && parsed.Name.Name != "acctest" {
			continue
		}
		found, writing := namedInWritingFunctions(files, parsed)
		checked += writing
		for _, finding := range found {
			t.Error(finding)
		}
	}
	if checked == 0 {
		t.Error("no function of the acceptance tests writes to a user; the test reads the wrong files")
	}
}

// namedInWritingFunctions returns each place of a file in which a function
// that writes to a user names the administrator of the test servers, and
// the number of functions that write to a user. A constant or a variable of
// the package is read as a function is: a configuration that is kept in one
// has its users there, and the function that applies it has none in its own
// text.
//
// The whole function is read, and not the arguments of the write alone: a
// name gets to a write through a variable, and into a configuration through
// a text that is put together. What is not seen is a name that a function
// is handed by its caller, or reads from a variable of its package that
// writes to no user itself.
func namedInWritingFunctions(files *token.FileSet, parsed *ast.File) (found []string, writing int) {
	for _, declaration := range parsed.Decls {
		for _, part := range readAsAWhole(declaration) {
			write := firstWriteToAUser(part.node)
			if write == "" {
				continue
			}
			writing++
			free, written := namedFreely(part.node), argumentsOfWrites(part.node)
			ast.Inspect(part.node, func(node ast.Node) bool {
				expression, ok := node.(ast.Expr)
				if !ok {
					return true
				}
				if free[expression] {
					return false
				}
				if namesTheAdministrator(expression, written[expression]) {
					found = append(found, fmt.Sprintf("%s: %s names the administrator of the test servers, as whom every "+
						"other test logs in, and writes to a user (%s)", files.Position(expression.Pos()), part.name, write))
					return false
				}
				return true
			})
		}
	}
	return found, writing
}

// part is what the test reads as a whole: the body of a function, or the
// value of a constant or of a variable of the package.
type part struct {
	name string
	node ast.Node
}

// readAsAWhole returns the parts of a declaration of a file.
func readAsAWhole(declaration ast.Decl) []part {
	switch typed := declaration.(type) {
	case *ast.FuncDecl:
		if typed.Body != nil {
			return []part{{name: typed.Name.Name, node: typed.Body}}
		}
	case *ast.GenDecl:
		var parts []part
		for _, spec := range typed.Specs {
			if values, ok := spec.(*ast.ValueSpec); ok {
				for i, value := range values.Values {
					// Each value under its own name; a call that gives several
					// names their values is under the first of them.
					parts = append(parts, part{name: values.Names[min(i, len(values.Names)-1)].Name, node: value})
				}
			}
		}
		return parts
	}
	return nil
}

// firstWriteToAUser returns what makes a function one that writes to a
// user: a call of writesToAUser, a resource block of a user, of an
// assignment or of a permission of a single user that the general helper
// renders, or a configuration written by hand that has one. It returns
// nothing for a function that does none of it.
func firstWriteToAUser(body ast.Node) (write string) {
	ast.Inspect(body, func(node ast.Node) bool {
		if write != "" {
			return false
		}
		switch typed := node.(type) {
		case *ast.CallExpr:
			name := calledName(typed)
			switch {
			case slices.Contains(writesToAUser, name):
				write = name
			case name == "block" && len(typed.Args) > 0:
				for _, constant := range userResourceTypes {
					if isIdentifier(typed.Args[0], constant) {
						write = "block(" + constant + ")"
					}
				}
			}
		case *ast.BasicLit:
			value, isText := textOf(typed)
			for _, resourceType := range slices.Sorted(maps.Keys(userResourceTypes)) {
				if isText && write == "" && strings.Contains(value, resourceType) {
					write = "a text with " + resourceType
				}
			}
		}
		return true
	})
	return write
}

// namedFreely returns the expressions of a function in which the name of the
// administrator changes nothing: the arguments of a read and of a login.
// A login is also every call that is handed the password of the
// administrator beside the name, and the user of a configuration of a
// client or of a provider block.
func namedFreely(body ast.Node) map[ast.Expr]bool {
	free := map[ast.Expr]bool{}
	ast.Inspect(body, func(node ast.Node) bool {
		switch typed := node.(type) {
		case *ast.CallExpr:
			if slices.Contains(namesAUserFreely, calledName(typed)) || slices.ContainsFunc(typed.Args, isAdministratorsPassword) {
				for _, argument := range typed.Args {
					free[argument] = true
				}
			}
		case *ast.KeyValueExpr:
			if isIdentifier(typed.Key, "Username") {
				free[typed.Value] = true
			}
		}
		return true
	})
	return free
}

// argumentsOfWrites returns the expressions that a call of writesToAUser is
// handed as they are.
func argumentsOfWrites(body ast.Node) map[ast.Expr]bool {
	written := map[ast.Expr]bool{}
	ast.Inspect(body, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok && slices.Contains(writesToAUser, calledName(call)) {
			for _, argument := range call.Args {
				written[argument] = true
			}
		}
		return true
	})
	return written
}

// calledName returns the name of the function or the method of a call.
func calledName(call *ast.CallExpr) string {
	switch function := call.Fun.(type) {
	case *ast.SelectorExpr:
		return function.Sel.Name
	case *ast.Ident:
		return function.Name
	}
	return ""
}

func isIdentifier(expression ast.Expr, name string) bool {
	identifier, ok := expression.(*ast.Ident)
	return ok && identifier.Name == name
}

// isAdministratorsPassword reports whether an expression is the constant of
// the password of the administrator.
func isAdministratorsPassword(expression ast.Expr) bool {
	switch typed := expression.(type) {
	case *ast.SelectorExpr:
		return typed.Sel.Name == "AdminPassword"
	case *ast.Ident:
		return typed.Name == "AdminPassword"
	}
	return false
}

// textOf returns the value of a literal that is a text.
func textOf(literal *ast.BasicLit) (string, bool) {
	if literal.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(literal.Value)
	return value, err == nil
}

// byHand matches the administrator in a configuration that is written out:
// as the name of a user, or as the id of an import.
var byHand = regexp.MustCompile(`\b(username|id)\s*=\s*"` + regexp.QuoteMeta(acctest.AdminUsername) + `"`)

// namesTheAdministrator reports whether an expression is the name of the
// administrator of the test servers: the constant, or a text of a
// configuration that has its value as a user or as an import id. The value
// alone is the name only where a write is handed it: it is also the name of
// a role that every workspace has, and of a place of the tests.
func namesTheAdministrator(expression ast.Expr, handedToAWrite bool) bool {
	switch typed := expression.(type) {
	case *ast.SelectorExpr:
		return typed.Sel.Name == "AdminUsername"
	case *ast.Ident:
		return typed.Name == "AdminUsername"
	case *ast.BasicLit:
		value, isText := textOf(typed)
		return isText && (byHand.MatchString(value) || handedToAWrite && value == acctest.AdminUsername)
	}
	return false
}

// TestNamesTheAdministrator holds the reading of an expression to what it
// claims.
func TestNamesTheAdministrator(t *testing.T) {
	t.Parallel()
	tests := []struct {
		source string
		// handed is whether the expression is an argument of a write.
		handed bool
		want   bool
	}{
		{source: `acctest.AdminUsername`, want: true},
		{source: `AdminUsername`, want: true},
		{source: `"admin"`, handed: true, want: true},
		{source: "`admin`", handed: true, want: true},
		{source: "`username = \"admin\"`", want: true},
		{source: `"import {\n  to = x.y\n  id = \"admin\"\n}"`, want: true},
		// The name of a role that every workspace has, and of a place.
		{source: `"admin"`},
		{source: `"name = \"admin\""`},
		{source: `"administrator"`, handed: true},
		{source: `"username = \"administrator\""`},
		{source: `name`, handed: true},
		{source: `acctest.AdminPassword`, handed: true},
		{source: `7`, handed: true},
	}
	for _, tc := range tests {
		expression, err := parser.ParseExpr(tc.source)
		if err != nil {
			t.Fatal(err)
		}
		if got := namesTheAdministrator(expression, tc.handed); got != tc.want {
			t.Errorf("namesTheAdministrator(%s, %t) = %t, want %t", tc.source, tc.handed, got, tc.want)
		}
	}
}

// TestAdministratorIsSeenInAFunctionThatWritesToAUser holds the reading of
// a function to what it claims: the name is found where it gets to a write
// by a detour, and a read or a login is left alone. So is the reading of a
// constant and of a variable of the package.
func TestAdministratorIsSeenInAFunctionThatWritesToAUser(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// outside is what the file declares beside the function, and body
		// what the function does.
		outside, body string
		// want is the number of places that are reported.
		want int
		// wantWriting is whether the function, or what is declared beside it,
		// writes to a user.
		wantWriting bool
	}{
		{
			name: "a write that names the administrator", body: `s.admin.SetUserAdmin(ctx, acctest.AdminUsername, false)`,
			want: 1, wantWriting: true,
		},
		{
			name: "the value of the constant, written out", body: `s.admin.DeleteUser(ctx, "admin")`,
			want: 1, wantWriting: true,
		},
		{
			name:        "through a variable",
			body:        "victim := acctest.AdminUsername\ns.admin.SetUserPassword(ctx, victim, password)\n_ = s.oneUser(victim, `is_admin = false`)",
			want:        1,
			wantWriting: true,
		},
		{
			name: "a block of the general helper, with the name put into a text",
			body: `_ = block(userType, "me", fmt.Sprintf("username = %q", acctest.AdminUsername))`,
			want: 1, wantWriting: true,
		},
		{
			name: "a block of the general helper, with the name written out",
			body: "_ = block(userType, `x`, `username = \"admin\"`, `is_admin = false`)",
			want: 1, wantWriting: true,
		},
		{
			name: "an assignment of the general helper, with the name put into a text",
			body: `_ = block(roleAssignmentType, "x", fmt.Sprintf("username = %q", acctest.AdminUsername), "role_id = 1")`,
			want: 1, wantWriting: true,
		},
		{
			name: "a permission of the general helper, with the name written out",
			body: "_ = block(userPermissionType, `x`, `username = \"admin\"`, `resource_type = \"experiment\"`, " +
				"`resource_pattern = \"*\"`, `permission = \"DENY\"`)",
			want: 1, wantWriting: true,
		},
		{
			name: "an assignment that is written out",
			body: "_ = `resource \"mlflow_role_assignment\" \"x\" {\n  username = \"admin\"\n  role_id  = 1\n}`",
			want: 1, wantWriting: true,
		},
		{
			name: "an assignment of the general helper for a user of the test",
			body: "_ = block(roleAssignmentType, `x`, fmt.Sprintf(`username = %q`, name), `role_id = 1`)\n_ = `name = \"admin\"`",
			want: 0, wantWriting: true,
		},
		{
			name: "an import block that is put together",
			body: `_ = fmt.Sprintf("import {\n  to = mlflow_user.x\n  id = %q\n}\n", acctest.AdminUsername)`,
			want: 1, wantWriting: true,
		},
		{
			name: "an import block that is written out",
			body: `_ = "import {\n  to = mlflow_user.x\n  id = \"admin\"\n}\n"`,
			want: 1, wantWriting: true,
		},
		{
			name: "a user of the test, and a read of the administrator",
			body: "_ = s.oneUser(name)\n_, err := s.owner.GetUser(ctx, acctest.AdminUsername)\n_, _ = s.admin.ListUserRoles(ctx, acctest.AdminUsername)",
			want: 0, wantWriting: true,
		},
		{
			// A data source reads, and what it reads may be the administrator.
			name: "a user of the test, and a lookup of the administrator",
			body: "_, _ = s.admin.CreateUser(ctx, name, password)\n_ = userDataBlock(`administrator`, acctest.AdminUsername)",
			want: 0, wantWriting: true,
		},
		{
			// The data source of a user that is written out is no resource of
			// one: the name in it is still seen, because a text does not say
			// which of the two it is.
			name: "a lookup that is written out, in a function that writes to a user",
			body: "_, _ = s.admin.CreateUser(ctx, name, password)\n_ = `data \"mlflow_user\" \"x\" {\n  username = \"admin\"\n}`",
			want: 1, wantWriting: true,
		},
		{
			name: "a user of the test, and a login as the administrator",
			body: "_, _ = admin.CreateUser(ctx, username, password)\n_ = block(acctest.AdminUsername, acctest.AdminPassword)\n" +
				"_ = target.ProviderConfigAs(acctest.AdminUsername, `not-the-password`)\n" +
				"_ = client.Config{Username: acctest.AdminUsername, Password: acctest.AdminPassword}\n" +
				"request.SetBasicAuth(AdminUsername, AdminPassword)",
			want: 0, wantWriting: true,
		},
		{
			// A login in a closure is one too, and so is a write.
			name: "a write in a closure, with the name beside it",
			body: "t.Cleanup(func() { _ = admin.DeleteUser(ctx, name) })\nt.Setenv(`MLFLOW_TRACKING_USERNAME`, acctest.AdminUsername)",
			want: 1, wantWriting: true,
		},
		{
			name: "the role that every workspace has, in a function that writes to a user",
			body: "_ = s.oneUser(name)\n_ = `name = \"admin\"`\n_ = []place{{name: `admin`}}",
			want: 0, wantWriting: true,
		},
		{
			name: "a function that writes to no user", body: "t.Setenv(`MLFLOW_TRACKING_USERNAME`, acctest.AdminUsername)\n_ = `admin`",
			want: 0,
		},
		{
			// The function that applies it has no user in its own text.
			name:    "a configuration of the package, with the name written out",
			outside: "const configuration = `resource \"mlflow_user\" \"x\" {\n  username = \"admin\"\n}`",
			body:    "_ = configuration",
			want:    1, wantWriting: true,
		},
		{
			name: "an import block in a configuration of the package",
			outside: "const configuration = `import {\n  to = mlflow_user.x\n  id = \"admin\"\n}\n\n" +
				"resource \"mlflow_user\" \"x\" {\n  username = \"{{.Name}}\"\n}`",
			want: 1, wantWriting: true,
		},
		{
			name: "a configuration of the package that is put together",
			outside: "var configuration = fmt.Sprintf(\"resource \\\"mlflow_role_assignment\\\" \\\"x\\\" {\\n  username = %q\\n}\", " +
				"acctest.AdminUsername)",
			want: 1, wantWriting: true,
		},
		{
			name: "a configuration of the package for the users of the test, and the role that every workspace has",
			outside: "const (\n\tconfiguration = `resource \"mlflow_user_permission\" \"x\" {\n  username = \"{{.Name}}\"\n}\n\n" +
				"data \"mlflow_role\" \"x\" {\n  name = \"admin\"\n}`\n\tplace = `admin`\n)",
			want: 0, wantWriting: true,
		},
		{
			name:    "a text of the package that writes to no user",
			outside: "const lookup = `data \"mlflow_role\" \"x\" {\n  id = \"admin\"\n}`\n\nvar administrator = acctest.AdminUsername",
			want:    0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := token.NewFileSet()
			source := "package probe_test\n\n" + tc.outside + "\n\nfunc probe() {\n" + tc.body + "\n}\n"
			parsed, err := parser.ParseFile(files, "probe_test.go", source, 0)
			if err != nil {
				t.Fatal(err)
			}
			found, writing := namedInWritingFunctions(files, parsed)
			if len(found) != tc.want {
				t.Errorf("%d places are reported, want %d: %q", len(found), tc.want, found)
			}
			if (writing == 1) != tc.wantWriting {
				t.Errorf("%d functions and declarations write to a user, want one: %t", writing, tc.wantWriting)
			}
		})
	}
}
