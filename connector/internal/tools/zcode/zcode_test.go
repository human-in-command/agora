package zcode

import "testing"

// Expected values recorded once with agora_outil_zcode.zcode_verdict.
func TestVerdict(t *testing.T) {
	if v, p := Verdict(10000, 1000, 3600, false, false, 9000*1000); !v || p != "sign of life 16 min ago" {
		t.Errorf("%v %q", v, p)
	}
	if v, p := Verdict(10000, 1000, 3600, false, false, 0); v ||
		p != "ZCode conversation without sign of life for 150 min (no watch, not in memory, no activity, no incoming message)" {
		t.Errorf("%v %q", v, p)
	}
	if v, p := Verdict(10000, 0, 3600, true, false, 0); !v || p != "watch active" {
		t.Errorf("%v %q", v, p)
	}
	if v, p := Verdict(10000, 0, 3600, false, true, 0); !v || p != "conversation in memory" {
		t.Errorf("%v %q", v, p)
	}
	if !ReSession.MatchString("sess_ab-1.x") || ReSession.MatchString("sess_") || ReSession.MatchString("x") {
		t.Error("RE_SESSION")
	}
}

// the date of the value — a database timestamp (ms, or s before 2001) in ISO 8601,
// the form Agora reads back.
func TestISODateFromBase(t *testing.T) {
	if s := ISODate(intToInstant(1791075932225)); s != "2026-10-04T01:05:32.225000Z" {
		t.Errorf("ms : %s", s)
	}
	if s := ISODate(intToInstant(1_000_000_000)); s != "2001-09-09T01:46:40.000000Z" {
		t.Errorf("s : %s", s)
	}
}
