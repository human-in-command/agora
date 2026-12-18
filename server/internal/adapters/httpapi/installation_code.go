package httpapi

import (
	"crypto/rand"
	"math/big"
	"strings"
)

// installCodeAlphabet matches the connector's unambiguous 30-character alphabet
// (digits 2-9 and uppercase letters without O, I, L, or U).
const (
	installCodeAlphabet = "23456789ABCDEFGHJKMNPQRSTVWXYZ"
	installCodeLength   = 8
)

func generateInstallationCode() (displayCode, normalizedCode string, err error) {
	maxIdx := big.NewInt(int64(len(installCodeAlphabet)))
	buf := make([]byte, installCodeLength)
	for i := range buf {
		n, randErr := rand.Int(rand.Reader, maxIdx)
		if randErr != nil {
			return "", "", randErr
		}
		buf[i] = installCodeAlphabet[n.Int64()]
	}
	normalized := string(buf)
	return normalized[:4] + "-" + normalized[4:], normalized, nil
}

func (rt *Router) publishedPublicKey() string {
	m, err := readOnboardingManifestFromDir(rt.deps.BinariesDir)
	if err != nil || m == nil {
		return ""
	}
	return strings.TrimSpace(m.PublicKey)
}

func (rt *Router) servedVersionForMachine(machineName string) string {
	m, err := readOnboardingManifestFromDir(rt.deps.BinariesDir)
	if err == nil && m != nil {
		if len(m.Machines) > 0 {
			allowed := false
			for _, allowedName := range m.Machines {
				if allowedName == machineName {
					allowed = true
					break
				}
			}
			if !allowed {
				return ""
			}
		}
		if v := strings.TrimSpace(m.Version); v != "" {
			return v
		}
	}
	if v := strings.TrimSpace(rt.deps.Version); v != "" && v != "dev" {
		return v
	}
	return ""
}
