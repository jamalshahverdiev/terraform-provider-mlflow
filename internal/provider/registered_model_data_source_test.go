package provider_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// modelDataIs checks every attribute of the data source against a
// registered model as the second client read it from the server. The
// aliases are given apart: the data source leaves out an alias whose
// version is gone, which the older releases still list.
func modelDataIs(address, workspace string, want client.RegisteredModel, wantAliases map[string]int64) []statecheck.StateCheck {
	attribute := func(name string, check knownvalue.Check) statecheck.StateCheck {
		return statecheck.ExpectKnownValue(address, tfjsonpath.New(name), check)
	}
	tags := map[string]knownvalue.Check{}
	for key, value := range want.Tags {
		tags[key] = knownvalue.StringExact(value)
	}
	aliases := map[string]knownvalue.Check{}
	for alias, version := range wantAliases {
		aliases[alias] = knownvalue.Int64Exact(version)
	}
	var description, latest knownvalue.Check = knownvalue.Null(), knownvalue.Null()
	if want.Description != "" {
		description = knownvalue.StringExact(want.Description)
	}
	if want.LatestVersion > 0 {
		latest = knownvalue.Int64Exact(want.LatestVersion)
	}
	return []statecheck.StateCheck{
		attribute("name", knownvalue.StringExact(want.Name)),
		attribute("workspace", knownvalue.StringExact(workspace)),
		attribute("description", description),
		attribute("tags", knownvalue.MapExact(tags)),
		attribute("aliases", knownvalue.MapExact(aliases)),
		attribute("latest_version", latest),
		attribute("creation_timestamp", knownvalue.Int64Exact(want.CreationTimestamp)),
		attribute("last_updated_timestamp", knownvalue.Int64Exact(want.LastUpdatedTimestamp)),
	}
}

// The data source finds a registered model by its name and returns what
// the server holds for it: the tags of MLflow's own namespace too, the
// aliases with their versions and the highest version there is. A model
// with nothing but its name has nulls and empty maps, not empty strings
// and zeros. After the highest version is deleted, the next one is the
// latest, and the alias that pointed to the deleted one is gone, on every
// release.
func TestAccRegisteredModelDataSource(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name, bare := acctest.RandomName("model"), acctest.RandomName("bare")
		server := s.server()
		s.createModel(t, server, name, "Looked up by the data source.", map[string]string{"team": "a", "empty": ""})
		s.createModel(t, server, bare, "", nil)
		s.createVersions(t, name, 3)
		do(t, "set a tag of MLflow's namespace", server.SetRegisteredModelTag(t.Context(), name, "mlflow.note.content", "written in the UI"))
		do(t, "set an alias", server.SetRegisteredModelAlias(t.Context(), name, "champion", 2))
		do(t, "set an alias", server.SetRegisteredModelAlias(t.Context(), name, "challenger", 3))

		// What the test wrote, so that the comparison with the server below
		// cannot pass on two empty answers.
		full, empty := s.modelNamed(t, name), s.modelNamed(t, bare)
		wantTags := map[string]string{"team": "a", "empty": "", "mlflow.note.content": "written in the UI"}
		if full.Description == "" || fmt.Sprint(full.Tags) != fmt.Sprint(wantTags) || full.LatestVersion != 3 ||
			len(full.Aliases) != 2 || full.CreationTimestamp == 0 || full.LastUpdatedTimestamp <= full.CreationTimestamp {
			t.Fatalf("the server holds %+v, not what the test created", full)
		}
		config := s.provider + s.dataBlock(modelType, "full", fmt.Sprintf("name = %q", name)) +
			s.dataBlock(modelType, "bare", fmt.Sprintf("name = %q", bare))
		const fullAddress, bareAddress = "data.mlflow_registered_model.full", "data.mlflow_registered_model.bare"

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{
				{
					Config: config,
					ConfigStateChecks: append(
						modelDataIs(fullAddress, s.workspace, full, map[string]int64{"champion": 2, "challenger": 3}),
						modelDataIs(bareAddress, s.workspace, empty, nil)...),
				},
				{
					PreConfig: func() {
						do(t, "delete the highest version", server.DeleteModelVersion(t.Context(), name, 3))
					},
					Config: config,
					ConfigStateChecks: []statecheck.StateCheck{
						statecheck.ExpectKnownValue(fullAddress, tfjsonpath.New("latest_version"), knownvalue.Int64Exact(2)),
						statecheck.ExpectKnownValue(fullAddress, tfjsonpath.New("aliases"),
							knownvalue.MapExact(map[string]knownvalue.Check{"champion": knownvalue.Int64Exact(2)})),
					},
				},
			},
		})
	})
}

// A registered model that does not exist is an error that says what was
// looked for and where, not an empty result; and a workspace is taken only
// where the server has workspaces.
func TestAccRegisteredModelDataSource_notFound(t *testing.T) {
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
		// A model of that name in another workspace is not this one.
		if s.named {
			elsewhere := site{target: s.target, admin: s.admin, workspace: client.DefaultWorkspace}
			elsewhere.createModel(t, elsewhere.server(), name, "", nil)
		}
		steps := []resource.TestStep{{
			Config: s.provider + s.dataBlock(modelType, "this", fmt.Sprintf("name = %q", name)),
			ExpectError: acctest.ErrorPattern(fmt.Sprintf(
				"The MLflow server at %s has no registered model named %q%s.", s.target.URL, name, where)),
		}}
		if !s.target.Server.HasWorkspaces() {
			steps = append(steps, resource.TestStep{
				Config: s.provider + fmt.Sprintf("data %q \"this\" {\n  name = %q\n  workspace = \"team-a\"\n}\n", modelType, name),
				ExpectError: acctest.ErrorPattern(fmt.Sprintf(
					`workspace is set to "team-a", and the MLflow server at %s runs without workspaces.`, s.target.URL)),
			})
		}
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps:                    steps,
		})
	})
}

// A prompt lives in the model registry, and the data source returns it as
// what it is, with the tag that says so: reading does no harm.
func TestAccRegisteredModelDataSource_prompt(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	s := place{server: acctest.Plain}.open(t, target)
	name := acctest.RandomName("prompt")
	s.createModel(t, s.server(), name, "", map[string]string{client.PromptTag: "true"})
	want := s.modelNamed(t, name)
	if !want.IsPrompt() {
		t.Fatalf("the server holds %+v, not the prompt the test created", want)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{{
			Config:            s.provider + s.dataBlock(modelType, "this", fmt.Sprintf("name = %q", name)),
			ConfigStateChecks: modelDataIs("data.mlflow_registered_model.this", s.workspace, want, nil),
		}},
	})
}

// The example of the docs has to work as it is printed there.
func TestAccRegisteredModelDataSource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/data-sources/mlflow_registered_model/data-source.tf")
	if err != nil {
		t.Fatal(err)
	}
	target := acctest.Use(t, acctest.Plain)
	s := place{server: acctest.Plain}.open(t, target)
	// The model the example looks up, which something else registered.
	const name = "churn-model"
	s.modelWithVersions(t, name, 2)
	do(t, "set an alias", s.server().SetRegisteredModelAlias(t.Context(), name, "champion", 1))
	want := s.modelNamed(t, name)
	if want.LatestVersion != 2 || want.Aliases["champion"] != 1 {
		t.Fatalf("the server holds %+v, not what the test created", want)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{{
			Config: s.provider + string(example),
			ConfigStateChecks: append(
				modelDataIs("data.mlflow_registered_model.churn", s.workspace, want, map[string]int64{"champion": 1}),
				statecheck.ExpectKnownOutputValue("churn_latest_version", knownvalue.Int64Exact(2)),
				statecheck.ExpectKnownOutputValue("churn_champion_version", knownvalue.Int64Exact(1)),
			),
		}},
	})
}
