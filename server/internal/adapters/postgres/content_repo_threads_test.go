package postgres

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestSystemMessageEventDataBytesNilIsSQLNull(t *testing.T) {
	t.Parallel()
	if got := systemMessageEventDataBytes(nil); got != nil {
		t.Fatalf("systemMessageEventDataBytes(nil) = %q, want nil (SQL NULL)", got)
	}
	if got := systemMessageEventDataBytes(json.RawMessage{}); got != nil {
		t.Fatalf("systemMessageEventDataBytes(empty) = %q, want nil (SQL NULL)", got)
	}
	raw := json.RawMessage(`{"archive_doc":"archiver"}`)
	if got := systemMessageEventDataBytes(raw); !bytes.Equal(got, raw) {
		t.Fatalf("systemMessageEventDataBytes(raw) = %q, want %q", got, raw)
	}
}
