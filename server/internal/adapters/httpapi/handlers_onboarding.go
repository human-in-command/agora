package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

const onboardingManifestFormat = 1

var (
	onboardingAllowedTargets = map[string]bool{
		"linux-amd64":   true,
		"linux-arm64":   true,
		"darwin-amd64":  true,
		"darwin-arm64":  true,
		"windows-amd64": true,
		"windows-arm64": true,
	}
	onboardingVersionRe = regexp.MustCompile(`^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}(-[0-9A-Za-z][0-9A-Za-z.]{0,30})?$`)
	onboardingSHA256Re  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	onboardingMachineRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	onboardingBaseURLRe = regexp.MustCompile(`^https?://[A-Za-z0-9.-]+(:[0-9]{1,5})?$`)
)

// onboardingManifest is the validated in-memory representation of a published
// connector release manifest read from disk.
type onboardingManifest struct {
	Format      int
	Version     string
	PublishedAt string
	KeyID       string
	PublicKey   string
	Machines    []string
	Targets     map[string]onboardingTarget
}

type onboardingTarget struct {
	File      string
	SHA256    string
	Size      int64
	Signature string
}

type errInvalidManifest struct {
	reason string
}

func (e errInvalidManifest) Error() string { return e.reason }

func (rt *Router) registerOnboardingRoutes() {
	rt.mux.HandleFunc("GET /api/v3/onboarding/agora/versions", rt.handleOnboardingVersions)
	// A connector's self-update never breaks (ADR 0001): the address and the
	// field names of connectors older than /api/v3. Nothing else of /v2 is served.
	rt.mux.HandleFunc("GET /v2/onboarding/agora/versions", rt.handleFormerOnboardingVersions)
	rt.mux.HandleFunc("GET /api/v3/onboarding/agora/downloads/{filename}", rt.handleOnboardingDownloadByFilename)
	rt.mux.HandleFunc("GET /api/v3/onboarding/agora/{version}/{target}", rt.handleOnboardingBinary)
	rt.mux.HandleFunc("GET /api/v3/installer", rt.handleInstallerScript)
}

func onboardingTargetFilenameWithPrefix(prefix, target string) string {
	if strings.HasPrefix(target, "windows-") {
		return prefix + target + ".exe"
	}
	return prefix + target
}

func onboardingBaseURL(r *http.Request) (string, error) {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if xfp := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); xfp != "" {
		if first, _, ok := strings.Cut(xfp, ","); ok {
			xfp = strings.TrimSpace(first)
		}
		if xfp == "http" || xfp == "https" {
			scheme = xfp
		}
	}
	host := strings.TrimSpace(r.Host)
	if xfh := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); xfh != "" {
		if first, _, ok := strings.Cut(xfh, ","); ok {
			xfh = strings.TrimSpace(first)
		}
		if xfh != "" {
			host = xfh
		}
	}
	base := strings.TrimRight(scheme+"://"+host, "/")
	if !onboardingBaseURLRe.MatchString(base) {
		return "", domain.NewRefusal(
			http.StatusBadRequest,
			apiv3.CodeUnreadableAddress,
			fmt.Sprintf("The instance address (%q) cannot be used in a script.", base),
			"Reach Odea by its hostname or IP address, e.g. https://odea.example.com or http://localhost:7820.",
		)
	}
	return base, nil
}

func readOnboardingManifestFromDir(dir string) (*onboardingManifest, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, nil
	}
	for _, name := range []string{"manifeste.json", "manifest.json"} {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, errInvalidManifest{reason: fmt.Sprintf("%s unreadable", name)}
		}
		if info.IsDir() {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, errInvalidManifest{reason: fmt.Sprintf("%s unreadable", name)}
		}
		return parseAndValidateManifest(raw)
	}
	return nil, nil
}

func parseAndValidateManifest(raw []byte) (*onboardingManifest, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return nil, errInvalidManifest{reason: "manifest JSON is unreadable"}
	}

	formatVal, ok := asInt64(doc["format"])
	if !ok || formatVal != onboardingManifestFormat {
		return nil, errInvalidManifest{reason: fmt.Sprintf("format %d expected", onboardingManifestFormat)}
	}

	version, _ := doc["version"].(string)
	if !onboardingVersionRe.MatchString(version) {
		return nil, errInvalidManifest{reason: fmt.Sprintf("invalid version %q", version)}
	}

	publishedAt := firstString(doc, "published_at", "publie_le")
	keyID := firstString(doc, "key_id", "cle")
	if publishedAt == "" || keyID == "" {
		return nil, errInvalidManifest{reason: "published_at and key_id are required"}
	}

	var publicKey string
	if rawPK, exists := firstPresent(doc, "public_key", "cle_publique"); exists && rawPK != nil {
		pkStr, ok := rawPK.(string)
		pkStr = strings.TrimSpace(pkStr)
		if !ok || pkStr == "" {
			return nil, errInvalidManifest{reason: "public_key must be non-empty base64"}
		}
		decoded, err := base64.StdEncoding.DecodeString(pkStr)
		if err != nil {
			return nil, errInvalidManifest{reason: "public_key is invalid base64"}
		}
		if len(decoded) != 32 {
			return nil, errInvalidManifest{reason: "public_key must decode to 32 bytes"}
		}
		publicKey = pkStr
	}

	var machines []string
	if rawMachines, exists := doc["machines"]; exists && rawMachines != nil {
		list, ok := rawMachines.([]any)
		if !ok || len(list) == 0 {
			return nil, errInvalidManifest{reason: "machines must be a non-empty list of machine names"}
		}
		machines = make([]string, 0, len(list))
		for _, item := range list {
			name, ok := item.(string)
			if !ok || !onboardingMachineRe.MatchString(name) {
				return nil, errInvalidManifest{reason: "machines must contain valid machine names"}
			}
			machines = append(machines, name)
		}
	}

	rawTargetsVal, _ := firstPresent(doc, "targets", "cibles")
	rawTargets, ok := rawTargetsVal.(map[string]any)
	if !ok || len(rawTargets) == 0 {
		return nil, errInvalidManifest{reason: "targets must contain at least one entry"}
	}

	targets := make(map[string]onboardingTarget, len(rawTargets))
	for targetName, rawEntry := range rawTargets {
		if !onboardingAllowedTargets[targetName] {
			return nil, errInvalidManifest{reason: fmt.Sprintf("unknown target %q", targetName)}
		}
		entry, ok := rawEntry.(map[string]any)
		if !ok {
			return nil, errInvalidManifest{reason: fmt.Sprintf("target %s must be an object", targetName)}
		}
		fileName := firstString(entry, "file", "fichier")
		sha := firstString(entry, "sha256")
		sig := firstString(entry, "signature")
		sizeVal, sizeOK := asInt64(firstValue(entry, "size", "taille"))
		if (fileName != onboardingTargetFilenameWithPrefix("odea-", targetName) && fileName != onboardingTargetFilenameWithPrefix("agora-", targetName)) ||
			!onboardingSHA256Re.MatchString(sha) ||
			!sizeOK || sizeVal <= 0 ||
			sig == "" {
			return nil, errInvalidManifest{reason: fmt.Sprintf("target %s requires valid file, sha256, size, and signature", targetName)}
		}
		targets[targetName] = onboardingTarget{
			File:      fileName,
			SHA256:    sha,
			Size:      sizeVal,
			Signature: sig,
		}
	}

	return &onboardingManifest{
		Format:      int(formatVal),
		Version:     version,
		PublishedAt: publishedAt,
		KeyID:       keyID,
		PublicKey:   publicKey,
		Machines:    machines,
		Targets:     targets,
	}, nil
}

func firstPresent(m map[string]any, keys ...string) (any, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v, true
		}
	}
	return nil, false
}

func firstValue(m map[string]any, keys ...string) any {
	v, _ := firstPresent(m, keys...)
	return v
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func asInt64(v any) (int64, bool) {
	f, ok := v.(float64)
	if !ok {
		return 0, false
	}
	i := int64(f)
	if float64(i) != f {
		return 0, false
	}
	return i, true
}

func (rt *Router) currentOnboardingManifest() (*onboardingManifest, error) {
	m, err := readOnboardingManifestFromDir(rt.deps.BinariesDir)
	if err != nil {
		return nil, domain.NewRefusal(
			http.StatusServiceUnavailable,
			apiv3.CodeInvalidManifest,
			fmt.Sprintf("The published manifest is invalid: %s.", err.Error()),
			"Republish the connector binaries with the release publisher tool.",
		)
	}
	return m, nil
}

// publishedManifest returns the published manifest and the base address of the
// request, or writes the refusal and returns false.
func (rt *Router) publishedManifest(w http.ResponseWriter, r *http.Request) (*onboardingManifest, string, bool) {
	m, err := rt.currentOnboardingManifest()
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return nil, "", false
	}
	if m == nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(
			apiv3.CodeNoVersion,
			"No host client version is published.",
			"Publish connector binaries and configure ODEA_BINARIES_DIR.",
		))
		return nil, "", false
	}
	base, err := onboardingBaseURL(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return nil, "", false
	}
	return m, base, true
}

func onboardingBinaryURL(base, version, target string) string {
	return fmt.Sprintf("%s/api/v3/onboarding/agora/%s/%s", base, version, target)
}

// otherMachines stands for the machines a version is published for first, in the
// manifest of a reader that is not one of them. It is no machine name a release
// can be published for (onboardingMachineRe): a connector of any version reads
// that this one is not for it yet, and waits.
const otherMachines = "other machines"

// manifestMachines returns the `machines` field of the manifest as this reader
// sees it: nothing when the version is open to every machine, its own name when
// it is one of the first machines, otherMachines for everyone else. A token that
// is not accepted never refuses the manifest: it is a connector's way back.
func (rt *Router) manifestMachines(r *http.Request, m *onboardingManifest) []string {
	if len(m.Machines) == 0 {
		return nil
	}
	if rt.deps.Auth != nil {
		actor, err := rt.deps.Auth.ResolveActor(r.Context(), extractCredentials(r))
		if err == nil && actor.MachineName != "" && slices.Contains(m.Machines, actor.MachineName) {
			return []string{actor.MachineName}
		}
	}
	return []string{otherMachines}
}

func (rt *Router) handleOnboardingVersions(w http.ResponseWriter, r *http.Request) {
	m, base, ok := rt.publishedManifest(w, r)
	if !ok {
		return
	}
	targets := make(map[string]any, len(m.Targets))
	for targetName, t := range m.Targets {
		targets[targetName] = map[string]any{
			"url":       onboardingBinaryURL(base, m.Version, targetName),
			"sha256":    t.SHA256,
			"size":      t.Size,
			"signature": t.Signature,
		}
	}

	resp := map[string]any{
		"format":       m.Format,
		"version":      m.Version,
		"published_at": m.PublishedAt,
		"key_id":       m.KeyID,
		"targets":      targets,
	}
	if m.PublicKey != "" {
		resp["public_key"] = m.PublicKey
	}
	if machines := rt.manifestMachines(r, m); len(machines) > 0 {
		resp["machines"] = machines
	}
	WriteJSON(w, http.StatusOK, resp)
}

// handleFormerOnboardingVersions serves the same manifest to a connector older
// than /api/v3, under the field names it reads. The signature, the digest and
// the binary are the same: the connector checks them as for any update.
func (rt *Router) handleFormerOnboardingVersions(w http.ResponseWriter, r *http.Request) {
	m, base, ok := rt.publishedManifest(w, r)
	if !ok {
		return
	}
	targets := make(map[string]any, len(m.Targets))
	for targetName, t := range m.Targets {
		targets[targetName] = map[string]any{
			"url":       onboardingBinaryURL(base, m.Version, targetName),
			"sha256":    t.SHA256,
			"taille":    t.Size,
			"signature": t.Signature,
		}
	}
	resp := map[string]any{
		"format":    m.Format,
		"version":   m.Version,
		"publie_le": m.PublishedAt,
		"cle":       m.KeyID,
		"cibles":    targets,
	}
	if machines := rt.manifestMachines(r, m); len(machines) > 0 {
		resp["machines"] = machines
	}
	WriteJSON(w, http.StatusOK, resp)
}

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
	defer f.Close()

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

func (rt *Router) handleInstallerScript(w http.ResponseWriter, r *http.Request) {
	osParam := strings.TrimSpace(r.URL.Query().Get("os"))
	if osParam == "" {
		osParam = "unix"
	}
	if osParam != "unix" && osParam != "windows" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Unsupported installer target OS.",
			"Use os=unix or os=windows.",
			apiv3.FieldProblem{Name: "os", Problem: "must be unix or windows"},
		))
		return
	}
	base, err := onboardingBaseURL(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	m, _ := readOnboardingManifestFromDir(rt.deps.BinariesDir)
	var script string
	if osParam == "windows" {
		script = renderWindowsInstallerScript(base, m)
	} else {
		script = renderUnixInstallerScript(base, m)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(script))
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
