package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// held is one kind of object that a workspace holds, with the objects the
// provider found there.
type held struct {
	// one and many name the kind in a sentence.
	one, many string
	// names are the objects as a sentence shows them: a name, or an id
	// where the kind has no name, with what a reader needs to know of it.
	names []string
}

// workspaceContent is what the provider found in a workspace before it
// deletes it. The server decides whether a workspace is empty by counting
// the rows of its tables, and says no more than the name of the first
// table that has one. This is the same in the words of a user.
type workspaceContent struct {
	// tombstones are the experiments that a destroy of this provider left
	// behind, by their names: deleted, under the name the provider gives an
	// experiment before it deletes it, and without a run, a trace or a
	// logged model. The server keeps them until `mlflow gc`, and counts
	// them. To a user they are nothing the workspace holds.
	tombstones []string
	// kinds is everything else, kind by kind in the order a sentence lists
	// it. A kind without an object is left out.
	kinds []held
	// taken is every name the workspace holds, by the table the server
	// keeps it in: what a move to the default workspace cannot be given
	// there a second time.
	taken map[string][]string
	// unlisted says what the provider could not ask for, and why. It is
	// empty when the provider saw everything it knows of.
	unlisted []string
}

// The tables whose names a move to the default workspace compares, as the
// sentences of the provider call what they keep.
const (
	tableExperiments = "experiments"
	tableModels      = "registered models and prompts"
	tableDatasets    = "evaluation datasets"
	tableWebhooks    = "webhooks"
	tableSecrets     = "gateway secrets"
	tableDefinitions = "model definitions"
	tableEndpoints   = "endpoints"
	tableGuardrails  = "guardrails"
	tableMCPServers  = "MCP servers"
	tableSkills      = "skills"
)

// comparedTables are the tables above in the order a sentence lists them.
var comparedTables = []string{
	tableExperiments, tableModels, tableDatasets, tableWebhooks, tableSecrets, tableDefinitions, tableEndpoints,
	tableGuardrails, tableMCPServers, tableSkills,
}

// listedKinds says in a sentence what lookInto asks a workspace for.
const listedKinds = "experiments, registered models and prompts, evaluation datasets, webhooks, the secrets, " +
	"model definitions, endpoints, budget policies and guardrails of the AI Gateway, and MCP servers and skills on a " +
	"release that has them"

// add puts a kind into the content, unless there is nothing of it.
func (c *workspaceContent) add(one, many string, names []string) {
	if len(names) > 0 {
		c.kinds = append(c.kinds, held{one: one, many: many, names: names})
	}
}

// empty reports whether the provider found nothing at all.
func (c workspaceContent) empty() bool {
	return len(c.tombstones) == 0 && len(c.kinds) == 0
}

// leftOvers reports whether all that keeps the server from deleting the
// workspace is what the destroys of the provider's resources leave on a
// server, and whether the provider saw everything it knows how to ask for.
// Only then does it take the workspace for one that a user would call
// empty.
//
// There are two such things, because the server deletes two kinds of object
// by marking them: an experiment, which the provider finds, and a webhook,
// which no list shows. table is the table that the server's refusal named.
// When the provider finds no webhook and the server counts one, it is a
// deleted one.
func (c workspaceContent) leftOvers(table string) bool {
	if len(c.kinds) > 0 || len(c.unlisted) > 0 {
		return false
	}
	return len(c.tombstones) > 0 || table == client.TableOfDeletedWebhooks
}

// deletedWebhooks is how a sentence names what the server keeps of the
// webhooks that were deleted in a workspace.
const deletedWebhooks = "what the server keeps of webhooks that were deleted in it, which no list shows"

// leftOversText names what leftOvers found, for a sentence. Whether there
// is a deleted webhook behind deleted experiments nobody can tell: the
// server names one table.
func (c workspaceContent) leftOversText() string {
	if len(c.tombstones) == 0 {
		return deletedWebhooks
	}
	return c.String() + ", and " + deletedWebhooks + ", if there is any"
}

// shownNames is how many names of a kind a sentence spells out.
const shownNames = 3

// some renders the first names of a list, and how many more there are.
func some(names []string) string {
	if len(names) <= shownNames {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:shownNames], ", "), len(names)-shownNames)
}

// counted renders a number of objects of a kind with a few of their names.
func counted(one, many string, names []string) string {
	kind := many
	if len(names) == 1 {
		kind = one
	}
	return fmt.Sprintf("%d %s (%s)", len(names), kind, some(names))
}

// String lists what the workspace holds, for a sentence: every kind with
// its number and a few names, the experiments the provider's destroys left
// behind last.
func (c workspaceContent) String() string {
	parts := make([]string, 0, len(c.kinds)+1)
	for _, kind := range c.kinds {
		parts = append(parts, counted(kind.one, kind.many, kind.names))
	}
	if len(c.tombstones) > 0 {
		parts = append(parts, counted("experiment that a destroy left deleted and that holds nothing",
			"experiments that a destroy left deleted and that hold nothing", c.tombstones))
	}
	return strings.Join(parts, "; ")
}

// takenIn returns the names of this workspace that another one has taken,
// table by table, for a sentence. It is empty when no name is.
func (c workspaceContent) takenIn(other workspaceContent) string {
	var parts []string
	for _, table := range comparedTables {
		var both []string
		for _, name := range c.taken[table] {
			if quotedName := fmt.Sprintf("%q", name); slices.Contains(other.taken[table], name) &&
				!slices.Contains(both, quotedName) {
				both = append(both, quotedName)
			}
		}
		if len(both) > 0 {
			parts = append(parts, fmt.Sprintf("%s: %s", table, some(both)))
		}
	}
	return strings.Join(parts, "; ")
}

// lookInto asks the server what a workspace holds. scoped is the client
// for that workspace.
//
// It asks for what the provider manages, and for what else the tested
// releases keep in a workspace and have a list for: prompts, which are
// registered models to the server, evaluation datasets, the guardrails of
// the AI Gateway, MCP servers and skills. The server counts one table more,
// the one of its jobs, which no route under /api lists, and a newer release
// may keep more. What the provider does not ask for, the server still
// counts: its refusal is passed on, and a move takes it along.
func lookInto(ctx context.Context, scoped *client.Client, info capability.ServerInfo) (workspaceContent, error) {
	content := workspaceContent{taken: map[string][]string{}}
	if err := content.experiments(ctx, scoped); err != nil {
		return content, err
	}
	for _, prompts := range []bool{false, true} {
		models, err := scoped.SearchRegisteredModels(ctx, prompts)
		if err != nil {
			return content, fmt.Errorf("list the registered models and prompts: %w", err)
		}
		names := make([]string, len(models))
		for i, model := range models {
			names[i] = model.Name
		}
		content.taken[tableModels] = append(content.taken[tableModels], names...)
		if prompts {
			content.add("prompt", "prompts", names)
		} else {
			content.add("registered model", "registered models", names)
		}
	}
	datasets, err := scoped.SearchEvaluationDatasets(ctx)
	if err != nil {
		return content, fmt.Errorf("list the evaluation datasets: %w", err)
	}
	content.taken[tableDatasets] = datasets
	content.add("evaluation dataset", "evaluation datasets", datasets)

	webhooks, err := scoped.ListWebhooks(ctx)
	if err != nil {
		return content, fmt.Errorf("list the webhooks: %w", err)
	}
	named(&content, tableWebhooks, "webhook", "webhooks", webhooks,
		func(webhook client.Webhook) string { return webhook.Name })

	if err := content.gateway(ctx, scoped, info); err != nil {
		return content, err
	}
	if err := content.registries(ctx, scoped, info); err != nil {
		return content, err
	}
	return content, nil
}

// named adds a kind whose objects have a name that the server compares.
func named[T any](c *workspaceContent, table, one, many string, objects []T, name func(T) string) {
	names := make([]string, len(objects))
	for i, object := range objects {
		names[i] = name(object)
	}
	c.taken[table] = names
	c.add(one, many, names)
}

// experiments sorts the experiments of the workspace into the ones that
// are in use, the ones that a destroy of the provider left behind, and the
// deleted ones that still count: one that holds data, and one that was
// deleted by somebody else, which keeps its name.
func (c *workspaceContent) experiments(ctx context.Context, scoped *client.Client) error {
	experiments, err := scoped.SearchExperiments(ctx)
	if err != nil {
		return fmt.Errorf("list the experiments: %w", err)
	}
	var active, withData, deletedElsewhere []string
	for _, experiment := range experiments {
		c.taken[tableExperiments] = append(c.taken[tableExperiments], experiment.Name)
		switch {
		case experiment.LifecycleStage != client.StageDeleted:
			active = append(active, experiment.Name)
		case !isTombstone(experiment.Name, experiment.ID):
			deletedElsewhere = append(deletedElsewhere, experiment.Name)
		default:
			holds, _, err := experimentHolds(ctx, scoped, experiment.ID)
			if err != nil {
				return fmt.Errorf("ask what the deleted experiment %s holds: %w", experiment.ID, err)
			}
			if holds == "" {
				c.tombstones = append(c.tombstones, experiment.Name)
				continue
			}
			withData = append(withData, fmt.Sprintf("%s, with at least one %s", experiment.Name, holds))
		}
	}
	c.add("experiment", "experiments", active)
	c.add("deleted experiment that holds data", "deleted experiments that hold data", withData)
	c.add("experiment that was deleted on the server", "experiments that were deleted on the server", deletedElsewhere)
	return nil
}

// gateway adds the objects of the AI Gateway. A server whose gateway is
// switched off answers none of the lists, and may hold objects from before
// all the same: they are then what the provider could not ask for.
func (c *workspaceContent) gateway(ctx context.Context, scoped *client.Client, info capability.ServerInfo) error {
	off := fmt.Sprintf("the objects of the AI Gateway, which is switched off (the setting %s of the server)",
		capability.GatewaySwitch)
	if capability.Check(info, capability.Gateway) != nil {
		c.unlisted = append(c.unlisted, off)
		return nil
	}
	secrets, err := scoped.ListGatewaySecrets(ctx)
	if client.IsNotImplemented(err) {
		c.unlisted = append(c.unlisted, off)
		return nil
	}
	if err != nil {
		return fmt.Errorf("list the gateway secrets: %w", err)
	}
	named(c, tableSecrets, "gateway secret", "gateway secrets", secrets,
		func(secret client.GatewaySecret) string { return secret.Name })

	definitions, err := scoped.ListGatewayModelDefinitions(ctx, "")
	if err != nil {
		return fmt.Errorf("list the model definitions: %w", err)
	}
	named(c, tableDefinitions, "model definition", "model definitions", definitions,
		func(definition client.GatewayModelDefinition) string { return definition.Name })

	endpoints, err := scoped.ListGatewayEndpoints(ctx)
	if err != nil {
		return fmt.Errorf("list the endpoints: %w", err)
	}
	named(c, tableEndpoints, "endpoint", "endpoints", endpoints,
		func(endpoint client.GatewayEndpoint) string { return endpoint.Name })

	policies, err := scoped.ListBudgetPolicies(ctx)
	if err != nil {
		return fmt.Errorf("list the budget policies: %w", err)
	}
	// A budget policy has no name, and nothing of it has to be unique.
	ids := make([]string, len(policies))
	for i, policy := range policies {
		ids[i] = policy.ID
	}
	c.add("budget policy", "budget policies", ids)

	guardrails, err := scoped.ListGatewayGuardrails(ctx)
	if err != nil {
		return fmt.Errorf("list the guardrails: %w", err)
	}
	c.taken[tableGuardrails] = guardrails
	c.add("guardrail", "guardrails", guardrails)
	return nil
}

// registries adds the MCP servers and the skills that are registered in the
// workspace. Each came with a release of its own, and an older server is
// not asked: it keeps none, and has no route to say so. A server that does
// not tell its release is asked, and one without the route has none.
func (c *workspaceContent) registries(ctx context.Context, scoped *client.Client, info capability.ServerInfo) error {
	if capability.Check(info, capability.MCPServers) == nil {
		servers, err := scoped.ListMCPServers(ctx)
		if err != nil && !client.IsRouteMissing(err) {
			return fmt.Errorf("list the MCP servers: %w", err)
		}
		c.taken[tableMCPServers] = servers
		c.add("MCP server", "MCP servers", servers)
	}
	if capability.Check(info, capability.Skills) == nil {
		skills, err := scoped.ListSkills(ctx)
		if err != nil && !client.IsRouteMissing(err) {
			return fmt.Errorf("list the skills: %w", err)
		}
		// A skill is known by its organization and its name together.
		named(c, tableSkills, "skill", "skills", skills, func(skill client.Skill) string {
			if skill.Organization == "" {
				return skill.Name
			}
			return "@" + skill.Organization + "/" + skill.Name
		})
	}
	return nil
}
