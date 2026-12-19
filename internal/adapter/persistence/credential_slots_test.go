package persistence

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luminyra/weir/internal/application/inference"
)

var errBlip = errors.New("connection reset")

func TestKeepLeaseSurvivesOneFailedRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		ctx, stop := keepLease(t.Context(), time.Now(), func(context.Context) (bool, error) {
			calls++
			if calls == 1 {
				return false, errBlip
			}
			return true, nil
		})
		defer stop()
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if err := context.Cause(ctx); err != nil {
			t.Fatalf("lease ended after one failed refresh: %v", err)
		}
		if calls < 2 {
			t.Fatalf("refresh was not retried: %d calls", calls)
		}
	})
}

func TestKeepLeaseEndsBeforeLeaseCouldExpire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		granted := time.Now()
		calls := 0
		// Every refresh hangs until its own timeout, the slowest failure.
		ctx, stop := keepLease(t.Context(), granted, func(ctx context.Context) (bool, error) {
			calls++
			<-ctx.Done()
			return false, ctx.Err()
		})
		defer stop()
		<-ctx.Done()
		if !errors.Is(context.Cause(ctx), inference.ErrSlotLost) {
			t.Fatalf("cause = %v, want ErrSlotLost", context.Cause(ctx))
		}
		elapsed := time.Since(granted)
		if elapsed >= slotLeaseTTL {
			t.Fatalf("lease given up after %v, past its %v lifetime", elapsed, slotLeaseTTL)
		}
		if elapsed < slotLeaseTTL-slotLeaseMargin {
			t.Fatalf("lease given up after %v while still safe", elapsed)
		}
		if calls < 2 {
			t.Fatalf("refresh was not retried: %d calls", calls)
		}
	})
}

func TestKeepLeaseEndsWhenRowIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		granted := time.Now()
		calls := 0
		ctx, stop := keepLease(t.Context(), granted, func(context.Context) (bool, error) {
			calls++
			return false, nil
		})
		defer stop()
		<-ctx.Done()
		if !errors.Is(context.Cause(ctx), inference.ErrSlotLost) {
			t.Fatalf("cause = %v, want ErrSlotLost", context.Cause(ctx))
		}
		if elapsed := time.Since(granted); elapsed != slotLeaseRefresh || calls != 1 {
			t.Fatalf("ended after %v and %d refreshes, want the first refresh", elapsed, calls)
		}
	})
}

func TestKeepLeaseStopDoesNotReportLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := keepLease(t.Context(), time.Now(), func(context.Context) (bool, error) { return true, nil })
		time.Sleep(time.Minute)
		stop()
		if errors.Is(context.Cause(ctx), inference.ErrSlotLost) {
			t.Fatal("released lease reported as lost")
		}
	})
}
