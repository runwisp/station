package domain

import (
	"errors"
	"fmt"
	"maps"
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
func CheckEnvKeys(env map[string]string) error {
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
