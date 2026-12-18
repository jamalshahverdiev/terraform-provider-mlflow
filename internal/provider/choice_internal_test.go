package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// configured is a number as Terraform hands it to a provider when a
// configuration has it with these digits.
func configured(t *testing.T, digits string) tftypes.Value {
	t.Helper()
	wire := tfprotov6.DynamicValue{JSON: []byte(digits)}
	value, err := wire.Unmarshal(tftypes.Number)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

// A number of the API is written into the state with the digits the server
// answers with: the shortest that mean the same float. To Terraform it is
// then the number of a configuration with those digits. Built from the float
// itself, 0.7 of 32 bits would be 0.699999988079071.
func TestFloatValues(t *testing.T) {
	t.Run("32 bits", func(t *testing.T) {
		for number, digits := range map[float32]string{
			0.7: "0.7", 0.3: "0.3", 1: "1", 0: "0", 1.0 / 3: "0.33333334", 0.123456789: "0.12345679", 16777216: "16777216",
		} {
			value := float32Value(t.Context(), number)
			if value.IsNull() || value.IsUnknown() || value.ValueFloat32() != number {
				t.Errorf("float32Value(%v) = %s, which is not the float it was made of", number, value)
			}
			want, err := types.Float32Type.ValueFromTerraform(t.Context(), configured(t, digits))
			if err != nil {
				t.Fatal(err)
			}
			if !value.Equal(want) {
				t.Errorf("float32Value(%v) is not the number %s of a configuration", number, digits)
			}
			// The float alone, widened to 64 bits, is another number unless
			// it is a whole one.
			if widened := types.Float32Value(number); number != float32(int32(number)) && value.Equal(widened) {
				t.Errorf("float32Value(%v) equals the float widened to 64 bits, %s", number, widened)
			}
		}
	})
	t.Run("64 bits", func(t *testing.T) {
		for number, digits := range map[float64]string{
			0.1: "0.1", 100.5: "100.5", 250: "250", 0: "0", 1.0 / 3: "0.3333333333333333", 123456789.12345679: "123456789.12345679",
		} {
			value := float64Value(t.Context(), number)
			if value.IsNull() || value.IsUnknown() || value.ValueFloat64() != number {
				t.Errorf("float64Value(%v) = %s, which is not the float it was made of", number, value)
			}
			want, err := types.Float64Type.ValueFromTerraform(t.Context(), configured(t, digits))
			if err != nil {
				t.Fatal(err)
			}
			if !value.Equal(want) {
				t.Errorf("float64Value(%v) is not the number %s of a configuration", number, digits)
			}
		}
	})
}

func TestSameNumber(t *testing.T) {
	tests := []struct {
		name                    string
		state, planned, wantNew types.Float64
	}{
		{
			name:  "the same float in other digits keeps the number of the state",
			state: float64Value(t.Context(), 0.1), planned: types.Float64Value(0.1), wantNew: float64Value(t.Context(), 0.1),
		},
		{name: "another number is planned", state: types.Float64Value(0.1), planned: types.Float64Value(0.2), wantNew: types.Float64Value(0.2)},
		{name: "nothing in the state", state: types.Float64Null(), planned: types.Float64Value(0.1), wantNew: types.Float64Value(0.1)},
		{name: "a number that is not known yet", state: types.Float64Value(0.1), planned: types.Float64Unknown(), wantNew: types.Float64Unknown()},
		{name: "no number any more", state: types.Float64Value(0.1), planned: types.Float64Null(), wantNew: types.Float64Null()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := planmodifier.Float64Response{PlanValue: tc.planned}
			sameNumber{}.PlanModifyFloat64(t.Context(), planmodifier.Float64Request{StateValue: tc.state, PlanValue: tc.planned}, &resp)
			if !resp.PlanValue.Equal(tc.wantNew) {
				t.Errorf("the plan has %s, want %s", resp.PlanValue, tc.wantNew)
			}
		})
	}
}
