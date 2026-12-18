package provider

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// systemTagPrefix starts the keys MLflow and its UI write themselves, such
// as mlflow.note.content for the description shown in the UI.
const systemTagPrefix = "mlflow."

// tagsAttribute is the tags of a resource: a map whose keys and values are
// what MLflow accepts, so that a tag the server would refuse fails
// `terraform validate` and not an apply that has already written the other
// tags. keys are the rules a resource adds for its keys.
func tagsAttribute(description string, keys ...validator.String) schema.MapAttribute {
	return schema.MapAttribute{
		ElementType:         types.StringType,
		Optional:            true,
		MarkdownDescription: description,
		Validators: []validator.Map{
			// A null element passes the validators of the values, and
			// the apply would fail on it with an error of the framework.
			mapvalidator.NoNullValues(),
			mapvalidator.KeysAre(append([]validator.String{tagKey{}}, keys...)...),
			mapvalidator.ValueStringsAre(stringvalidator.UTF8LengthAtMost(maxTagValueLength)),
		},
	}
}

// managedTags picks, from the tags an object has on the server, the ones
// Terraform answers for: every tag outside the "mlflow." namespace, and
// inside it only the keys the configuration declares. The server and its
// UI write tags of that namespace on their own, and those must neither
// show as drift nor be removed.
//
// declared is what the configuration or the last state holds. It also
// decides between null and an empty map when no tag is left, so that
// `tags = {}` and no tags attribute both read back as they were written.
func managedTags(ctx context.Context, onServer map[string]string, declared types.Map) (types.Map, diag.Diagnostics) {
	known := map[string]string{}
	var diags diag.Diagnostics
	if !declared.IsNull() && !declared.IsUnknown() {
		diags.Append(declared.ElementsAs(ctx, &known, false)...)
	}
	managed := map[string]string{}
	for key, value := range onServer {
		if _, isDeclared := known[key]; isDeclared || !strings.HasPrefix(key, systemTagPrefix) {
			managed[key] = value
		}
	}
	if len(managed) == 0 && (declared.IsNull() || declared.IsUnknown()) {
		return types.MapNull(types.StringType), diags
	}
	value, mapDiags := types.MapValueFrom(ctx, types.StringType, managed)
	diags.Append(mapDiags...)
	return value, diags
}

// tagsOf reads a map of texts, such as tags; one that is null has none.
func tagsOf(ctx context.Context, value types.Map, diags *diag.Diagnostics) map[string]string {
	tags := map[string]string{}
	if !value.IsNull() && !value.IsUnknown() {
		diags.Append(value.ElementsAs(ctx, &tags, false)...)
	}
	return tags
}

// tagWriter is the two calls that change the tags of one object.
type tagWriter struct {
	set    func(ctx context.Context, key, value string) error
	remove func(ctx context.Context, key string) error
}

// writeTags brings the tags Terraform manages to what is wanted, with one
// call for each key that differs on the server and none for the others. A
// key is removed when Terraform answers for it and it is not wanted any
// more: every key outside MLflow's namespace, and inside it the keys the
// last state held.
func writeTags(
	ctx context.Context, write tagWriter, onServer, wanted, previous map[string]string,
) (changed bool, err error) {
	// In the order of the keys, so that two runs send the same requests.
	for _, key := range slices.Sorted(maps.Keys(wanted)) {
		value := wanted[key]
		if existing, found := onServer[key]; found && existing == value {
			continue
		}
		if err := write.set(ctx, key, value); err != nil {
			return changed, err
		}
		changed = true
	}
	for _, key := range slices.Sorted(maps.Keys(onServer)) {
		_, keep := wanted[key]
		_, managedBefore := previous[key]
		if keep || (strings.HasPrefix(key, systemTagPrefix) && !managedBefore) {
			continue
		}
		if err := write.remove(ctx, key); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}
