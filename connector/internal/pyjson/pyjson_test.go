package pyjson

import "testing"

// The expected outputs were recorded once with Python 3.12 (repr,
// json.dumps(ensure_ascii=False, indent=1), f"{n:,}").
func TestFloatLikePython(t *testing.T) {
	cases := map[float64]string{1.0: "1.0", 0.1: "0.1", 61.7: "61.7", 1e16: "1e+16", 1.5e-5: "1.5e-05",
		123456789012345.0: "123456789012345.0", 1e-4: "0.0001", 12345678901234567890.0: "1.2345678901234567e+19",
		2.5e-05: "2.5e-05", 1e22: "1e+22", 0.30000000000000004: "0.30000000000000004"}
	for f, want := range cases {
		if got := Float(f); got != want {
			t.Errorf("%v : %q, attendu %q", f, got, want)
		}
	}
}

func TestDumpsOrderedLikePython(t *testing.T) {
	v, err := Load([]byte(`{"a": [1, {"b": null, "c": "é\n\"\u0001"}], "d": {}, "e": []}`))
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n \"a\": [\n  1,\n  {\n   \"b\": null,\n   \"c\": \"é\\n\\\"\\u0001\"\n  }\n ],\n \"d\": {},\n \"e\": []\n}"
	if got := Dumps(v, 1); got != want {
		t.Errorf("%s", got)
	}
	if got := Dumps(v, -1); got != `{"a": [1, {"b": null, "c": "é\n\"\u0001"}], "d": {}, "e": []}` {
		t.Errorf("compact : %s", got)
	}
	// the order of the keys is kept, a repeated key keeps its place
	o, _ := Load([]byte(`{"z": 1, "a": 2, "z": 3}`))
	if got := Dumps(o, -1); got != `{"z": 3, "a": 2}` {
		t.Errorf("%s", got)
	}
	for _, bad := range []string{"", "{", "[1,]", `{"a": 1} x`} {
		if _, err := Load([]byte(bad)); err == nil {
			t.Errorf("%q accepté", bad)
		}
	}
}

func TestStrReprThousands(t *testing.T) {
	v, _ := Load([]byte(`{"a": [true, null, "l'x", 1.5]}`))
	if got := Repr(v); got != `{'a': [True, None, "l'x", 1.5]}` {
		t.Errorf("%s", got)
	}
	n, _ := Load([]byte(`1234567`))
	f, _ := Load([]byte(`1234567.25`))
	if Thousands(n) != "1,234,567" || Thousands(int64(-1234)) != "-1,234" || Thousands(f) != "1,234,567.25" {
		t.Errorf("%s %s %s", Thousands(n), Thousands(int64(-1234)), Thousands(f))
	}
	if Str(nil) != "None" || Str("x") != "x" || !Equal(n, int64(1234567)) || Equal("1", int64(1)) || !Equal(true, int64(1)) {
		t.Error("Str / Egal")
	}
}
