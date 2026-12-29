package usagemgmt

import (
	"context"
	"errors"
	"fmt"
	"runtime/pprof"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/orggate"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/usage"
)

const (
	// maxConcurrentReports bounds the reports being stored at once, one per org,
	// and reportTimeout each one, wait for its turn included (Hub stops waiting
	// after the same time).
	maxConcurrentReports = 4
	reportTimeout        = 15 * time.Second

	// rollEvery is how often a daemon's minutes are added to its totals, at these
	// hours of the UTC day.
	rollEvery = 6 * time.Hour
	// keepMinutes covers the last two days and the hour before.
	keepMinutes = 49 * time.Hour

	// maxLate is how old a report can be (daemons keep them for 7 days), and
	// maxAhead how far a daemon's clock may run ahead of the station's.
	maxLate  = 8 * 24 * time.Hour
	maxAhead = time.Hour

	// maxSeries is how many series one row holds, the rest summed as usage.Other.
	maxSeries    = 1000
	maxTextBytes = 256
	maxCores     = 1 << 16
	// maxValue is far above what a minute of any machine has.
	maxValue = 1e13
)

// totals is what the minutes are added up to.
var totals = []usage.Totals{usage.Hourly, usage.Daily}

// SubscribeReports answers Hub's req.usage.report (a daemon's usage:report)
// until ctx is cancelled. A refusal still replies, with Code set, so Hub doesn't
// wait out its timeout.
func (s *Service) SubscribeReports(ctx context.Context, bus core.Replier, queue string) error {
	gate := orggate.New(maxConcurrentReports)
	return bus.SubscribeReply(ctx, msg.TopicReqUsageReport, queue, func(m core.InboundMessage) ([]byte, error) {
		var req msg.UsageReportRequest
		if err := wire.Decode(m.Data, &req); err != nil {
			return wire.Encode(msg.UsageReportReply{Code: "invalid", Error: "malformed request"})
		}
		ctx, cancel := context.WithTimeout(ctx, reportTimeout)
		defer cancel()
		leave, err := gate.Enter(ctx, req.OrgID)
		if err != nil {
			return wire.Encode(msg.UsageReportReply{Code: "busy", Error: "the station is storing other reports; try again shortly"})
		}
		defer leave()
		pprof.Do(ctx, pprof.Labels("org", req.OrgID), func(ctx context.Context) { err = s.Report(ctx, req) })
		switch {
		case errors.Is(err, ErrInvalid):
			return wire.Encode(msg.UsageReportReply{Code: "invalid", Error: err.Error()})
		case err != nil:
			s.Logger.Warn("usagemgmt: report not stored", "orgId", req.OrgID, "runnerId", req.RunnerID, "err", err)
			return wire.Encode(msg.UsageReportReply{Code: "unavailable", Error: "the station couldn't store the report"})
		}
		return wire.Encode(msg.UsageReportReply{})
	})
}

// block is a daemon's report as it is stored: its cells are minutes, the first
// one the minute Start (Unix ms) is in.
type block struct {
	Start int64
	usage.Block
}

// Report stores one usage:report, once however often it comes. The first report
// after each rollEvery adds the minutes before it to the totals, so those are
// written 4 times a day and not with every report.
func (s *Service) Report(ctx context.Context, req msg.UsageReportRequest) error {
	if req.Fingerprint == "" {
		return fmt.Errorf("%w: the daemon has no install id", ErrInvalid)
	}
	now := s.Clock.Now()
	b, err := reportBlock(req.Report, now)
	if err != nil {
		return err
	}
	data, err := b.Encode()
	if err != nil {
		return err
	}
	return core.WithRepo(ctx, s.Repo, req.OrgID, func(repo Repo) error {
		rolled := false
		if err := repo.RunInTx(ctx, func(tx Repo) error {
			rolled = false
			d := domain.UsageDaemon{RunnerID: req.RunnerID, Fingerprint: req.Fingerprint}
			period := b.Start - b.Start%rollEvery.Milliseconds()
			var err error
			if d.RolledUntil, err = tx.UsageRolledUntil(ctx, d.RunnerID, d.Fingerprint, period); err != nil {
				return err
			}
			if added, err := tx.AddUsageMinutes(ctx, d.RunnerID, d.Fingerprint, b.Start, data); err != nil || !added {
				return err
			}
			switch {
			case b.Start < d.RolledUntil:
				// Late: its period is in the totals already.
				return addTotals(ctx, tx, d, []block{b})
			case period > d.RolledUntil:
				rolled = true
				return roll(ctx, tx, d, period)
			}
			return nil
		}); err != nil {
			return err
		}
		if !rolled {
			return nil
		}
		// It goes through all daemons of the org, so the first one that gets here
		// does it for the others.
		period := now.Truncate(rollEvery).UnixMilli()
		if last, ok := s.expired.Swap(req.OrgID, period); ok && last == period {
			return nil
		}
		// The report is stored: a failure here is for the next one to make good.
		if err := expire(ctx, repo, now); err != nil {
			s.expired.Delete(req.OrgID)
			s.Logger.Warn("usagemgmt: old usage not removed", "orgId", req.OrgID, "err", err)
		}
		return nil
	})
}

// roll adds d's minutes up to until (Unix ms) to its totals.
func roll(ctx context.Context, tx Repo, d domain.UsageDaemon, until int64) error {
	rows, err := tx.UsageMinutes(ctx, d.RunnerID, d.Fingerprint, d.RolledUntil, until)
	if err != nil {
		return err
	}
	blocks := make([]block, len(rows))
	for i, row := range rows {
		b, err := usage.DecodeBlock(row.Data)
		if err != nil {
			return err
		}
		blocks[i] = block{row.StartAt, b}
	}
	if err := addTotals(ctx, tx, d, blocks); err != nil {
		return err
	}
	d.RolledUntil = until
	return tx.SetUsageRolledUntil(ctx, d)
}

// addTotals adds blocks to every row of d's totals they have minutes in.
func addTotals(ctx context.Context, tx Repo, d domain.UsageDaemon, blocks []block) error {
	for _, t := range totals {
		rows := map[int64]*usage.Block{}
		for _, b := range blocks {
			minute := func(i int) time.Time {
				return time.UnixMilli(b.Start).Truncate(time.Minute).Add(time.Duration(i) * time.Minute)
			}
			// A report over midnight has minutes in two rows.
			first, last := t.Row(minute(0)), t.Row(minute(len(b.Seconds)-1))
			for _, start := range slices.CompactFunc([]time.Time{first, last}, time.Time.Equal) {
				row := rows[start.UnixMilli()]
				if row == nil {
					row = &usage.Block{}
					rows[start.UnixMilli()] = row
				}
				cells := make(usage.Cells, b.Len())
				for i := range cells {
					cells[i] = -1
					if at := minute(i); t.Row(at).Equal(start) {
						cells[i] = int(at.Sub(start) / t.Bucket)
					}
				}
				row.Add(b.Block, cells)
			}
		}
		for start, row := range rows {
			hours := int(t.Bucket.Hours())
			stored, err := tx.UsageTotals(ctx, d.RunnerID, d.Fingerprint, hours, start)
			if err != nil {
				return err
			}
			if stored != nil {
				old, err := usage.DecodeBlock(stored)
				if err != nil {
					return err
				}
				row.Add(old, nil)
			}
			row.Fold(maxSeries)
			data, err := row.Encode()
			if err != nil {
				return err
			}
			if err := tx.SaveUsageTotals(ctx, d.Fingerprint, domain.UsageRow{RunnerID: d.RunnerID, BucketHours: hours, StartAt: start, Data: data}); err != nil {
				return err
			}
		}
	}
	return nil
}

// expire removes what is past its time in the org. The minutes of a daemon that
// went silent are added to its totals first. An org where nobody reports any more
// keeps its last two days.
func expire(ctx context.Context, repo Repo, now time.Time) error {
	before := now.Add(-keepMinutes)
	stale, err := repo.StaleUsageDaemons(ctx, before)
	if err != nil {
		return err
	}
	for _, d := range stale {
		if err := repo.RunInTx(ctx, func(tx Repo) error {
			return roll(ctx, tx, d, before.Truncate(rollEvery).Add(rollEvery).UnixMilli())
		}); err != nil {
			return err
		}
	}
	if err := repo.DeleteOldUsageMinutes(ctx, before); err != nil {
		return err
	}
	return repo.DeleteOldUsageTotals(ctx, now.Add(-usage.Hourly.Keep-usage.Hourly.MaxRow()), now.Add(-usage.Daily.Keep-usage.Daily.MaxRow()))
}

// reportBlock checks a daemon's report and brings it into the stored form.
func reportBlock(r msg.UsageReport, now time.Time) (block, error) {
	n := len(r.Seconds)
	switch at := time.UnixMilli(r.StartAt); {
	case n == 0 || n > usage.Minutes:
		return block{}, fmt.Errorf("%w: it covers %d minutes, not 1 to %d", ErrInvalid, n, usage.Minutes)
	case at.Before(now.Add(-maxLate)) || at.After(now.Add(maxAhead)):
		return block{}, fmt.Errorf("%w: its time is too far from the station's", ErrInvalid)
	}
	list := func(in []int64) usage.List {
		out := make(usage.List, min(len(in), n))
		for i := range out {
			out[i] = min(max(in[i], 0), maxValue)
		}
		return out
	}
	b := block{Start: r.StartAt, Block: usage.Block{
		Seconds: make(usage.List, n), CoreSeconds: make(usage.List, n), MemoryTotal: make(usage.List, n),
	}}
	cores, memory := int64(min(max(r.Cores, 1), maxCores)), min(max(r.MemoryTotalKiB, 0), int64(maxValue)/60)
	for i, sec := range r.Seconds {
		sec = min(max(sec, 0), 60)
		b.Seconds[i], b.CoreSeconds[i], b.MemoryTotal[i] = sec, sec*cores, sec*memory
	}
	for _, line := range r.Series {
		b.Use(cleanText(line.Key)).Add(usage.Use{
			CPU: list(line.CPUMs), Memory: list(line.MemoryKiBSeconds), Peak: list(line.PeakMemoryKiB), Runs: list(line.Runs),
		}, nil)
	}
	b.Fold(maxSeries)
	return b, nil
}

// cleanText is s without what a Postgres text can't hold, and not longer than
// maxTextBytes.
func cleanText(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
	if len(s) > maxTextBytes {
		s = s[:maxTextBytes]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}
