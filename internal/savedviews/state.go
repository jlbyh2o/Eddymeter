package savedviews

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
)

// StateVersion is the version of the view state layout that this release
// reads and writes. Bump it when the layout changes in a way that older
// views can't follow as they are, and migrate older views where they are
// read.
const StateVersion = 1

// Limits on the search parameters of a state.
const (
	maxSearchParams = 64
	maxArrayItems   = 100
)

// paramName matches the name of a search parameter.
var paramName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,31}$`)

// ValidateState checks a view state and returns it as compact JSON.
//
// A state is a JSON object with exactly two members:
//
//	{"version": 1, "search": {"f": "service = https", "r": "7d", "g": "internal.host"}}
//
// version is StateVersion. search holds the Explore page's URL search
// parameters by name; each value is a string, a number, a boolean, or an
// array of those. The server checks only this shape and the size limit
// (MaxStateBytes); it never interprets the parameters, so a new Explore
// parameter needs no server change.
func ValidateState(raw json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, invalid("the view state is missing")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return nil, invalid("the view state is not valid JSON")
	}
	if compact.Len() > MaxStateBytes {
		return nil, invalid("the view is too large to save: its state is over %d KB", MaxStateBytes>>10)
	}

	dec := json.NewDecoder(bytes.NewReader(compact.Bytes()))
	dec.UseNumber()
	var top map[string]any
	if err := dec.Decode(&top); err != nil || top == nil {
		return nil, invalid("the view state must be a JSON object")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, invalid("the view state must be a single JSON object")
	}
	for k := range top {
		if k != "version" && k != "search" {
			return nil, invalid("the view state has an unknown member %q", k)
		}
	}

	version, ok := top["version"].(json.Number)
	if !ok {
		return nil, invalid("the view state has no version")
	}
	if n, err := version.Int64(); err != nil || n != StateVersion {
		return nil, invalid("view state version %s is not supported; this version of Flowalyzer saves version %d", version, StateVersion)
	}

	search, ok := top["search"].(map[string]any)
	if !ok {
		return nil, invalid("the view state's search must be a JSON object")
	}
	if len(search) > maxSearchParams {
		return nil, invalid("the view state has more than %d search parameters", maxSearchParams)
	}
	for name, value := range search {
		if !paramName.MatchString(name) {
			return nil, invalid("%q is not a valid search parameter name", name)
		}
		if !validParam(value) {
			return nil, invalid("search parameter %q must be a string, number, boolean, or a list of those", name)
		}
	}
	return compact.Bytes(), nil
}

// validParam reports whether a search parameter value is a scalar or an
// array of scalars.
func validParam(v any) bool {
	if arr, ok := v.([]any); ok {
		if len(arr) > maxArrayItems {
			return false
		}
		for _, item := range arr {
			if !scalar(item) {
				return false
			}
		}
		return true
	}
	return scalar(v)
}

func scalar(v any) bool {
	switch v.(type) {
	case string, json.Number, bool:
		return true
	}
	return false
}
