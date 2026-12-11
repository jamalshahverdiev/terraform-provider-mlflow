package client

import (
	"encoding/json"
	"math"
	"testing"
)

func TestInt64(t *testing.T) {
	t.Parallel()
	tests := []struct {
		json    string
		want    Int64
		wantErr bool
	}{
		{json: `1797008042480`, want: 1797008042480},
		{json: `"1797008042480"`, want: 1797008042480},
		{json: `0`, want: 0},
		{json: `"0"`, want: 0},
		{json: `-5`, want: -5},
		{json: `"-5"`, want: -5},
		{json: ` 7 `, want: 7},
		{json: `9223372036854775807`, want: math.MaxInt64},
		{json: `"9223372036854775807"`, want: math.MaxInt64},
		{json: `null`, want: 0},
		{json: `9223372036854775808`, wantErr: true},
		{json: `1.5`, wantErr: true},
		{json: `"1.5"`, wantErr: true},
		{json: `1e3`, wantErr: true},
		{json: `"abc"`, wantErr: true},
		{json: `""`, wantErr: true},
		{json: `" 7"`, wantErr: true},
		{json: `true`, wantErr: true},
		{json: `[1]`, wantErr: true},
		{json: `{"n": 1}`, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.json, func(t *testing.T) {
			t.Parallel()
			var out struct {
				N Int64 `json:"n"`
			}
			err := json.Unmarshal([]byte(`{"n": `+tc.json+`}`), &out)
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, want an error: %t", err, tc.wantErr)
			}
			if err == nil && out.N != tc.want {
				t.Errorf("decoded %d, want %d", out.N, tc.want)
			}
		})
	}
}
