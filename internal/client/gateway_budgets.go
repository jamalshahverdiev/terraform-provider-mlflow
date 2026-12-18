package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
)

// budgetPolicyIDParameter is how the routes of the gateway take the id of a
// budget policy, in a query and in a body alike.
const budgetPolicyIDParameter = "budget_policy_id"

// The values MLflow knows for the settings of a budget policy that are a
// choice, spelt as the server spells them. A create with another one is
// answered with an error that names no valid value, and an update with
// another one with a success that changes nothing.
const (
	BudgetUSD = "USD"

	BudgetAlert  = "ALERT"
	BudgetReject = "REJECT"

	BudgetGlobal    = "GLOBAL"
	BudgetWorkspace = "WORKSPACE"
	// BudgetEndpoint is for one endpoint, named by its id. The oldest tested
	// release does not have it.
	BudgetEndpoint = "ENDPOINT"
	// BudgetUser is for one user of the basic-auth app, named by a name the
	// server does not check. Only the newest tested release has it.
	BudgetUser = "USER"
)

// BudgetDurationUnits returns the units of the time a budget is for, as the
// server spells them, from the shortest to the longest.
func BudgetDurationUnits() []string {
	return []string{"MINUTES", "HOURS", "DAYS", "WEEKS", "MONTHS"}
}

// BudgetDuration is the time a budget is for. The server takes the unit and
// the number together and never one of them.
type BudgetDuration struct {
	Unit string `json:"unit"`
	// Value is a positive number of 32 bits.
	Value int64 `json:"value"`
}

// BudgetPolicySettings is everything about a budget policy that can be set.
// A create sends it as a whole.
type BudgetPolicySettings struct {
	// Unit is BudgetUSD. No update changes it.
	Unit string `json:"budget_unit"`
	// Amount is what may be spent in one Duration.
	Amount   float64        `json:"budget_amount"`
	Duration BudgetDuration `json:"duration"`
	// TargetScope says whose spending counts.
	TargetScope string `json:"target_scope"`
	// TargetValue is the id of the endpoint or the name of the user that a
	// policy with such a scope is for, and empty for the other scopes.
	TargetValue string `json:"target_value,omitempty"`
	// Action is BudgetAlert or BudgetReject.
	Action string `json:"budget_action"`
}

// BudgetPolicy is a budget policy of the AI Gateway as the server returns
// it. It has no name, and nothing about it is unique: any number of
// policies may have the same settings.
type BudgetPolicy struct {
	// ID is "bp-" and 32 hexadecimal digits. It is all that identifies a
	// policy.
	ID string `json:"budget_policy_id"`
	BudgetPolicySettings
	// CreatedAt is in milliseconds since the epoch.
	CreatedAt Int64 `json:"created_at"`
}

// budgetPolicyAnswer is the body of the calls that return a budget policy.
type budgetPolicyAnswer struct {
	BudgetPolicy *BudgetPolicy `json:"budget_policy"`
}

// budgetPolicy checks that the answer holds a budget policy. A body that is
// JSON and is not this would otherwise read as a policy without an id.
func (a budgetPolicyAnswer) budgetPolicy(r request) (BudgetPolicy, error) {
	if a.BudgetPolicy == nil || a.BudgetPolicy.ID == "" {
		return BudgetPolicy{}, unexpected(r, errors.New(`the answer has no "budget_policy" with an id`))
	}
	return *a.BudgetPolicy, nil
}

// CreateBudgetPolicy creates a budget policy and returns it as the server
// answered. An endpoint the server does not have, as the target of a policy
// for one, is answered with an error that IsNotFound recognises: there is no
// policy yet that could be missing.
//
// The request is never sent twice. After an error that IsAmbiguousWrite
// recognises the policy may exist, and nothing tells it for certain from
// another one with the same settings: the id is in the answer that was
// lost. ListBudgetPolicies finds the ones it could be.
func (c *Client) CreateBudgetPolicy(ctx context.Context, settings BudgetPolicySettings) (BudgetPolicy, error) {
	r := request{method: http.MethodPost, path: gatewayBudgetsPath + "create", body: settings}
	var out budgetPolicyAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return BudgetPolicy{}, err
	}
	return out.budgetPolicy(r)
}

// GetBudgetPolicy reads a budget policy by its id, in the client's
// workspace. One that does not exist, or exists in another workspace, is
// answered with an error that IsNotFound recognises. A policy whose endpoint
// was deleted is returned as it was, with the id of that endpoint.
func (c *Client) GetBudgetPolicy(ctx context.Context, id string) (BudgetPolicy, error) {
	r := request{
		method: http.MethodGet, path: gatewayBudgetsPath + "get", query: url.Values{budgetPolicyIDParameter: {id}},
	}
	var out budgetPolicyAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return BudgetPolicy{}, err
	}
	return out.budgetPolicy(r)
}

// BudgetPolicyChange is what an update sets. A field that is nil or empty
// is left out of the request, and the server keeps what it has. The unit of
// the budget is not among it: the server answers an update that names
// another one with a success and keeps the one it has.
type BudgetPolicyChange struct {
	Amount   *float64        `json:"budget_amount,omitempty"`
	Duration *BudgetDuration `json:"duration,omitempty"`
	// TargetScope has to be there when the policy is to lose its target: a
	// scope without one takes the target away.
	TargetScope *string `json:"target_scope,omitempty"`
	// TargetValue is left out unless it changes. The server looks for the
	// endpoint whenever a request names one, so a policy whose endpoint is
	// gone could not be changed at all with its target in every request.
	TargetValue *string `json:"target_value,omitempty"`
	Action      *string `json:"budget_action,omitempty"`
}

// UpdateBudgetPolicy changes a budget policy. An error that IsNotFound
// recognises is about the policy or about the endpoint the request names as
// its target, in the same code: only a read of the policy tells which.
func (c *Client) UpdateBudgetPolicy(ctx context.Context, id string, change BudgetPolicyChange) error {
	body := struct {
		ID string `json:"budget_policy_id"`
		BudgetPolicyChange
	}{id, change}
	return c.call(ctx, request{
		method: http.MethodPost, path: gatewayBudgetsPath + "update", body: body, idempotent: true,
	}, nil)
}

// DeleteBudgetPolicy removes a budget policy for good. One that is not
// there is answered with an error that IsNotFound recognises.
func (c *Client) DeleteBudgetPolicy(ctx context.Context, id string) error {
	return c.call(ctx, request{
		method: http.MethodDelete, path: gatewayBudgetsPath + "delete",
		body: map[string]string{budgetPolicyIDParameter: id}, idempotent: true,
	}, nil)
}

// budgetPoliciesPerPage is what the server puts on one page when it is not
// asked for a number. It takes up to 50000.
const budgetPoliciesPerPage = "1000"

// ListBudgetPolicies returns every budget policy of the client's workspace.
func (c *Client) ListBudgetPolicies(ctx context.Context) ([]BudgetPolicy, error) {
	return collect(ctx, func(ctx context.Context, pageToken string) ([]BudgetPolicy, string, error) {
		query := url.Values{"max_results": {budgetPoliciesPerPage}}
		if pageToken != "" {
			query.Set("page_token", pageToken)
		}
		// Without a policy the answer is an empty object.
		var page struct {
			BudgetPolicies []BudgetPolicy `json:"budget_policies"`
			NextPageToken  string         `json:"next_page_token"`
		}
		err := c.call(ctx, request{method: http.MethodGet, path: gatewayBudgetsPath + "list", query: query}, &page)
		return page.BudgetPolicies, page.NextPageToken, err
	})
}
