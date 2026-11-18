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

