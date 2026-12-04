//go:build windows

package machine

// Repository discovery on Windows: the pure logic of
// discovery_windows_pure.go plugged into the real disk (os.ReadDir, file
// attributes for reparse points, volume name) and into git. Past sessions
// are not used (Rules.Sessions false). The folder browser
// (`agora/host.fs.browse`) reads the same disk (readWindowsDir,
// windowsStat): windows.go.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// gitTimeout: validating a repository (about 28 ms measured on a Windows
// machine).
const gitTimeout = 10 * time.Second

// DiscoveryConf: WindowsDiscoveryConf on this machine.
func DiscoveryConf(conf *pyjson.Object) *contract.Rules {
	return WindowsDiscoveryConf(conf, WindowsEnv{Profile: PersonalFolder(), Drive: os.Getenv("SystemDrive"),
		Exists: IsDir, Cloud: onCloudVolume, Env: os.Getenv})
}

// onCloudVolume: does the volume of `chemin` bear a cloud drive name
// ("Google Drive"…)? Unreadable name: no.
func onCloudVolume(path string) bool {
	root, err := windows.UTF16PtrFromString(filepath.VolumeName(path) + `\`)
	if err != nil {
		return false
	}
	name := make([]uint16, windows.MAX_PATH+1)
	if windows.GetVolumeInformation(root, &name[0], uint32(len(name)), nil, nil, nil, nil, 0) != nil {
		return false
	}
	return CloudVolume(windows.UTF16ToString(name))
}

// UnderRoot: UnderWindowsRoot (without case, by components).
func UnderRoot(path string, roots []string) (string, bool) {
	return UnderWindowsRoot(path, roots)
}

// AllowedPath: a folder under an allowed root, of which no component under
// the root is excluded or a reparse point — WindowsAllowedPath on the real
// disk (the rule of the folder browser).
func AllowedPath(path string, r *contract.Rules) (string, bool) {
	return WindowsAllowedPath(path, r, PersonalFolder(), WindowsDisk{Read: readWindowsDir}, IsDir)
}

// ExcludedUnder: its Unix version — is a component of `reel` under `base` (its
// ancestor) excluded?
func ExcludedUnder(base, real string, r *contract.Rules) bool {
	if r == nil {
		r = &contract.Rules{}
	}
	profile := PersonalFolder()
	current := WindowsPath(base)
	real = WindowsPath(real)
	sep := func(r rune) bool { return r == '\\' }
	doneSet := len(strings.FieldsFunc(current, sep))
	parts := strings.FieldsFunc(real, sep)
	if len(parts) < doneSet {
		return true
	}
	for _, part := range parts[doneSet:] {
		current = joinWindows(current, part)
		if IsExcludedWindows(current, r, r.Hidden, profile) {
			return true
		}
	}
	return false
}

// FindRepositories: the paths of FindWindowsRepositories on this machine.
func FindRepositories(r *contract.Rules, journal func(string)) []string {
	var out []string
	for _, d := range FindWindowsRepositories(r, PersonalFolder(), localDisk(journal), journal) {
		out = append(out, d.Path)
	}
	return out
}

// Discover: DiscoverWindows on this machine; `sessionFolders` is not
// used (past sessions not ported on Windows).
func Discover(r *contract.Rules, sessionFolders []string, explicitList []Pair, journal func(string)) []Row {
	resolve := func(p string) (string, bool) {
		real := RealPath(Expand(p))
		if c := WindowsPath(real); c != "" {
			real = c
		}
		return real, IsDir(real)
	}
	return DiscoverWindows(r, PersonalFolder(), localDisk(journal), explicitList, resolve, journal)
}

// localDisk: the real disk, and git if it is in the PATH (otherwise each
// folder with `.git` counts, without validation or attachment, and the log
// says so).
func localDisk(journal func(string)) WindowsDisk {
	d := WindowsDisk{Read: readWindowsDir}
	if git, err := exec.LookPath("git"); err == nil {
		d.Git = func(folder string) (string, string, error) { return windowsRevParse(git, folder) }
	} else if journal != nil {
		journal("discovery: git not found in PATH, repositories not validated by git")
	}
	return d
}

func readWindowsDir(folder string) ([]WindowsEntry, error) {
	readList, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	out := make([]WindowsEntry, 0, len(readList))
	for _, e := range readList {
		x := WindowsEntry{Name: e.Name(), Folder: e.IsDir(), Reparse: e.Type()&os.ModeSymlink != 0}
		if info, err := e.Info(); err == nil {
			windowsAttributes(&x, info)
		}
		out = append(out, x)
	}
	return out, nil
}

// windowsStat: the entry of `chemin` itself, without following a reparse
// point (os.Lstat).
func windowsStat(path string) (WindowsEntry, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return WindowsEntry{}, err
	}
	x := WindowsEntry{Name: info.Name(), Folder: info.IsDir(), Reparse: info.Mode()&os.ModeSymlink != 0}
	windowsAttributes(&x, info)
	return x, nil
}

// windowsAttributes: folder and reparse point according to the file
// attributes, when readable (FILE_ATTRIBUTE_REPARSE_POINT also covers
// junctions, which the Go mode does not always say).
func windowsAttributes(x *WindowsEntry, info os.FileInfo) {
	if a, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		x.Folder = a.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
		x.Reparse = a.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
	}
}

// windowsRevParse: `git -C <folder> rev-parse --show-toplevel
// --git-common-dir`, the path as one argument, without a window.
func windowsRevParse(git, folder string) (string, string, error) {
	cmd, end := CommandWithTimeout(gitTimeout, git, WindowsGitArguments(folder)...)
	defer end()
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	output, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return "", "", errors.New(strings.TrimSpace(string(ee.Stderr)))
		}
		return "", "", err
	}
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(string(output)), "\r\n", "\n"), "\n")
	if len(lines) < 2 {
		return "", "", errors.New("unreadable output: " + strings.TrimSpace(string(output)))
	}
	return strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1]), nil
}
