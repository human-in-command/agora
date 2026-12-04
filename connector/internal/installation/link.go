package installation

import "agora/connector/internal/contract"

// Pointer 3 (PATH): a single implementation, in `machine`
// (`contract.Pointer`, `m.InstallPathPointer()`). Before, it was
// `lien_unix.go`/`lien_windows.go`, outside any interface. `m`: the machine,
// injected.

// LinkLocation: where pointer 3 lives, for `agora etat`.
func LinkLocation(m contract.Machine) string { return m.PointerPath().Location() }

// SetLink: the binary on the PATH.
func SetLink(m contract.Machine, binary string) (string, error) {
	return m.PointerPath().Install(binary)
}

// RemoveLink: the binary removed from the PATH.
func RemoveLink(m contract.Machine, binary string) (string, error) {
	return m.PointerPath().Remove(binary)
}

// VerifyLink: "" if the binary is on the PATH.
func VerifyLink(m contract.Machine, binary string) string {
	return m.PointerPath().Verify(binary)
}
