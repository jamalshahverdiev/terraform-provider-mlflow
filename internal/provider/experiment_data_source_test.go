package provider_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// dataBlock renders one mlflow_experiment data source. Where the site puts
// its experiments in a workspace of their own, the data source names it.
func (s site) dataBlock(label, argument string) string {
	lines := []string{argument}
	if s.named {
		lines = append(lines, fmt.Sprintf("workspace = %q", s.workspace))
	}
	return fmt.Sprintf("data %q %q {\n  %s\n}\n", experimentType, label, strings.Join(lines, "\n  "))
}

// experimentIs checks every attribute of the data source against an
// experiment as the second client read it from the server.
func experimentIs(address string, want client.Experiment) []statecheck.StateCheck {
	attribute := func(name string, check knownvalue.Check) statecheck.StateCheck {
		return statecheck.ExpectKnownValue(address, tfjsonpath.New(name), check)
	}
	tags := map[string]knownvalue.Check{}
	for key, value := range want.Tags {
		tags[key] = knownvalue.StringExact(value)
	}
	return []statecheck.StateCheck{
		attribute("id", knownvalue.StringExact(want.ID)),
		attribute("name", knownvalue.StringExact(want.Name)),
		attribute("workspace", knownvalue.StringExact(want.Workspace)),
		attribute("artifact_location", knownvalue.StringExact(want.ArtifactLocation)),
		attribute("lifecycle_stage", knownvalue.StringExact(want.LifecycleStage)),
		attribute("creation_time", knownvalue.Int64Exact(want.CreationTime)),
		attribute("last_update_time", knownvalue.Int64Exact(want.LastUpdateTime)),
		attribute("tags", knownvalue.MapExact(tags)),
	}
}

// The data source finds an experiment by its name and by its id and
// returns everything the server holds for it: the tags of MLflow's own
// namespace too, and a deleted experiment as deleted.
func TestAccExperimentDataSource(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name := acctest.RandomName("experiment")
		id := s.create(t, name)
		server := s.server()
		do(t, "set a tag", server.SetExperimentTag(t.Context(), id, "team", "a"))
		do(t, "set an empty tag", server.SetExperimentTag(t.Context(), id, "empty", ""))
		do(t, "set the description", server.SetExperimentTag(t.Context(), id, "mlflow.note.content", "written in the UI"))

		// What the test wrote, so that the comparison with the server below
		// cannot pass on two empty answers.
		active := s.experimentWithID(t, id)
		wantTags := map[string]string{"team": "a", "empty": "", "mlflow.note.content": "written in the UI"}
		if active.Name != name || active.Workspace != s.workspace || active.LifecycleStage != client.StageActive ||
			fmt.Sprint(active.Tags) != fmt.Sprint(wantTags) || active.CreationTime == 0 || active.ArtifactLocation == "" {
			t.Fatalf("the server holds %+v, not what the test created", active)
		}

		config := s.provider + s.dataBlock("by_name", fmt.Sprintf("name = %q", name)) +
			s.dataBlock("by_id", fmt.Sprintf("id = %q", "0"+id))
		const byName, byID = "data.mlflow_experiment.by_name", "data.mlflow_experiment.by_id"
		var deleted client.Experiment

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{
				{
					Config:            config,
					ConfigStateChecks: append(experimentIs(byName, active), experimentIs(byID, active)...),
				},
				{
					PreConfig: func() {
						do(t, "delete", server.DeleteExperiment(t.Context(), id))
						deleted = s.experimentWithID(t, id)
						if deleted.LifecycleStage != client.StageDeleted || deleted.LastUpdateTime == active.LastUpdateTime {
							t.Fatalf("the server holds %+v after the delete", deleted)
						}
					},
					Config: config,
					ConfigStateChecks: []statecheck.StateCheck{
						statecheck.ExpectKnownValue(byName, tfjsonpath.New("lifecycle_stage"), knownvalue.StringExact(client.StageDeleted)),
						statecheck.ExpectKnownValue(byID, tfjsonpath.New("lifecycle_stage"), knownvalue.StringExact(client.StageDeleted)),
						statecheck.ExpectKnownValue(byName, tfjsonpath.New("id"), knownvalue.StringExact(id)),
						lastUpdateOf(byName, &deleted),
						// The delete moved the time of the last change and
						// left the time of creation where it was.
						statecheck.ExpectKnownValue(byName, tfjsonpath.New("creation_time"), knownvalue.Int64Exact(active.CreationTime)),
					},
				},
			},
		})
	})
}

// lastUpdateOf checks last_update_time against an experiment the test
// reads only while the steps run.
func lastUpdateOf(address string, want *client.Experiment) statecheck.StateCheck {
	return statecheck.ExpectKnownValue(address, tfjsonpath.New("last_update_time"),
		knownvalue.Int64Func(func(got int64) error {
			if got != want.LastUpdateTime {
				return fmt.Errorf("last_update_time is %d, and the server says %d", got, want.LastUpdateTime)
			}
			return nil
		}))
}

// An experiment that does not exist is an error that says what was looked
// for and where, not an empty result.
func TestAccExperimentDataSource_notFound(t *testing.T) {
	places := map[acctest.Server][]place{
		acctest.Plain:  {{name: "plain", server: acctest.Plain}},
		acctest.Auth:   {{name: "non-admin", server: acctest.Auth, nonAdmin: true}},
		acctest.AuthWS: {{name: "own-workspace", server: acctest.AuthWS, ownWorkspace: true}},
	}
	inPlaces(t, places, func(t *testing.T, s site) {
		name := acctest.RandomName("nobody")
		where := ""
		if s.target.Server.HasWorkspaces() {
			where = fmt.Sprintf(" in the workspace %q", s.workspace)
		}
		// An experiment of that name in another workspace is not this one.
		if s.named {
			elsewhere := site{target: s.target, admin: s.admin, workspace: client.DefaultWorkspace}
			elsewhere.create(t, name)
		}
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{
				{
					Config: s.provider + s.dataBlock("this", fmt.Sprintf("name = %q", name)),
					ExpectError: acctest.ErrorPattern(fmt.Sprintf(
						"The MLflow server at %s has no experiment named %q%s.", s.target.URL, name, where)),
				},
				{
					Config: s.provider + s.dataBlock("this", `id = "987654321"`),
					ExpectError: acctest.ErrorPattern(fmt.Sprintf(
						"The MLflow server at %s has no experiment with the id %q%s.", s.target.URL, "987654321", where)),
				},
			},
		})
	})
}

// The data source takes a name or an id, and says so before it asks the
// server; and a workspace only where the server has workspaces.
func TestAccExperimentDataSource_arguments(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	tests := []struct {
		name      string
		body      string
		wantError string
	}{
		{
			name: "neither a name nor an id", body: "",
			wantError: "Missing Attribute Configuration with data.mlflow_experiment.this",
		},
		{
			name: "a name and an id", body: "name = \"a\"\n  id = \"1\"",
			wantError: "Invalid Attribute Combination with data.mlflow_experiment.this",
		},
		{
			name: "a workspace on a server without workspaces", body: "name = \"a\"\n  workspace = \"team-a\"",
			wantError: fmt.Sprintf(`workspace is set to "team-a", and the MLflow server at %s runs without workspaces.`, target.URL),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				Steps: []resource.TestStep{{
					Config:      target.ProviderConfig() + fmt.Sprintf("data %q \"this\" {\n  %s\n}\n", experimentType, tc.body),
					ExpectError: acctest.ErrorPattern(tc.wantError),
				}},
			})
		})
	}
}

// The example of the docs has to work as it is printed there.
func TestAccExperimentDataSource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/data-sources/mlflow_experiment/data-source.tf")
	if err != nil {
		t.Fatal(err)
	}
	target := acctest.Use(t, acctest.Plain)
	s := place{server: acctest.Plain}.open(t, target)
	// The experiment the example looks up, which something else created.
	const name = "churn-model"
	id := s.create(t, name)
	want := s.experimentWithID(t, id)
	if want.Name != name || want.ArtifactLocation == "" {
		t.Fatalf("the server holds %+v, not what the test created", want)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{{
			Config: s.provider + string(example),
			ConfigStateChecks: append(experimentIs("data.mlflow_experiment.training", want),
				statecheck.ExpectKnownOutputValue("training_experiment_id", knownvalue.StringExact(id)),
				statecheck.ExpectKnownOutputValue("training_artifacts", knownvalue.StringExact(want.ArtifactLocation)),
			),
		}},
	})
}
