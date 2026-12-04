// Package config reads the `AGORA_*` environment variables of the machine,
// in a single place (before, `os.Getenv` read them in about ten files). It
// is a leaf package (stdlib only): `machine`, `installation`, `connector`,
// `shim`, `tools/*` and `cmd/agora` can all import it without a cycle.
//
// Each call reads the environment again (as each `os.Getenv` did before): no
// change of behaviour, only a single place where these names appear.
package config

import (
	"os"
	"strings"
)

// Config: the machine's settings taken from the environment, at the time of
// the call.
type Config struct {
	URL           string // AGORA_URL: the address of Agora
	MachineConfig string // AGORA_POSTE_CONFIG: path of config.json
	TokenFile     string // AGORA_TOKEN_FILE: path of the token
	Socket        string // AGORA_SOCKET: the local socket of the service
	BinDir        string // AGORA_BIN_DIR: the folder of pointer 3 (PATH)
	Browser       string // AGORA_NAVIGATEUR: "aucun" to turn off automatic opening
	QuietOutageS  string // AGORA_QUIET_OUTAGE_S: silence after an outage, in s
	NoSystemctl   bool   // AGORA_SANS_SYSTEMCTL=1: no service manager is called
	NoDocker      bool   // AGORA_SANS_DOCKER=1: detection does not look for Docker mounts
	NoStartup     bool   // AGORA_SANS_DEMARRAGE=1: trials, the hook shim never starts the service
	NoUpdate      bool   // AGORA_NO_UPDATE=1: autonomous update is turned off
	// PageDurationS and PageIdleS: AGORA_PAGE_DUREE_S and
	// AGORA_PAGE_INACTIVITE_S (trials) — raw, the page parses them (they are
	// read here, not by `installation.envDuration`).
	PageDurationS string
	PageIdleS     string
}

// Read: the current environment configuration.
func Read() Config {
	return Config{
		URL:           os.Getenv("AGORA_URL"),
		MachineConfig: os.Getenv("AGORA_POSTE_CONFIG"),
		TokenFile:     os.Getenv("AGORA_TOKEN_FILE"),
		Socket:        os.Getenv("AGORA_SOCKET"),
		BinDir:        os.Getenv("AGORA_BIN_DIR"),
		Browser:       os.Getenv("AGORA_NAVIGATEUR"),
		QuietOutageS:  strings.TrimSpace(os.Getenv("AGORA_QUIET_OUTAGE_S")),
		NoSystemctl:   os.Getenv("AGORA_SANS_SYSTEMCTL") == "1",
		NoDocker:      os.Getenv("AGORA_SANS_DOCKER") == "1",
		NoStartup:     os.Getenv("AGORA_SANS_DEMARRAGE") == "1",
		NoUpdate:      os.Getenv("AGORA_NO_UPDATE") == "1",
		PageDurationS: os.Getenv("AGORA_PAGE_DUREE_S"),
		PageIdleS:     os.Getenv("AGORA_PAGE_INACTIVITE_S"),
	}
}
