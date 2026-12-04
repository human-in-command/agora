package zcode

// The Zhipu family of an account provider: the OAuth entries of the vault carry a
// family — `zai` or `bigmodel` (measured in zcode.cjs 0.17.0 on a Windows machine,
// table `lv`). The connector only pushes `zai` accounts; bigmodel is only there so
// as not to pick the wrong entry.

import (
	"strings"

	"agora/connector/internal/zcodevault"
)

type zcodeFamily string

const (
	zaiFamily      zcodeFamily = "zai"
	bigmodelFamily zcodeFamily = "bigmodel"
)

// familyOf: the family of an account providerId — "zai" by default
// ("account:zai-individual-coding-plan" carries zai).
func familyOf(pid string) zcodeFamily {
	if strings.Contains(pid, "bigmodel") {
		return bigmodelFamily
	}
	return zaiFamily
}

// entreeAccessToken: the NAME of the family's access_token entry.
func (f zcodeFamily) entreeAccessToken() string {
	if f == bigmodelFamily {
		return "oauth:bigmodel:access_token"
	}
	return zcodevault.ZaiAccessTokenEntry
}
