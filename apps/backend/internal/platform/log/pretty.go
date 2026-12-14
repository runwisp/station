package log

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
)

// 24-bit truecolor ANSI escapes for pretty output; the trailing hex is the
// color each reproduces. Emitted unconditionally when color is on: there is
// no TTY check, which task runners like moon don't reliably pass through even
// in an interactive shell. Non-interactive deployments turn color off with
// NO_COLOR (the container image sets it) or use RUNWISP_LOG_FORMAT=json.
const (
	ansiReset = "\x1b[0m"
	ansiBold  = "\x1b[1m"
	ansiDim   = "\x1b[38;2;107;114;128m" // #6B7280
	ansiInfo  = "\x1b[38;2;0;147;113m"   // #009371
	ansiWarn  = "\x1b[38;2;251;191;36m"  // #FBBF24
	ansiError = "\x1b[38;2;239;68;68m"   // #EF4444
	ansiURL   = "\x1b[1;38;2;6;182;212m" // #06B6D4, bold
)

// noColor honors the NO_COLOR convention (https://no-color.org).
var noColor = os.Getenv("NO_COLOR") != ""

// useColor reports whether pretty output should carry ANSI color.
func useColor() bool {
	return !noColor
}

// prettyHandler is a slog.Handler that renders a human-readable line, e.g.:
//
//	2026-06-27 14:53:41 [INFO] runwisp starting api_addr=:8787
//
// replacing Go's terse logfmt default. Color is applied via ANSI escapes and
// gated by useColor so piped/non-TTY output (Docker, journald, `| cat`)
// stays plain and escape-free.
type prettyHandler struct {
	w  io.Writer
	mu *sync.Mutex // shared across WithAttrs/WithGroup clones; serializes writes

	level slog.Leveler
	color bool

	groupPrefix  string
	preformatted string
}

func newPrettyHandler(w io.Writer, level slog.Leveler, color bool) *prettyHandler {
	return &prettyHandler{w: w, mu: &sync.Mutex{}, level: level, color: color}
}

func (h *prettyHandler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= h.level.Level()
}

func (h *prettyHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder

	if !r.Time.IsZero() {
		b.WriteString(h.paint(ansiDim, r.Time.Format("2006-01-02 15:04:05")))
		b.WriteByte(' ')
	}

	b.WriteString(h.levelLabel(r.Level))
	b.WriteByte(' ')
	b.WriteString(h.paint(ansiBold, r.Message))

	b.WriteString(h.preformatted)
	r.Attrs(func(a slog.Attr) bool {
		h.appendAttr(&b, h.groupPrefix, a)
		return true
	})
	b.WriteByte('\n')

	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := io.WriteString(h.w, b.String())
	return err
}

func (h *prettyHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	nh := h.clone()
	var b strings.Builder
	for _, a := range attrs {
		nh.appendAttr(&b, h.groupPrefix, a)
	}
	nh.preformatted = h.preformatted + b.String()
	return nh
}

func (h *prettyHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	nh := h.clone()
	nh.groupPrefix = h.groupPrefix + name + "."
	return nh
}

func (h *prettyHandler) clone() *prettyHandler {
	c := *h // shares w and mu by value (mu is a pointer)
	return &c
}

func (h *prettyHandler) levelLabel(l slog.Level) string {
	label, code := "[INFO]", ansiInfo
	switch {
	case l < slog.LevelInfo:
		label, code = "[DEBUG]", ansiDim
	case l >= slog.LevelError:
		label, code = "[ERROR]", ansiError
	case l >= slog.LevelWarn:
		label, code = "[WARN]", ansiWarn
	}
	return h.paint(code, label)
}

// appendAttr writes " key=value", flattening groups into dotted keys.
func (h *prettyHandler) appendAttr(b *strings.Builder, prefix string, a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	if a.Value.Kind() == slog.KindGroup {
		group := a.Value.Group()
		if len(group) == 0 {
			return
		}
		np := prefix
		if a.Key != "" {
			np = prefix + a.Key + "."
		}
		for _, ga := range group {
			h.appendAttr(b, np, ga)
		}
		return
	}
	b.WriteByte(' ')
	b.WriteString(h.paint(ansiDim, prefix+a.Key+"="))
	b.WriteString(quoteIfNeeded(a.Value.String()))
}

func (h *prettyHandler) paint(code, s string) string {
	if !h.color {
		return s
	}
	return code + s + ansiReset
}

// quoteIfNeeded matches slog's TextHandler quoting: bare tokens stay bare,
// anything with whitespace, '=', quotes, or control bytes gets Go-quoted.
func quoteIfNeeded(s string) string {
	if s == "" {
		return `""`
	}
	if strings.ContainsAny(s, " =\"\n\t\r") {
		return strconv.Quote(s)
	}
	return s
}

// PrintListening writes a short decorated "Running on <url>" line to stderr
// so an operator can click straight through to the login page. Skipped when
// format is "json": those consumers get the plain "runwisp starting" slog
// line instead, which already carries the address. Skipped in a container
// too: there the listen address is the container's own localhost, which
// nobody outside can open.
func PrintListening(format, url string) {
	if strings.EqualFold(format, "json") || inContainer() {
		return
	}
	rendered := url
	if useColor() {
		rendered = ansiURL + url + ansiReset
	}
	_, _ = io.WriteString(os.Stderr, "\n  ➜  Running on "+rendered+"\n\n")
}

// inContainer reports whether the process runs in a Docker (/.dockerenv) or
// Podman (/run/.containerenv) container.
func inContainer() bool {
	for _, f := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(f); err == nil {
			return true
		}
	}
	return false
}
