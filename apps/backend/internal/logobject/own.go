package logobject

import "strings"

// OwnsKey reports whether key belongs to orgID's namespace: every archive,
// chunk and delete key starts with "{orgID}/". A trailing slash is allowed
// because a streamed run's chunk set is addressed as a prefix.
//
// The check is the object-store analogue of a row's org_id filter: without it
// a path an untrusted party can name (a daemon-echoed log_path, for example)
// could address another organization's objects. Empty and traversal segments
// are rejected too, so the filesystem driver's pathFor never has to defend
// against a key that already passed this gate.
func OwnsKey(orgID, key string) bool {
	if orgID == "" || !strings.HasPrefix(key, orgID+"/") {
		return false
	}
	trimmed := strings.TrimSuffix(key, "/")
	if trimmed == "" || trimmed == orgID {
		return false
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// ValidArchiveKey reports whether key is the canonical archive object of
// (orgID, executionID): {orgID}/{yyyy-mm}/{executionID}.log.gz. The month is
// any well-formed calendar month because a run may be dispatched months before
// it finishes, but the org and the execution are exact.
func ValidArchiveKey(orgID, executionID, key string) bool {
	if !safeSegment(executionID) || !OwnsKey(orgID, key) {
		return false
	}
	rest, ok := strings.CutPrefix(key, orgID+"/")
	if !ok {
		return false
	}
	month, file, ok := strings.Cut(rest, "/")
	if !ok || !validMonth(month) {
		return false
	}
	return file == executionID+".log.gz"
}

// OwnsExecutionKey reports whether key is one of (orgID, executionID)'s own
// keys: its archive object or its chunk-set prefix. This is what a daemon may
// report back as an execution's log_path.
//
// The execution ID is daemon-supplied for a service run, so both branches
// vet it: "../../other/2026-05" as an ID would otherwise make a chunk prefix
// that matches itself yet points into another org's folder.
func OwnsExecutionKey(orgID, executionID, key string) bool {
	if orgID == "" || !safeSegment(executionID) || !OwnsKey(orgID, key) {
		return false
	}
	return ValidArchiveKey(orgID, executionID, key) || key == ChunkPrefix(orgID, executionID)
}

// safeSegment reports whether s can stand as one path segment of a key.
func safeSegment(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.Contains(s, "/")
}

// validMonth reports whether s is a calendar month in the yyyy-mm form
// LogObjectKey writes.
func validMonth(s string) bool {
	if len(s) != len("2006-01") || s[4] != '-' {
		return false
	}
	for i, c := range []byte(s) {
		if i == 4 {
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
	}
	month := int(s[5]-'0')*10 + int(s[6]-'0')
	return month >= 1 && month <= 12
}
