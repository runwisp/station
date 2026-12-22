package checkinshandlers

import (
	"errors"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/services/api/checkinmgmt"
)

// PingPath is the public ping URL, for GET, HEAD and POST. exit (the job's
// exit code, 0 when absent) and machine come as query or form fields: curl -d
// exit=$? -d machine=$(hostname).
const PingPath = "/ping/{key}/{name}"

const (
	// maxPingBody bounds a ping's form body.
	maxPingBody = 4 << 10
	// pingsPerMin is how often one machine may ping one check-in. pingsPerIP
	// is generous: a whole fleet can sit behind one address.
	pingsPerMin = 60
	pingsPerIP  = 3000
)

// signals are the exit statuses systemd passes by name when a signal ended
// the service (EXIT_STATUS=KILL), as the exit code a shell would report.
var signals = map[string]int{
	"HUP": 129, "INT": 130, "QUIT": 131, "ILL": 132, "ABRT": 134, "BUS": 135, "FPE": 136,
	"KILL": 137, "SEGV": 139, "PIPE": 141, "ALRM": 142, "TERM": 143,
}

// exitCode reads the exit field. Whatever isn't a number still means the job
// didn't end well.
func exitCode(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if n, err := strconv.Atoi(raw); err == nil && n >= math.MinInt32 && n <= math.MaxInt32 {
		return n
	}
	if n, ok := signals[strings.TrimPrefix(strings.ToUpper(raw), "SIG")]; ok {
		return n
	}
	return 1
}

// PingHandler answers the public ping URL. It is not a huma operation: curl
// sends a form body, and a crontab wants a plain-text answer. limiter may be
// nil.
func PingHandler(svc *checkinmgmt.Service, limiter httpx.RateLimiter, clientIP func(*http.Request) string, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, maxPingBody)
		// A form that can't be read may hold a failure: never take it as a success.
		if form, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); r.ContentLength != 0 &&
			(r.Method != http.MethodPost || form != "application/x-www-form-urlencoded") {
			http.Error(w, "Send exit and machine in the query or as a URL-encoded form (curl -d).", http.StatusBadRequest)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "The ping couldn't be read.", http.StatusBadRequest)
			return
		}
		in := checkinmgmt.PingInput{
			Key: chi.URLParam(r, "key"), Name: chi.URLParam(r, "name"),
			Host: r.Form.Get("machine"), ExitCode: exitCode(r.Form.Get("exit")),
		}
		allow := func(key, bucket string, limit int) bool {
			if limiter == nil {
				return true
			}
			ok, retry, err := limiter.Allow(r.Context(), key, bucket, limit, time.Minute)
			if err != nil {
				logger.Warn("rate-limit check failed; allowing", "bucket", bucket, "err", err)
				return true
			}
			if !ok {
				w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
				http.Error(w, "Too many pings.", http.StatusTooManyRequests)
			}
			return ok
		}
		if !allow(httpx.RateLimitKey(clientIP(r)), "ping-ip", pingsPerIP) {
			return
		}
		err := in.Normalize() // first: the limiter keeps its keys in memory
		if err == nil {
			if !allow(in.Key+"/"+in.Name+"/"+in.Host, "ping", pingsPerMin) {
				return
			}
			err = svc.Ping(r.Context(), in)
		}
		switch {
		case err == nil:
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte("OK\n"))
		case errors.Is(err, checkinmgmt.ErrUnknownKey):
			http.Error(w, "Unknown ping key.", http.StatusNotFound)
		case errors.Is(err, checkinmgmt.ErrInvalidName):
			http.Error(w, "Check-in name: "+httpx.ErrDetail(err, checkinmgmt.ErrInvalidName)+".", http.StatusBadRequest)
		case errors.Is(err, checkinmgmt.ErrInvalidHost):
			http.Error(w, "Machine name: "+httpx.ErrDetail(err, checkinmgmt.ErrInvalidHost)+".", http.StatusBadRequest)
		case errors.Is(err, checkinmgmt.ErrLimit):
			http.Error(w, "Limit reached: "+httpx.ErrDetail(err, checkinmgmt.ErrLimit)+".", http.StatusForbidden)
		default:
			logger.Error("ping not recorded", "err", err)
			http.Error(w, "The ping wasn't recorded. Try again.", http.StatusServiceUnavailable)
		}
	}
}
