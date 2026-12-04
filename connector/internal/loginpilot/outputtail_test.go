package loginpilot

import "testing"

func TestOutputTail(t *testing.T) {
	cases := map[string]string{
		"":                                    "",
		"  \n\n":                              "",
		"starting\ncannot locate config: x\n": " : cannot locate config: x",
		"error: boom\nhttps://z.ai/oauth?x=1": " : error: boom",
	}
	for in, want := range cases {
		if got := OutputTail(in); got != want {
			t.Errorf("OutputTail(%q) = %q, want %q", in, got, want)
		}
	}
}
