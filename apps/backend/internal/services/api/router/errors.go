package router

import (
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
)

// internalPrefix matches the package names service errors carry for logs
// ("taskmgmt: invalid cron expression: cron: invalid expression: ..."). Handlers
// pass some of those errors' text through as a 4xx detail, so the names would
// reach API clients; every huma error drops them instead.
var internalPrefix = regexp.MustCompile(`\b(?:authsvc|dispatchmgmt|notifymgmt|orgmgmt|runnermgmt|taskmgmt): |\bcron: invalid (?:expression|timezone): `)

// publicDetail is the detail an API client sees: no Go package names, and a
// sentence (capital first letter, closing period), since the dashboard shows
// it as is.
func publicDetail(msg string) string {
	msg = strings.TrimSpace(internalPrefix.ReplaceAllString(msg, ""))
	if msg == "" {
		return msg
	}
	r, size := utf8.DecodeRuneInString(msg)
	msg = string(unicode.ToUpper(r)) + msg[size:]
	if !strings.ContainsRune(".!?", rune(msg[len(msg)-1])) {
		msg += "."
	}
	return msg
}

func init() {
	base := huma.NewError
	huma.NewError = func(status int, msg string, errs ...error) huma.StatusError {
		return base(status, publicDetail(msg), publicErrors(status, errs)...)
	}
}

// publicErrors drops the causes of a server error from the response: huma
// would send each one's text, the whole wrapped chain down to SQL and
// connection errors. They are logged instead. A 502 keeps its causes: those
// are what the org's own runner answered.
func publicErrors(status int, errs []error) []error {
	if status < 500 || status == http.StatusBadGateway || len(errs) == 0 {
		return errs
	}
	slog.Default().Error("api: server error", "status", status, "err", errors.Join(errs...))
	return nil
}
