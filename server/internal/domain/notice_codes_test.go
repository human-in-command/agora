package domain

import (
	"os"
	"regexp"
	"testing"
)

func TestNoticeCodeFromConnectorReason(t *testing.T) {
	t.Parallel()
	cases := map[string]NoticeCode{
		"tool_to_confirm":                  NoticeToolToConfirm,
		"tool_excluded":                    NoticeToolExcluded,
		"":                                 "",
		"not declared":                     "",
		"CLI login required":               "",
		"tool_excluded by owner":           "",
		"adapter x does not implement y()": "",
	}
	for reason, want := range cases {
		if got := NoticeCodeFromConnectorReason(reason); got != want {
			t.Errorf("NoticeCodeFromConnectorReason(%q) = %q, want %q", reason, got, want)
		}
	}
}

func TestAllNoticeCodesIsTheWholeClosedList(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("notice_codes.go")
	if err != nil {
		t.Fatal(err)
	}
	declared := regexp.MustCompile(`NoticeCode = "([a-z_]+)"`).FindAllStringSubmatch(string(src), -1)
	listed := map[NoticeCode]bool{}
	for _, c := range AllNoticeCodes() {
		if listed[c] {
			t.Errorf("code %q listed twice", c)
		}
		listed[c] = true
	}
	if len(declared) != len(listed) {
		t.Fatalf("%d constants declared, %d codes listed", len(declared), len(listed))
	}
	for _, m := range declared {
		if !listed[NoticeCode(m[1])] {
			t.Errorf("constant %q is not in AllNoticeCodes", m[1])
		}
	}
}
