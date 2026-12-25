package provider

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	dataschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// The attributes that the resources of the AI Gateway share.
const (
	attrLLMProvider = "llm_provider"
	attrCreatedAt   = "created_at"
	attrSecretID    = "secret_id"
)

// The forms of the ids the server gives the objects of the gateway.
var (
	gatewaySecretID          = regexp.MustCompile(`^s-[0-9a-f]{32}$`)
	gatewayModelDefinitionID = regexp.MustCompile(`^d-[0-9a-f]{32}$`)
	gatewayEndpointID        = regexp.MustCompile(`^e-[0-9a-f]{32}$`)
	budgetPolicyID           = regexp.MustCompile(`^bp-[0-9a-f]{32}$`)
)

// gatewayFailure turns the error of a call about an object of the gateway
// into the text of a diagnostic. Two answers are said in the provider's own
// words: the one of a gateway that is switched off, which the server gave
// although it did not report the switch when it was asked what it is, and
// the error of the database, whose words say nothing a reader can act on.
// Where MLflow gives a reason of its own, such as an address it does not
// call, that reason is in the text as it stands.
func gatewayFailure(mlflow *client.Client, what kind, err error, origin workspaceOrigin) string {
	switch {
	case client.IsNotImplemented(err):
		return fmt.Sprintf("The AI Gateway of the MLflow server at %s is switched off, which is the setting %s of "+
			"the server.", mlflow.TrackingURI(), capability.GatewaySwitch)
	case client.IsBadRequest(err):
		return fmt.Sprintf("The database of the MLflow server refused to store the %s. A value of the %s is then "+
			"what the database does not take, for example because it is too long for its column.", what.noun, what.noun)
	default:
		return what.explain(err, origin)
	}
}

// holderLookup is how a create asks the server what holds the name it
// wanted. find returns the id of the object that has the name, and an empty
// one when nothing has. read reads that object by its id, which is what an
// import does first.
//
// The two can disagree. Under the basic-auth app the lists of the gateway
// are not filtered by owner, while a read by the id is refused to a user who
// is not an administrator for what somebody else created, on a server with
// workspaces. An import command for such an object would be one the server
// refuses.
type holderLookup struct {
	find func(ctx context.Context) (string, error)
	read func(ctx context.Context, id string) error
}

// nameConflict is the diagnostic for a create that leaves open what the
// server holds under the name it asked for, and nil for any other failure.
// Three answers do that: a name that is taken, a write whose answer was
// lost, and an error of the database, which says nothing of what was
// stored. For each the holder of the name is looked up, and read, before
// anything is said. Nothing a server said about the name is repeated, and
// nothing is taken over.
//
// What an error of the database leaves open depends on the server. MLflow
// creates an object of the gateway in one transaction, so on a server
// without the basic-auth app the refusal is the end of it: nothing of the
// request was stored, and a holder of the name was there before. That is
// how such a server says that the name of an endpoint is taken. With the
// app a create has a second step, the permission of the creator, whose
// refusal comes after the object was stored.
func nameConflict(
	ctx context.Context, scoped *client.Client, info capability.ServerInfo, what kind, name string, cause error,
	origin workspaceOrigin, lookup holderLookup,
) diag.Diagnostic {
	summary := "Cannot create the " + what.noun
	taken, ambiguous, refused := client.IsAlreadyExists(cause), client.IsAmbiguousWrite(cause), client.IsBadRequest(cause)
	if !taken && !ambiguous && !refused {
		return nil
	}
	storedNothing := refused && !info.AuthEnabled
	holder, err := lookup.find(ctx)
	readable := true
	if err == nil && holder != "" {
		switch err = lookup.read(ctx, holder); {
		case client.IsNotFound(err):
			// Removed since the list was made.
			holder, err = "", nil
		case client.IsPermissionDenied(err):
			readable, err = false, nil
		}
	}
	switch {
	case err != nil && taken:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The server answered that %s named %q already exists. "+
			"The provider then looked for it, to say how to import it, and that failed: %s",
			what.keeper, name, gatewayFailure(scoped, what, err, origin)))
	case err != nil && storedNothing:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The database of the MLflow server refused the request. "+
			"The provider then looked for %s named %q, to see whether the name is taken, and that failed: %s",
			what.keeper, name, gatewayFailure(scoped, what, err, origin)))
	case err != nil && refused:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The database of the MLflow server refused a part of the "+
			"request. The provider then looked for %s named %q, which the server may have stored all the same, and "+
			"that failed: %s", what.keeper, name, gatewayFailure(scoped, what, err, origin)))
	case err != nil:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe provider then looked for %s named %q, to "+
			"see whether the request was applied, and that failed too: %s",
			sentence(what.explain(cause, origin)), what.keeper, name, gatewayFailure(scoped, what, err, origin)))
	case holder == "" && ambiguous:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe server holds no %s named %q%s, so the request "+
			"was not applied. Apply again.",
			sentence(what.explain(cause, origin)), what.noun, name, inTheWorkspace(scoped, info)))
	case holder == "" && refused:
		return diag.NewErrorDiagnostic(summary, gatewayFailure(scoped, what, cause, origin))
	case holder == "":
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The server answered that %s named %q already exists, "+
			"and holds none of that name when it is asked for it: it may have been removed in between. Apply again.",
			what.keeper, name))
	}
	command := what.importCommand(importIDIn(info, workspaceOf(scoped, info), holder))
	if ambiguous || (refused && !storedNothing) {
		said := sentence(what.explain(cause, origin))
		if refused {
			// Without the words of the database.
			said = "The database of the MLflow server refused a part of the request."
		}
		const unconfirmed = "%s\n\nThe server now holds %s named %q, with the id %s. The provider cannot tell " +
			"whether this request created it or it was there before, and takes over nothing on a guess. "
		if !readable {
			return diag.NewErrorDiagnostic("The creation of the "+what.noun+" was not confirmed", fmt.Sprintf(
				unconfirmed+"%s An administrator of the server can tell whose it is, and remove it or grant access to it.",
				said, what.keeper, name, holder, unreadableHolder))
		}
		return diag.NewErrorDiagnostic("The creation of the "+what.noun+" was not confirmed", fmt.Sprintf(
			unconfirmed+"If it is the one this run asked for, import it:\n\n  %s\n\n%s",
			said, what.keeper, name, holder, command, importCommandNote))
	}
	// With the article of the kind, which is not the same for all of them.
	exists := fmt.Sprintf("%s named %q already exists%s, with the id %s. The provider does not take over %s it did "+
		"not create.", strings.ToUpper(what.keeper[:1])+what.keeper[1:], name, inTheWorkspace(scoped, info), holder,
		what.keeper)
	if !readable {
		return diag.NewErrorDiagnostic("The "+what.noun+" already exists",
			fmt.Sprintf("%s %s Choose another name.", exists, unreadableHolder))
	}
	return diag.NewErrorDiagnostic("The "+what.noun+" already exists", fmt.Sprintf(
		"%s To manage it here, import it:\n\n  %s\n\n%s Otherwise choose another name.", exists, command, importCommandNote))
}

// unreadableHolder says why an error about a name that is held gives no
// import command: the import would start with the read that was refused.
const unreadableHolder = "It cannot be imported either: the server lists it and refuses the provider's user to read " +
	"it, as MLflow's basic-auth app does on a server with workspaces for what another user created."

// needsARole follows the refusal of the create of a gateway secret on a
// server with workspaces. A secret names nothing of somebody else, so the
// basic-auth app has one reason to refuse a user who is not an
// administrator: no role in the workspace. The sentences of every refusal
// are about objects of others and objects that are gone, and say nothing of
// it.
func needsARole(scoped *client.Client, info capability.ServerInfo) string {
	return fmt.Sprintf("To create something on a server with workspaces, a user who is not an administrator also "+
		"needs a role in the workspace, which is %q here: an administrator assigns one, such as `%s`, and the guide "+
		"to access management in the documentation of this provider has a configuration that does.",
		workspaceOf(scoped, info), client.MemberRole)
}

// secretHolder looks up the gateway secret that has a name.
func secretHolder(scoped *client.Client, name string) holderLookup {
	return holderLookup{find: secretNamed(scoped, name), read: func(ctx context.Context, id string) error {
		_, err := scoped.GetGatewaySecret(ctx, id)
		return err
	}}
}

// modelDefinitionHolder is secretHolder for a model definition.
func modelDefinitionHolder(scoped *client.Client, name string) holderLookup {
	return holderLookup{find: modelDefinitionNamed(scoped, name), read: func(ctx context.Context, id string) error {
		_, err := scoped.GetGatewayModelDefinition(ctx, id)
		return err
	}}
}

// secretNamed finds the gateway secret that has a name, through the list:
// the server has no call that reads one by its name.
func secretNamed(scoped *client.Client, name string) func(ctx context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		secrets, err := scoped.ListGatewaySecrets(ctx)
		if err != nil {
			return "", err
		}
		index := slices.IndexFunc(secrets, func(secret client.GatewaySecret) bool { return secret.Name == name })
		if index < 0 {
			return "", nil
		}
		return secrets[index].ID, nil
	}
}

// modelDefinitionNamed is secretNamed for a model definition.
func modelDefinitionNamed(scoped *client.Client, name string) func(ctx context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		definitions, err := scoped.ListGatewayModelDefinitions(ctx, "")
		if err != nil {
			return "", err
		}
		index := slices.IndexFunc(definitions, func(definition client.GatewayModelDefinition) bool {
			return definition.Name == name
		})
		if index < 0 {
			return "", nil
		}
		return definitions[index].ID, nil
	}
}

// endpointHolder is secretHolder for an endpoint.
func endpointHolder(scoped *client.Client, name string) holderLookup {
	return holderLookup{find: endpointNamed(scoped, name), read: func(ctx context.Context, id string) error {
		_, err := scoped.GetGatewayEndpoint(ctx, id)
		return err
	}}
}

// endpointNamed is secretNamed for an endpoint. The newest tested release
// reads an endpoint by its name too, and the two older ones answer that
// request as one without an id, so the list it is on all of them.
func endpointNamed(scoped *client.Client, name string) func(ctx context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		endpoints, err := scoped.ListGatewayEndpoints(ctx)
		if err != nil {
			return "", err
		}
		index := slices.IndexFunc(endpoints, func(endpoint client.GatewayEndpoint) bool { return endpoint.Name == name })
		if index < 0 {
			return "", nil
		}
		return endpoints[index].ID, nil
	}
}

// quoted renders objects of the gateway for a sentence, each with its name
// in quotes and its id.
func quoted[T any](objects []T, describe func(T) (name, id string)) string {
	parts := make([]string, len(objects))
	for i, object := range objects {
		name, id := describe(object)
		parts[i] = fmt.Sprintf("%q (%s)", name, id)
	}
	return strings.Join(parts, ", ")
}

// shortestHiddenValue is the length from which on a value of a secret is
// taken out of the text of a diagnostic. A shorter one cannot be told from
// the letters of an ordinary word.
const shortestHiddenValue = 4

// withoutValues takes the values of a secret out of a text that goes into a
// diagnostic. No answer of a tested server repeats a value it was sent, but
// an error of MLflow may quote the request it refuses, and a diagnostic is
// printed and logged.
func withoutValues(text string, value map[string]string) string {
	hidden := make([]string, 0, len(value))
	for _, element := range value {
		if len(element) >= shortestHiddenValue {
			hidden = append(hidden, element)
		}
	}
	// The longest first, so that a value which holds another one goes as a
	// whole; and all in one pass, so that no value is looked for in what was
	// put in the place of another.
	slices.SortFunc(hidden, func(a, b string) int { return cmp.Or(len(b)-len(a), strings.Compare(a, b)) })
	pairs := make([]string, 0, 2*len(hidden))
	for _, element := range hidden {
		pairs = append(pairs, element, "(a value of the secret)")
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

// dataWorkspaceAttribute is the workspace of a data source of the gateway:
// where to look, and after the lookup where the object was found.
func dataWorkspaceAttribute() dataschema.StringAttribute {
	return dataschema.StringAttribute{
		Optional: true,
		Computed: true,
		MarkdownDescription: "Workspace to look in, on a server that runs with workspaces. Unset, it is the " +
			"workspace of the provider configuration, or the server's `default` workspace. Setting a name other " +
			"than `default` for a server without workspaces is an error; there it shows `default`.",
		Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
	}
}

// gatewayPlace is where a data source of the gateway looks: the server,
// and the client for the workspace the data source names.
type gatewayPlace struct {
	mlflow, scoped *client.Client
	info           capability.ServerInfo
	origin         workspaceOrigin
}

// gatewayPlaceOf settles the workspace of a data source of the gateway, on
// a server that has said what it is. It reports whether the lookup can go
// on.
func gatewayPlaceOf(
	mlflow *client.Client, info capability.ServerInfo, workspace types.String, diags *diag.Diagnostics,
) (gatewayPlace, bool) {
	if !info.WorkspacesEnabled {
		if detail, refused := withoutWorkspaces(workspace, mlflow); refused {
			diags.AddAttributeError(path.Root(attrWorkspace), withoutWorkspacesSummary, detail)
			return gatewayPlace{}, false
		}
	}
	return gatewayPlace{
		mlflow: mlflow, scoped: inWorkspace(mlflow, info, workspace), info: info,
		origin: namedOrProvider(workspace, workspaceOfDataSource),
	}, true
}

// lookUp reads an object of the gateway for a data source: by its id, or by
// its name, which is a search of the list and then a read by the id it
// found. The second step is not for the content, which the list has too.
// Under the basic-auth app on a server with workspaces the lists of the
// gateway show a user what it may not read, and a data source does not hand
// out what the server refuses: the error then names the object and its id,
// and does not call it missing.
func lookUp[T any](
	ctx context.Context, place gatewayPlace, what kind, id, name types.String,
	find func(ctx context.Context) (string, error), read func(ctx context.Context, id string) (T, error),
) (T, diag.Diagnostic) {
	var none T
	missing := func(sought string) diag.Diagnostic {
		return diag.NewErrorDiagnostic("No such "+what.noun, fmt.Sprintf("The MLflow server at %s has no %s %s%s.",
			place.mlflow.TrackingURI(), what.noun, sought, inTheWorkspace(place.scoped, place.info)))
	}
	unreadable := func(err error) diag.Diagnostic {
		return diag.NewErrorDiagnostic("Cannot read the "+what.noun, gatewayFailure(place.scoped, what, err, place.origin))
	}
	if !isSet(name) {
		object, err := read(ctx, id.ValueString())
		switch {
		case client.IsNotFound(err):
			return none, missing(fmt.Sprintf("with the id %q", id.ValueString()))
		case err != nil:
			return none, unreadable(err)
		}
		return object, nil
	}
	sought := fmt.Sprintf("named %q", name.ValueString())
	found, err := find(ctx)
	switch {
	case err != nil:
		return none, diag.NewErrorDiagnostic("Cannot list the "+what.keepers,
			gatewayFailure(place.scoped, what, err, place.origin))
	case found == "":
		return none, missing(sought)
	}
	object, err := read(ctx, found)
	switch {
	case client.IsNotFound(err):
		// Removed since the list was made.
		return none, missing(sought)
	case client.IsPermissionDenied(err):
		return none, diag.NewErrorDiagnostic("The "+what.noun+" cannot be read", fmt.Sprintf("The server lists %s %s%s, "+
			"with the id %s, and refuses the provider's user to read it, as MLflow's basic-auth app does on a server "+
			"with workspaces for what another user created. An administrator can grant access to it.",
			what.keeper, sought, inTheWorkspace(place.scoped, place.info), found))
	case err != nil:
		return none, unreadable(err)
	}
	return object, nil
}
