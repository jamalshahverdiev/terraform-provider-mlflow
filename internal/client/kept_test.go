package client

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

const (
	guardrailsList = "GET /api/3.0/mlflow/gateway/guardrails/list"
	mcpServers     = "/api/3.0/mlflow/mcp-servers"
	skills         = "/api/3.0/mlflow/skills"
)

// keptCalls are the calls about what a workspace keeps and the provider
// does not manage: the lists that a destroy of a workspace asks for, and
// what the tests send to put such an object there.
func keptCalls(t *testing.T) []apiCall {
	t.Helper()
	return []apiCall{
		{
			name: "ListGatewayGuardrails", route: guardrailsList,
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ListGatewayGuardrails(ctx)
				return err
			},
			wantQuery: "max_results=1000", success: testdata(t, "gateway-guardrails-list-last.json"), repeated: true,
		},
		{
			name: "ListMCPServers", route: "GET " + mcpServers,
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ListMCPServers(ctx)
				return err
			},
			wantQuery: "max_results=1000", success: testdata(t, "mcp-servers-list-last.json"), repeated: true,
		},
		{
			name: "RegisterMCPServer", route: "POST " + mcpServers,
			invoke: func(ctx context.Context, c *Client) error {
				return c.RegisterMCPServer(ctx, "com.example/probe-one")
			},
			wantBody: `{"name":"com.example/probe-one"}`, success: testdata(t, "mcp-server-create.json"),
		},
		{
			name: "ListSkills", route: "GET " + skills,
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ListSkills(ctx)
				return err
			},
			wantQuery: "max_results=1000", success: testdata(t, "skills-list-last.json"), repeated: true,
		},
		{
			name: "RegisterSkill", route: "POST " + skills,
			invoke: func(ctx context.Context, c *Client) error {
				return c.RegisterSkill(ctx, "probe-one")
			},
			wantBody: `{"name":"probe-one"}`, success: testdata(t, "skill-create.json"),
		},
		{
			name: "CreateEvaluationDataset", route: "POST /api/3.0/mlflow/datasets/create",
			invoke: func(ctx context.Context, c *Client) error {
				return c.CreateEvaluationDataset(ctx, "probe-dataset")
			},
			wantBody: `{"name":"probe-dataset"}`, success: testdata(t, "dataset-create.json"),
		},
	}
}

func TestKeptRequests(t *testing.T) {
	t.Parallel()
	checkRequests(t, keptCalls(t))
}

func TestKeptFailures(t *testing.T) {
	t.Parallel()
	checkFailures(t, keptCalls(t))
}

// The three lists, each over the two pages a real server cut them into,
// without anything, and with the second page failing. The lists of the MCP
// servers and of the skills end with a token that is null.
func TestListsOfWhatAWorkspaceKeeps(t *testing.T) {
	t.Parallel()
	const second = "eyJvZmZzZXQiOiAxfQ=="
	const secondSkills = "eyJmaWx0ZXJfc3RyaW5nIjogbnVsbCwgIm9mZnNldCI6IDEsICJvcmRlcl9ieSI6IG51bGwsICJxdWVyeV9zY29wZSI6ICJ3b3Jrc3BhY2U6cHJvYmUtd3M6c2tpbGxzIn0="
	guardrails := func(ctx context.Context, c *Client) ([]string, error) { return c.ListGatewayGuardrails(ctx) }
	servers := func(ctx context.Context, c *Client) ([]string, error) { return c.ListMCPServers(ctx) }
	registered := func(ctx context.Context, c *Client) ([]string, error) {
		found, err := c.ListSkills(ctx)
		names := make([]string, len(found))
		for i, skill := range found {
			names[i] = skill.Organization + "/" + skill.Name
		}
		return names, err
	}
	tests := []struct {
		name string
		// route is the list; the files are its first page, its last page
		// under the token, and what it answers without anything.
		route              string
		first, last, empty string
		token              string
		list               func(ctx context.Context, c *Client) ([]string, error)
		want               []string
	}{
		{
			name: "guardrails", route: guardrailsList, token: second, list: guardrails,
			first: "gateway-guardrails-list.json", last: "gateway-guardrails-list-last.json", empty: "empty.json",
			want: []string{"probe-second", "probe-guard"},
		},
		{
			name: "MCP servers", route: "GET " + mcpServers, token: second, list: servers,
			first: "mcp-servers-list.json", last: "mcp-servers-list-last.json", empty: "mcp-servers-list-empty.json",
			want: []string{"com.example/probe-one", "com.example/probe-two"},
		},
		{
			name: "skills", route: "GET " + skills, token: secondSkills, list: registered,
			first: "skills-list.json", last: "skills-list-last.json", empty: "skills-list-empty.json",
			want: []string{"/probe-one", "probe-org/probe-two"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name+" over two pages", func(t *testing.T) {
			t.Parallel()
			c, _ := newTestClient(t, searchPages(t, tc.route, map[string]reply{
				"":       {status: 200, body: testdata(t, tc.first)},
				tc.token: {status: 200, body: testdata(t, tc.last)},
			}).URL)
			got, err := tc.list(t.Context(), c)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("the list returns %q, want %q", got, tc.want)
			}
		})
		t.Run(tc.name+": none", func(t *testing.T) {
			t.Parallel()
			c, _ := newTestClient(t, searchPages(t, tc.route, map[string]reply{
				"": {status: 200, body: testdata(t, tc.empty)},
			}).URL)
			if got, err := tc.list(t.Context(), c); err != nil || len(got) != 0 {
				t.Errorf("the list returns %q, %v; want nothing", got, err)
			}
		})
		t.Run(tc.name+": the second page fails", func(t *testing.T) {
			t.Parallel()
			c, _ := newTestClient(t, searchPages(t, tc.route, map[string]reply{
				"":       {status: 200, body: testdata(t, tc.first)},
				tc.token: {status: 403, body: testdata(t, "forbidden.txt")},
			}).URL)
			if got, err := tc.list(t.Context(), c); !IsPermissionDenied(err) {
				t.Errorf("the list returns %q, %v; want the refusal of the second page", got, err)
			}
		})
		t.Run(tc.name+": a release without the route", func(t *testing.T) {
			t.Parallel()
			c, _ := newTestClient(t, searchPages(t, "GET /nowhere", nil).URL)
			if got, err := tc.list(t.Context(), c); !IsRouteMissing(err) {
				t.Errorf("the list returns %q, %v; want the error of a missing route", got, err)
			}
		})
	}
}

// A success that is not the object that was asked for is no success: the
// page of a proxy, or the answer to another request.
func TestRegisteringWhatTheProviderDoesNotManage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		route    string
		register func(ctx context.Context, c *Client) error
	}{
		{
			name: "an MCP server", route: "POST " + mcpServers,
			register: func(ctx context.Context, c *Client) error { return c.RegisterMCPServer(ctx, "com.example/other") },
		},
		{
			name: "a skill", route: "POST " + skills,
			register: func(ctx context.Context, c *Client) error { return c.RegisterSkill(ctx, "other") },
		},
		{
			name: "an evaluation dataset", route: "POST /api/3.0/mlflow/datasets/create",
			register: func(ctx context.Context, c *Client) error { return c.CreateEvaluationDataset(ctx, "other") },
		},
	}
	for _, tc := range tests {
		for _, body := range []string{"empty.json", "mcp-server-create.json", "dataset-create.json"} {
			t.Run(tc.name+" answered with "+body, func(t *testing.T) {
				t.Parallel()
				routes := plainServer(t)
				routes[tc.route] = reply{status: 200, body: testdata(t, body)}
				c, _ := newTestClient(t, newFake(t, routes).URL)
				err := tc.register(t.Context(), c)
				if _, unexpected := errors.AsType[*AnswerError](err); !unexpected || !IsAmbiguousWrite(err) {
					t.Errorf("the call returns %v, want the error of an answer that is not the object", err)
				}
			})
		}
	}
}
