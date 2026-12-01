package domain

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
)

// TaskParamKind is how a resolved parameter value is injected into a task's
// script by the daemon: as an env var overlay, or as a shell-quoted argv
// token (positional, "--name value", or a bare flag). Mirrors the daemon's
// model.TaskParam.Kind (internal/model/param.go in the runwisp daemon repo).
type TaskParamKind string

const (
	TaskParamEnv    TaskParamKind = "env"
	TaskParamArg    TaskParamKind = "arg"
	TaskParamOption TaskParamKind = "option"
	TaskParamFlag   TaskParamKind = "flag"
)

// Valid reports whether k is a known parameter kind. Empty is not valid here;
// callers that want "unset defaults to arg" (matching the daemon) check for
// empty separately before calling Valid.
func (k TaskParamKind) Valid() bool {
	switch k {
	case TaskParamEnv, TaskParamArg, TaskParamOption, TaskParamFlag:
		return true
	default:
		return false
	}
}

// TaskParamType constrains a parameter's declared value type. Only "string"
// (the default) and "number" exist, matching the daemon's own type set.
type TaskParamType string

const (
	TaskParamTypeString TaskParamType = "string"
	TaskParamTypeNumber TaskParamType = "number"
)

// Valid reports whether t is a known type. Empty means "unset" (defaults to
// string) and is treated as valid by callers, not by this method.
func (t TaskParamType) Valid() bool {
	switch t {
	case TaskParamTypeString, TaskParamTypeNumber:
		return true
	default:
		return false
	}
}

// TaskParam is one task parameter definition, mirroring the daemon's
// model.TaskParam (TOML [tasks.*.params], internal/model/param.go in the
// runwisp daemon repo). It carries the same Kind/Type/Required/Default/
// Choices/AllowCustom/Description semantics; the InputDefinition map key is
// the parameter's name/identity, so there's no separate Key field here.
type TaskParam struct {
	Kind        TaskParamKind `json:"kind,omitempty"`
	Type        TaskParamType `json:"type,omitempty"`
	Required    bool          `json:"required,omitempty"`
	Default     *string       `json:"default,omitempty"`
	Choices     []string      `json:"choices,omitempty"`
	AllowCustom bool          `json:"allowCustom,omitempty"`
	Description string        `json:"description,omitempty"`
	// Order is the parameter's declaration index in the daemon's task, set when
	// the definition is synced from it. Zero for a parameter the daemon never
	// declared, which sorts with the others by name.
	Order int `json:"order,omitempty"`
}

// InputDefinition is a task's declared set of parameters, keyed by name.
type InputDefinition map[string]TaskParam

// Keys returns the parameter names in declaration order: by Order, then by
// name. It is the order a daemon's ordered params are sent in.
func (d InputDefinition) Keys() []string {
	keys := slices.Sorted(maps.Keys(d))
	slices.SortStableFunc(keys, func(a, b string) int { return cmp.Compare(d[a].Order, d[b].Order) })
	return keys
}

// InputValues is the runtime values supplied by a trigger, keyed by
// parameter name.
type InputValues map[string]string

// Validate checks the definition itself: every parameter's Kind and Type (if
// set) must be known, and Choices, when present, must be non-empty.
func (d InputDefinition) Validate() error {
	for name, p := range d {
		if p.Kind != "" && !p.Kind.Valid() {
			return fmt.Errorf("parameter %q: invalid kind %q", name, p.Kind)
		}
		if p.Type != "" && !p.Type.Valid() {
			return fmt.Errorf("parameter %q: invalid type %q", name, p.Type)
		}
		if p.Choices != nil && len(p.Choices) == 0 {
			return fmt.Errorf("parameter %q: choices must be non-empty when set", name)
		}
	}
	return nil
}

// ValidateValues checks a value map against the definition: for every key
// that has a declaration, a "number" typed value must parse as a float, and
// a value must be in Choices unless AllowCustom is set. A key with no
// declaration is left alone: InputDefinition is optional metadata layered
// onto InputValues, not an exhaustive schema every value must match (a task
// may declare none at all), so an undeclared key is not an error.
func (d InputDefinition) ValidateValues(values InputValues) error {
	for name, v := range values {
		p, ok := d[name]
		if !ok {
			continue
		}
		if p.Type == TaskParamTypeNumber {
			if _, err := strconv.ParseFloat(v, 64); err != nil {
				return fmt.Errorf("parameter %q: %q is not a number", name, v)
			}
		}
		if len(p.Choices) > 0 && !p.AllowCustom && !slices.Contains(p.Choices, v) {
			return fmt.Errorf("parameter %q: %q is not one of the allowed choices", name, v)
		}
	}
	return nil
}

// MissingRequired reports the names of required parameters absent from
// values with no default to fall back on. Callers should merge task defaults
// into values (see MergeInputValues) before calling this, so a required
// parameter satisfied by the task's own default isn't flagged.
func (d InputDefinition) MissingRequired(values InputValues) []string {
	var missing []string
	for name, p := range d {
		if !p.Required {
			continue
		}
		if _, ok := values[name]; ok {
			continue
		}
		if p.Default != nil {
			continue
		}
		missing = append(missing, name)
	}
	return missing
}

// MergeInputValues layers override onto base per key, override winning. Used
// wherever a task's own InputValues defaults need combining with a specific
// run's caller-supplied overrides (manual dispatch, schedule fires). Returns
// nil, not an empty map, when both sides are empty.
func MergeInputValues(base, override InputValues) InputValues {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	merged := make(InputValues, len(base)+len(override))
	maps.Copy(merged, base)
	maps.Copy(merged, override)
	return merged
}
