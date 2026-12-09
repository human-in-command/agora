package cmdusage

import (
	"errors"
	"testing"
	"time"

	"agora/connector/internal/api"
)

func TestTotalsLeaveInOneBatch(t *testing.T) {
	var sent []Total
	calls := 0
	c := &Collector{Send: func(l []Total) error { calls++; sent = append(sent, l...); return nil }}
	for i := 0; i < 3; i++ {
		c.Record(7, "read", OK, "ignored", 80*time.Millisecond)
	}
	c.Record(7, "write", Refused, "not_received", 2*time.Hour)
	if calls != 0 {
		t.Fatal("a command must not make a network call")
	}
	c.Flush()
	if calls != 1 || len(sent) != 2 {
		t.Fatalf("calls=%d sent=%+v", calls, sent)
	}
	got := map[Key]int64{}
	for _, x := range sent {
		got[x.Key] = x.Uses
	}
	if got[Key{7, "read", OK, "", 100}] != 3 || got[Key{7, "write", Refused, "not_received", 600000}] != 1 {
		t.Fatalf("unexpected totals: %+v", got)
	}
	c.Flush()
	if calls != 1 {
		t.Fatal("nothing to send must send nothing")
	}
}

func TestAnErrorThatIsNotASlugIsNotReported(t *testing.T) {
	var sent []Total
	c := &Collector{Send: func(l []Total) error { sent = l; return nil }}
	c.Record(0, "read", Error, "Some free text", time.Millisecond)
	c.Flush()
	if len(sent) != 1 || sent[0].Error != "other" {
		t.Fatalf("sent=%+v", sent)
	}
}

func TestFailedBatchWaitsAndRefusedBatchIsDropped(t *testing.T) {
	fail := errors.New("unreachable")
	var sent []Total
	c := &Collector{Send: func(l []Total) error {
		if fail != nil {
			return fail
		}
		sent = l
		return nil
	}}
	c.Record(1, "read", OK, "", 0)
	c.Flush()
	c.Record(1, "read", OK, "", 0)
	fail = nil
	c.Flush()
	if len(sent) != 1 || sent[0].Uses != 2 {
		t.Fatalf("the failed batch must wait: %+v", sent)
	}
	sent = nil
	fail = api.NewRefusal(404, nil)
	c.Record(1, "read", OK, "", 0)
	c.Flush()
	fail = nil
	c.Flush()
	if sent != nil {
		t.Fatalf("a refused batch must be dropped: %+v", sent)
	}
}

func TestMemoryIsBounded(t *testing.T) {
	c := &Collector{}
	for i := 0; i < maxKeys+50; i++ {
		c.Record(int64(i), "read", OK, "", 0)
	}
	if len(c.totals) != maxKeys {
		t.Fatalf("keys=%d", len(c.totals))
	}
	var none *Collector
	none.Record(1, "read", OK, "", 0)
	none.Flush()
}
