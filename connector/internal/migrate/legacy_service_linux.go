//go:build linux

package migrate

import (
	"agora/connector/internal/config"
	"agora/connector/internal/machine"
)

// DisableLegacyServiceDetached disables the pre-0.4.0 `agora.service` unit and
// asks systemd (`--no-block`) to stop it cleanly. Using `systemctl --user stop
// --no-block` lets systemd itself terminate the legacy unit outside our cgroup
// without triggering `Restart=always` (unlike a forked `sleep 1; systemctl ...`
// child, which systemd's default `KillMode=control-group` kills on exit).
func DisableLegacyServiceDetached(_ string) error {
	if config.Read().NoSystemctl {
		return nil
	}
	_, _ = machine.Systemctl("disable", "agora.service")
	_, err := machine.Systemctl("stop", "--no-block", "agora.service")
	return err
}
