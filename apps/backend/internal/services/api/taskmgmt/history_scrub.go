package taskmgmt

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/runwisp/station-backend/internal/domain"
)

// maskedText replaces a secret's value in a stored version, as in run logs.
const maskedText = "[redacted]"

// minMaskedValue is the shortest secret value looked for in text: a shorter
// one ("1", "yes") would mask unrelated text all over the history. A variable
// that became a secret is dropped whatever its length.
const minMaskedValue = 4

// scrubHistory removes the values patch turns into secrets from the task's
// history, where they may stand from when they were plain: a variable moved
// to a secret, a password taken out of the script.
//
// ponytail: verbatim matches only, as the daemon's log redaction; a value that
// was split up or encoded in a script stays.
func scrubHistory(ctx context.Context, tx Repo, taskID string, patch map[string]*domain.SecretInput) error {
	secrets := map[string]string{}
	for name, in := range patch {
		if in != nil && in.Value != nil {
			secrets[name] = *in.Value
		}
	}
	if len(secrets) == 0 {
		return nil
	}
	return tx.RewriteTaskChanges(ctx, taskID, func(raw json.RawMessage) (json.RawMessage, bool) {
		var v taskVersion
		if json.Unmarshal(raw, &v) != nil || !v.scrub(secrets) {
			return raw, false
		}
		return mustJSON(v), true
	})
}

// scrub hides secrets (name to value) in v and reports whether it held any.
func (v *taskVersion) scrub(secrets map[string]string) bool {
	var values []string
	for _, value := range secrets {
		if len(value) >= minMaskedValue {
			values = append(values, value)
		}
	}
	// Longest first, so one that contains another goes whole.
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })

	changed := false
	var env map[string]string
	if json.Unmarshal(v.Fields[overrideEnv], &env) == nil {
		for name, value := range env {
			if _, ok := secrets[name]; ok || slices.ContainsFunc(values, func(s string) bool { return strings.Contains(value, s) }) {
				delete(env, name)
				v.HiddenEnv, changed = unionOverrides(v.HiddenEnv, []string{name}), true
			}
		}
		if changed {
			v.Fields[overrideEnv] = mustJSON(env)
		}
	}
	for key, raw := range v.Fields {
		if key == overrideEnv {
			continue
		}
		if masked, ok := maskJSON(raw, values); ok {
			v.Fields[key] = masked
			v.Masked, changed = unionOverrides(v.Masked, []string{key}), true
		}
	}
	return changed
}

// maskJSON masks values in raw's strings; ok is false when there are none.
func maskJSON(raw json.RawMessage, values []string) (out json.RawMessage, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if dec.Decode(&doc) != nil {
		return raw, false
	}
	var walk func(any) any
	walk = func(v any) any {
		switch v := v.(type) {
		case string:
			for _, value := range values {
				if strings.Contains(v, value) {
					v, ok = strings.ReplaceAll(v, value, maskedText), true
				}
			}
			return v
		case []any:
			for i := range v {
				v[i] = walk(v[i])
			}
		case map[string]any:
			for k := range v {
				v[k] = walk(v[k])
			}
		}
		return v
	}
	doc = walk(doc)
	if !ok {
		return raw, false
	}
	return mustJSON(doc), true
}
