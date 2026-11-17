package domain

// LogStorage is where an execution's log ends up. It is resolved per execution
// at dispatch: the task's choice, else the org's, else the deployment default
// (RUNWISP_LOG_STORAGE_DEFAULT).
type LogStorage string

const (
	// LogStorageArchive: the runner uploads one compressed archive when the
	// run ends.
	LogStorageArchive LogStorage = "archive"
	// LogStorageStream: as archive, plus the runner uploads the new output
	// every few seconds while the run is going, so a runner that dies or loses
	// its disk mid-run still leaves the log behind.
	LogStorageStream LogStorage = "stream"
	// LogStorageRunner: nothing is uploaded. The log stays on the runner and
	// is read from it on demand, so it is unavailable while the runner is
	// offline and gone once the runner's own retention drops it.
	LogStorageRunner LogStorage = "runner"
)

// LogStorageInherit is how the API spells "no mode picked at this level" (the
// domain's ""): a task inherits its org's mode, an org the deployment default.
const LogStorageInherit = "inherit"

// LogStorageFromAPI maps the API spelling back to the domain value.
func LogStorageFromAPI(s string) LogStorage {
	if s == LogStorageInherit {
		return ""
	}
	return LogStorage(s)
}

// API returns the API spelling of s.
func (s LogStorage) API() string {
	if s == "" {
		return LogStorageInherit
	}
	return string(s)
}

// Valid reports whether s is a known mode. The empty string ("inherit") is
// not valid here; callers resolve it first.
func (s LogStorage) Valid() bool {
	switch s {
	case LogStorageArchive, LogStorageStream, LogStorageRunner:
		return true
	default:
		return false
	}
}
