package mole

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Unknown is shown when Mole omits a field or sends null instead of a value.
const Unknown = "Unknown"

// Opt holds a decoded JSON field. OK is false when the field was missing or
// null, so callers can show Unknown instead of a misleading zero value.
type Opt[T any] struct {
	Value T
	OK    bool
}

// UnmarshalJSON marks null as unknown and decodes any other value into Value.
func (o *Opt[T]) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		*o = Opt[T]{}
		return nil
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return fmt.Errorf("unexpected value %s: %w", strings.TrimSpace(string(data)), err)
	}
	*o = Opt[T]{Value: v, OK: true}
	return nil
}

// MarshalJSON writes Value, or null when the field is unknown.
func (o Opt[T]) MarshalJSON() ([]byte, error) {
	if !o.OK {
		return []byte("null"), nil
	}
	return json.Marshal(o.Value)
}

// Get returns the value and whether it is known.
func (o Opt[T]) Get() (T, bool) {
	return o.Value, o.OK
}

// String returns the value as text, or Unknown when missing, null or empty.
func (o Opt[T]) String() string {
	if !o.OK {
		return Unknown
	}
	if s, ok := any(o.Value).(string); ok {
		if strings.TrimSpace(s) == "" {
			return Unknown
		}
		return s
	}
	return fmt.Sprint(o.Value)
}

// ParseError describes output that could not be understood.
type ParseError struct {
	Command string
	Detail  string
}

func (e *ParseError) Error() string {
	return fmt.Sprintf("mole: %s: %s", e.Command, e.Detail)
}

func parseErr(command, format string, args ...any) error {
	return &ParseError{Command: command, Detail: fmt.Sprintf(format, args...)}
}

// require returns a clear error when a field that must carry a value is
// missing or null.
func require[T any](v Opt[T], command, field string) error {
	if !v.OK {
		return parseErr(command, "missing or null field %q", field)
	}
	return nil
}

func requireString[T ~string](v Opt[T], command, field string) error {
	if !v.OK || strings.TrimSpace(string(v.Value)) == "" {
		return parseErr(command, "missing or empty field %q", field)
	}
	return nil
}

// requireObject rejects missing or null objects.
func requireObject(raw json.RawMessage, command, field string) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return parseErr(command, "missing or null field %q", field)
	}
	if trimmed[0] != '{' {
		return parseErr(command, "field %q is not an object", field)
	}
	return nil
}

// decodeObject parses one JSON object, rejecting anything that is not an object.
func decodeObject(command string, data []byte, dst any) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return parseErr(command, "empty output")
	}
	if trimmed[0] != '{' {
		return parseErr(command, "unexpected output: expected a JSON object, got %q", preview(trimmed))
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		return parseErr(command, "invalid JSON: %v", err)
	}
	return nil
}

func preview(b []byte) string {
	const max = 40
	s := strings.TrimSpace(string(b))
	if len(s) > max {
		s = s[:max] + "..."
	}
	return s
}
