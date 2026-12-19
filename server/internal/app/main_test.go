package app

import (
	"testing"

	"odea/server/internal/testpg"
)

func TestMain(m *testing.M) {
	testpg.RunTestMain(m)
}
