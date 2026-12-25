package provider

import (
	"context"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// recorded returns an answer of a real MLflow server, from the files the
// tests of the client replay.
func recorded(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "client", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// answer is one canned answer of the scripted server.
type answer struct {
	status int
	body   string
	// interrupted makes it an answer that never arrives: the server calls
	// the interrupt of the script, which is how a test presses Ctrl-C at
	// this request, and waits until the provider has hung up.
	interrupted bool
}

// ok is an answer with the status of a success.
func ok(body string) answer {
	return answer{status: http.StatusOK, body: body}
}

// scripted is an MLflow server that answers each route from a list: one
// answer for each request in turn, and the last one for every request
// after that. It writes down what it was asked.
type scripted struct {
	t *testing.T
	// workspaces makes the server one that runs with workspaces.
	workspaces bool
	// version is the release the server reports; the newest tested one
	// when empty.
	version string
	// auth makes the server one that runs the basic-auth app, with the
	// provider as its administrator.
	auth bool
	// nonAdmin makes the provider's user on such a server one who is no
	// administrator.
	nonAdmin bool
	// unnamed makes such a server one that does not say who the provider's
	// user is: it refuses the question, as it refuses what a user may not
	// do.
	unnamed bool
	// storeType is the kind of store the server reports; a database when
	// empty.
	storeType string
	// gatewayOff makes the server one that reports its AI Gateway as
	// switched off, as a real one answered.
	gatewayOff bool
	// interrupt cancels the operation of the provider that is under way.
	// The server calls it for an answer that is marked as interrupted.
	interrupt func()

	mu      sync.Mutex
	answers map[string][]answer
	asked   []string
	address string
	// identified says that the server was asked for its version, which is
	// the first of the questions about what it is.
	identified bool
}

// on sets the answers of a route, named as "METHOD /path".
func (s *scripted) on(route string, answers ...answer) *scripted {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.answers == nil {
		s.answers = map[string][]answer{}
	}
	s.answers[route] = answers
	return s
}

// start serves the script and returns the address.
func (s *scripted) start() string {
	s.t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		chosen := s.next(r, string(body))
		if chosen.interrupted {
			s.interrupt()
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
				s.t.Error("the provider did not give up a request after its operation was interrupted")
			}
			return
		}
		if strings.HasPrefix(chosen.body, "{") {
			w.Header().Set("Content-Type", "application/json")
		} else {
			// As MLflow labels its plain text and its HTML pages.
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		}
		w.WriteHeader(chosen.status)
		_, _ = io.WriteString(w, chosen.body)
	}))
	s.t.Cleanup(server.Close)
	s.address = server.URL
	return server.URL
}

func (s *scripted) next(r *http.Request, body string) answer {
	s.mu.Lock()
	defer s.mu.Unlock()
	route := r.Method + " " + r.URL.Path
	workspace := r.Header.Get("X-MLFLOW-WORKSPACE")
	switch route {
	case "GET /version":
		if workspace != "" {
			// Not one of the questions about the server, which carry no
			// workspace, but a question about that workspace.
			break
		}
		if s.identified {
			// The provider asks a server once what it is. The same request
			// after that is a call of a resource, which is written down.
			break
		}
		s.identified = true
		if s.version != "" {
			return ok(s.version)
		}
		return ok("3.18.1")
	case "GET /api/3.0/mlflow/server-info":
		if s.gatewayOff {
			// As a real server answered, which ran without workspaces.
			off := recorded(s.t, "server-info-gateway-off.json")
			if s.workspaces {
				off = strings.Replace(off, `"workspaces_enabled":false`, `"workspaces_enabled":true`, 1)
			}
			return ok(off)
		}
		storeType := s.storeType
		if storeType == "" {
			storeType = "SqlStore"
		}
		return ok(fmt.Sprintf(`{"store_type":%q,"workspaces_enabled":%t}`, storeType, s.workspaces))
	case "GET /api/2.0/mlflow/users/current":
		if s.auth && s.unnamed {
			return answer{status: http.StatusForbidden, body: recorded(s.t, "forbidden.txt")}
		}
		if s.auth {
			current := recorded(s.t, "users-current.json")
			if s.nonAdmin {
				current = strings.Replace(current, `"is_admin":true`, `"is_admin":false`, 1)
			}
			return ok(current)
		}
		return answer{status: http.StatusNotFound, body: recorded(s.t, "missing-route.html")}
	}
	// Only what the provider sends after it knows the server is written
	// down: the tests are about the calls of a resource.
	line := strings.TrimPrefix(route, "GET ")
	line = strings.Replace(line, "/api/2.0/mlflow/", "", 1)
	line = strings.Replace(line, "/api/3.0/mlflow/", "3.0:", 1)
	if r.URL.RawQuery != "" {
		line += "?" + r.URL.RawQuery
	}
	if body != "" {
		line += " " + body
	}
	if workspace != "" {
		line += " [in " + workspace + "]"
	}
	s.asked = append(s.asked, line)

	queue := s.answers[route]
	switch len(queue) {
	case 0:
		if route == "GET /version" {
			// A server that has the workspace answers as it always does.
			if s.version != "" {
				return ok(s.version)
			}
			return ok("3.18.1")
		}
		return answer{status: http.StatusNotFound, body: recorded(s.t, "missing-route.html")}
	case 1:
		return queue[0]
	default:
		s.answers[route] = queue[1:]
		return queue[0]
	}
}

// requests returns what the server was asked after it was identified, one
// line a request: the route without the API prefix, the query, the body,
// and the workspace of the request in brackets. A GET has no method.
func (s *scripted) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

// configured returns the provider, configured for the scripted server.
func (s *scripted) configured(more map[string]any) *protocol {
	s.t.Helper()
	clearEnvironment(s.t)
	mlflow := newProtocol(s.t)
	values := map[string]any{"tracking_uri": s.start(), "max_retries": int64(0)}
	maps.Copy(values, more)
	if diagnostics := mlflow.configure(values); len(diagnostics) > 0 {
		s.t.Fatalf("ConfigureProvider: %s", texts(diagnostics))
	}
	return mlflow
}

// attributes is an object of a schema as Go values: string, bool, int64,
// float64 for a number with a fraction, map[string]string,
// map[string]int64 for a map of numbers, []string for a set of texts,
// events for the events of a webhook, map[string]any for a nested object,
// []map[string]any for a list of them, nil for null and unknown{} for a
// value that is not known yet.
type attributes map[string]any

// events is a set of events, each as "ENTITY ACTION". An event of which one
// half is "?" has a half that is not known yet, and "null" is no event.
type events []string

func (e events) elements(objectType tftypes.Type) []tftypes.Value {
	elements := make([]tftypes.Value, len(e))
	for i, event := range e {
		if event == "null" {
			elements[i] = tftypes.NewValue(objectType, nil)
			continue
		}
		half := func(text string) tftypes.Value {
			if text == "?" {
				return tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
			}
			return tftypes.NewValue(tftypes.String, text)
		}
		entity, action, _ := strings.Cut(event, " ")
		elements[i] = tftypes.NewValue(objectType, map[string]tftypes.Value{"entity": half(entity), "action": half(action)})
	}
	return elements
}

// encode builds the value Terraform sends; nil stands for no object at
// all, as in the prior state of a create.
func (p *protocol) encode(schema *tfprotov6.Schema, values attributes) *tfprotov6.DynamicValue {
	p.t.Helper()
	if values == nil {
		objectType := schema.ValueType()
		encoded, err := tfprotov6.NewDynamicValue(objectType, tftypes.NewValue(objectType, nil))
		if err != nil {
			p.t.Fatal(err)
		}
		return &encoded
	}
	return p.object(schema, values)
}

// decode reads a value the provider returned; nil for no object.
func (p *protocol) decode(schema *tfprotov6.Schema, value *tfprotov6.DynamicValue) attributes {
	p.t.Helper()
	if value == nil {
		return nil
	}
	object, err := value.Unmarshal(schema.ValueType())
	if err != nil {
		p.t.Fatal(err)
	}
	if object.IsNull() {
		return nil
	}
	var fields map[string]tftypes.Value
	if err := object.As(&fields); err != nil {
		p.t.Fatal(err)
	}
	out := attributes{}
	for name, field := range fields {
		out[name] = goValue(p.t, field)
	}
	return out
}

func goValue(t *testing.T, value tftypes.Value) any {
	t.Helper()
	switch {
	case !value.IsKnown():
		return unknown{}
	case value.IsNull():
		return nil
	case value.Type().Is(tftypes.String):
		var out string
		must(t, value.As(&out))
		return out
	case value.Type().Is(tftypes.Bool):
		var out bool
		must(t, value.As(&out))
		return out
	case value.Type().Is(tftypes.Number):
		var out big.Float
		must(t, value.As(&out))
		if !out.IsInt() {
			// The weight of a model, or the amount of a budget.
			fraction, _ := out.Float64()
			return fraction
		}
		number, _ := out.Int64()
		return number
	case value.Type().Is(tftypes.Object{}):
		var members map[string]tftypes.Value
		must(t, value.As(&members))
		out := map[string]any{}
		for name, member := range members {
			out[name] = goValue(t, member)
		}
		return out
	case value.Type().Is(tftypes.List{}):
		var elements []tftypes.Value
		must(t, value.As(&elements))
		out := make([]map[string]any, len(elements))
		for i, element := range elements {
			if object, isObject := goValue(t, element).(map[string]any); isObject {
				out[i] = object
			}
		}
		return out
	case value.Type().Equal(tftypes.Map{ElementType: tftypes.Number}):
		var elements map[string]tftypes.Value
		must(t, value.As(&elements))
		out := map[string]int64{}
		for key, element := range elements {
			var number big.Float
			must(t, element.As(&number))
			out[key], _ = number.Int64()
		}
		return out
	case value.Type().Equal(tftypes.Set{ElementType: tftypes.String}):
		var elements []tftypes.Value
		must(t, value.As(&elements))
		out := make([]string, len(elements))
		for i, element := range elements {
			must(t, element.As(&out[i]))
		}
		// A set has no order; the comparison needs one.
		slices.Sort(out)
		return out
	case value.Type().Is(tftypes.Set{}):
		var elements []tftypes.Value
		must(t, value.As(&elements))
		out := events{}
		for _, element := range elements {
			if !element.IsFullyKnown() {
				out = append(out, "?")
				continue
			}
			event := goValue(t, element).(map[string]any)
			out = append(out, fmt.Sprint(event["entity"], " ", event["action"]))
		}
		// A set has no order; the comparison needs one.
		slices.Sort(out)
		return out
	default:
		var elements map[string]tftypes.Value
		must(t, value.As(&elements))
		out := map[string]string{}
		for key, element := range elements {
			var text string
			must(t, element.As(&text))
			out[key] = text
		}
		return out
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// proposed merges a configuration with a prior state the way Terraform
// does before it asks the provider for a plan: what the configuration
// sets, and for an attribute the provider computes what the state holds. A
// write-only value stays in the configuration.
func proposed(schema *tfprotov6.Schema, prior, config attributes) attributes {
	merged := attributes{}
	for _, attribute := range schema.Block.Attributes {
		if attribute.WriteOnly {
			continue
		}
		if value, set := config[attribute.Name]; set && value != nil {
			merged[attribute.Name] = value
		} else if attribute.Computed && prior != nil {
			merged[attribute.Name] = prior[attribute.Name]
		}
	}
	return merged
}

// planned is the answer to a request for a plan.
type planned struct {
	state    attributes
	raw      *tfprotov6.DynamicValue
	replaces []string
}

// plan asks the provider what it would do to bring a resource from a prior
// state, nil for none, to a configuration, nil for a resource that is to
// be destroyed.
func (p *protocol) plan(typeName string, prior, config attributes) (planned, []*tfprotov6.Diagnostic) {
	p.t.Helper()
	schema := p.schema.ResourceSchemas[typeName]
	var wanted attributes
	if config != nil {
		wanted = proposed(schema, prior, config)
	}
	resp, err := p.server.PlanResourceChange(p.t.Context(), &tfprotov6.PlanResourceChangeRequest{
		TypeName:         typeName,
		PriorState:       p.encode(schema, prior),
		ProposedNewState: p.encode(schema, wanted),
		Config:           p.encode(schema, config),
	})
	must(p.t, err)
	result := planned{state: p.decode(schema, resp.PlannedState), raw: resp.PlannedState}
	for _, path := range resp.RequiresReplace {
		result.replaces = append(result.replaces, path.String())
	}
	return result, resp.Diagnostics
}

// apply plans and applies: a create when prior is nil, an update otherwise.
// It returns the new state, nil when the provider returned none.
func (p *protocol) apply(typeName string, prior, config attributes) (attributes, []*tfprotov6.Diagnostic) {
	p.t.Helper()
	return p.applyUntil(p.t.Context(), typeName, prior, config)
}

// applyUntil is apply for an operation that the test may interrupt: the
// apply runs under the context given, as an apply of Terraform runs until
// somebody presses Ctrl-C.
func (p *protocol) applyUntil(
	ctx context.Context, typeName string, prior, config attributes,
) (attributes, []*tfprotov6.Diagnostic) {
	p.t.Helper()
	schema := p.schema.ResourceSchemas[typeName]
	plan, diagnostics := p.plan(typeName, prior, config)
	if hasError(diagnostics) {
		return nil, diagnostics
	}
	resp, err := p.server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
		TypeName:     typeName,
		PriorState:   p.encode(schema, prior),
		PlannedState: plan.raw,
		Config:       p.encode(schema, config),
	})
	must(p.t, err)
	return p.decode(schema, resp.NewState), resp.Diagnostics
}

// applyPlanned applies a planned state that the test wrote itself, without
// asking the provider for a plan: what an apply is asked for when a value
// that no plan knew has turned out.
func (p *protocol) applyPlanned(typeName string, prior, planned, config attributes) (attributes, []*tfprotov6.Diagnostic) {
	p.t.Helper()
	schema := p.schema.ResourceSchemas[typeName]
	resp, err := p.server.ApplyResourceChange(p.t.Context(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName:     typeName,
		PriorState:   p.encode(schema, prior),
		PlannedState: p.encode(schema, planned),
		Config:       p.encode(schema, config),
	})
	must(p.t, err)
	return p.decode(schema, resp.NewState), resp.Diagnostics
}

// destroy applies the removal of a resource and returns the state that is
// left: nil when the destroy went through.
func (p *protocol) destroy(typeName string, prior attributes) (attributes, []*tfprotov6.Diagnostic) {
	p.t.Helper()
	schema := p.schema.ResourceSchemas[typeName]
	resp, err := p.server.ApplyResourceChange(p.t.Context(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName:     typeName,
		PriorState:   p.encode(schema, prior),
		PlannedState: p.encode(schema, nil),
		Config:       p.encode(schema, nil),
	})
	must(p.t, err)
	return p.decode(schema, resp.NewState), resp.Diagnostics
}

// refresh reads a resource; the state is nil when the provider took the
// resource out of it.
func (p *protocol) refresh(typeName string, state attributes) (attributes, []*tfprotov6.Diagnostic) {
	p.t.Helper()
	schema := p.schema.ResourceSchemas[typeName]
	resp, err := p.server.ReadResource(p.t.Context(), &tfprotov6.ReadResourceRequest{
		TypeName:     typeName,
		CurrentState: p.encode(schema, state),
	})
	must(p.t, err)
	return p.decode(schema, resp.NewState), resp.Diagnostics
}

// importing runs the first half of an import: the state the provider
// makes of an import ID, before the read that follows.
func (p *protocol) importing(typeName, id string) (attributes, []*tfprotov6.Diagnostic) {
	p.t.Helper()
	resp, err := p.server.ImportResourceState(p.t.Context(), &tfprotov6.ImportResourceStateRequest{
		TypeName: typeName,
		ID:       id,
	})
	must(p.t, err)
	if len(resp.ImportedResources) != 1 {
		return nil, resp.Diagnostics
	}
	return p.decode(p.schema.ResourceSchemas[typeName], resp.ImportedResources[0].State), resp.Diagnostics
}

// data reads a data source.
func (p *protocol) data(typeName string, config attributes) (attributes, []*tfprotov6.Diagnostic) {
	p.t.Helper()
	schema := p.schema.DataSourceSchemas[typeName]
	resp, err := p.server.ReadDataSource(p.t.Context(), &tfprotov6.ReadDataSourceRequest{
		TypeName: typeName,
		Config:   p.encode(schema, config),
	})
	must(p.t, err)
	return p.decode(schema, resp.State), resp.Diagnostics
}

func hasError(diagnostics []*tfprotov6.Diagnostic) bool {
	return slices.ContainsFunc(diagnostics, func(diagnostic *tfprotov6.Diagnostic) bool {
		return diagnostic.Severity == tfprotov6.DiagnosticSeverityError
	})
}

// printed renders attributes for a comparison: the keys in order, nil for
// null, which an empty string must not pass for.
func (a attributes) String() string {
	if a == nil {
		return "no object"
	}
	names := make([]string, 0, len(a))
	for name := range a {
		names = append(names, name)
	}
	slices.Sort(names)
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = fmt.Sprintf("%s: %#v", name, a[name])
	}
	return strings.Join(parts, ", ")
}

// validateResource is what `terraform validate` asks about a resource
// block: the provider is not configured and no server is involved.
func (p *protocol) validateResource(typeName string, config attributes) []*tfprotov6.Diagnostic {
	p.t.Helper()
	resp, err := p.server.ValidateResourceConfig(p.t.Context(), &tfprotov6.ValidateResourceConfigRequest{
		TypeName: typeName,
		Config:   p.object(p.schema.ResourceSchemas[typeName], config),
		// Both CLIs have write-only attributes, and say so.
		ClientCapabilities: &tfprotov6.ValidateResourceConfigClientCapabilities{WriteOnlyAttributesAllowed: true},
	})
	must(p.t, err)
	return resp.Diagnostics
}

// validateDataSource is the same for a data block.
func (p *protocol) validateDataSource(typeName string, config attributes) []*tfprotov6.Diagnostic {
	p.t.Helper()
	resp, err := p.server.ValidateDataResourceConfig(p.t.Context(), &tfprotov6.ValidateDataResourceConfigRequest{
		TypeName: typeName,
		Config:   p.object(p.schema.DataSourceSchemas[typeName], config),
	})
	must(p.t, err)
	return resp.Diagnostics
}
