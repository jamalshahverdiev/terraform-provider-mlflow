package client

import (
	"cmp"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

// MLflow removes and moves routes between releases. The tests of this file
// hold every request the client can send to the routes that the tested
// releases serve, as hack/mlflow-routes.sh read them off each release
// (testdata/routes-<release>.txt).
//
// What the client sends is not kept in a list beside it. It is found in two
// ways that have to agree. The code says where a request is built: every
// request is a literal of the type request, and the functions that have one
// are read from the source. The tests say what is sent: every call of the
// tables that the tests of the other files share (everyCall) is made once
// against a server that writes down the request, together with the
// functions of this package that were on the stack. A function that builds
// a request and was on no stack is a call that no table has, and its route
// would be held to nothing.
//
// A stack tells that a function ran, not which of the routes it can choose
// it sent. So the source is also held to what makes the two the same: the
// method and the path of a request are written into its literal, from
// constants, the parameters of the function and the helpers that build a
// path, and nothing outside do.go makes a request of net/http. What is left
// open is said in the development guide, under "Tests".

// sentRequest is one request as it left the client.
type sentRequest struct {
	method string
	// path is the path as it was sent, with what is escaped in it.
	path string
	// stack holds the functions of this package that were being run, the
	// innermost first, named as the source names them.
	stack []string
}

// route is the request without what it was sent for.
func (s sentRequest) route() string {
	return s.method + " " + s.path
}

// recordingTransport writes down every request on its way out.
type recordingTransport struct {
	next http.RoundTripper
	mu   sync.Mutex
	sent []sentRequest
}

func (r *recordingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	// net/http calls the transport on the goroutine of the caller, so the
	// stack leads back to the method of the client that sent the request.
	callers := make([]uintptr, 64)
	frames := runtime.CallersFrames(callers[:runtime.Callers(2, callers)])
	var stack []string
	for {
		frame, more := frames.Next()
		if name, ours := strings.CutPrefix(frame.Function, packagePath+"."); ours {
			stack = append(stack, sourceName(name))
		}
		if !more {
			break
		}
	}
	r.mu.Lock()
	r.sent = append(r.sent, sentRequest{method: request.Method, path: request.URL.EscapedPath(), stack: stack})
	r.mu.Unlock()
	return r.next.RoundTrip(request)
}

// packagePath is the import path of this package, as the runtime names its
// functions.
var packagePath = reflect.TypeFor[Client]().PkgPath()

var (
	closureSuffix = regexp.MustCompile(`(\.func\d+|\.gowrap\d+|\.\d+)+$`)
	typeArguments = regexp.MustCompile(`\[[^\]]*\]`)
)

// sourceName turns the name the runtime gives a function into the one the
// source gives it: a function literal counts as the function it is written
// in, and a generic function has no type arguments.
func sourceName(runtimeName string) string {
	return closureSuffix.ReplaceAllString(typeArguments.ReplaceAllString(runtimeName, ""), "")
}

func TestSourceName(t *testing.T) {
	t.Parallel()
	for runtimeName, want := range map[string]string{
		"(*Client).GetExperiment":         "(*Client).GetExperiment",
		"(*Client).ListWebhooks.func1":    "(*Client).ListWebhooks",
		"(*Client).ListWebhooks.func1.2":  "(*Client).ListWebhooks",
		"collect[...]":                    "collect",
		"collect[go.shape.struct {}]":     "collect",
		"(*Client).Server.gowrap1":        "(*Client).Server",
		"everyCall.func3":                 "everyCall",
		"(*recordingTransport).RoundTrip": "(*recordingTransport).RoundTrip",
	} {
		if got := sourceName(runtimeName); got != want {
			t.Errorf("sourceName(%q) = %q, want %q", runtimeName, got, want)
		}
	}
}

// everyCall returns the calls of every table the tests of this package
// have. A table that is not listed here leaves its methods without a
// request, which TestEveryRequestOfTheClientIsSentByATest reports.
func everyCall(t *testing.T) []apiCall {
	t.Helper()
	return slices.Concat(
		experimentCalls(t), runCalls(t), registryCalls(t), webhookCalls(t),
		gatewayCalls(t), endpointCalls(t), budgetPolicyCalls(t),
		workspaceCalls(t), datasetCalls(t), keptCalls(t), roleCalls(t), userCalls(t), userPermissionCalls(t),
		callsWithTestsOfTheirOwn(),
	)
}

// callsWithTestsOfTheirOwn are the calls that no table of another file has,
// because the checks those tables go through do not fit them. They are
// here for what they send, and only that is looked at.
func callsWithTestsOfTheirOwn() []apiCall {
	return []apiCall{
		{
			// The id of the trace is chosen anew for every call, so the body
			// is no fixed text: TestCreateTrace.
			name: "CreateTrace", route: tracesCreate,
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateTrace(ctx, "23")
				return err
			},
		},
		{
			// It goes to the route that also tells what the server is, so an
			// answer of the table would be the answer to that question too:
			// TestPingWorkspace.
			name: "PingWorkspace", route: "GET /version",
			invoke: func(ctx context.Context, c *Client) error {
				return c.PingWorkspace(ctx)
			},
		},
	}
}

// sentByEveryCall makes every call once and returns what the client sent,
// the questions it asks a server before its first call included.
func sentByEveryCall(t *testing.T) []sentRequest {
	t.Helper()
	calls := everyCall(t)
	// Each call sends its own request after the three questions about the
	// server.
	sent := make([]sentRequest, 0, 4*len(calls))
	for _, call := range calls {
		routes := authServer(t)
		routes["GET /api/3.0/mlflow/server-info"] = reply{
			status: http.StatusOK, body: `{"store_type":"SqlStore","workspaces_enabled":true}`,
		}
		if _, answered := routes[call.route]; !answered {
			status := http.StatusOK
			if call.success == "" {
				status = http.StatusNoContent
			}
			routes[call.route] = reply{status: status, body: call.success}
		}
		server := newFake(t, routes)
		c, _ := newTestClient(t, server.URL)
		recorder := &recordingTransport{next: c.http.Transport}
		c.http.Transport = recorder

		// What the call returns is left to the tests of the call. A call
		// that fails has sent its request all the same, and one that sends
		// to a route the server of the table does not have is the one this
		// is looking for.
		_ = call.invoke(t.Context(), c)
		sent = append(sent, recorder.sent...)
	}
	if len(sent) == 0 {
		t.Fatal("no call sent a request; the transport that writes them down is not the one the client uses")
	}
	return sent
}

// source is what the code of the client says about its requests.
type source struct {
	// builders are the functions that have a literal of the type request,
	// each with the number of its literals.
	builders map[string]int
	// calls holds, for every function, the names of what it calls, without
	// the receiver.
	calls map[string][]string
	// exported are the exported methods of the client.
	exported []string
	// otherwise are the places where a request is made in a way that the
	// requests of the tables say nothing about, each with what it is.
	otherwise []string
}

const (
	// requestType is the name of the type every request of the client is a
	// value of.
	requestType = "request"
	// onePath is the file with the one path every request takes.
	onePath = "do.go"
	// clientFile is the file in which the one HTTP client is made.
	clientFile = "client.go"
	// httpField is the field of the client that holds it.
	httpField = "http"
)

// routeFields are the fields of a request that say which route it is for.
var routeFields = []string{"method", "path"}

// ofNetHTTP says in which file a name of net/http may be written: each of
// them makes a request or sends one, which is the business of do.go, or is
// the client that sends, which client.go makes once. A name with no file is
// written nowhere.
var ofNetHTTP = map[string]string{
	"NewRequest": onePath, "NewRequestWithContext": onePath,
	"Get": "", "Head": "", "Post": "", "PostForm": "", "DefaultClient": "",
	"Client": clientFile,
}

// readSource reads the files of this package that are no tests.
func readSource(t *testing.T) source {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := source{builders: map[string]int{}, calls: map[string][]string{}}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		if err := found.read(file, nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(found.builders) == 0 || len(found.exported) == 0 {
		t.Fatalf("the source of the client has %d functions that build a request and %d exported methods; "+
			"the test reads the wrong files", len(found.builders), len(found.exported))
	}
	return found
}

// reporter writes down a place of the source and what is wrong there.
type reporter func(node ast.Node, format string, args ...any)

// read adds what one file says. The content is nil for a file that is read
// where it is, and the text of one that a test made up.
func (s *source) read(file string, content any) error {
	fileSet := token.NewFileSet()
	parsed, err := parser.ParseFile(fileSet, file, content, parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	report := func(node ast.Node, format string, args ...any) {
		s.otherwise = append(s.otherwise, fileSet.Position(node.Pos()).String()+": "+fmt.Sprintf(format, args...))
	}
	pastTheOnePath(parsed, file, report)
	for _, declaration := range parsed.Decls {
		function, isFunction := declaration.(*ast.FuncDecl)
		if !isFunction || function.Body == nil {
			continue
		}
		name := declaredName(function)
		if function.Recv != nil && function.Name.IsExported() && strings.HasSuffix(name, "Client)."+function.Name.Name) {
			s.exported = append(s.exported, name)
		}
		s.readFunction(name, function.Body, report)
	}
	return nil
}

// pastTheOnePath reports what makes or sends a request of net/http in a
// file that is not the one for it, anywhere in the file, the variables of
// the package included.
func pastTheOnePath(parsed *ast.File, file string, report reporter) {
	ast.Inspect(parsed, func(node ast.Node) bool {
		selected, isSelector := node.(*ast.SelectorExpr)
		if !isSelector {
			return true
		}
		if selected.Sel.Name == httpField && file != onePath {
			report(node, "the HTTP client is used outside %s; %s", onePath, throughDo)
		}
		from, isPackage := selected.X.(*ast.Ident)
		where, held := ofNetHTTP[selected.Sel.Name]
		switch {
		case !held || !isPackage || from.Name != "http" || file == where:
		case where == "":
			report(node, "http.%s; %s", selected.Sel.Name, throughDo)
		default:
			report(node, "http.%s outside %s; %s", selected.Sel.Name, where, throughDo)
		}
		return true
	})
}

// readFunction adds the requests a function builds and the functions it
// calls, and reports a request whose route the tables do not settle.
func (s *source) readFunction(name string, body *ast.BlockStmt, report reporter) {
	set := setIn(body)
	ast.Inspect(body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.CompositeLit:
			if isRequestType(node.Type) {
				s.builders[name]++
				for _, problem := range openRoute(node, set) {
					report(node, "%s %s", name, problem)
				}
			}
		case *ast.ValueSpec:
			if isRequestType(node.Type) {
				report(node, "%s", noLiteral)
			}
		case *ast.AssignStmt:
			for _, target := range node.Lhs {
				field, isField := target.(*ast.SelectorExpr)
				if isField && slices.Contains(routeFields, field.Sel.Name) {
					report(node, "%s sets the %s of a request after its literal; %s", name, field.Sel.Name, writeItThere)
				}
			}
		case *ast.CallExpr:
			if called, isIdent := node.Fun.(*ast.Ident); isIdent && called.Name == "new" &&
				len(node.Args) == 1 && isRequestType(node.Args[0]) {
				report(node, "%s", noLiteral)
			}
			if called := calledName(node); called != "" {
				s.calls[name] = append(s.calls[name], called)
			}
		}
		return true
	})
}

// calledName is the name of what a call calls, without the receiver; empty
// for a call of something that has no name.
func calledName(call *ast.CallExpr) string {
	switch called := call.Fun.(type) {
	case *ast.Ident:
		return called.Name
	case *ast.SelectorExpr:
		return called.Sel.Name
	case *ast.IndexExpr:
		// A generic function that is given its type.
		if generic, isIdent := called.X.(*ast.Ident); isIdent {
			return generic.Name
		}
	}
	return ""
}

// What a report says to do.
const (
	noLiteral = "a request that is no literal; write `request{...}`, which is how this test finds the requests " +
		"of the client"
	writeItThere = "a test sends one of the routes such a function can choose, and the others are held to no " +
		"list. Write the method and the path into the literal, and give a second route a function of its own"
	throughDo = "a request that does not go through `do` is held to no list of routes. Send it as a " +
		"`request{...}`, through `call`"
	addTheCall = "add the call to the table of its file, and the table to everyCall"
)

func isRequestType(expression ast.Expr) bool {
	named, isIdent := expression.(*ast.Ident)
	return isIdent && named.Name == requestType
}

// setIn returns the names that the body of a function gives a value: its
// variables, and a parameter that it changes.
func setIn(body *ast.BlockStmt) map[string]bool {
	names := map[string]bool{}
	add := func(targets ...ast.Expr) {
		for _, target := range targets {
			if named, isIdent := target.(*ast.Ident); isIdent {
				names[named.Name] = true
			}
		}
	}
	ast.Inspect(body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			add(node.Lhs...)
		case *ast.RangeStmt:
			add(node.Key, node.Value)
		case *ast.ValueSpec:
			for _, named := range node.Names {
				names[named.Name] = true
			}
		}
		return true
	})
	return names
}

// openRoute says what in the literal of a request leaves its route open:
// a method or a path that is not there, or one that is read from a name the
// function gives a value itself. Such a name can hold another route in
// another branch, and a test sends the route of one.
func openRoute(literal *ast.CompositeLit, set map[string]bool) []string {
	var problems []string
	given := map[string]bool{}
	for _, element := range literal.Elts {
		pair, keyed := element.(*ast.KeyValueExpr)
		if !keyed {
			return []string{"builds a request without the names of its fields; " + writeItThere}
		}
		field, isIdent := pair.Key.(*ast.Ident)
		if !isIdent || !slices.Contains(routeFields, field.Name) {
			continue
		}
		given[field.Name] = true
		// What is selected is the name of a field, or of something in a
		// package, and no variable of the function. The selection is met
		// before the name is.
		selected := map[*ast.Ident]bool{}
		ast.Inspect(pair.Value, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.SelectorExpr:
				selected[node.Sel] = true
			case *ast.Ident:
				if set[node.Name] && !selected[node] {
					problems = append(problems, fmt.Sprintf("takes the %s of its request from %s, which it sets "+
						"itself; %s", field.Name, node.Name, writeItThere))
				}
			}
			return true
		})
	}
	for _, field := range routeFields {
		if !given[field] {
			problems = append(problems, fmt.Sprintf("builds a request whose literal has no %s; %s", field, writeItThere))
		}
	}
	return problems
}

// declaredName names a function as the runtime does: "(*Client).Server"
// for a method, the bare name for a function.
func declaredName(function *ast.FuncDecl) string {
	if function.Recv == nil || len(function.Recv.List) == 0 {
		return function.Name.Name
	}
	receiver := function.Recv.List[0].Type
	pointer := ""
	if star, isPointer := receiver.(*ast.StarExpr); isPointer {
		pointer, receiver = "*", star.X
	}
	if generic, isGeneric := receiver.(*ast.IndexExpr); isGeneric {
		receiver = generic.X
	}
	typeName := "?"
	if named, isIdent := receiver.(*ast.Ident); isIdent {
		typeName = named.Name
	}
	if pointer == "" {
		return typeName + "." + function.Name.Name
	}
	return "(" + pointer + typeName + ")." + function.Name.Name
}

// bareName is the name of a function as a call writes it.
func bareName(declared string) string {
	return declared[strings.LastIndex(declared, ".")+1:]
}

// reachesABuilder reports whether a function builds a request or calls,
// through any number of others, one that does. A call is followed by its
// name alone, so two methods of one name count as one: that can make a
// method look like one that sends, and never the other way round.
func (s source) reachesABuilder(start string) bool {
	byBareName := map[string][]string{}
	for declared := range s.calls {
		byBareName[bareName(declared)] = append(byBareName[bareName(declared)], declared)
	}
	for declared := range s.builders {
		if _, calls := s.calls[declared]; !calls {
			byBareName[bareName(declared)] = append(byBareName[bareName(declared)], declared)
		}
	}
	seen := map[string]bool{}
	var visit func(declared string) bool
	visit = func(declared string) bool {
		if seen[declared] {
			return false
		}
		seen[declared] = true
		if s.builders[declared] > 0 {
			return true
		}
		for _, called := range s.calls[declared] {
			if slices.ContainsFunc(byBareName[called], visit) {
				return true
			}
		}
		return false
	}
	return visit(start)
}

// unsent returns what the source builds and the requests do not show: a
// function with a request that was on no stack, and an exported method
// that leads to one and was on no stack either.
func unsent(code source, sent []sentRequest) []string {
	onAStack := map[string]bool{}
	for _, request := range sent {
		for _, function := range request.stack {
			onAStack[function] = true
		}
	}
	var problems []string
	for _, builder := range slices.Sorted(mapKeys(code.builders)) {
		if !onAStack[builder] {
			problems = append(problems, builder+" builds a request that no call of the tables sends; "+addTheCall)
		}
		if code.builders[builder] > 1 {
			// Which of them a call sent is more than a stack tells.
			problems = append(problems, fmt.Sprintf("%s builds %d requests; build each in a function of its own, "+
				"so that a test can tell that each was sent", builder, code.builders[builder]))
		}
	}
	for _, method := range slices.Sorted(slices.Values(code.exported)) {
		if code.reachesABuilder(method) && !onAStack[method] {
			problems = append(problems, method+" sends a request and no call of the tables makes it; "+addTheCall)
		}
	}
	return append(problems, code.otherwise...)
}

func mapKeys(counts map[string]int) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for key := range counts {
			if !yield(key) {
				return
			}
		}
	}
}

// TestEveryRequestOfTheClientIsSentByATest: the routes of the client are
// what its tests send, so a method that no table calls would be held to no
// list of routes.
func TestEveryRequestOfTheClientIsSentByATest(t *testing.T) {
	t.Parallel()
	for _, problem := range unsent(readSource(t), sentByEveryCall(t)) {
		t.Error(problem)
	}
}

// TestUnsentRequestsAreNoticed shows what TestEveryRequestOfTheClientIsSentByATest
// reports, on a client that is made up.
func TestUnsentRequestsAreNoticed(t *testing.T) {
	t.Parallel()
	code := source{
		builders: map[string]int{"(*Client).GetThing": 1, "(*Client).listThings": 1, "(*Client).ask": 2},
		calls: map[string][]string{
			"(*Client).GetThing":    {"call"},
			"(*Client).ListThings":  {"collect", "listThings"},
			"(*Client).ThingExists": {"GetThing"},
			"(*Client).Name":        {"String"},
			"(*Client).listThings":  {"call"},
			"(*Client).ask":         {"do"},
		},
		exported:  []string{"(*Client).GetThing", "(*Client).ListThings", "(*Client).ThingExists", "(*Client).Name"},
		otherwise: []string{"thing.go:7:2: " + noLiteral},
	}
	sent := []sentRequest{{
		method: http.MethodGet, path: "/things/get",
		stack: []string{"(*recordingTransport).RoundTrip", "(*Client).do", "(*Client).call", "(*Client).GetThing"},
	}}
	want := []string{
		"(*Client).ask builds a request that no call of the tables sends; " + addTheCall,
		"(*Client).ask builds 2 requests; build each in a function of its own, so that a test can tell that each was sent",
		"(*Client).listThings builds a request that no call of the tables sends; " + addTheCall,
		"(*Client).ListThings sends a request and no call of the tables makes it; " + addTheCall,
		"(*Client).ThingExists sends a request and no call of the tables makes it; " + addTheCall,
		"thing.go:7:2: " + noLiteral,
	}
	if got := unsent(code, sent); !slices.Equal(got, want) {
		t.Errorf("unsent() =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// TestRequestsThatNoTableFollowsAreNoticed shows what the source is refused
// for, on files that are made up: the ways in which a request could be sent
// while every function with a literal was on the stack of a test.
func TestRequestsThatNoTableFollowsAreNoticed(t *testing.T) {
	t.Parallel()
	const start = "package client\n\n"
	tests := []struct {
		name string
		// file is the name of the made-up file; thing.go unless it is given.
		file string
		code string
		// want are the reports without the places, which wantAt has for one.
		want   []string
		wantAt string
	}{
		{
			name: "the route is in the literal",
			code: `func (c *Client) getThing(ctx context.Context, route, id string) error {
	query := url.Values{"id": {id}}
	var out thing
	return c.call(ctx, request{method: http.MethodGet, path: api2 + route + "/" + url.PathEscape(id), query: query}, &out)
}

func (c *Client) ListThings(ctx context.Context) ([]Thing, error) {
	return collect(ctx, func(token string) ([]Thing, string, error) {
		query := url.Values{}
		err := c.call(ctx, request{method: http.MethodGet, path: thingPath(token), query: query}, nil)
		return nil, "", err
	})
}`,
		},
		{
			// The shape of a fix for a route that MLflow moved.
			name: "a branch chooses the path",
			code: `func (c *Client) TestThing(ctx context.Context, id string) error {
	path := thingPath(id) + "/test"
	if len(id) > 100 {
		path = thingPath(id) + "/deliver"
	}
	return c.call(ctx, request{method: http.MethodPost, path: path}, nil)
}`,
			want:   []string{"(*Client).TestThing takes the path of its request from path, which it sets itself; " + writeItThere},
			wantAt: "thing.go:8:21: ",
		},
		{
			name: "a branch chooses the method, and a parameter is given another value",
			code: `func (c *Client) SetThing(ctx context.Context, route string, exists bool) error {
	var method = http.MethodPost
	if exists {
		method, route = http.MethodPatch, "/things/update"
	}
	return c.call(ctx, request{method: method, path: api2 + route}, nil)
}`,
			want: []string{
				"(*Client).SetThing takes the method of its request from method, which it sets itself; " + writeItThere,
				"(*Client).SetThing takes the path of its request from route, which it sets itself; " + writeItThere,
			},
		},
		{
			name: "the path is a field of a variable, or the value of a loop",
			code: `func (c *Client) sweep(ctx context.Context, paths []string) error {
	chosen := c.choose()
	for _, path := range paths {
		_ = c.call(ctx, request{method: http.MethodDelete, path: path}, nil)
	}
	return c.call(ctx, request{method: http.MethodGet, path: chosen.path}, nil)
}`,
			want: []string{
				"(*Client).sweep takes the path of its request from path, which it sets itself; " + writeItThere,
				"(*Client).sweep takes the path of its request from chosen, which it sets itself; " + writeItThere,
			},
		},
		{
			name: "the route comes after the literal, or not at all",
			code: `func (c *Client) late(ctx context.Context) error {
	r := request{method: http.MethodGet}
	r.path = "/later"
	return c.call(ctx, r, nil)
}

func (c *Client) bare(ctx context.Context) error {
	return c.call(ctx, request{http.MethodGet, "/version"}, nil)
}`,
			want: []string{
				"(*Client).late builds a request whose literal has no path; " + writeItThere,
				"(*Client).late sets the path of a request after its literal; " + writeItThere,
				"(*Client).bare builds a request without the names of its fields; " + writeItThere,
			},
		},
		{
			name: "a request that is no literal",
			code: `func (c *Client) empty(ctx context.Context) error {
	var r request
	return c.call(ctx, r, new(request))
}`,
			want: []string{noLiteral, noLiteral},
		},
		{
			// A method that no table calls, and that no literal gives away.
			name: "a request past the one path",
			code: `var fallback = http.DefaultClient

func (c *Client) PauseThing(ctx context.Context, id string) error {
	out, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base.String()+"/pause", nil)
	if err != nil {
		return err
	}
	_, err = c.http.Do(out)
	return err
}

func probe(address string) error {
	own := &http.Client{}
	_, err := own.Get(address)
	_, err = http.Get(address)
	return err
}`,
			want: []string{
				"http.DefaultClient; " + throughDo,
				"http.NewRequestWithContext outside do.go; " + throughDo,
				"the HTTP client is used outside do.go; " + throughDo,
				"http.Client outside client.go; " + throughDo,
				"http.Get; " + throughDo,
			},
		},
		{
			name: "the one path itself", file: onePath,
			code: `func (c *Client) do(ctx context.Context, r request) error {
	out, err := http.NewRequestWithContext(ctx, r.method, c.base.JoinPath(r.path).String(), nil)
	if err != nil {
		return err
	}
	_, err = c.http.Do(out)
	return err
}`,
		},
		{
			name: "where the client is made", file: clientFile,
			code: `func New() *Client {
	return &Client{http: &http.Client{Timeout: time.Minute}}
}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			file := cmp.Or(tc.file, "thing.go")
			found := source{builders: map[string]int{}, calls: map[string][]string{}}
			if err := found.read(file, start+tc.code); err != nil {
				t.Fatal(err)
			}
			got := make([]string, 0, len(found.otherwise))
			for _, report := range found.otherwise {
				place, said, _ := strings.Cut(report, ": ")
				if !strings.HasPrefix(place, file+":") {
					t.Errorf("the report %q does not start with its place in %s", report, file)
				}
				got = append(got, said)
			}
			slices.Sort(got)
			want := slices.Sorted(slices.Values(tc.want))
			if !slices.Equal(got, want) {
				t.Errorf("the reports are\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
			}
			if tc.wantAt != "" && (len(found.otherwise) != 1 || !strings.HasPrefix(found.otherwise[0], tc.wantAt)) {
				t.Errorf("the reports are %q, want one at %s", found.otherwise, tc.wantAt)
			}
		})
	}
}

// area is a part of MLflow's API and the row of the capability table that
// says from which release on a server has it.
type area struct {
	// prefix is what the paths of the area start with.
	prefix  string
	feature capability.Feature
}

// areas says for every path the client sends which row of the capability
// table it belongs to. It is the one thing a new part of the API adds here
// by hand: the table does not know paths, and the client does not know the
// table. A path that fits none fails the tests of the routes.
var areas = []area{
	// What the provider asks every server before anything else, and the
	// experiments: older than every release the provider accepts.
	{"/version", capability.Tracking},
	{api3 + "/server-info", capability.Tracking},
	{api2 + "/experiments/", capability.Tracking},
	{api2 + "/runs/", capability.Tracking},
	{api2 + "/logged-models", capability.Tracking},
	{api3 + "/traces", capability.Tracking},
	{api2 + "/registered-models/", capability.Registry},
	{api2 + "/model-versions/", capability.Registry},
	{webhooksPath, capability.Webhooks},
	{gatewaySecretsPath, capability.Gateway},
	{gatewayModelDefinitionsPath, capability.Gateway},
	{gatewayEndpointsPath, capability.Gateway},
	{gatewayBudgetsPath, capability.GatewayBudgets},
	// The call of a model through an endpoint, which is not under /api.
	{"/gateway/", capability.Gateway},
	{api3 + "/workspaces", capability.Workspaces},
	// What a workspace holds besides what the provider manages, asked for
	// before a workspace is deleted, and so of a server that has them.
	{api3 + "/datasets/", capability.Workspaces},
	{api3 + "/gateway/guardrails/", capability.Gateway},
	{mcpServersPath, capability.MCPServers},
	{skillsPath, capability.Skills},
	{api2 + "/users/", capability.Auth},
	{api3 + "/users/", capability.Auth},
	{api3 + "/roles/", capability.Roles},
}

// since returns the first release that has the path, by the capability
// table.
func since(path string) (capability.Version, error) {
	for _, known := range areas {
		if !strings.HasPrefix(path, known.prefix) {
			continue
		}
		row, found := capability.Lookup(known.feature)
		if !found {
			return capability.Version{}, fmt.Errorf("%q is in no row of the capability table", known.feature)
		}
		return row.Since, nil
	}
	return capability.Version{}, fmt.Errorf("%s is in no area of the API that this test knows; say in `areas` "+
		"which row of the capability table it belongs to", path)
}

// served is the list of the routes of one release.
type served struct {
	release capability.Version
	// file is where the list was read from, for the messages.
	file string
	// routes are the routes a request can be for, and listed the number of
	// all that the list has.
	routes []servedRoute
	listed int
}

type servedRoute struct {
	method  string
	pattern *regexp.Regexp
}

// A value in the path of a route, as hack/mlflow-routes.py writes it:
// `<name>` for one segment, `<path:name>` for the rest of the path.
var routeParameter = regexp.MustCompile(`<(path:)?\w+>`)

// routesEveryReleaseHas are in every list that was read off a server.
var routesEveryReleaseHas = []string{"GET /health", "GET /version"}

// listOf is what the first line of a list starts with. The release follows,
// as the MLflow that was asked for its routes names itself.
const listOf = "# MLflow "

// readServed reads a list of routes. A list that is empty, out of order or
// without the routes every release has was not written by
// hack/mlflow-routes.sh, and proves nothing. Neither does the list of
// another release: no route has gone between the tested ones, so the list of
// the newest would stand in for the oldest without a sign.
func readServed(release capability.Version, file string) (served, error) {
	list := served{release: release, file: file}
	content, err := os.ReadFile(file)
	if err != nil {
		return list, fmt.Errorf("the routes of MLflow %s: %w", release, err)
	}
	lines := strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")
	if want := listOf + release.String(); lines[0] != want {
		return list, fmt.Errorf("%s starts with %q and not with %q, so it is not what hack/mlflow-routes.sh read off "+
			"MLflow %s", file, lines[0], want, release)
	}
	lines = lines[1:]
	if !slices.IsSorted(lines) {
		return list, fmt.Errorf("%s is not sorted, so it is not what hack/mlflow-routes.sh wrote", file)
	}
	list.listed = len(lines)
	for number, line := range lines {
		method, path, found := strings.Cut(line, " ")
		if !found || method == "" || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, " \t") {
			return list, fmt.Errorf("%s:%d: %q is no route: a method, a space and a path", file, number+1, line)
		}
		// A value that takes the rest of the path matches every path below
		// it, and a route of the client that is gone would go on matching
		// the route of the UI's files. No request of the client is for such
		// a route, so none is matched by one.
		if strings.Contains(path, "<path:") {
			continue
		}
		var pattern strings.Builder
		pattern.WriteString("^")
		rest := path
		for {
			at := routeParameter.FindStringIndex(rest)
			if at == nil {
				break
			}
			pattern.WriteString(regexp.QuoteMeta(rest[:at[0]]) + "[^/]+")
			rest = rest[at[1]:]
		}
		pattern.WriteString(regexp.QuoteMeta(rest) + "$")
		compiled, err := regexp.Compile(pattern.String())
		if err != nil {
			return list, fmt.Errorf("%s:%d: %w", file, number+1, err)
		}
		list.routes = append(list.routes, servedRoute{method: method, pattern: compiled})
	}
	for _, route := range routesEveryReleaseHas {
		if !slices.Contains(lines, route) {
			return list, fmt.Errorf("%s does not have %s, which every release of MLflow has", file, route)
		}
	}
	return list, nil
}

// has reports whether the release serves a request.
func (s served) has(method, path string) bool {
	return slices.ContainsFunc(s.routes, func(route servedRoute) bool {
		return route.method == method && route.pattern.MatchString(path)
	})
}

// missingFrom returns one sentence for every request that a release has to
// serve by the capability table and does not have a route for. A route that
// is newer than the release is not looked for: the provider does not send
// it to such a server.
func missingFrom(list served, sent []sentRequest) []string {
	var problems []string
	told := map[string]bool{}
	for _, request := range sent {
		if told[request.route()] {
			continue
		}
		told[request.route()] = true
		first, err := since(request.path)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		if list.release.Less(first) || list.has(request.method, request.path) {
			continue
		}
		// The outermost method of the client on the stack is the one that
		// was called.
		sender := "the client"
		for _, function := range request.stack {
			if strings.Contains(function, "Client).") {
				sender = function
			}
		}
		problems = append(problems, fmt.Sprintf("MLflow %s has no route for %s, which %s sends (%s)",
			list.release, request.route(), sender, list.file))
	}
	return problems
}

// TestEveryRouteOfTheClientIsOneTheTestedReleasesServe holds the client to
// the routes of each tested release.
func TestEveryRouteOfTheClientIsOneTheTestedReleasesServe(t *testing.T) {
	t.Parallel()
	sent := sentByEveryCall(t)
	for _, release := range capability.Tested() {
		file := filepath.Join("testdata", "routes-"+release.String()+".txt")
		list, err := readServed(release, file)
		if err != nil {
			t.Errorf("%v; a tested release has its list, which `hack/mlflow-routes.sh %s > internal/client/%s` writes",
				err, release, file)
			continue
		}
		for _, problem := range missingFrom(list, sent) {
			t.Error(problem)
		}
	}
}

// The environment of TestEveryRouteOfTheClientIsOneTheNewestReleaseServes,
// which hack/mlflow-upstream.sh sets: a release of MLflow, and the file with
// its routes.
const (
	envUpstreamRelease = "UPSTREAM_RELEASE"
	envUpstreamRoutes  = "UPSTREAM_ROUTES"
)

// TestEveryRouteOfTheClientIsOneTheNewestReleaseServes holds the client to
// the routes of a release that is not a tested one: the newest that MLflow
// has published, which hack/mlflow-upstream.sh finds every day. Without
// such a release in the environment there is nothing to compare with.
func TestEveryRouteOfTheClientIsOneTheNewestReleaseServes(t *testing.T) {
	t.Parallel()
	named, file := os.Getenv(envUpstreamRelease), os.Getenv(envUpstreamRoutes)
	if named == "" && file == "" {
		t.Skipf("no release to look at: hack/mlflow-upstream.sh sets %s and %s", envUpstreamRelease, envUpstreamRoutes)
	}
	release, err := capability.ParseVersion(named)
	if err != nil || file == "" {
		t.Fatalf("%s=%q and %s=%q: a release of MLflow and the file with its routes (%v)",
			envUpstreamRelease, named, envUpstreamRoutes, file, err)
	}
	list, err := readServed(release, file)
	if err != nil {
		t.Fatal(err)
	}
	sent := sentByEveryCall(t)
	problems := missingFrom(list, sent)
	for _, problem := range problems {
		t.Error(problem)
	}
	routes := map[string]bool{}
	for _, request := range sent {
		routes[request.route()] = true
	}
	t.Logf("MLflow %s serves %d routes; %d of the %d requests the client sends have none among them",
		release, list.listed, len(problems), len(routes))
}

func TestMissingRoutesAreFound(t *testing.T) {
	t.Parallel()
	// The first release with the budget policies of the AI Gateway, which is
	// what the capability table says, and the one before it.
	row, found := capability.Lookup(capability.GatewayBudgets)
	if !found || row.Since.IsZero() {
		t.Fatalf("the capability table has no first release for %q", capability.GatewayBudgets)
	}
	before := capability.Version{Major: row.Since.Major, Minor: row.Since.Minor - 1}
	list := func(release capability.Version, lines ...string) served {
		file := filepath.Join(t.TempDir(), "routes.txt")
		slices.Sort(lines)
		content := listOf + release.String() + "\n" + strings.Join(lines, "\n") + "\n"
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		read, err := readServed(release, file)
		if err != nil {
			t.Fatal(err)
		}
		read.file = "routes.txt"
		return read
	}
	everywhere := []string{
		"GET /health", "GET /version", "GET /static-files/<path:path>", "GET /<path:anything>",
		"GET " + webhooksPath + "/<webhook_id>", "POST /gateway/<endpoint_name>/mlflow/invocations",
	}
	withBudgets := append([]string{"GET " + gatewayBudgetsPath + "get"}, everywhere...)
	budget := sentRequest{
		method: http.MethodGet, path: gatewayBudgetsPath + "get",
		stack: []string{"(*recordingTransport).RoundTrip", "(*Client).do", "(*Client).call", "(*Client).GetBudgetPolicy", "everyCall"},
	}
	webhook := sentRequest{method: http.MethodGet, path: webhooksPath + "/4f2c", stack: []string{"(*Client).GetWebhook"}}
	tests := []struct {
		name string
		list served
		sent []sentRequest
		want []string
	}{
		{name: "every route is there", list: list(row.Since, withBudgets...), sent: []sentRequest{budget, webhook, budget}},
		{
			// Not an exception: the table says that such a server has none.
			name: "a route that is newer than the release is not looked for",
			list: list(before, everywhere...), sent: []sentRequest{budget},
		},
		{
			name: "a route the release has to have is gone, and is named once",
			list: list(row.Since, everywhere...), sent: []sentRequest{budget, budget},
			want: []string{"MLflow " + row.Since.String() + " has no route for GET " + gatewayBudgetsPath +
				"get, which (*Client).GetBudgetPolicy sends (routes.txt)"},
		},
		{
			name: "the method is part of the route",
			list: list(row.Since, withBudgets...),
			sent: []sentRequest{{method: http.MethodDelete, path: gatewayBudgetsPath + "get"}},
			want: []string{"MLflow " + row.Since.String() + " has no route for DELETE " + gatewayBudgetsPath +
				"get, which the client sends (routes.txt)"},
		},
		{
			name: "a value is one segment of the path",
			list: list(row.Since, everywhere...),
			sent: []sentRequest{
				{method: http.MethodGet, path: webhooksPath + "/4f2c/test"},
				{method: http.MethodPost, path: "/gateway/chat/mlflow/invocations"},
				{method: http.MethodPost, path: "/gateway/a%2Fb/mlflow/invocations"},
			},
			want: []string{"MLflow " + row.Since.String() + " has no route for GET " + webhooksPath +
				"/4f2c/test, which the client sends (routes.txt)"},
		},
		{
			// The route that takes everything is the one of the UI.
			name: "a route that takes the rest of the path serves no request of the client",
			list: list(row.Since, everywhere...),
			sent: []sentRequest{{method: http.MethodGet, path: api2 + "/experiments/get"}},
			want: []string{"MLflow " + row.Since.String() + " has no route for GET " + api2 +
				"/experiments/get, which the client sends (routes.txt)"},
		},
		{
			name: "a path of no known area",
			list: list(row.Since, everywhere...),
			sent: []sentRequest{{method: http.MethodGet, path: "/api/4.0/mlflow/things"}},
			want: []string{"/api/4.0/mlflow/things is in no area of the API that this test knows; say in `areas` " +
				"which row of the capability table it belongs to"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := missingFrom(tc.list, tc.sent); !slices.Equal(got, tc.want) {
				t.Errorf("missingFrom() =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
			}
		})
	}
}

func TestAListThatIsNoneIsRefused(t *testing.T) {
	t.Parallel()
	release := capability.Newest()
	named := listOf + release.String() + "\n"
	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{name: "empty", content: "", wantErr: "starts with \"\""},
		{name: "the release and nothing else", content: named, wantErr: "GET /health"},
		{name: "without the routes every release has", content: named + "GET /api/2.0/mlflow/experiments/get\n", wantErr: "GET /health"},
		{name: "without the version", content: named + "GET /health\n", wantErr: "GET /version"},
		{name: "out of order", content: named + "GET /version\nGET /health\n", wantErr: "is not sorted"},
		{name: "a line that is no route", content: named + "GET /health\nGET /version\nan error of docker\n", wantErr: "is no route"},
		{name: "a path with a space", content: named + "GET /health\nGET /version\nGET /with a space\n", wantErr: "is no route"},
		{name: "without the release it was read off", content: "GET /health\nGET /version\n", wantErr: "starts with \"GET /health\""},
		{
			// The list of one release under the name of another.
			name: "the list of another release", content: listOf + "3.99.0\nGET /health\nGET /version\n",
			wantErr: "starts with \"# MLflow 3.99.0\" and not with \"" + listOf + release.String() + "\"",
		},
		{
			name: "a release that only starts like it", content: listOf + release.String() + "0\nGET /health\nGET /version\n",
			wantErr: "so it is not what hack/mlflow-routes.sh read off MLflow " + release.String(),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			file := filepath.Join(t.TempDir(), "routes.txt")
			if err := os.WriteFile(file, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := readServed(release, file); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("readServed() = %v, want an error with %q", err, tc.wantErr)
			}
		})
	}
	if _, err := readServed(release, filepath.Join(t.TempDir(), "none.txt")); err == nil {
		t.Error("readServed() of a file that is not there = nil, want an error")
	}
}
