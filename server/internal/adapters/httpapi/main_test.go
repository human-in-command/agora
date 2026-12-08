package httpapi_test

import (
	"testing"

	"agora/server/internal/testpg"
)

func TestMain(m *testing.M) {
	testpg.RunTestMain(m)
}
