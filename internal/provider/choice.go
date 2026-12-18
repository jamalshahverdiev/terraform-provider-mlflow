package provider

import (
	"context"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

// choice is the value of an attribute that MLflow takes from a list of
// names, such as the strategy of an endpoint or the action of a budget
// policy. The lists grow with the releases, and the server does not say
// what is on them: it answers a name it does not know with an error that
// names no other, or with a success that changes nothing.
type choice struct {
	// attribute is where the value is in the configuration.
	attribute path.Path
	// what names the kind of value in a sentence, such as "routing strategy".
	what  string
	value types.String
	// known is every value the tested MLflow releases take.
	known []string
}

// strange reports that the value is one no tested release has.
func (c choice) strange() bool {
	return isSet(c.value) && !slices.Contains(c.known, c.value.ValueString())
}

// planChoices refuses the values that the server is known not to have: it
// is no newer than the newest tested release, and none of those has them.
// Such a server would drop or ignore the value without a word, or refuse it
// in the middle of an apply. A newer server is left to judge for itself, so
// that a value that MLflow adds can be used at once; what it makes of one
// is looked at after the write, with kept.
func planChoices(info capability.ServerInfo, resp *resource.ModifyPlanResponse, choices ...choice) {
	if info.Version.IsZero() || capability.Newest().Less(info.Version) {
		return
	}
	for _, c := range choices {
		if c.strange() {
			resp.Diagnostics.AddAttributeError(c.attribute, "The server does not have this "+c.what,
				fmt.Sprintf("MLflow %s, which the server runs, does not have the %s %s. It has: %s.",
					info.Version, c.what, c.value.ValueString(), strings.Join(c.known, ", ")))
		}
	}
}

// kept compares what a write asked for with what the server holds after it,
// for a value that no tested release has, and returns nil when they are the
// same. MLflow answers a name it does not know with a success in more than
// one place and keeps what it had, or nothing. Only a server newer than the
// tested releases is sent such a name at all. Without this its apply would
// end with an error of Terraform about a provider that does not keep its
// plan, which says nothing of the name.
func (c choice) kept(what kind, held string) diag.Diagnostic {
	if !c.strange() || c.value.ValueString() == held {
		return nil
	}
	now := "none"
	if held != "" {
		now = held
	}
	return diag.NewAttributeErrorDiagnostic(c.attribute, "The server did not take the "+c.what,
		fmt.Sprintf("The %s was written with the %s %s, and the server answered with a success and holds %s. "+
			"MLflow does that with a name it does not know. The Terraform state has what the server holds.\n\n%s",
			what.noun, c.what, c.value.ValueString(), now, c.testedText()))
}

// testedText says which values the tested releases have.
func (c choice) testedText() string {
	return fmt.Sprintf("The MLflow releases this provider is tested with have these for the %s: %s.",
		c.what, strings.Join(c.known, ", "))
}

// strangeChoices follows the server's refusal of a request, for each value
// in it that no tested release has: the server names the attribute at most,
// and never what it would have taken.
func strangeChoices(choices ...choice) string {
	var texts []string
	for _, c := range choices {
		if c.strange() {
			texts = append(texts, fmt.Sprintf("%s is %s. %s", c.attribute, c.value.ValueString(), c.testedText()))
		}
	}
	return strings.Join(texts, " ")
}

// decimalPrecision is the precision Terraform reads a number of a
// configuration with. A number that the provider builds with the same one,
// from the same digits, is that number to Terraform, and not one that
// differs from it in the fortieth place.
const decimalPrecision = 512

// decimal reads the shortest decimal number that is a float of the API, as
// Terraform would read it from a configuration.
func decimal(number float64, bits int) (*big.Float, error) {
	exact, _, err := big.ParseFloat(strconv.FormatFloat(number, 'g', -1, bits), 10, decimalPrecision, big.ToNearestEven)
	return exact, err
}

// float32Value is a 32-bit float of the API as the value of an attribute.
// MLflow keeps the weight of a model as one: 0.7 is 0.699999988079071 when
// it is widened to 64 bits, and the state would show that. So the value is
// built from the digits the server answers with, which are the shortest
// that mean the same float.
func float32Value(ctx context.Context, number float32) types.Float32 {
	exact, err := decimal(float64(number), 32)
	if err != nil {
		return types.Float32Value(number)
	}
	value, err := types.Float32Type.ValueFromTerraform(ctx, tftypes.NewValue(tftypes.Number, exact))
	if err != nil {
		return types.Float32Value(number)
	}
	if float, ok := value.(types.Float32); ok {
		return float
	}
	return types.Float32Value(number)
}

// float64Value is float32Value for a 64-bit float, such as the amount of a
// budget: 0.1 in the state, and not the nearest binary fraction.
func float64Value(ctx context.Context, number float64) types.Float64 {
	exact, err := decimal(number, 64)
	if err != nil {
		return types.Float64Value(number)
	}
	value, err := types.Float64Type.ValueFromTerraform(ctx, tftypes.NewValue(tftypes.Number, exact))
	if err != nil {
		return types.Float64Value(number)
	}
	if float, ok := value.(types.Float64); ok {
		return float
	}
	return types.Float64Value(number)
}

// sameNumber keeps the number of the state in the plan when the
// configuration has the same 64-bit float written with other digits, such
// as 0.10 for 0.1 or a number with more digits than a float holds. The
// server stores the float, so there is nothing to update.
type sameNumber struct{}

func (sameNumber) Description(context.Context) string {
	return "A number that is the same 64-bit float as the one in the state plans no change."
}

func (m sameNumber) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (sameNumber) PlanModifyFloat64(
	_ context.Context, req planmodifier.Float64Request, resp *planmodifier.Float64Response,
) {
	if req.StateValue.IsNull() || req.PlanValue.IsNull() || req.PlanValue.IsUnknown() {
		return
	}
	if req.PlanValue.ValueFloat64() == req.StateValue.ValueFloat64() {
		resp.PlanValue = req.StateValue
	}
}
