package logindextest

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"
)

// LogGen writes synthetic service logs for the index benchmarks: timestamped
// lines from message templates full of UUIDs, order numbers, hashes and IPs,
// with Java and PHP stack traces under errors.
type LogGen struct {
	Rng *rand.Rand
	// Templates are every component's messages, 200 in all.
	Templates []string
}

// NewLogGen returns a generator seeded with seed.
func NewLogGen(seed uint64) *LogGen {
	g := &LogGen{Rng: rand.New(rand.NewPCG(seed, seed))}
	for _, c := range genComponents {
		for _, a := range genActions {
			g.Templates = append(g.Templates, "["+c+"] "+a)
		}
	}
	return g
}

var (
	genComponents = []string{"orders", "billing", "payments", "auth", "search", "mailer", "inventory", "shipping", "reports", "gateway"}
	genActions    = []string{
		"created order {order} for customer {uuid}",
		"charged card ending {d4} for order {order} amount {n} EUR",
		"retrying request {uuid} attempt {d1} of 5",
		"deployed commit {hash} to production",
		"fetched {n} rows from table {table} in {n} ms",
		"user {uuid} signed in from {ip}",
		"refund issued for order {order}",
		"cache miss for key {table}:{order}",
		"job {uuid} finished in {n}ms status=ok",
		"connection to {ip}:5432 timed out after {n}ms",
		"reconciled ledger batch {n} with {n} entries",
		"sent email {uuid} to customer {n}",
		"webhook delivery {uuid} returned HTTP {status}",
		"queue depth is {n} on {table}",
		"processed payment {uuid} trace_id={uuid} span={h16}",
		"invoice {order} rendered to /var/data/invoices/{order}.pdf",
		"rate limit hit for api key {h16}",
		"migrated {n} records from {table} batch {n}",
		"scheduled export {uuid} for tenant {n}",
		"health check ok after {n} ms",
	}
	genTables     = []string{"orders", "customers", "payments", "invoices", "sessions", "events", "ledger", "products"}
	genExceptions = []string{"IllegalStateException", "NullPointerException", "SQLTimeoutException", "IOException",
		"IllegalArgumentException", "ConcurrentModificationException", "PaymentDeclinedException", "ValidationException",
		"ModelNotFoundException", "QueryException", "RuntimeException", "TimeoutException"}
	genLevels = []string{"INFO", "INFO", "INFO", "INFO", "INFO", "INFO", "INFO", "INFO", "WARN", "DEBUG", "ERROR"}
)

// UUID returns a random version 4 UUID.
func (g *LogGen) UUID() string {
	a, b := g.Rng.Uint64(), g.Rng.Uint64()
	return fmt.Sprintf("%08x-%04x-4%03x-%04x-%012x", a>>32, a>>16&0xffff, a&0xfff, b>>48&0x3fff|0x8000, b&0xffffffffffff)
}

// Order returns a random 10-digit order number.
func (g *LogGen) Order() string {
	return strconv.Itoa(1_000_000_000 + g.Rng.IntN(8_000_000_000))
}

func (g *LogGen) hex(n int) string {
	const digits = "0123456789abcdef"
	b := make([]byte, n)
	for i := range b {
		b[i] = digits[g.Rng.IntN(16)]
	}
	return string(b)
}

// Fill replaces a template's {placeholders} with random values.
func (g *LogGen) Fill(t string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(t, '{')
		if i < 0 {
			b.WriteString(t)
			return b.String()
		}
		j := strings.IndexByte(t, '}')
		b.WriteString(t[:i])
		switch t[i+1 : j] {
		case "order":
			b.WriteString(g.Order())
		case "uuid":
			b.WriteString(g.UUID())
		case "hash":
			b.WriteString(g.hex(40))
		case "h16":
			b.WriteString(g.hex(16))
		case "d1":
			b.WriteString(strconv.Itoa(1 + g.Rng.IntN(5)))
		case "d4":
			fmt.Fprintf(&b, "%04d", g.Rng.IntN(10000))
		case "n":
			b.WriteString(strconv.Itoa(g.Rng.IntN(100000)))
		case "ip":
			fmt.Fprintf(&b, "10.%d.%d.%d", g.Rng.IntN(256), g.Rng.IntN(256), g.Rng.IntN(256))
		case "table":
			b.WriteString(genTables[g.Rng.IntN(len(genTables))])
		case "status":
			b.WriteString([]string{"200", "202", "404", "500", "503"}[g.Rng.IntN(5)])
		}
		t = t[j+1:]
	}
}

// Line writes one log line from one of templates; with trace an ERROR line
// is followed by a Java or PHP stack trace.
func (g *LogGen) Line(b *bytes.Buffer, ts time.Time, templates []string, trace bool) {
	level := genLevels[g.Rng.IntN(len(genLevels))]
	fmt.Fprintf(b, "%s %-5s %s\n", ts.Format("2006-01-02T15:04:05.000Z"), level, g.Fill(templates[g.Rng.IntN(len(templates))]))
	if level != "ERROR" || !trace {
		return
	}
	exc := genExceptions[g.Rng.IntN(len(genExceptions))]
	comp := genComponents[g.Rng.IntN(len(genComponents))]
	if g.Rng.IntN(2) == 0 {
		fmt.Fprintf(b, "java.lang.%s: order %s failed\n", exc, g.Order())
		for i := range 4 + g.Rng.IntN(10) {
			fmt.Fprintf(b, "\tat com.acme.%s.Service%d.handle(Service%d.java:%d)\n", comp, i, i, 10+g.Rng.IntN(900))
		}
		fmt.Fprintf(b, "Caused by: java.sql.SQLTimeoutException: timeout after %dms\n", g.Rng.IntN(60000))
		return
	}
	fmt.Fprintf(b, "PHP Fatal error:  Uncaught App\\Exceptions\\%s: request %s failed in /var/www/app/src/%s/Handler.php:%d\nStack trace:\n", exc, g.UUID(), comp, g.Rng.IntN(500))
	for i := range 3 + g.Rng.IntN(8) {
		fmt.Fprintf(b, "#%d /var/www/app/src/%s/Step%d.php(%d): App\\%s\\Step%d->run()\n", i, comp, i, g.Rng.IntN(300), comp, i)
	}
	b.WriteString("#9 {main}\n")
}

// TaskTemplates picks n tasks' messages, 8 templates each.
func (g *LogGen) TaskTemplates(n int) [][]string {
	tasks := make([][]string, n)
	for i := range tasks {
		for range 8 {
			tasks[i] = append(tasks[i], g.Templates[g.Rng.IntN(len(g.Templates))])
		}
	}
	return tasks
}

// SmallRun writes one short run of a task: 20 to 200 lines from ts on, with
// stack traces when failing (a fifth of runs fail). It returns the log and
// the time of its last line.
func (g *LogGen) SmallRun(templates []string, ts time.Time) ([]byte, time.Time) {
	failing := g.Rng.IntN(5) == 0
	var buf bytes.Buffer
	for range 20 + g.Rng.IntN(181) {
		ts = ts.Add(time.Duration(g.Rng.IntN(2000)) * time.Millisecond)
		g.Line(&buf, ts, templates, failing)
	}
	return buf.Bytes(), ts
}
