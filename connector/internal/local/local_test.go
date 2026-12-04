package local

import (
	"bytes"
	"encoding/json"
	"errors"
	"runtime"
	"testing"

	"agora/connector/internal/machine"
)

// The framing of multiprocessing.connection, as `send_bytes(b'{"a": 1}')`
// writes it (recorded once in Python): length 8, big-endian, on 4 bytes.
func TestFrameLikeMultiprocessing(t *testing.T) {
	var b bytes.Buffer
	if err := writeFrame(&b, []byte(`{"a": 1}`)); err != nil {
		t.Fatal(err)
	}
	if got, want := b.Bytes(), append([]byte{0, 0, 0, 8}, `{"a": 1}`...); !bytes.Equal(got, want) {
		t.Fatalf("cadre %x, attendu %x", got, want)
	}
	seen := false
	body, err := readFrame(&b, 100, func() { seen = true })
	if err != nil || string(body) != `{"a": 1}` || !seen {
		t.Fatalf("relu %q, %v, après tête %v", body, err, seen)
	}
}

func TestFrameErrors(t *testing.T) {
	cases := map[string]struct {
		raw  []byte
		max  int
		name string
	}{
		"vide":        {nil, 10, "EOFError"},
		"tete_coupee": {[]byte{0, 0}, 10, "OSError"},
		"corps_coupe": {[]byte{0, 0, 0, 5, 'a'}, 10, "OSError"},
		"trop_long":   {[]byte{0, 0, 0, 50}, 10, "OSError"},
		"negatif":     {[]byte{0xff, 0xff, 0xff, 0xfe}, 10, "OSError"},
	}
	for name, c := range cases {
		_, err := readFrame(bytes.NewReader(c.raw), c.max, nil)
		var ec *frameError
		if !errors.As(err, &ec) || ec.name != c.name {
			t.Errorf("%s : %v, attendu %s", name, err, c.name)
		}
	}
	// -1 then 8 bytes: the long form
	long := []byte{0xff, 0xff, 0xff, 0xff, 0, 0, 0, 0, 0, 0, 0, 2, 'o', 'k'}
	if c, err := readFrame(bytes.NewReader(long), 0, nil); err != nil || string(c) != "ok" {
		t.Errorf("forme longue : %q %v", c, err)
	}
}

func TestDecodeResponse(t *testing.T) {
	r, err := decodeResponse([]byte(`{"v": 1, "code": 0, "sortie": "été", "notes": ["n"]}`))
	if err != nil || r.Output() != "été" || r.Code(1) != 0 || len(r.Notes()) != 1 {
		t.Fatalf("%v %v", r, err)
	}
	for raw, reason := range map[string]string{
		`[1]`:                   "unreadable answer of the connector",
		`{"sortie": 3}`:         "unreadable answer of the connector",
		`{"code": 0}`:           "unreadable answer of the connector",
		`{`:                     "exchange interrupted (JSONDecodeError)",
		"{\"sortie\":\"\xff\"}": "exchange interrupted (UnicodeDecodeError)",
	} {
		_, err := decodeResponse([]byte(raw))
		var inj *Unreachable
		if !errors.As(err, &inj) || inj.Reason != reason {
			t.Errorf("%q : %v, attendu %q", raw, err, reason)
		}
	}
}

func TestCodeLikePython(t *testing.T) {
	for raw, expected := range map[string]int{
		`{"sortie":"","code":0}`: 0, `{"sortie":"","code":3}`: 3, `{"sortie":"","code":127}`: 127,
		`{"sortie":"","code":128}`: 1, `{"sortie":"","code":-1}`: 1, `{"sortie":"","code":2.0}`: 1,
		`{"sortie":"","code":"0"}`: 1, `{"sortie":""}`: 1, `{"sortie":"","code":true}`: 1,
		`{"sortie":"","code":false}`: 0,
	} {
		r, err := decodeResponse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if c := r.Code(1); c != expected {
			t.Errorf("%s : %d, attendu %d", raw, c, expected)
		}
	}
}

func TestEncodeWithoutHTMLEscaping(t *testing.T) {
	b, err := encode(map[string]any{"texte": "<a> & é"})
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]string
	if json.Unmarshal(b, &v) != nil || v["texte"] != "<a> & é" || bytes.Contains(b, []byte("\\u003c")) {
		t.Errorf("%s", b)
	}
}

func TestCommandAddress(t *testing.T) {
	m := machine.LocalePath()
	if a := CommandAddress(m, "", "/h"); a != "/h/.agora/run/agora.sock" && runtime.GOOS != "windows" {
		t.Errorf("service Go : %s", a)
	}
	if a := CommandAddress(m, "/x.sock", "/h"); a != "/x.sock" {
		t.Errorf("AGORA_SOCKET : %s", a)
	}
}
