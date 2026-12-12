package taskmgmt

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// A script written through the API is checked here, in the shape the
// dashboard's editor stores (packages/station-ui task-script-schema.ts), against
// the rules the daemon enforces when the hub hands it over (daemon.WireSpec,
// then the daemon's own spec parsing). A script the daemon would refuse is
// refused at save time instead of as a rejected run. Scripts a runner syncs
// from its runwisp.toml don't come through here.

// The stored script of each type. Every field the editor writes is listed,
// so an unknown one (a typo, a wire-only spelling) is refused rather than
// silently dropped.
type (
	containerDef struct {
		Type       string           `json:"type"`
		Script     string           `json:"script"`
		BaseImage  string           `json:"baseImage"`
		Blocks     []scriptBlock    `json:"blocks"`
		Env        []scriptKeyValue `json:"env"`
		Volumes    []scriptVolume   `json:"volumes"`
		Ports      []scriptPort     `json:"ports"`
		Dockerfile string           `json:"dockerfile"`
	}
	// scriptBlock carries the editor's bookkeeping besides what the wire
	// takes (label, dockerfile, enabled).
	scriptBlock struct {
		ID              string            `json:"id"`
		Label           string            `json:"label"`
		Reason          string            `json:"reason"`
		Dockerfile      string            `json:"dockerfile"`
		Enabled         bool              `json:"enabled"`
		AutoDetected    bool              `json:"autoDetected"`
		Modified        bool              `json:"modified"`
		Pinned          bool              `json:"pinned"`
		ManagedPackages map[string]string `json:"managedPackages"`
	}
	scriptKeyValue struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	scriptVolume struct {
		Host      string `json:"host"`
		Container string `json:"container"`
		ReadOnly  bool   `json:"readonly"`
	}
	scriptPort struct {
		Host      int    `json:"host"`
		Container int    `json:"container"`
		Protocol  string `json:"protocol"`
	}
	shellDef struct {
		Type       string `json:"type"`
		Script     string `json:"script"`
		Shell      string `json:"shell"`
		WorkingDir string `json:"workingDir"`
		Umask      string `json:"umask"`
		EnvBase    string `json:"envBase"`
	}
	httpDef struct {
		Type    string           `json:"type"`
		Method  string           `json:"method"`
		URL     string           `json:"url"`
		Headers []scriptKeyValue `json:"headers"`
		Body    *httpDefBody     `json:"body"`
	}
	httpDefBody struct {
		Kind   string           `json:"kind"`
		JSON   string           `json:"json"`
		Fields []scriptKeyValue `json:"fields"`
	}
	composeDef struct {
		Type         string   `json:"type"`
		File         string   `json:"file"`
		ProjectName  string   `json:"projectName"`
		Service      string   `json:"service"`
		Mode         string   `json:"mode"`
		Profiles     []string `json:"profiles"`
		EnvFile      []string `json:"envFile"`
		WorkingDir   string   `json:"workingDir"`
		WithDeps     bool     `json:"withDeps"`
		Pull         string   `json:"pull"`
		ServicePorts bool     `json:"servicePorts"`
		Command      string   `json:"command"`
	}
	// configRef is a reference to a runwisp.toml task. Only the sync
	// stores one; whether an API write may send it is checkEditable's and
	// CreateTask's call.
	configRef struct {
		Type     string `json:"type"`
		TaskName string `json:"taskName"`
	}
)

// The daemon's enums (runwisp.v1 PortProtocol, EnvBase, ComposeMode,
// ComposePull) and the editor's HTTP methods and body kinds. Empty is the
// default wherever a field is optional.
var (
	portProtocols   = []string{"", "tcp", "udp", "sctp"}
	envBases        = []string{"", "inherit", "clean"}
	composeModes    = []string{"run", "stack", "exec"}
	composePulls    = []string{"", "missing", "always", "never"}
	httpMethods     = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}
	httpBodyKinds   = []string{"none", "json", "formData"}
	umaskPattern    = regexp.MustCompile(`^[0-7]{3,4}$`)
	scriptTypeNames = "container, shell, http or compose"
)

// validateScript refuses a script the daemon would refuse to run, naming the
// field.
func validateScript(raw json.RawMessage) error {
	if err := checkScript(raw); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidScript, err)
	}
	return nil
}

func checkScript(raw json.RawMessage) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return errors.New("a task needs a script")
	}
	if raw[0] != '{' {
		return errors.New("a script is a JSON object with a type")
	}
	var head struct {
		Type any `json:"type"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return errors.New("a script is a JSON object with a type")
	}
	typ, _ := head.Type.(string)
	switch typ {
	case "container":
		var s containerDef
		if err := decodeScript(raw, typ, &s); err != nil {
			return err
		}
		return s.check()
	case "shell":
		var s shellDef
		if err := decodeScript(raw, typ, &s); err != nil {
			return err
		}
		return s.check()
	case "http":
		var s httpDef
		if err := decodeScript(raw, typ, &s); err != nil {
			return err
		}
		return s.check()
	case "compose":
		var s composeDef
		if err := decodeScript(raw, typ, &s); err != nil {
			return err
		}
		return s.check()
	case "config":
		var s configRef
		if err := decodeScript(raw, typ, &s); err != nil {
			return err
		}
		return required("taskName", s.TaskName)
	case "":
		return fmt.Errorf("type is required: %s", scriptTypeNames)
	}
	return fmt.Errorf("type %q is not one of %s", typ, scriptTypeNames)
}

// decodeScript reads raw, a script of type typ, strictly into dst, wording a
// failure by its field.
func decodeScript(raw json.RawMessage, typ string, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if err == nil {
		return nil
	}
	if te, ok := errors.AsType[*json.UnmarshalTypeError](err); ok && te.Field != "" {
		return fmt.Errorf("%s must be %s", te.Field, kindName(te.Type))
	}
	if field, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return fmt.Errorf("a %s script has no field %s", typ, field)
	}
	return err
}

func kindName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "a string"
	case reflect.Bool:
		return "true or false"
	case reflect.Int, reflect.Int64:
		return "a whole number"
	case reflect.Slice:
		return "a list"
	default:
		return "an object"
	}
}

func (s containerDef) check() error {
	if err := required("script", s.Script); err != nil {
		return err
	}
	// The editor stores the Dockerfile it assembles next to the image and
	// blocks it came from; a raw Dockerfile replaces them (daemon.WireSpec).
	if blank(s.Dockerfile) && blank(s.BaseImage) {
		return errors.New("a container script needs a baseImage or a dockerfile")
	}
	for i, kv := range s.Env {
		if blank(kv.Key) {
			return fmt.Errorf("env[%d].key must not be empty", i)
		}
	}
	for i, v := range s.Volumes {
		if blank(v.Host) {
			return fmt.Errorf("volumes[%d].host must not be empty", i)
		}
		if blank(v.Container) {
			return fmt.Errorf("volumes[%d].container must not be empty", i)
		}
	}
	for i, p := range s.Ports {
		if p.Host < 1 || p.Host > 65535 {
			return fmt.Errorf("ports[%d].host must be a port from 1 to 65535", i)
		}
		if p.Container < 1 || p.Container > 65535 {
			return fmt.Errorf("ports[%d].container must be a port from 1 to 65535", i)
		}
		if err := oneOf(fmt.Sprintf("ports[%d].protocol", i), p.Protocol, portProtocols); err != nil {
			return err
		}
	}
	return nil
}

func (s shellDef) check() error {
	if err := required("script", s.Script); err != nil {
		return err
	}
	// Both reach the daemon's shell wrapper unquoted.
	if s.Shell != "" && !path.IsAbs(s.Shell) {
		return fmt.Errorf("shell %q must be an absolute path", s.Shell)
	}
	if s.Umask != "" && !umaskPattern.MatchString(s.Umask) {
		return fmt.Errorf("umask %q must be 3 or 4 octal digits", s.Umask)
	}
	return oneOf("envBase", s.EnvBase, envBases)
}

func (s httpDef) check() error {
	if err := oneOf("method", s.Method, httpMethods); err != nil {
		return err
	}
	if err := required("url", s.URL); err != nil {
		return err
	}
	for i, kv := range s.Headers {
		if blank(kv.Key) {
			return fmt.Errorf("headers[%d].key must not be empty", i)
		}
	}
	if b := s.Body; b != nil {
		if err := oneOf("body.kind", b.Kind, httpBodyKinds); err != nil {
			return err
		}
		for i, kv := range b.Fields {
			if blank(kv.Key) {
				return fmt.Errorf("body.fields[%d].key must not be empty", i)
			}
		}
	}
	return nil
}

func (s composeDef) check() error {
	if err := required("file", s.File); err != nil {
		return err
	}
	if err := oneOf("mode", s.Mode, composeModes); err != nil {
		return err
	}
	if err := oneOf("pull", s.Pull, composePulls); err != nil {
		return err
	}
	// run and exec act on one service; exec runs command in its container.
	if s.Mode != "stack" {
		if err := required("service", s.Service); err != nil {
			return fmt.Errorf("%w in %s mode", err, s.Mode)
		}
	}
	if s.Mode == "exec" {
		return required("command", s.Command)
	}
	return nil
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

func required(field, v string) error {
	if blank(v) {
		return fmt.Errorf("%s must not be empty", field)
	}
	return nil
}

func oneOf(field, v string, allowed []string) error {
	if slices.Contains(allowed, v) {
		return nil
	}
	named := slices.DeleteFunc(slices.Clone(allowed), func(s string) bool { return s == "" })
	return fmt.Errorf("%s must be one of %s, not %q", field, strings.Join(named, ", "), v)
}

// sameScript compares two execution defs as JSON values, so key order and
// whitespace don't matter. An empty def matches nothing.
func sameScript(a, b json.RawMessage) bool {
	ka, ok := scriptKey(a)
	if !ok {
		return false
	}
	kb, ok := scriptKey(b)
	return ok && ka == kb
}

// scriptKey is a def's canonical JSON (object keys sorted, whitespace
// dropped), equal for two defs exactly when their values are; false for an
// empty or malformed def.
func scriptKey(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return "", false
	}
	b, err := json.Marshal(v)
	return string(b), err == nil
}
