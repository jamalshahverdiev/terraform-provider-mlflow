package client

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const (
	registeredModels = " /api/2.0/mlflow/registered-models/"
	modelVersions    = " /api/2.0/mlflow/model-versions/"
)

func registryCalls(t *testing.T) []apiCall {
	t.Helper()
	empty, found := testdata(t, "empty.json"), testdata(t, "registered-model-get.json")
	return []apiCall{
		{
			name: "CreateRegisteredModel", route: "POST" + registeredModels + "create",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateRegisteredModel(ctx, "probe-model", "A model for the probes.",
					map[string]string{"team": "a", "empty": ""})
				return err
			},
			// The tags in the order of their keys, whatever order the map
			// gave them in.
			wantBody: `{"name":"probe-model","description":"A model for the probes.",` +
				`"tags":[{"key":"empty","value":""},{"key":"team","value":"a"}]}`,
			success: testdata(t, "registered-model-create.json"),
		},
		{
			name: "GetRegisteredModel", route: "GET" + registeredModels + "get",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.GetRegisteredModel(ctx, "a name with 'what' & a URL escapes?")
				return err
			},
			wantQuery: "name=a+name+with+%27what%27+%26+a+URL+escapes%3F", success: found, repeated: true,
		},
		{
			name: "SetRegisteredModelDescription", route: "PATCH" + registeredModels + "update",
			invoke: func(ctx context.Context, c *Client) error {
				return c.SetRegisteredModelDescription(ctx, "probe-model", "Another description.")
			},
			wantBody: `{"description":"Another description.","name":"probe-model"}`,
			success:  testdata(t, "registered-model-update.json"), repeated: true,
		},
		{
			// A request without the field would clear the description as
			// well; the client says what it means.
			name: "SetRegisteredModelDescription to none", route: "PATCH" + registeredModels + "update",
			invoke: func(ctx context.Context, c *Client) error {
				return c.SetRegisteredModelDescription(ctx, "probe-model", "")
			},
			wantBody: `{"description":"","name":"probe-model"}`,
			success:  testdata(t, "registered-model-get-minimal.json"), repeated: true,
		},
		{
			name: "RenameRegisteredModel", route: "POST" + registeredModels + "rename",
			invoke: func(ctx context.Context, c *Client) error {
				return c.RenameRegisteredModel(ctx, "probe-plain", "probe-renamed")
			},
			wantBody: `{"name":"probe-plain","new_name":"probe-renamed"}`,
			success:  testdata(t, "registered-model-rename.json"),
		},
		{
			// The server reads the name of a DELETE from a JSON body only.
			name: "DeleteRegisteredModel", route: "DELETE" + registeredModels + "delete",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteRegisteredModel(ctx, "probe-model")
			},
			wantBody: `{"name":"probe-model"}`, success: empty, repeated: true,
		},
		{
			name: "SetRegisteredModelTag", route: "POST" + registeredModels + "set-tag",
			invoke: func(ctx context.Context, c *Client) error {
				return c.SetRegisteredModelTag(ctx, "probe-model", "team", "")
			},
			// An empty value is a value, and is sent.
			wantBody: `{"key":"team","name":"probe-model","value":""}`, success: empty, repeated: true,
		},
		{
			name: "DeleteRegisteredModelTag", route: "DELETE" + registeredModels + "delete-tag",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteRegisteredModelTag(ctx, "probe-model", "team")
			},
			wantBody: `{"key":"team","name":"probe-model"}`, success: empty, repeated: true,
		},
		{
			name: "SetRegisteredModelAlias", route: "POST" + registeredModels + "alias",
			invoke: func(ctx context.Context, c *Client) error {
				return c.SetRegisteredModelAlias(ctx, "probe-model", "champion", 2)
			},
			// The version as a string: the server refuses a number.
			wantBody: `{"alias":"champion","name":"probe-model","version":"2"}`, success: empty, repeated: true,
		},
		{
			name: "DeleteRegisteredModelAlias", route: "DELETE" + registeredModels + "alias",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteRegisteredModelAlias(ctx, "probe-model", "champion")
			},
			wantBody: `{"alias":"champion","name":"probe-model"}`, success: empty, repeated: true,
		},
		{
			name: "GetModelVersion", route: "GET" + modelVersions + "get",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.GetModelVersion(ctx, "probe model", 2)
				return err
			},
			wantQuery: "name=probe+model&version=2", success: testdata(t, "model-version-get.json"), repeated: true,
		},
		{
			name: "CreateModelVersion", route: "POST" + modelVersions + "create",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateModelVersion(ctx, "probe-model", "s3://bucket/path/model")
				return err
			},
			wantBody: `{"name":"probe-model","source":"s3://bucket/path/model"}`,
			success:  testdata(t, "model-version-create.json"),
		},
		{
			name: "DeleteModelVersion", route: "DELETE" + modelVersions + "delete",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteModelVersion(ctx, "probe-model", 2)
			},
			wantBody: `{"name":"probe-model","version":"2"}`, success: empty, repeated: true,
		},
		{
			name: "SearchRegisteredModels", route: "GET" + registeredModels + "search",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.SearchRegisteredModels(ctx, false)
				return err
			},
			wantQuery: "max_results=1000", success: testdata(t, "registered-models-search-last.json"), repeated: true,
		},
		{
			// The prompts, which the search above leaves out, with the
			// filter of MLflow's own client.
			name: "SearchRegisteredModels for the prompts", route: "GET" + registeredModels + "search",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.SearchRegisteredModels(ctx, true)
				return err
			},
			wantQuery: "filter=tags.%60mlflow.prompt.is_prompt%60+%3D+%27true%27&max_results=1000",
			success:   testdata(t, "registered-models-search-prompts.json"), repeated: true,
		},
	}
}

func TestRegistryRequests(t *testing.T) {
	t.Parallel()
	checkRequests(t, registryCalls(t))
}

func TestRegistryFailures(t *testing.T) {
	t.Parallel()
	checkFailures(t, registryCalls(t))
}

func TestCreateRegisteredModel(t *testing.T) {
	t.Parallel()
	const route = "POST" + registeredModels + "create"
	created := RegisteredModel{
		Name: "probe-model", Description: "A model for the probes.",
		CreationTimestamp: 1797035281759, LastUpdatedTimestamp: 1797035281759,
		Tags: map[string]string{"empty": "", "team": "a"}, Aliases: map[string]int64{},
	}
	tests := []struct {
		name        string
		description string
		tags        map[string]string
		answer      reply
		wantBody    string
		want        RegisteredModel
		wantErr     string // empty: success
	}{
		{
			name:     "only a name: the optional fields are left out, not sent empty",
			answer:   reply{status: 200, body: testdata(t, "registered-model-create.json")},
			wantBody: `{"name":"probe-model"}`, want: created,
		},
		{
			name: "a description and tags", description: "A model for the probes.", tags: map[string]string{"b": "2", "a": "1"},
			answer: reply{status: 200, body: testdata(t, "registered-model-create.json")},
			wantBody: `{"name":"probe-model","description":"A model for the probes.",` +
				`"tags":[{"key":"a","value":"1"},{"key":"b","value":"2"}]}`,
			want: created,
		},
		{
			name:     "the name is taken by a model",
			answer:   reply{status: 400, body: testdata(t, "registered-model-already-exists.json")},
			wantBody: `{"name":"probe-model"}`,
			wantErr: "POST /api/2.0/mlflow/registered-models/create: HTTP 400 RESOURCE_ALREADY_EXISTS: Registered Model " +
				"(name=probe-model) already exists.",
		},
		{
			name:     "the name is taken by a prompt",
			answer:   reply{status: 400, body: testdata(t, "registered-model-already-exists-prompt.json")},
			wantBody: `{"name":"probe-model"}`,
			wantErr: "HTTP 400 RESOURCE_ALREADY_EXISTS: Tried to create a registered model with name 'probe-prompt', " +
				"but the name is already taken by a prompt.",
		},
		{
			name:     "a name the server refuses",
			answer:   reply{status: 400, body: testdata(t, "registered-model-invalid-name.json")},
			wantBody: `{"name":"probe-model"}`,
			wantErr:  "HTTP 400 INVALID_PARAMETER_VALUE: Invalid model name 'a/b'. Names cannot contain '/' or ':'.",
		},
		{
			name:     "an answer without a model",
			answer:   reply{status: 200, body: "{}"},
			wantBody: `{"name":"probe-model"}`,
			wantErr:  `POST /api/2.0/mlflow/registered-models/create: the answer has no "registered_model" with a name`,
		},
		{
			name:     "an answer that is not JSON",
			answer:   reply{status: 200, body: "<html><title>Sign in</title></html>"},
			wantBody: `{"name":"probe-model"}`,
			wantErr:  "the answer is not the JSON MLflow sends",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes[route] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			got, err := c.CreateRegisteredModel(t.Context(), "probe-model", tc.description, tc.tags)
			switch {
			case tc.wantErr == "" && (err != nil || !reflect.DeepEqual(got, tc.want)):
				t.Errorf("CreateRegisteredModel() =\n  %+v, %v\nwant\n  %+v", got, err, tc.want)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Errorf("CreateRegisteredModel() = %+v, %v; want an error with %q", got, err, tc.wantErr)
			case tc.wantErr != "" && got.Name != "":
				t.Errorf("CreateRegisteredModel() returns the model %q with an error", got.Name)
			case tc.wantErr != "" && IsAmbiguousWrite(err) != (tc.answer.status == http.StatusOK):
				t.Errorf("IsAmbiguousWrite(%v) = %t", err, IsAmbiguousWrite(err))
			}
			requests := server.seenRequests()
			if sent := requests[len(requests)-1]; sent.body != tc.wantBody {
				t.Errorf("body = %s\nwant   %s", sent.body, tc.wantBody)
			}
		})
	}
}

// The writes of the registry that are not safe to repeat are sent once,
// whatever the answer: a second create would be told that the name is
// taken by the model the first one made, a second rename that the model
// the first one renamed does not exist, and a second version would be one
// too many.
func TestRegistryWritesThatAreNeverSentTwice(t *testing.T) {
	t.Parallel()
	writes := map[string]func(ctx context.Context, c *Client) error{
		"POST" + registeredModels + "create": func(ctx context.Context, c *Client) error {
			_, err := c.CreateRegisteredModel(ctx, "probe-model", "", nil)
			return err
		},
		"POST" + registeredModels + "rename": func(ctx context.Context, c *Client) error {
			return c.RenameRegisteredModel(ctx, "probe-plain", "probe-renamed")
		},
		"POST" + modelVersions + "create": func(ctx context.Context, c *Client) error {
			_, err := c.CreateModelVersion(ctx, "probe-model", "s3://bucket/path/model")
			return err
		},
	}
	for route, write := range writes {
		for _, status := range []int{http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
			t.Run(fmt.Sprintf("%s answered with %d", route, status), func(t *testing.T) {
				t.Parallel()
				routes := plainServer(t)
				routes[route] = reply{status: status, body: testdata(t, "temporarily-unavailable.json")}
				server := newFake(t, routes)
				c, _ := newTestClient(t, server.URL)

				if err := write(t.Context(), c); !IsAmbiguousWrite(err) {
					t.Errorf("the call = %v, want an error that IsAmbiguousWrite", err)
				}
				method, path, _ := strings.Cut(route, " ")
				if got := server.count(method, path); got != 1 {
					t.Errorf("the write was sent %d times, want once", got)
				}
			})
		}
	}
}

func TestGetRegisteredModel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		answer     reply
		want       RegisteredModel
		wantPrompt bool
		wantErr    string // empty: success
	}{
		{
			name:   "with a description and tags, one of them empty",
			answer: reply{status: 200, body: testdata(t, "registered-model-get.json")},
			want: RegisteredModel{
				Name: "probe-model", Description: "A model for the probes.",
				CreationTimestamp: 1797035281759, LastUpdatedTimestamp: 1797035281759,
				Tags: map[string]string{"empty": "", "team": "a"}, Aliases: map[string]int64{},
			},
		},
		{
			name:   "with nothing but its name: the lists are absent, and the maps are empty",
			answer: reply{status: 200, body: testdata(t, "registered-model-get-minimal.json")},
			want: RegisteredModel{
				Name: "probe-plain", CreationTimestamp: 1797035281782, LastUpdatedTimestamp: 1797035281782,
				Tags: map[string]string{}, Aliases: map[string]int64{},
			},
		},
		{
			name:   "with versions and aliases: the versions are strings on the wire",
			answer: reply{status: 200, body: testdata(t, "registered-model-get-versions.json")},
			want: RegisteredModel{
				Name: "probe-model", Description: "A model for the probes.",
				CreationTimestamp: 1797035281759, LastUpdatedTimestamp: 1797035282270,
				Tags:    map[string]string{"empty": "", "team": "a"},
				Aliases: map[string]int64{"challenger": 3, "champion": 2}, LatestVersion: 3,
			},
		},
		{
			// latest_versions lists the newest version of each stage, in
			// the order of the stages and not of the versions.
			name:   "with versions in three stages: the highest of them is the latest",
			answer: reply{status: 200, body: testdata(t, "registered-model-get-stages.json")},
			want: RegisteredModel{
				Name: "probe-model", Description: "A model for the probes.",
				CreationTimestamp: 1797035281759, LastUpdatedTimestamp: 1797035313193,
				Tags:    map[string]string{"empty": "", "team": "a"},
				Aliases: map[string]int64{"challenger": 3, "champion": 2}, LatestVersion: 3,
			},
		},
		{
			// MLflow 3.14.0 after version 2 was deleted: the alias that
			// pointed to it is still listed.
			name:   "with an alias whose version was deleted, as the older releases keep it",
			answer: reply{status: 200, body: testdata(t, "registered-model-get-dangling-alias-3.14.0.json")},
			want: RegisteredModel{
				Name: "probe-model", Description: "A model for the probes.",
				CreationTimestamp: 1797035521526, LastUpdatedTimestamp: 1797035522135,
				Tags:    map[string]string{"empty": "", "team": "a"},
				Aliases: map[string]int64{"challenger": 3, "champion": 2}, LatestVersion: 3,
			},
		},
		{
			name:   "a prompt: returned like any model, with its tag",
			answer: reply{status: 200, body: testdata(t, "registered-model-get-prompt.json")},
			want: RegisteredModel{
				Name: "probe-prompt", CreationTimestamp: 1797035313376, LastUpdatedTimestamp: 1797035313376,
				Tags: map[string]string{PromptTag: "true"}, Aliases: map[string]int64{},
			},
			wantPrompt: true,
		},
		{
			// The server calls a model with the tag a prompt whatever the
			// value: observed in the answer to a create under its name.
			name: "a model whose prompt tag says false is a prompt to the server all the same",
			answer: reply{status: 200, body: `{"registered_model":{"name":"n","creation_timestamp":1,` +
				`"last_updated_timestamp":2,"tags":[{"key":"mlflow.prompt.is_prompt","value":"false"}]}}`},
			want: RegisteredModel{
				Name: "n", CreationTimestamp: 1, LastUpdatedTimestamp: 2,
				Tags: map[string]string{PromptTag: "false"}, Aliases: map[string]int64{},
			},
			wantPrompt: true,
		},
		{
			name: "another tag of the namespace of prompts does not make a prompt",
			answer: reply{status: 200, body: `{"registered_model":{"name":"n","creation_timestamp":1,` +
				`"last_updated_timestamp":2,"tags":[{"key":"mlflow.prompt.text","value":"hello"}]}}`},
			want: RegisteredModel{
				Name: "n", CreationTimestamp: 1, LastUpdatedTimestamp: 2,
				Tags: map[string]string{"mlflow.prompt.text": "hello"}, Aliases: map[string]int64{},
			},
		},
		{
			name: "the times and a version as numbers and strings, as other routes of MLflow send them",
			answer: reply{status: 200, body: `{"registered_model":{"name":"n","creation_timestamp":"1797035281759",` +
				`"last_updated_timestamp":"1797035281760","aliases":[{"alias":"a","version":7}],` +
				`"latest_versions":[{"version":7},{"version":"12"}]}}`},
			want: RegisteredModel{
				Name: "n", CreationTimestamp: 1797035281759, LastUpdatedTimestamp: 1797035281760,
				Tags: map[string]string{}, Aliases: map[string]int64{"a": 7}, LatestVersion: 12,
			},
		},
		{
			name:    "an answer without a model",
			answer:  reply{status: 200, body: "{}"},
			wantErr: `GET /api/2.0/mlflow/registered-models/get: the answer has no "registered_model" with a name`,
		},
		{
			name:    "a model without a name",
			answer:  reply{status: 200, body: `{"registered_model":{"creation_timestamp":1}}`},
			wantErr: `the answer has no "registered_model" with a name`,
		},
		{
			name:    "a version that is no number",
			answer:  reply{status: 200, body: `{"registered_model":{"name":"n","aliases":[{"alias":"a","version":"two"}]}}`},
			wantErr: `"two" is not a 64-bit integer`,
		},
		{
			name:    "the login page of a proxy",
			answer:  reply{status: 200, body: "<html><title>Sign in</title></html>"},
			wantErr: "the answer is not the JSON MLflow sends",
		},
		{
			name:    "no model of that name",
			answer:  reply{status: 404, body: testdata(t, "registered-model-not-found.json")},
			wantErr: "HTTP 404 RESOURCE_DOES_NOT_EXIST: Registered Model with name=probe-nobody not found",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes["GET"+registeredModels+"get"] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			got, err := c.GetRegisteredModel(t.Context(), "probe-model")
			switch {
			case tc.wantErr == "" && (err != nil || !reflect.DeepEqual(got, tc.want)):
				t.Errorf("GetRegisteredModel() =\n  %+v, %v\nwant\n  %+v", got, err, tc.want)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Errorf("GetRegisteredModel() = %+v, %v; want an error with %q", got, err, tc.wantErr)
			}
			if got.IsPrompt() != tc.wantPrompt {
				t.Errorf("IsPrompt() = %t, want %t", got.IsPrompt(), tc.wantPrompt)
			}
		})
	}
}

func TestModelVersions(t *testing.T) {
	t.Parallel()
	want := ModelVersion{Name: "probe-model", Version: 1, Source: "s3://bucket/path/model"}
	tests := []struct {
		name    string
		answer  reply
		wantErr string // empty: success
	}{
		{name: "a version", answer: reply{status: 200, body: testdata(t, "model-version-get.json")}},
		{
			name:    "an answer without a version",
			answer:  reply{status: 200, body: "{}"},
			wantErr: `the answer has no "model_version" with a version`,
		},
		{
			name:    "a version without its number",
			answer:  reply{status: 200, body: `{"model_version":{"name":"probe-model"}}`},
			wantErr: `the answer has no "model_version" with a version`,
		},
		{
			name:    "no such version",
			answer:  reply{status: 404, body: testdata(t, "model-version-not-found.json")},
			wantErr: "HTTP 404 RESOURCE_DOES_NOT_EXIST: Model Version (name=probe-model, version=99) not found",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes["GET"+modelVersions+"get"] = tc.answer
			routes["POST"+modelVersions+"create"] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			calls := map[string]func() (ModelVersion, error){
				"GetModelVersion": func() (ModelVersion, error) { return c.GetModelVersion(t.Context(), "probe-model", 1) },
				"CreateModelVersion": func() (ModelVersion, error) {
					return c.CreateModelVersion(t.Context(), "probe-model", "s3://bucket/path/model")
				},
			}
			for name, call := range calls {
				got, err := call()
				switch {
				case tc.wantErr == "" && (err != nil || got != want):
					t.Errorf("%s() = %+v, %v; want %+v", name, got, err, want)
				case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
					t.Errorf("%s() = %+v, %v; want an error with %q", name, got, err, tc.wantErr)
				}
			}
		})
	}
}

// The answers that are particular to one call of the registry, and the
// class the provider acts on.
func TestRegistryAnswersOfOneCall(t *testing.T) {
	t.Parallel()
	const prematurely = "already exists. Error: (raised as a result of Query-invoked autoflush; consider using a " +
		"session.no_autoflush block if this flush is occurring prematurely)\n"
	rename := func(ctx context.Context, c *Client) error {
		return c.RenameRegisteredModel(ctx, "probe-plain", "probe-model")
	}
	tests := []struct {
		name      string
		route     string
		answer    reply
		invoke    func(ctx context.Context, c *Client) error
		is        func(error) bool
		wantError string
	}{
		{
			name: "a rename onto a taken name, on SQLite", route: "POST" + registeredModels + "rename",
			answer: reply{status: 400, body: testdata(t, "registered-model-rename-taken.json")},
			invoke: rename, is: IsAlreadyExists,
			wantError: "POST /api/2.0/mlflow/registered-models/rename: HTTP 400 RESOURCE_ALREADY_EXISTS: Registered Model " +
				"(name=probe-model) " + prematurely + "(sqlite3.IntegrityError) UNIQUE constraint failed: " +
				"registered_models.workspace, registered_models.name",
		},
		{
			name: "a rename onto a taken name, on PostgreSQL", route: "POST" + registeredModels + "rename",
			answer: reply{status: 400, body: testdata(t, "registered-model-rename-taken-postgres.json")},
			invoke: rename, is: IsAlreadyExists,
			wantError: "POST /api/2.0/mlflow/registered-models/rename: HTTP 400 RESOURCE_ALREADY_EXISTS: Registered Model " +
				"(name=probe-model) " + prematurely + "(psycopg.errors.UniqueViolation) duplicate key value violates " +
				`unique constraint "registered_model_pk"` + "\n" +
				"DETAIL:  Key (workspace, name)=(default, probe-model) already exists.",
		},
		{
			// The older releases talk to PostgreSQL through another driver,
			// which sets the statement off with an empty line.
			name: "a rename onto a taken name, on PostgreSQL and MLflow 3.14.0", route: "POST" + registeredModels + "rename",
			answer: reply{status: 400, body: testdata(t, "registered-model-rename-taken-postgres-3.14.0.json")},
			invoke: rename, is: IsAlreadyExists,
			wantError: "POST /api/2.0/mlflow/registered-models/rename: HTTP 400 RESOURCE_ALREADY_EXISTS: Registered Model " +
				"(name=probe-model) " + prematurely + "(psycopg2.errors.UniqueViolation) duplicate key value violates " +
				`unique constraint "registered_model_pk"` + "\n" +
				"DETAIL:  Key (workspace, name)=(default, probe-model) already exists.",
		},
		{
			// MLflow 3.18.1 under the auth app. The older releases rename
			// the model and leave the permission with the old name.
			name: "a rename while a role holds a permission on the name", route: "POST" + registeredModels + "rename",
			answer: reply{status: 400, body: testdata(t, "registered-model-rename-granted.json")},
			invoke: rename, is: IsInvalidParameter,
			wantError: "POST /api/2.0/mlflow/registered-models/rename: HTTP 400 INVALID_PARAMETER_VALUE: Cannot rename " +
				"'probe-held' to 'probe-held-2' because role grants reference these names by exact name (role " +
				"'probe-readers-4353' has READ on registered_model 'probe-held'). Renaming would change which model or " +
				"prompt those grants apply to. An admin must update or remove these role grants before the rename.",
		},
		{
			// The same release, for a permission that a single user holds
			// for the new name. The older releases rename the model and then
			// answer with the error of their database.
			name: "a rename to a name that a user holds a permission for", route: "POST" + registeredModels + "rename",
			answer: reply{status: 400, body: testdata(t, "registered-model-rename-user-granted.json")},
			invoke: rename, is: IsInvalidParameter,
			wantError: "POST /api/2.0/mlflow/registered-models/rename: HTTP 400 INVALID_PARAMETER_VALUE: Cannot rename " +
				"'probe-model' to 'probe-renamed' because users already have permissions on 'probe-renamed' (user " +
				"'probe-user' has EDIT on registered_model 'probe-renamed'). They would start applying to the renamed " +
				"model or prompt. An admin must remove these permissions before the rename.",
		},
		{
			name: "a delete while a role holds a permission on the name", route: "DELETE" + registeredModels + "delete",
			answer: reply{status: 400, body: testdata(t, "registered-model-delete-granted.json")},
			invoke: func(ctx context.Context, c *Client) error { return c.DeleteRegisteredModel(ctx, "probe-held") },
			is:     IsInvalidParameter,
			wantError: "DELETE /api/2.0/mlflow/registered-models/delete: HTTP 400 INVALID_PARAMETER_VALUE: Cannot delete " +
				"'probe-held' because role grants reference it by exact name (role 'probe-readers-4353' has READ on " +
				"registered_model 'probe-held'). Those grants would apply to the next model or prompt created with " +
				"this name. An admin must update or remove these role grants before the delete.",
		},
		{
			// The auth app on PostgreSQL: the model was stored, and the
			// permission of its creator did not fit its column.
			name: "a name of 256 characters under the auth app, on PostgreSQL", route: "POST" + registeredModels + "create",
			answer: reply{status: 400, body: testdata(t, "registered-model-name-256-postgres.json")},
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateRegisteredModel(ctx, "probe-model", "", nil)
				return err
			},
			is: IsBadRequest,
			wantError: "POST /api/2.0/mlflow/registered-models/create: HTTP 400 BAD_REQUEST: " +
				"(psycopg.errors.StringDataRightTruncation) value too long for type character varying(255)",
		},
		{
			// The same app after a rename: the model has its new name, and
			// the permissions that name it did not follow.
			name: "a rename to a name of 256 characters under the auth app, on PostgreSQL", route: "POST" + registeredModels + "rename",
			answer: reply{status: 400, body: testdata(t, "registered-model-rename-256-postgres.json")},
			invoke: rename, is: IsBadRequest,
			wantError: "POST /api/2.0/mlflow/registered-models/rename: HTTP 400 BAD_REQUEST: " +
				"(psycopg.errors.StringDataRightTruncation) value too long for type character varying(255)",
		},
		{
			// One character more does not fit the column of the model
			// itself: nothing was renamed.
			name: "a rename to a name of 257 characters, on PostgreSQL", route: "POST" + registeredModels + "rename",
			answer: reply{status: 400, body: testdata(t, "registered-model-rename-257-postgres.json")},
			invoke: rename, is: IsBadRequest,
			wantError: "POST /api/2.0/mlflow/registered-models/rename: HTTP 400 BAD_REQUEST: (raised as a result of " +
				"Query-invoked autoflush; consider using a session.no_autoflush block if this flush is occurring " +
				"prematurely)\n(psycopg.errors.StringDataRightTruncation) value too long for type character varying(256)",
		},
		{
			name: "a description that does not fit the column, on PostgreSQL", route: "PATCH" + registeredModels + "update",
			answer: reply{status: 400, body: testdata(t, "registered-model-description-too-long-postgres.json")},
			invoke: func(ctx context.Context, c *Client) error {
				return c.SetRegisteredModelDescription(ctx, "probe-model", "long")
			},
			is: IsBadRequest,
			wantError: "PATCH /api/2.0/mlflow/registered-models/update: HTTP 400 BAD_REQUEST: " +
				"(psycopg.errors.StringDataRightTruncation) value too long for type character varying(5000)",
		},
		{
			name: "an alias for a version that does not exist", route: "POST" + registeredModels + "alias",
			answer: reply{status: 404, body: testdata(t, "registered-model-alias-version-not-found.json")},
			invoke: func(ctx context.Context, c *Client) error {
				return c.SetRegisteredModelAlias(ctx, "probe-model", "champion", 99)
			},
			is: IsNotFound,
			wantError: "POST /api/2.0/mlflow/registered-models/alias: HTTP 404 RESOURCE_DOES_NOT_EXIST: Model Version " +
				"(name=probe-model, version=99) not found",
		},
		{
			// In the same words as for a version: only a read of the model
			// tells which of the two is missing.
			name: "an alias for a model that does not exist", route: "POST" + registeredModels + "alias",
			answer: reply{status: 404, body: testdata(t, "registered-model-alias-model-not-found.json")},
			invoke: func(ctx context.Context, c *Client) error {
				return c.SetRegisteredModelAlias(ctx, "probe-nobody", "champion", 1)
			},
			is: IsNotFound,
			wantError: "POST /api/2.0/mlflow/registered-models/alias: HTTP 404 RESOURCE_DOES_NOT_EXIST: Model Version " +
				"(name=probe-nobody, version=1) not found",
		},
		{
			name: "an alias the server refuses", route: "POST" + registeredModels + "alias",
			answer: reply{status: 400, body: testdata(t, "registered-model-alias-invalid-name.json")},
			invoke: func(ctx context.Context, c *Client) error {
				return c.SetRegisteredModelAlias(ctx, "probe-model", "with space", 1)
			},
			is: IsInvalidParameter,
			wantError: "POST /api/2.0/mlflow/registered-models/alias: HTTP 400 INVALID_PARAMETER_VALUE: Invalid alias " +
				"name: 'with space'. Names may only contain alphanumerics, underscores (_), and dashes (-).",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes[tc.route] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			err := tc.invoke(t.Context(), c)
			if err == nil || !tc.is(err) {
				t.Fatalf("the call = %v, not the expected class of error", err)
			}
			if err.Error() != tc.wantError {
				t.Errorf("error =\n  %s\nwant\n  %s", err, tc.wantError)
			}
			if IsAmbiguousWrite(err) {
				t.Errorf("the error is taken for a write whose fate is not known: %v", err)
			}
		})
	}
}
