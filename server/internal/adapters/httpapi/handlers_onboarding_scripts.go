package httpapi

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleOnboardingBinary(w http.ResponseWriter, r *http.Request) {
	version := r.PathValue("version")
	target := r.PathValue("target")

	unknownErr := domain.NotFound(
		apiv3.CodeUnknownBinary,
		fmt.Sprintf("No published binary for %s in version %s.", target, version),
		"Read GET /api/v3/onboarding/agora/versions.",
	)

	if !onboardingAllowedTargets[target] || !onboardingVersionRe.MatchString(version) {
		WriteError(w, r, rt.deps.Logger, unknownErr)
		return
	}
	if strings.TrimSpace(rt.deps.BinariesDir) == "" {
		WriteError(w, r, rt.deps.Logger, unknownErr)
		return
	}

	versionDir := filepath.Join(rt.deps.BinariesDir, version)
	m, err := readOnboardingManifestFromDir(versionDir)
	if err != nil || m == nil || m.Version != version {
		WriteError(w, r, rt.deps.Logger, unknownErr)
		return
	}
	entry, ok := m.Targets[target]
	if !ok {
		WriteError(w, r, rt.deps.Logger, unknownErr)
		return
	}

	rt.serveOnboardingBinaryFile(w, r, versionDir, version, target, entry)
}

func (rt *Router) handleOnboardingDownloadByFilename(w http.ResponseWriter, r *http.Request) {
	filename := r.PathValue("filename")
	unknownErr := domain.NotFound(
		apiv3.CodeUnknownBinary,
		fmt.Sprintf("No published binary matches %q.", filename),
		"Read GET /api/v3/onboarding/agora/versions.",
	)

	m, err := readOnboardingManifestFromDir(rt.deps.BinariesDir)
	if err != nil || m == nil {
		WriteError(w, r, rt.deps.Logger, unknownErr)
		return
	}
	for targetName, entry := range m.Targets {
		if entry.File == filename {
			versionDir := filepath.Join(rt.deps.BinariesDir, m.Version)
			rt.serveOnboardingBinaryFile(w, r, versionDir, m.Version, targetName, entry)
			return
		}
	}
	WriteError(w, r, rt.deps.Logger, unknownErr)
}

func (rt *Router) serveOnboardingBinaryFile(w http.ResponseWriter, r *http.Request, versionDir, version, target string, entry onboardingTarget) {
	fullPath := filepath.Join(versionDir, entry.File)
	f, err := os.Open(fullPath)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusServiceUnavailable,
			apiv3.CodeCorruptBinary,
			fmt.Sprintf("The binary %s %s does not match its manifest.", target, version),
			"Republish this version with the release publisher tool.",
		))
		return
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil || info.IsDir() || info.Size() != entry.Size {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusServiceUnavailable,
			apiv3.CodeCorruptBinary,
			fmt.Sprintf("The binary %s %s does not match its manifest.", target, version),
			"Republish this version with the release publisher tool.",
		))
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", entry.File))
	w.Header().Set("X-Agora-Sha256", entry.SHA256)
	http.ServeContent(w, r, entry.File, info.ModTime(), f)
}

func renderUnixInstallerScript(base string, m *onboardingManifest) string {
	if m == nil {
		return fmt.Sprintf("#!/bin/sh\necho \"odea: no client version is published on %s.\" >&2\nexit 1\n", base)
	}
	keys := make([]string, 0, len(m.Targets))
	for k := range m.Targets {
		if !strings.HasPrefix(k, "windows-") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var cases []string
	for _, k := range keys {
		cases = append(cases, fmt.Sprintf("  %s) sha='%s' ;;", k, m.Targets[k].SHA256))
	}
	return fmt.Sprintf(`#!/bin/sh
# Odea host client bootstrap script. No secrets in the URL: pass the
# installation code as a script argument (sh -s -- <code>).
set -eu
URL='%s'
VERSION='%s'
code="${1:-}"
case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) echo "odea: unsupported OS: $(uname -s)" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "odea: unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac
target="$os-$arch"
case "$target" in
%s
  *) echo "odea: no $VERSION binary published for $target" >&2; exit 1 ;;
esac
umask 077
dest="$HOME/.odea/bin"
mkdir -p "$dest"
chmod 700 "$HOME/.odea"
tmp="$dest/odea.download"
trap 'rm -f "$tmp"' EXIT
curl -fsS "$URL/api/v3/onboarding/agora/$VERSION/$target" -o "$tmp"
if command -v sha256sum >/dev/null 2>&1; then
  got=$(sha256sum "$tmp" | cut -d' ' -f1)
else
  got=$(shasum -a 256 "$tmp" | cut -d' ' -f1)
fi
if [ "$got" != "$sha" ]; then
  echo "odea: unexpected digest for $target $VERSION, refusing binary" >&2
  exit 1
fi
chmod 755 "$tmp"
if [ -f "$dest/odea" ]; then mv -f "$dest/odea" "$dest/odea.previous"; fi
mv -f "$tmp" "$dest/odea"
trap - EXIT
if [ -n "$code" ]; then
  set -- --url "$URL" --code "$code"
else
  set -- --url "$URL"
fi
if (: </dev/tty) 2>/dev/null; then
  exec "$dest/odea" install "$@" </dev/tty
fi
exec "$dest/odea" install "$@"
`, base, m.Version, strings.Join(cases, "\n"))
}

func renderWindowsInstallerScript(base string, m *onboardingManifest) string {
	if m == nil {
		return fmt.Sprintf("Write-Error \"odea: no client version is published on %s.\"\nexit 1\n", base)
	}
	keys := make([]string, 0, len(m.Targets))
	for k := range m.Targets {
		if strings.HasPrefix(k, "windows-") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var entries []string
	for _, k := range keys {
		entries = append(entries, fmt.Sprintf("  '%s' = '%s'", k, m.Targets[k].SHA256))
	}
	return fmt.Sprintf(`# Odea host client bootstrap script for Windows.
param([string]$Code = '')
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$Url = '%s'
$Version = '%s'
$Digests = @{
%s
}
switch ($env:PROCESSOR_ARCHITECTURE) {
  'AMD64' { $Target = 'windows-amd64' }
  'ARM64' { $Target = 'windows-arm64' }
  default { throw "odea: unsupported architecture: $env:PROCESSOR_ARCHITECTURE" }
}
if (-not $Digests.ContainsKey($Target)) { throw "odea: no $Version binary published for $Target" }
$Dest = Join-Path $env:USERPROFILE '.odea\bin'
New-Item -ItemType Directory -Force -Path $Dest | Out-Null
$Tmp = Join-Path $Dest 'odea.download'
$Exe = Join-Path $Dest 'odea.exe'
Invoke-WebRequest -UseBasicParsing -Uri "$Url/api/v3/onboarding/agora/$Version/$Target" -OutFile $Tmp
$Got = (Get-FileHash -Algorithm SHA256 -Path $Tmp).Hash.ToLower()
if ($Got -ne $Digests[$Target]) {
  Remove-Item -Force $Tmp
  throw "odea: unexpected digest for $Target $Version, refusing binary"
}
if (Test-Path $Exe) { Move-Item -Force $Exe (Join-Path $Dest 'odea.exe.previous') }
Move-Item -Force $Tmp $Exe
if ($Code) { & $Exe install --url $Url --code $Code } else { & $Exe install --url $Url }
`, base, m.Version, strings.Join(entries, "\n"))
}
