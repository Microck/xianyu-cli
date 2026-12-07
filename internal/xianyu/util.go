package xianyu

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

func sortStrings(s []string) { sort.Strings(s) }

// intFromJSON reads a whole number the API may send as a JSON number or a
// quoted string. It refuses a fractional value rather than truncating it: a
// count or a millisecond timestamp with a fraction is a shape change, not a
// number to round.
func intFromJSON(raw json.RawMessage) int {
	n, _ := int64FromJSON(raw)
	return int(n)
}

// int64FromJSON is intFromJSON without the machine-sized conversion, for
// timestamps (epoch milliseconds no longer fit in 32 bits) and large counts.
func int64FromJSON(raw json.RawMessage) (int64, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return 0, nil
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return 0, nil
		}
		return strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil {
		return 0, err
	}
	return n, nil
}

// floatFromJSON reads a decimal the API may send as a JSON number or a quoted
// string ("0.00" for a free-delivery fee). ok is false when the field is absent
// or unreadable, so a caller can tell "no fee field" from "a fee of zero".
func floatFromJSON(raw json.RawMessage) (float64, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return 0, false
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return 0, false
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		return f, err == nil
	}
	f, err := strconv.ParseFloat(string(raw), 64)
	return f, err == nil
}

// jsonKeys names the top-level keys of a JSON object, sorted, for diagnostics.
// Only names: a value may be a credential and must never reach a log line or an
// error message.
func jsonKeys(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// stringFromJSON reads an id or other identifier the API answers as either a
// quoted string or a number. A JSON number is parsed as its exact decimal text,
// never through float64: goofish item ids pass 2^53 and a float round trip
// changes the last digits.
func stringFromJSON(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
		return ""
	}
	return string(raw)
}

// id is a goofish identifier the mtop answers send either as a quoted string or
// as a bare JSON number. Keeping it as text from the start is what preserves the
// digits: a float64 round trip changes an id past 2^53.
type id string

func (v *id) UnmarshalJSON(raw []byte) error {
	*v = id(stringFromJSON(raw))
	return nil
}

// String is the id as the answer spelled it.
func (v id) String() string { return string(v) }
