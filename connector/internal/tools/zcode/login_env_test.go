package zcode

import (
	"reflect"
	"testing"
)

func TestLoginConfigEnv(t *testing.T) {
	if got := loginConfigEnv("", ""); len(got) != 0 {
		t.Fatalf("empty paths: got %v", got)
	}
	got := loginConfigEnv(`C:\b.json`, "/p.json")
	want := []string{`ZCODE_BUILTIN_PROVIDER_CONFIG_FILE=C:\b.json`, "ZCODE_PERSONAL_PROVIDER_CONFIG_FILE=/p.json"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
