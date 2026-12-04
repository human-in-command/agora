package shim

import "testing"

// A hook input written on Windows (UTF-8 byte order mark at the head) reads
// like the others.
func TestJSONInputWithBOM(t *testing.T) {
	if m := JSONInput([]byte("\xef\xbb\xbf{\"session_id\": \"c\"}")); m["session_id"] != "c" {
		t.Fatalf("%v", m)
	}
	if m := JSONInput([]byte("pas du json")); len(m) != 0 {
		t.Fatalf("%v", m)
	}
}
