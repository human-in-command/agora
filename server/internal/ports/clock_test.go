package ports

import (
	"sync"
	"testing"
	"time"
)

func TestRealClockReturnsUTC(t *testing.T) {
	t.Parallel()

	var clk Clock = RealClock{}
	now := clk.Now()
	if now.Location() != time.UTC {
		t.Fatalf("RealClock.Now().Location() = %v, want UTC", now.Location())
	}
	if now.IsZero() {
		t.Fatal("RealClock.Now() returned zero time")
	}
}

func TestFakeClock(t *testing.T) {
	t.Parallel()

	paris := time.FixedZone("UTC+2", 2*3600)
	initial := time.Date(2026, 12, 1, 14, 0, 0, 0, paris)

	fc := NewFakeClock(initial)
	var clk Clock = fc

	if got := clk.Now(); !got.Equal(initial) || got.Location() != time.UTC {
		t.Fatalf("initial Now() = %v (%v), want %v UTC", got, got.Location(), initial.UTC())
	}

	advanced := fc.Advance(5 * time.Minute)
	want := initial.UTC().Add(5 * time.Minute)
	if !advanced.Equal(want) || !clk.Now().Equal(want) {
		t.Fatalf("after Advance: got %v, want %v", clk.Now(), want)
	}

	target := time.Date(2027, 1, 1, 0, 0, 0, 0, paris)
	fc.Set(target)
	if got := clk.Now(); !got.Equal(target) || got.Location() != time.UTC {
		t.Fatalf("after Set: got %v (%v), want %v UTC", got, got.Location(), target.UTC())
	}
}

func TestFakeClockConcurrentAccess(t *testing.T) {
	t.Parallel()

	fc := NewFakeClock(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				fc.Advance(time.Second)
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_ = fc.Now()
			}
		}()
	}
	wg.Wait()

	want := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(8 * 50 * time.Second)
	if got := fc.Now(); !got.Equal(want) {
		t.Fatalf("final concurrent Now() = %v, want %v", got, want)
	}
}
