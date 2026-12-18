package domain

import "testing"

func TestLaunchActionDeclaredSession(t *testing.T) {
	for name, tc := range map[string]struct {
		result []byte
		want   string
	}{
		"numeric identifier": {[]byte(`{"session_id": 4242}`), "4242"},
		"textual identifier": {[]byte(`{"session_id": "4242"}`), "4242"},
		"padded text":        {[]byte(`{"session_id": " 4242 "}`), "4242"},
		"blank text":         {[]byte(`{"session_id": "  "}`), ""},
		"null value":         {[]byte(`{"session_id": null}`), ""},
		"absent key":         {[]byte(`{"job": "bg-1"}`), ""},
		"non-object result":  {[]byte(`["4242"]`), ""},
		"invalid JSON":       {[]byte(`{"session_id": `), ""},
		"empty result":       {nil, ""},
		"unrelated datatype": {[]byte(`{"session_id": true}`), ""},
	} {
		if got := LaunchActionDeclaredSession(tc.result); got != tc.want {
			t.Errorf("%s: declared session = %q, want %q", name, got, tc.want)
		}
	}
}

func TestLaunchCompletedWithoutSession(t *testing.T) {
	for name, tc := range map[string]struct {
		state  string
		result []byte
		want   bool
	}{
		"done without a session":   {ActionStateDone, []byte(`{}`), true},
		"done with a session":      {ActionStateDone, []byte(`{"session_id": 8}`), false},
		"failed without a session": {ActionStateFailed, []byte(`{}`), false},
		"in progress":              {ActionStateInProgress, []byte(`{}`), false},
	} {
		if got := LaunchCompletedWithoutSession(tc.state, tc.result); got != tc.want {
			t.Errorf("%s: completed without session = %v, want %v", name, got, tc.want)
		}
	}
}
