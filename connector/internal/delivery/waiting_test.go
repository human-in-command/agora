package delivery

import (
	"reflect"
	"testing"
)

// Which messages a ⏳ line quotes, and when it is delivered.
func TestToAnnounce(t *testing.T) {
	depositedList := map[string]deposited{
		"12":       {thread: "7", le: 0, message: true},
		"10":       {thread: "7", le: 10, message: true},
		"11":       {thread: "8", le: 0, message: true},
		"13":       {thread: "7", le: 100, message: true}, // too recent
		"ariane-4": {thread: "7", le: 0, message: false},
		"9":        {thread: "9", le: 0, message: true}, // already quoted
		"14":       {thread: "6", le: 0, message: true}, // thread already announced this turn
	}
	got := ToAnnounce(depositedList, map[string]int64{"9": 500}, map[string]bool{"6": true}, 150, TurnWaitS)
	want := map[string][]int64{"7": {10, 12}, "8": {11}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("à annoncer : %v, attendu %v", got, want)
	}
}

func TestEnterResetsLine(t *testing.T) {
	s := &Served{}
	s.noteDeposited("10", deposited{thread: "7", message: true})
	s.noteDeposited("12", deposited{thread: "7", message: true})
	s.waiting = &turnWait{announced: map[string]int64{"10": 99, "12": 99}, remaining: map[int64]int{99: 2}}
	if l := s.enters("10"); l != 0 {
		t.Errorf("un message sur deux entré : ligne %d remise", l)
	}
	if l := s.enters("12"); l != 99 {
		t.Errorf("tous entrés : ligne %d, attendu 99", l)
	}
	if len(s.depositedList) != 0 || len(s.waiting.remaining) != 0 {
		t.Errorf("reste : %v %v", s.depositedList, s.waiting.remaining)
	}
	if l := s.enters("15"); l != 0 {
		t.Errorf("message jamais cité : ligne %d", l)
	}
}
