package domain

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// MaxEnvBytes bounds a task's or a runner's env, keys and values together.
// Far above any hand-written env; an oversized one would weigh on every read
// and every dispatch.
const MaxEnvBytes = 64 << 10

// CheckEnvSize refuses an env past MaxEnvBytes.
func CheckEnvSize(env map[string]string) error {
	n := 0
	for k, v := range env {
		n += len(k) + len(v)
	}
	if n > MaxEnvBytes {
		return fmt.Errorf("env larger than %d bytes", MaxEnvBytes)
	}
	return nil
}

// CheckEnvKeys refuses a key a process env can't hold: empty, or with '='
// or NUL in it.
func CheckEnvKeys[V any](env map[string]V) error {
	for k := range env {
		if k == "" || strings.ContainsAny(k, "=\x00") {
			return errors.New("env variable names can't be empty or contain '=' or NUL")
		}
	}
	return nil
}

// MergeEnv is base with over on top (over wins), as a new map; nil when both
// are empty.
func MergeEnv(base, over map[string]string) map[string]string {
	if len(base) == 0 && len(over) == 0 {
		return nil
	}
	out := make(map[string]string, len(base)+len(over))
	maps.Copy(out, base)
	maps.Copy(out, over)
	return out
}

// MaxSecretsBytes bounds a task's or a runner's sealed secrets, names and
// sealed values together. Sealing grows a value by about a third plus 40
// bytes, so this holds roughly as much as MaxEnvBytes of plain values.
const MaxSecretsBytes = 96 << 10

// SecretChange is one entry of a secrets patch; a nil entry removes the
// secret. Sealed is the new value, already sealed; CopyFrom instead names an
// existing secret of the same task or runner whose sealed value it takes,
// which is how a secret is renamed without anyone reading it.
type SecretChange struct {
	Sealed   string
	CopyFrom string
}

// ApplySecretPatch returns cur with patch applied, as a new map; nil when
// none is left. A CopyFrom reads cur as it was before the patch, so
// {NEW: copy of OLD, OLD: nil} renames OLD whatever the map order. A
// CopyFrom of a name cur lacks changes nothing: one edit spans copies on
// several runners, and only some may have the secret it renames.
func ApplySecretPatch(cur map[string]string, patch map[string]*SecretChange) map[string]string {
	out := maps.Clone(cur)
	if out == nil {
		out = map[string]string{}
	}
	for name, c := range patch {
		switch {
		case c == nil:
			delete(out, name)
		case c.CopyFrom != "":
			if v, ok := cur[c.CopyFrom]; ok {
				out[name] = v
			}
		default:
			out[name] = c.Sealed
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// CheckVars refuses plain variables and secrets that can't stand together:
// names a process env can't hold, a name that is both plain and secret,
// either set past its size cap.
func CheckVars(env, secrets map[string]string) error {
	if err := CheckEnvKeys(env); err != nil {
		return err
	}
	if err := CheckEnvKeys(secrets); err != nil {
		return err
	}
	for k := range secrets {
		if _, ok := env[k]; ok {
			return fmt.Errorf("%s can't be both a plain variable and a secret", k)
		}
	}
	if err := CheckEnvSize(env); err != nil {
		return err
	}
	n := 0
	for k, v := range secrets {
		n += len(k) + len(v)
	}
	if n > MaxSecretsBytes {
		return fmt.Errorf("secrets larger than %d bytes once sealed", MaxSecretsBytes)
	}
	return nil
}

// RunEnv is the plain env and the secrets a run gets: the runner's under the
// task's. Any name the task sets, plain or secret, hides the runner's, so a
// task's plain variable can stand in for a runner secret and the other way
// round. The two results stay apart: the daemon redacts only the secrets.
func RunEnv(runnerEnv, runnerSecrets, env, secrets map[string]string) (map[string]string, map[string]string) {
	hide := func(m map[string]string) map[string]string {
		out := maps.Clone(m)
		maps.DeleteFunc(out, func(k, _ string) bool {
			_, e := env[k]
			_, s := secrets[k]
			return e || s
		})
		return out
	}
	return MergeEnv(hide(runnerEnv), env), MergeEnv(hide(runnerSecrets), secrets)
}

// SecretInput is one entry of a secrets patch as a client sends it; a nil
// entry removes the secret. Exactly one of Value (the new value) and
// CopyFrom (another secret of the same task or runner) is set.
type SecretInput struct {
	Value    *string
	CopyFrom string
}

// ErrNoSecretBox refuses a secret value when the station can't seal it.
var ErrNoSecretBox = errors.New("secrets can't be stored: the station has no encryption key")

// SealSecretPatch checks a client's secrets patch and seals its values with
// seal (nil: no key, so a value is refused with ErrNoSecretBox). Run it
// once, before any transaction, so a retried attempt reuses the sealed
// values. A malformed patch fails with an error wrapping ErrInvalidSecrets.
func SealSecretPatch(in map[string]*SecretInput, seal func(string) (string, error)) (map[string]*SecretChange, error) {
	if len(in) == 0 {
		return nil, nil
	}
	if err := CheckEnvKeys(in); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSecrets, err)
	}
	out := make(map[string]*SecretChange, len(in))
	for name, c := range in {
		switch {
		case c == nil:
			out[name] = nil
		case (c.Value != nil) == (c.CopyFrom != ""):
			return nil, fmt.Errorf("%w: secret %s needs either a value or copyFrom", ErrInvalidSecrets, name)
		case c.CopyFrom != "":
			out[name] = &SecretChange{CopyFrom: c.CopyFrom}
		default:
			if len(*c.Value) > MaxEnvBytes {
				return nil, fmt.Errorf("%w: secret %s is larger than %d bytes", ErrInvalidSecrets, name, MaxEnvBytes)
			}
			if seal == nil {
				return nil, ErrNoSecretBox
			}
			sealed, err := seal(*c.Value)
			if err != nil {
				return nil, fmt.Errorf("seal secret %s: %w", name, err)
			}
			out[name] = &SecretChange{Sealed: sealed}
		}
	}
	return out, nil
}

// ErrInvalidSecrets wraps a malformed secrets patch.
var ErrInvalidSecrets = errors.New("invalid secrets")

// SecretAudit is what an audit entry keeps of a secrets patch applied over
// before: the names set and the names removed, never a value. Nil when it
// changed nothing.
func SecretAudit(before map[string]string, patch map[string]*SecretChange) map[string]any {
	var set, removed []string
	for _, name := range slices.Sorted(maps.Keys(patch)) {
		if patch[name] != nil {
			set = append(set, name)
		} else if _, ok := before[name]; ok {
			removed = append(removed, name)
		}
	}
	if set == nil && removed == nil {
		return nil
	}
	d := map[string]any{}
	if set != nil {
		d["set"] = set
	}
	if removed != nil {
		d["removed"] = removed
	}
	return d
}
