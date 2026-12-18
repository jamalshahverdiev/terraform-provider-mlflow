package provider_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

const (
	endpointType    = "mlflow_gateway_endpoint"
	endpointAddress = "mlflow_gateway_endpoint.this"
	budgetType      = "mlflow_gateway_budget_policy"
	budgetAddress   = "mlflow_gateway_budget_policy.this"

	primary  = client.GatewayPrimary
	fallback = client.GatewayFallback
	// trafficSplit and sequential are the one routing strategy and the one
	// fallback strategy the tested releases have.
	trafficSplit = client.GatewayTrafficSplit
	sequential   = client.GatewaySequential
)

// endpointName is a name with every character the server takes in one: the
// letters and digits of ASCII and the three signs, a sign also first and
// last.
func endpointName() string {
	return "._-" + acctest.RandomName("Endpoint") + "-AZaz09_."
}

// routed is one model of an endpoint, as a configuration writes it and as a
// test expects it. of is the label of a mlflow_gateway_model_definition of
// the configuration, and id an id itself.
type routed struct {
	of, id  string
	linkage string
	// weight is the weight as the configuration writes it; empty leaves it
	// to the default, which is 1.
	weight string
	// order is the fallback_order as the configuration writes it; empty for
	// none, which is not what zero is.
	order string
}

// expression is how the configuration names the model definition.
func (r routed) expression() string {
	if r.of != "" {
		return definitionType + "." + r.of + ".id"
	}
	return strconv.Quote(r.id)
}

// written renders the model as an element of the models attribute.
func (r routed) written() string {
	members := []string{"model_definition_id = " + r.expression(), fmt.Sprintf("linkage_type = %q", r.linkage)}
	if r.weight != "" {
		members = append(members, "weight = "+r.weight)
	}
	if r.order != "" {
		members = append(members, "fallback_order = "+r.order)
	}
	return "{ " + strings.Join(members, ", ") + " }"
}

// models renders the models attribute.
func models(routes ...routed) string {
	elements := make([]string, len(routes))
	for i, route := range routes {
		elements[i] = route.written()
	}
	return "models = [\n    " + strings.Join(elements, ",\n    ") + ",\n  ]"
}

// endpointBlock renders the endpoint of a configuration.
func (s site) endpointBlock(name string, routes []routed, more ...string) string {
	return block(endpointType, "this", s.lines(name, append([]string{models(routes...)}, more...)...)...)
}

// tracked returns the two attributes of usage tracking into an experiment of
// the configuration, by the label of its resource.
func tracked(experiment string) []string {
	return []string{"usage_tracking = true", "experiment_id = " + experimentType + "." + experiment + ".id"}
}

// usageExperiment renders an experiment for the calls of an endpoint.
func (s site) usageExperiment(label, name string) string {
	return experimentBlock(label, s.lines(name)...)
}

// heldEndpoint is what a test expects the server to hold for an endpoint.
type heldEndpoint struct {
	name string
	// models are the models in the order of the configuration, which is the
	// order the state has to have them in.
	models   []routed
	routing  string
	strategy string
	// attempts is the max_attempts of the fallback; zero for none.
	attempts int64
	tracking bool
	// experimentOf is the address of the experiment of the configuration
	// whose id the endpoint has to name; empty for none.
	experimentOf string
	tags         map[string]string
	// workspace is the workspace; empty stands for the one of the site.
	workspace string
}

// endpointIs is a state check with two halves. The server, asked through
// the second client for the id in the state, has to hold what the test
// expects; and the state has to say what the server says, attribute by
// attribute, with the models in the order of the configuration and each
// weight in the digits it was written with.
func (s site) endpointIs(address string, want heldEndpoint) statecheck.StateCheck {
	return endpointIs{site: s, address: address, want: want}
}

type endpointIs struct {
	site    site
	address string
	want    heldEndpoint
}

func (c endpointIs) CheckState(
	ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse,
) {
	resp.Error = c.check(ctx, req.State)
}

// modelLine is one model for a comparison: what the server knows it by and
// what it keeps of it, the weight as the 32-bit float it is stored as.
func modelLine(definition, linkage string, weight float32, order *int64) string {
	text := fmt.Sprintf("%s %s weight %v", linkage, definition, weight)
	if order != nil {
		text += fmt.Sprintf(" order %d", *order)
	}
	return text
}

func (c endpointIs) check(ctx context.Context, state *tfjson.State) error {
	attributes, err := attributesOf(state, c.address)
	if err != nil {
		return err
	}
	workspace := c.want.workspace
	if workspace == "" {
		workspace = c.site.workspace
	}
	idOf := func(address string) (string, error) {
		found, err := attributesOf(state, address)
		if err != nil {
			return "", err
		}
		return fmt.Sprint(found["id"]), nil
	}
	// What the test expects, with the ids the state has for the resources
	// of the configuration.
	var wantModels, wantWeights []string
	for _, route := range c.want.models {
		definition := route.id
		if route.of != "" {
			if definition, err = idOf(definitionType + "." + route.of); err != nil {
				return err
			}
		}
		weight := route.weight
		if weight == "" {
			weight = "1"
		}
		number, err := strconv.ParseFloat(weight, 32)
		if err != nil {
			return fmt.Errorf("the weight %q of the test: %w", weight, err)
		}
		var order *int64
		if route.order != "" {
			place, err := strconv.ParseInt(route.order, 10, 64)
			if err != nil {
				return fmt.Errorf("the fallback_order %q of the test: %w", route.order, err)
			}
			order = &place
		}
		wantModels = append(wantModels, modelLine(definition, route.linkage, float32(number), order))
		wantWeights = append(wantWeights, weight)
	}
	var experiment string
	if c.want.experimentOf != "" {
		if experiment, err = idOf(c.want.experimentOf); err != nil {
			return err
		}
	}

	id := fmt.Sprint(attributes["id"])
	onServer, err := c.site.in(workspace).GetGatewayEndpoint(ctx, id)
	if err != nil {
		return fmt.Errorf("%s: the server does not return the endpoint %q of the state: %w", c.address, id, err)
	}
	var problems []string
	differ := func(what string, got, want any) {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			problems = append(problems, fmt.Sprintf("%s: %v, want %v", what, got, want))
		}
	}
	// The server against what the test expects. The server keeps no order of
	// the models, so they are compared as a set.
	held := make([]string, len(onServer.Models))
	for i, model := range onServer.Models {
		held[i] = modelLine(model.ModelDefinitionID, model.LinkageType, model.Weight, model.FallbackOrder)
	}
	differ("name on the server", onServer.Name, c.want.name)
	differ("models on the server", slices.Sorted(slices.Values(held)), slices.Sorted(slices.Values(wantModels)))
	differ("routing_strategy on the server", onServer.RoutingStrategy, c.want.routing)
	differ("fallback strategy on the server", onServer.Fallback.Strategy, c.want.strategy)
	var attempts int64
	if onServer.Fallback.MaxAttempts != nil {
		attempts = *onServer.Fallback.MaxAttempts
	}
	differ("max_attempts on the server", attempts, c.want.attempts)
	differ("usage_tracking on the server", onServer.UsageTracking, c.want.tracking)
	differ("experiment_id on the server", onServer.ExperimentID, experiment)
	differ("tags on the server", onServer.Tags, orEmpty(c.want.tags))

	// The state against the server. What the server does not have is null
	// in the state, not empty.
	orNull := func(text string) any {
		if text == "" {
			return nil
		}
		return text
	}
	differ("name in the state", attributes["name"], onServer.Name)
	differ("routing_strategy in the state", attributes["routing_strategy"], orNull(onServer.RoutingStrategy))
	differ("usage_tracking in the state", attributes["usage_tracking"], onServer.UsageTracking)
	differ("experiment_id in the state", attributes["experiment_id"], orNull(onServer.ExperimentID))
	differ("tags in the state", stateTags(attributes["tags"]), onServer.Tags)
	differ("workspace in the state", attributes["workspace"], workspace)
	differ("created_at in the state", attributes["created_at"], onServer.CreatedAt)
	if onServer.CreatedAt <= 0 {
		problems = append(problems, fmt.Sprintf("created_at on the server: %d, want a time", onServer.CreatedAt))
	}
	if c.want.strategy == "" && c.want.attempts == 0 {
		differ("fallback in the state", attributes["fallback"], nil)
	} else {
		configured, _ := attributes["fallback"].(map[string]any)
		differ("fallback.strategy in the state", configured["strategy"], orNull(onServer.Fallback.Strategy))
		var held any
		if onServer.Fallback.MaxAttempts != nil {
			held = *onServer.Fallback.MaxAttempts
		}
		differ("fallback.max_attempts in the state", configured["max_attempts"], held)
	}
	// The models of the state, in their order: the one of the configuration,
	// whatever order the server answers in.
	elements, _ := attributes["models"].([]any)
	var inState, weights []string
	for _, element := range elements {
		model, _ := element.(map[string]any)
		weight, err := strconv.ParseFloat(fmt.Sprint(model["weight"]), 32)
		if err != nil {
			return fmt.Errorf("%s: the weight %v of the state: %w", c.address, model["weight"], err)
		}
		var order *int64
		if model["fallback_order"] != nil {
			number, err := strconv.ParseInt(fmt.Sprint(model["fallback_order"]), 10, 64)
			if err != nil {
				return fmt.Errorf("%s: the fallback_order %v of the state: %w", c.address, model["fallback_order"], err)
			}
			order = &number
		}
		inState = append(inState, modelLine(fmt.Sprint(model["model_definition_id"]), fmt.Sprint(model["linkage_type"]), float32(weight), order))
		weights = append(weights, fmt.Sprint(model["weight"]))
	}
	differ("models in the state, in the order of the configuration", inState, wantModels)
	// A weight is in the state as it was written: 0.7, and a third with all
	// its digits, not the 32-bit float widened to 64 bits.
	differ("the digits of the weights in the state", weights, wantWeights)
	// Nothing of the mappings the server makes for the models, whose ids
	// change with every write.
	if text := fmt.Sprint(attributes); strings.Contains(text, "mapping") || strings.Contains(text, " m-") {
		problems = append(problems, "the state holds something of the mappings of the models: "+text)
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s (endpoint %q):\n  %s", c.address, id, strings.Join(problems, "\n  "))
	}
	return nil
}

// budgetBlock renders one budget policy.
func (s site) budgetBlock(label string, lines ...string) string {
	if s.named {
		lines = append([]string{fmt.Sprintf("workspace = %q", s.workspace)}, lines...)
	}
	return block(budgetType, label, lines...)
}

// budgetLines returns the attributes every budget policy has, the amount as
// the configuration writes it.
func budgetLines(amount, unit string, value int, scope, action string, more ...string) []string {
	return append([]string{
		"budget_amount = " + amount, fmt.Sprintf("duration_unit = %q", unit), fmt.Sprintf("duration_value = %d", value),
		fmt.Sprintf("target_scope = %q", scope), fmt.Sprintf("budget_action = %q", action),
	}, more...)
}

// randomAmount returns an amount that no other policy of a server has, as a
// configuration writes it. A budget policy has no name, so its amount is
// how a test finds its own among those of the tests beside it.
func randomAmount() string {
	return fmt.Sprintf("%d.25", 1000+rand.IntN(1_000_000_000))
}

// heldBudget is what a test expects the server to hold for a budget policy.
type heldBudget struct {
	// amount is the amount as the configuration writes it.
	amount string
	unit   string
	value  int64
	scope  string
	// targetOf is the address of the endpoint of the configuration that the
	// policy is for, and target a target itself; both empty for none.
	targetOf, target string
	action           string
	// workspace is the workspace; empty stands for the one of the site.
	workspace string
}

// budgetIs is endpointIs for a budget policy.
func (s site) budgetIs(address string, want heldBudget) statecheck.StateCheck {
	return budgetIs{site: s, address: address, want: want}
}

type budgetIs struct {
	site    site
	address string
	want    heldBudget
}

func (c budgetIs) CheckState(
	ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse,
) {
	resp.Error = c.check(ctx, req.State)
}

func (c budgetIs) check(ctx context.Context, state *tfjson.State) error {
	attributes, err := attributesOf(state, c.address)
	if err != nil {
		return err
	}
	workspace := c.want.workspace
	if workspace == "" {
		workspace = c.site.workspace
	}
	target := c.want.target
	if c.want.targetOf != "" {
		endpoint, err := attributesOf(state, c.want.targetOf)
		if err != nil {
			return err
		}
		target = fmt.Sprint(endpoint["id"])
	}
	amount, err := strconv.ParseFloat(c.want.amount, 64)
	if err != nil {
		return fmt.Errorf("the amount %q of the test: %w", c.want.amount, err)
	}
	id := fmt.Sprint(attributes["id"])
	onServer, err := c.site.in(workspace).GetBudgetPolicy(ctx, id)
	if err != nil {
		return fmt.Errorf("%s: the server does not return the budget policy %q of the state: %w", c.address, id, err)
	}
	var problems []string
	differ := func(what string, got, want any) {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			problems = append(problems, fmt.Sprintf("%s: %v, want %v", what, got, want))
		}
	}
	// The server against what the test expects.
	differ("the settings on the server", onServer.BudgetPolicySettings, client.BudgetPolicySettings{
		Unit: client.BudgetUSD, Amount: amount, Duration: client.BudgetDuration{Unit: c.want.unit, Value: c.want.value},
		TargetScope: c.want.scope, TargetValue: target, Action: c.want.action,
	})
	// The state against the server.
	var targeted any
	if onServer.TargetValue != "" {
		targeted = onServer.TargetValue
	}
	differ("budget_amount in the state", attributes["budget_amount"], c.want.amount)
	differ("budget_unit in the state", attributes["budget_unit"], onServer.Unit)
	differ("duration_unit in the state", attributes["duration_unit"], onServer.Duration.Unit)
	differ("duration_value in the state", attributes["duration_value"], onServer.Duration.Value)
	differ("target_scope in the state", attributes["target_scope"], onServer.TargetScope)
	differ("target_value in the state", attributes["target_value"], targeted)
	differ("budget_action in the state", attributes["budget_action"], onServer.Action)
	differ("workspace in the state", attributes["workspace"], workspace)
	differ("created_at in the state", attributes["created_at"], onServer.CreatedAt)
	if onServer.CreatedAt <= 0 {
		problems = append(problems, fmt.Sprintf("created_at on the server: %d, want a time", onServer.CreatedAt))
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s (budget policy %q):\n  %s", c.address, id, strings.Join(problems, "\n  "))
	}
	return nil
}

// refreshed is a plan check that holds the state a plan was made from to
// the server: the state of the last apply after the refresh of the plan.
// What somebody changed behind Terraform's back has to be in it, attribute
// by attribute, before the apply that undoes the change. The action of the
// plan does not show that: an update that one attribute asks for sends
// others along, and so repairs what the refresh missed.
//
// Each check is one of a state, such as endpointIs, with what the server
// holds at that moment for what it wants.
type refreshed []stateHeld

// stateHeld is a check of a state against the server and against what a
// test expects of both.
type stateHeld interface {
	check(ctx context.Context, state *tfjson.State) error
}

// heldLater is a stateHeld that is made when it runs: what it wants is known
// only after a step did something behind Terraform's back.
type heldLater func() stateHeld

func (later heldLater) check(ctx context.Context, state *tfjson.State) error {
	return later().check(ctx, state)
}

func (checks refreshed) CheckPlan(ctx context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	// The state of a plan comes with its numbers as floats, and the checks
	// read a state as a step has it: with every number as it was written.
	state := &tfjson.State{}
	state.UseJSONNumber(true)
	written, err := json.Marshal(req.Plan.PriorState)
	if err == nil {
		err = json.Unmarshal(written, state)
	}
	if err != nil {
		resp.Error = fmt.Errorf("read the state the plan was made from: %w", err)
		return
	}
	var problems []error
	for _, one := range checks {
		if err := one.check(ctx, state); err != nil {
			problems = append(problems, fmt.Errorf("the state the plan was made from, after its refresh: %w", err))
		}
	}
	resp.Error = errors.Join(problems...)
}

// idComparison is what statecheck.CompareValue returns: a comparison of
// the value an attribute has in one step with the one it has in the others.
// It takes one value each time it is added to a step.
type idComparison interface {
	AddStateValue(resourceAddress string, attributePath tfjsonpath.Path) statecheck.StateCheck
}

// endpointsNamed asks the server for the endpoints of the site with a name:
// one, or none.
func (s site) endpointsNamed(t *testing.T, name string) []client.GatewayEndpoint {
	t.Helper()
	all, err := s.server().ListGatewayEndpoints(t.Context())
	if err != nil {
		t.Fatalf("list the endpoints: %v", err)
	}
	return slices.DeleteFunc(all, func(endpoint client.GatewayEndpoint) bool { return endpoint.Name != name })
}

// theEndpoint is endpointsNamed for a name that has to be there.
func (s site) theEndpoint(t *testing.T, name string) client.GatewayEndpoint {
	t.Helper()
	found := s.endpointsNamed(t, name)
	if len(found) != 1 {
		t.Fatalf("the server holds %d endpoints named %q, want one: %+v", len(found), name, found)
	}
	return found[0]
}

// createEndpoint makes an endpoint behind Terraform's back, as a user of the
// server and without usage tracking, and removes it when the test is over
// if it is still there.
func (s site) createEndpoint(t *testing.T, as *client.Client, name string, definitions ...string) client.GatewayEndpoint {
	t.Helper()
	settings := client.GatewayEndpointSettings{Name: name}
	for _, definition := range definitions {
		settings.Models = append(settings.Models, client.GatewayEndpointModel{
			ModelDefinitionID: definition, LinkageType: client.GatewayPrimary, Weight: 1,
		})
	}
	created, err := as.CreateGatewayEndpoint(t.Context(), settings)
	if err != nil {
		t.Fatalf("create the endpoint %q behind Terraform's back: %v", name, err)
	}
	server, cleanup := s.server(), context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		if err := server.DeleteGatewayEndpoint(cleanup, created.ID); err != nil && !client.IsNotFound(err) &&
			!client.IsWorkspaceMissing(err) {
			t.Errorf("delete the endpoint %q: %v", created.ID, err)
		}
	})
	return created
}

// noExperimentOfTheServer is the check that the server made no experiment
// of its own for endpoints of these names. With usage tracking and no
// experiment it finds or makes one named gateway/<name>, which stays behind
// when the endpoint is renamed or deleted. An experiment that was deleted
// is found by its name too, so one that was made and deleted shows here.
func (s site) noExperimentOfTheServer(t *testing.T, endpoints ...string) func(*terraform.State) error {
	return func(*terraform.State) error {
		for _, endpoint := range endpoints {
			name := "gateway/" + endpoint
			switch found, err := s.server().GetExperimentByName(t.Context(), name); {
			case err == nil:
				return fmt.Errorf("the server made the experiment %q (%s, %s) for an endpoint of the provider",
					name, found.ID, found.LifecycleStage)
			case !client.IsNotFound(err):
				return fmt.Errorf("look for the experiment %q: %w", name, err)
			}
		}
		return nil
	}
}

// hasScope reports whether the lane's release has a scope of budget
// policies, and returns the sentence of the plan for a lane that has not.
// It is read from the release the lane declares and the capability table,
// never from what the server reports.
func (s site) hasScope(feature capability.Feature) (has bool, refusal string) {
	err := capability.Check(s.target.Declared, feature)
	if err == nil {
		return true, ""
	}
	return false, err.Error()
}
