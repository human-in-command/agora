package domain

import "testing"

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
