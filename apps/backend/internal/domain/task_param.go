package domain

import (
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
}

// InputDefinition is a task's declared set of parameters, keyed by name.
type InputDefinition map[string]TaskParam

// InputValues is the runtime values supplied by a trigger, keyed by
// parameter name.
type InputValues map[string]string

