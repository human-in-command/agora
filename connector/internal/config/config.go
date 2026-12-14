// Package config reads the `ODEA_*` environment variables of the machine,
// in a single place (before, `os.Getenv` read them in about ten files). It
// is a leaf package (stdlib only): `machine`, `installation`, `connector`,
// `shim`, `tools/*` and `cmd/odea` can all import it without a cycle.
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
	URL           string // ODEA_URL: the address of Odea
	MachineConfig string // ODEA_POSTE_CONFIG: path of config.json
	TokenFile     string // ODEA_TOKEN_FILE: path of the token
	Socket        string // ODEA_SOCKET: the local socket of the service
	BinDir        string // ODEA_BIN_DIR: the folder of pointer 3 (PATH)
	Browser       string // ODEA_NAVIGATEUR: "aucun" to turn off automatic opening
	QuietOutageS  string // ODEA_QUIET_OUTAGE_S: silence after an outage, in s
	NoSystemctl   bool   // ODEA_SANS_SYSTEMCTL=1: no service manager is called
	NoDocker      bool   // ODEA_SANS_DOCKER=1: detection does not look for Docker mounts
	NoStartup     bool   // ODEA_SANS_DEMARRAGE=1: trials, the hook shim never starts the service
	NoUpdate      bool   // ODEA_NO_UPDATE=1: autonomous update is turned off
	// PageDurationS: ODEA_PAGE_DUREE_S (trials) — raw, the page parses it (it
	// is read here, not by `installation.envDuration`).
	PageDurationS string
}

// Read: the current environment configuration.
func Read() Config {
	return Config{
		URL:           os.Getenv("ODEA_URL"),
		MachineConfig: os.Getenv("ODEA_POSTE_CONFIG"),
		TokenFile:     os.Getenv("ODEA_TOKEN_FILE"),
		Socket:        os.Getenv("ODEA_SOCKET"),
		BinDir:        os.Getenv("ODEA_BIN_DIR"),
		Browser:       os.Getenv("ODEA_NAVIGATEUR"),
		QuietOutageS:  strings.TrimSpace(os.Getenv("ODEA_QUIET_OUTAGE_S")),
		NoSystemctl:   os.Getenv("ODEA_SANS_SYSTEMCTL") == "1",
		NoDocker:      os.Getenv("ODEA_SANS_DOCKER") == "1",
		NoStartup:     os.Getenv("ODEA_SANS_DEMARRAGE") == "1",
		NoUpdate:      os.Getenv("ODEA_NO_UPDATE") == "1",
		PageDurationS: os.Getenv("ODEA_PAGE_DUREE_S"),
	}
}
