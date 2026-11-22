// Package secret provides a string type that refuses to be printed.
package secret

import (
	"encoding/json"
	"log/slog"
)

const redacted = "[REDACTED]"

// String holds a sensitive value (API token). Every way of printing it —
// fmt, slog, JSON — yields "[REDACTED]". Call Reveal to get the real value
// at the single place where it is sent to the external service.
type String string

// Reveal returns the raw secret value.
func (s String) Reveal() string { return string(s) }

// IsSet reports whether the secret has a non-empty value.
func (s String) IsSet() bool { return s != "" }

// String implements fmt.Stringer.
func (s String) String() string { return redacted }

// GoString implements fmt.GoStringer (used by %#v).
func (s String) GoString() string { return redacted }

// LogValue implements slog.LogValuer.
func (s String) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalJSON implements json.Marshaler.
func (s String) MarshalJSON() ([]byte, error) { return json.Marshal(redacted) }
