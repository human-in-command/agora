//go:build windows

package machine

// Pointer 3 on Windows: no link, the `%USERPROFILE%\.agora\bin` folder added
// to the user's Path (HKCU\Environment, value "Path", without
// administrator), then WM_SETTINGCHANGE broadcast so that Explorer, and the
// terminals opened afterwards, see it. Terminals already open keep their
// Path. Merged into `contract.Pointer`: before,
// `installation.SetLink`/`RemoveLink`/`VerifyLink` worked outside any
// interface.

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"agora/connector/internal/contract"
)

func (machineWindows) PointerPath() contract.Pointer { return windowsLink{} }

type windowsLink struct{}

const environmentKey = `Environment`

// Location: where pointer 3 lives, for `agora etat`.
func (windowsLink) Location() string { return `Path utilisateur, HKCU\Environment` }

// readPath: the user's "Path" value and its type (REG_SZ or REG_EXPAND_SZ;
// missing: "", REG_EXPAND_SZ).
func readPath() (string, uint32, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, environmentKey, registry.QUERY_VALUE)
	if err != nil {
		return "", 0, err
	}
	defer k.Close()
	v, typ, err := k.GetStringValue("Path")
	if errors.Is(err, registry.ErrNotExist) {
		return "", registry.EXPAND_SZ, nil
	}
	return v, typ, err
}

func writePath(value string, typ uint32) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, environmentKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if typ == registry.SZ && !strings.Contains(value, "%") {
		return k.SetStringValue("Path", value)
	}
	return k.SetExpandStringValue("Path", value)
}

var (
	user32                 = windows.NewLazySystemDLL("user32.dll")
	procSendMessageTimeout = user32.NewProc("SendMessageTimeoutW")
)

// broadcast: WM_SETTINGCHANGE "Environment" to all windows (SMTO_ABORTIFHUNG,
// 5 s at most per window).
func broadcast() {
	const hwndBroadcast, wmSettingChange, smtoAbortIfHung = 0xFFFF, 0x001A, 0x0002
	name, err := windows.UTF16PtrFromString("Environment")
	if err != nil || procSendMessageTimeout.Find() != nil {
		return
	}
	var result uintptr
	_, _, _ = procSendMessageTimeout.Call(hwndBroadcast, wmSettingChange, 0, uintptr(unsafe.Pointer(name)),
		smtoAbortIfHung, 5000, uintptr(unsafe.Pointer(&result)))
}

// Install: the binary's folder added to the user Path. Returns the line.
func (windowsLink) Install(binary string) (string, error) {
	folder := filepath.Dir(binary)
	value, typ, err := readPath()
	if err != nil {
		return "", fmt.Errorf(`unreadable user Path (HKCU\Environment): %v`, err)
	}
	fresh, change := AddToPath(value, folder, PersonalFolder())
	if !change {
		return fmt.Sprintf("link: %s already in user Path", folder), nil
	}
	if err := writePath(fresh, typ); err != nil {
		return "", fmt.Errorf(`Path utilisateur non modifiable (HKCU\Environment) : %v`, err)
	}
	broadcast()
	return fmt.Sprintf("link: %s added to user Path (for terminals opened after install)", folder), nil
}

// Remove: the binary's folder removed from the user Path.
func (windowsLink) Remove(binary string) (string, error) {
	folder := filepath.Dir(binary)
	value, typ, err := readPath()
	if err != nil {
		return "", fmt.Errorf(`unreadable user Path (HKCU\Environment): %v`, err)
	}
	fresh, change := RemoveFromPath(value, folder, PersonalFolder())
	if !change {
		return "link: " + folder + " not in user Path, nothing to remove", nil
	}
	if err := writePath(fresh, typ); err != nil {
		return "", fmt.Errorf(`Path utilisateur non modifiable (HKCU\Environment) : %v`, err)
	}
	broadcast()
	return "link: " + folder + " removed from user Path", nil
}

// Verify: "" if the binary's folder is in the user Path.
func (windowsLink) Verify(binary string) string {
	folder := filepath.Dir(binary)
	value, _, err := readPath()
	if err != nil {
		return `unreadable user Path (HKCU\Environment)`
	}
	if !EntryPresent(value, folder, PersonalFolder()) {
		return folder + ` missing from user Path (HKCU\Environment)`
	}
	return ""
}
