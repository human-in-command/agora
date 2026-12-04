//go:build linux

package machine

import (
	"reflect"
	"testing"
)

func TestScopeNames(t *testing.T) {
	output := "agora-zcode-1cf2d5139c78705a-m1x.scope loaded active running /home/x/agora __relais-zcode\n" +
		"\n" +
		"agora-zcode-b68fcaa18193ac45.scope loaded active running python3 -m http.server\n" +
		"autre.service loaded active running pas un scope\n"
	want := []string{"agora-zcode-1cf2d5139c78705a-m1x.scope", "agora-zcode-b68fcaa18193ac45.scope"}
	if got := ScopeNames(output); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
