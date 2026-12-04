package version

import (
	"runtime"
	"strings"
	"testing"
)

func TestText(t *testing.T) {
	if Target() != runtime.GOOS+"-"+runtime.GOARCH {
		t.Error(Target())
	}
	if !strings.HasPrefix(Text(), "agora "+Version+" (") {
		t.Error(Text())
	}
}
