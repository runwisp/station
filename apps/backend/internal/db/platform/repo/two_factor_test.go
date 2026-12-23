package platformrepo

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

func TestTwoFactor(t *testing.T) {
	r := New(dbtest.Platform(t), nil)
	ctx := t.Context()
	now := time.Now().UTC()
	for _, id := range []string{"u", "v"} {
		if _, err := r.InsertUser(ctx, domain.User{ID: id, Name: id, Email: id + "@x.test", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.GetTwoFactor(ctx, "u"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("before: err = %v, want ErrNotFound", err)
	}
	if ok, err := r.ReplaceRecoveryCodes(ctx, "u", []string{"x"}); ok || err != nil {
		t.Fatalf("new codes while off = %v, %v", ok, err)
	}
	for _, id := range []string{"u", "v"} {
		if ok, err := r.InsertTwoFactor(ctx, id, domain.TwoFactor{Secret: "sealed", LastStep: 5}, []string{"a", "b", "c"}, now); !ok || err != nil {
			t.Fatalf("insert = %v, %v", ok, err)
		}
	}
	if ok, err := r.InsertTwoFactor(ctx, "u", domain.TwoFactor{Secret: "other"}, nil, now); ok || err != nil {
		t.Fatalf("second insert = %v, %v", ok, err)
	}

	// Of concurrent uses of one code, one wins.
	once := func(what string, use func() (bool, error)) {
		t.Helper()
		var wins atomic.Int32
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if ok, err := use(); err != nil {
					t.Errorf("%s: %v", what, err)
				} else if ok {
					wins.Add(1)
				}
			})
		}
		wg.Wait()
		if wins.Load() != 1 {
			t.Errorf("%s accepted %d times, want once", what, wins.Load())
		}
	}
	once("step", func() (bool, error) { return r.UseTwoFactorStep(ctx, "u", 6) })
	once("recovery code", func() (bool, error) { return r.UseRecoveryCode(ctx, "u", "b") })
	if ok, _ := r.UseTwoFactorStep(ctx, "u", 5); ok {
		t.Error("an earlier step was accepted")
	}
	if tf, err := r.GetTwoFactor(ctx, "u"); err != nil || tf != (domain.TwoFactor{Secret: "sealed", LastStep: 6, RecoveryCodesLeft: 2}) {
		t.Errorf("after use = %+v, %v", tf, err)
	}
	if tf, _ := r.GetTwoFactor(ctx, "v"); tf.LastStep != 5 || tf.RecoveryCodesLeft != 3 {
		t.Errorf("another user's row changed: %+v", tf)
	}

	if ok, err := r.ReplaceRecoveryCodes(ctx, "u", []string{"d"}); !ok || err != nil {
		t.Fatalf("new codes = %v, %v", ok, err)
	}
	if ok, _ := r.UseRecoveryCode(ctx, "u", "a"); ok {
		t.Error("a replaced recovery code still works")
	}
	if ok, err := r.DeleteTwoFactor(ctx, "u"); !ok || err != nil {
		t.Fatalf("delete = %v, %v", ok, err)
	}
	if ok, err := r.DeleteTwoFactor(ctx, "u"); ok || err != nil {
		t.Fatalf("second delete = %v, %v", ok, err)
	}
}
