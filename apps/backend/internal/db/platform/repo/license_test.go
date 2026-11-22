package platformrepo

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
)

func TestLicenseMeterRoundTrip(t *testing.T) {
	r := New(dbtest.Platform(t), nil)
	ctx := context.Background()
	h := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

	if err := r.RecordLicenseSample(ctx, h, 3, h.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	// A restart within the hour keeps the larger count.
	if err := r.RecordLicenseSample(ctx, h, 1, h.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	next := h.Add(time.Hour)
	if err := r.RecordLicenseSample(ctx, next, 4, h); err != nil {
		t.Fatal(err)
	}
	got, err := r.LicenseSamplesSince(ctx, h)
	slices.Sort(got)
	if err != nil || !slices.Equal(got, []int{3, 4}) {
		t.Fatalf("samples = %v, %v", got, err)
	}
	// The cutoff prunes older samples.
	if err := r.RecordLicenseSample(ctx, next, 0, next); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.LicenseSamplesSince(ctx, time.Time{}); !slices.Equal(got, []int{4}) {
		t.Fatalf("pruned samples = %v", got)
	}

}
