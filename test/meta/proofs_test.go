package meta

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
)

// needs is what the test of a proof cannot do without: fields of a test
// step, plan checks, and the second client. Each inner list is a choice;
// one name of every inner list has to appear in the test or in a function
// of its package that the test calls.
var needs = map[acctest.Proof][][]string{
	// A step with a configuration, a check after it, and the server asked
	// through the second client.
	acctest.ProofCreate: {{"Config"}, {"ConfigStateChecks", "Check"}, {"Client"}},
	// The plan after a refresh, which has to be empty.
	acctest.ProofIdempotent: {{"RefreshState"}, {"ExpectEmptyPlan"}},
	acctest.ProofImport:     {{"ImportState"}, {"ImportStateVerify"}},
	acctest.ProofUpdate:     {{"ResourceActionUpdate"}, {"Client"}},
	acctest.ProofReplace: {
		{"ResourceActionReplace", "ResourceActionDestroyBeforeCreate", "ResourceActionCreateBeforeDestroy"}, {"Client"},
	},
	// Something done before the step, behind Terraform's back, and a plan
	// that is not empty.
	acctest.ProofDriftChanged: {{"PreConfig"}, {"ExpectNonEmptyPlan", "ResourceActionUpdate"}, {"Client"}},
	acctest.ProofDriftDeleted: {{"PreConfig"}, {"ResourceActionCreate", "ResourceActionUpdate"}, {"Client"}},
	// The server asked after the destroy.
	acctest.ProofDestroy: {{"CheckDestroy"}, {"Client"}},
	// A step that destroys, between two that apply.
	acctest.ProofRecreate: {{"Destroy"}, {"Client"}},
}

// testFunctions parses the tests of internal/provider and returns, for
// every function and method of the package, the names its body uses.
func testFunctions(t *testing.T) map[string][]string {
	t.Helper()
	used := map[string][]string{}
	for _, file := range glob(t, "internal/provider/*_test.go") {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, read(t, file), 0)
		if err != nil {
			t.Fatal(err)
		}
		// The acceptance tests are in the package of the tests, not in the
		// provider's own.
		if !strings.HasSuffix(parsed.Name.Name, "_test") {
			continue
		}
		for _, declaration := range parsed.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Body == nil {
				continue
			}
			var names []string
			ast.Inspect(function.Body, func(node ast.Node) bool {
				if identifier, ok := node.(*ast.Ident); ok {
					names = append(names, identifier.Name)
				}
				return true
			})
			used[function.Name.Name] = append(used[function.Name.Name], names...)
		}
	}
	if len(used) == 0 {
		t.Fatal("internal/provider has no test functions; the test reads the wrong files")
	}
	return used
}

// reach returns every name a function uses, itself or through the
// functions of its package that it calls, and how often: each function is
// read once, however many times it is called.
func reach(functions map[string][]string, start string) map[string]int {
	seen, names := map[string]bool{start: true}, map[string]int{}
	for queue := []string{start}; len(queue) > 0; queue = queue[1:] {
		for _, name := range functions[queue[0]] {
			names[name]++
			if _, isFunction := functions[name]; isFunction && !seen[name] {
				seen[name] = true
				queue = append(queue, name)
			}
		}
	}
	return names
}

// TestEveryResourceHasTheNineProofs: a resource without one of the nine
// proofs has a part of its life that no test ever saw on a server. The
// table of internal/acctest names the test of each proof; this test holds
// the table to the resources the provider registers and to the tests that
// exist, and each named test to the constructs its proof needs.
//
// It reads names, not meanings: it cannot tell whether a check compares
// the right thing. What it rules out is a proof that nobody wrote, a row
// that points at a test that was renamed, and a test that was thinned out
// until the step that made the proof was gone. That the tests run and pass
// in every lane is counted by hack/testacc.sh, which fails on a skip.
//
// Where one test holds a proof for several resources, the names do not say
// for which of them a step is. One proof is counted all the same: an import
// is a step of its own for each resource, so a test that holds the import
// of two has two such steps, each with its verification. For the other
// proofs of such a test, a step that was thinned out for one resource is
// found by the test itself, whose checks name every resource.
func TestEveryResourceHasTheNineProofs(t *testing.T) {
	t.Parallel()
	_, resources := registered(t)
	functions := testFunctions(t)
	if len(needs) != len(acctest.Proofs()) {
		t.Fatalf("this test knows what %d proofs need, and there are %d", len(needs), len(acctest.Proofs()))
	}
	// imported are the resources whose import each test holds.
	imported := map[string][]string{}
	for _, resource := range resources {
		row := acctest.ProofsOf(resource)
		if len(row) == 0 {
			t.Errorf("%s has no row in the table of proofs in internal/acctest/proofs.go", resource)
			continue
		}
		for _, proof := range acctest.Proofs() {
			name := row[proof]
			if !strings.HasPrefix(name, "TestAcc") {
				t.Errorf("%s, proof %q: the table names %q; an acceptance test starts with TestAcc, which is what "+
					"hack/testacc.sh runs and counts", resource, proof, name)
				continue
			}
			if _, exists := functions[name]; !exists {
				t.Errorf("%s, proof %q: the table names %s, and internal/provider has no such test", resource, proof, name)
				continue
			}
			if proof == acctest.ProofImport {
				imported[name] = append(imported[name], resource)
			}
			uses := reach(functions, name)
			for _, choice := range needs[proof] {
				if !slices.ContainsFunc(choice, func(needed string) bool { return uses[needed] > 0 }) {
					t.Errorf("%s, proof %q: %s uses none of %v, without which the proof cannot be made",
						resource, proof, name, choice)
				}
			}
		}
	}
	shared := 0
	for name, held := range imported {
		if len(held) > 1 {
			shared++
		}
		uses := reach(functions, name)
		for _, field := range []string{"ImportState", "ImportStateVerify"} {
			if uses[field] < len(held) {
				t.Errorf("%s holds the import of %v and sets %s %d times, want once for each of them: the import of one "+
					"would be verified and pass for both", name, held, field, uses[field])
			}
		}
	}
	if shared == 0 {
		t.Error("no test holds the import of two resources; the count of the import steps looks at nothing")
	}
}

// TestReach holds the reading of the test files to what it claims: names
// are found in the function itself and in the helpers it calls, and not in
// functions it does not call.
func TestReach(t *testing.T) {
	t.Parallel()
	functions := map[string][]string{
		"TestAccThing_basic": {"resource", "Test", "steps", "CheckDestroy"},
		"steps":              {"Config", "holds", "steps"},
		"holds":              {"Client"},
		"unrelated":          {"ImportStateVerify"},
	}
	got := reach(functions, "TestAccThing_basic")
	for _, name := range []string{"CheckDestroy", "Config", "Client", "holds"} {
		if got[name] == 0 {
			t.Errorf("reach() lacks %q, which the test uses itself or through a helper", name)
		}
	}
	if got["ImportStateVerify"] != 0 {
		t.Error("reach() has a name of a function the test does not call")
	}
	// A helper that names itself and is named twice is read once.
	if got["steps"] != 2 || got["Config"] != 1 {
		t.Errorf("reach() counts steps %d times and Config %d times, want 2 and 1", got["steps"], got["Config"])
	}
}
