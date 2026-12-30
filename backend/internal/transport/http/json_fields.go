package http

import (
	"encoding/json"
	"errors"
	"strings"
)

// optionalJSONField distinguishes omitted fields from explicit false/zero.
// JSON null and mismatched types are rejected rather than silently ignored.
func optionalJSONField[T any](raw json.RawMessage) (*T, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if strings.TrimSpace(string(raw)) == "null" {
		return nil, errors.New("null optional field")
	}
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, errors.New("invalid optional field type")
	}
	return &value, nil
}
