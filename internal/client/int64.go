package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
)

// Int64 is a 64-bit integer of the API. MLflow's answers are protobuf
// messages rendered as JSON in some places and hand-built in others, so the
// same kind of number arrives as 1 from one route and as "1" from another.
type Int64 int64

// UnmarshalJSON accepts a JSON number or a string that holds one.
func (i *Int64) UnmarshalJSON(data []byte) error {
	text := string(bytes.TrimSpace(data))
	if text == "null" {
		return nil
	}
	if len(text) > 0 && text[0] == '"' {
		if err := json.Unmarshal(data, &text); err != nil {
			return err
		}
	}
	number, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return fmt.Errorf("%s is not a 64-bit integer", data)
	}
	*i = Int64(number)
	return nil
}
