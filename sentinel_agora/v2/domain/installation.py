"""Installing a host with the Go client: the pure rules, without database or
network.

Two subjects:

**The installation code** (design §7.1, §7.4). The user creates it in their web
interface ("Install this machine" button); it is already approved, since the
user is signed in. 8 characters taken from `ALPHABET` (unambiguous digits and
capitals: no 0/O, 1/I/L, or U), shown as `K7QM-2XPA`; on input, dash, spaces and
case do not matter. The database keeps only its sha-256 hash. It lasts
`installation_ttl_s` (10 min), serves ONCE (exchanged for a token), and is
refused when expired or reused. 30^8 ≈ 6.6·10^11 codes: over 10 minutes, no
brute-force attempt on the LAN has a useful chance; each failure is logged like
those of `/v2/enroll`.

**Publishing the binary** (§8, §9). One manifest per version, written by
`tools/agora-publier` into the folder of published binaries (`poste.publies`);
each target carries its size, sha256 and an ed25519 signature of
`message_signe(version, target, sha256)`: the signature binds version, target
and hash (a signed binary cannot pass itself off as another version or system).
The binary verifies with its embedded public key; the server verifies nothing
(it has no private key, and the HTTP channel is not trusted: the host
verifies).
"""

from __future__ import annotations

import hashlib
import re
import secrets
from datetime import datetime
from typing import Any, Mapping, Optional

# -- the installation code ----------------------------------------------------------------

ALPHABET = "23456789ABCDEFGHJKMNPQRSTVWXYZ"
CODE_LEN = 8

# Refusals of an exchange (error codes of `POST /v2/enroll/installation`).
UNKNOWN, EXPIRE, USED = "code_inconnu", "code_expire", "code_utilise"
MALFORMED = "code_mal_forme"  # beyond the shape: why the input is not a code


def new_code() -> str:
    return "".join(secrets.choice(ALPHABET) for _ in range(CODE_LEN))


def show(code: str) -> str:
    """`K7QM2XPA` -> `K7QM-2XPA`."""
    return f"{code[:4]}-{code[4:]}"


def canonical(raw: Optional[str]) -> Optional[str]:
    """`k7qm-2xpa`, `K7QM 2XPA`, `K7QM2XPA` -> `K7QM2XPA`; None if it is not a
    code (length, character outside the alphabet)."""
    code = "".join(ch for ch in (raw or "") if ch not in "- ").upper()
    if len(code) != CODE_LEN or any(ch not in ALPHABET for ch in code):
        return None
    return code


def default_code(raw: Optional[str]) -> Optional[str]:
    """Why `brut` is not a code, in words (« caractère « ~ » », « 7 caractères
    au lieu de 8 », « vide »), or None if it is one. The refusal then says "code
    malformed" rather than "unknown" (found in beta testing: a trailing `~`
    from a paste)."""
    code = "".join(ch for ch in (raw or "") if ch not in "- \t\r\n").upper()
    if not code:
        return "empty"
    for ch in code:
        if ch not in ALPHABET:
            return f"character '{ch}'"
    if len(code) != CODE_LEN:
        return f"{len(code)} characters instead of {CODE_LEN}"
    return None


def state_name(linked: Optional[str], active_token_row: bool) -> str:
    """What becomes of a name when a code is exchanged: `liee` (linked: the code
    reinstalls this machine, "Reinstall" in the interface), `existe` (exists: a
    machine of this name has an active token: `machine_existe` refusal at
    exchange, the host offers "Replace machine X", approved in the interface),
    `libre` (free) otherwise."""
    if linked:
        return "liee"
    return "existe" if active_token_row else "libre"


def digest(code: str) -> str:
    """The hash kept in the database, of an already normalized code."""
    return hashlib.sha256(code.encode()).hexdigest()


def refus(used_at: Optional[str], expire_le: datetime, right_now: datetime) -> Optional[str]:
    """Why this code cannot be exchanged, or None. Order: used first (a served
    code stays so, even if expired afterwards), then expired (from the first
    instant of `expire_le`, like `enrollment.is_expired`)."""
    if used_at:
        return USED
    if right_now >= expire_le:
        return EXPIRE
    return None


# -- the commands displayed by the interface -------------------------------------------------

def commands(base: str, code: str) -> dict:
    """The two lines to paste (§7.1): the code is passed as an ARGUMENT of the
    script, never in the URL (no access log sees it)."""
    c = show(code)
    return {
        "unix": f"curl -fsS {base}/v2/installer | sh -s -- {c}",
        "windows": (f"& ([scriptblock]::Create((irm {base}/v2/installer?os=windows))) {c}"),
    }


# -- publication --------------------------------------------------------------------------

SYSTEMS = ("linux", "darwin", "windows")
ARCHITECTURES = ("amd64", "arm64")
TARGETS = tuple(f"{s}-{a}" for s in SYSTEMS for a in ARCHITECTURES)
# A version: 1.2.3, possibly followed by a suffix (1.2.3-rc.1). Neither "/" nor
# ".." possible: it serves as a folder name. `\Z` and not `$`: `$` allows a
# trailing newline.
RE_VERSION = re.compile(r"^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}(-[0-9A-Za-z][0-9A-Za-z.]{0,30})?\Z")
RE_SHA256 = re.compile(r"^[0-9a-f]{64}\Z")
RE_MACHINE = re.compile(r"^[a-z0-9][a-z0-9-]{0,62}\Z")
SIGNED_HEADER = "agora-poste"
MANIFEST_FORMAT = 1
MANIFEST = "manifeste.json"


def file_of(cible: str) -> str:
    """The name of a target's binary, as the CI produces it and as it is stored:
    `agora-linux-amd64`, `agora-windows-arm64.exe`."""
    return f"agora-{cible}" + (".exe" if cible.startswith("windows-") else "")


def signed_message(version: str, cible: str, sha256: str) -> bytes:
    """The bytes signed with ed25519 for a target: four lines, each ended by
    "\\n", in UTF-8:

        agora-poste
        <version>
        <target>
        <sha256 in lowercase hexadecimal>

    The Go binary rebuilds exactly these bytes to verify."""
    return f"{SIGNED_HEADER}\n{version}\n{cible}\n{sha256}\n".encode("utf-8")


def key_id(public_key: bytes) -> str:
    """The short identifier of a raw ed25519 public key (32 bytes): the first 16
    hexadecimal characters of its sha256. The manifest carries it, the binary
    chooses the embedded key that matches. Called by `tools/agora-publier`
    (outside the package: do not think it is dead code)."""
    return hashlib.sha256(public_key).hexdigest()[:16]


class InvalidManifest(ValueError):
    pass


def validate_manifest(m: Any) -> dict:
    """Checks the shape of a manifest read from disk; returns it, or raises
    `ManifesteInvalide` (one line). Shape:

        {format: 1, version, publie_le, machines?: [nom],
         cle: <id_cle>, cibles: {<cible>: {fichier, sha256, taille, signature}}}
    """
    if not isinstance(m, dict) or m.get("format") != MANIFEST_FORMAT:
        raise InvalidManifest(f"format {MANIFEST_FORMAT} expected")
    if not isinstance(m.get("version"), str) or not RE_VERSION.match(m["version"]):
        raise InvalidManifest(f"unreadable version: {m.get('version')!r}")
    if not isinstance(m.get("publie_le"), str) or not isinstance(m.get("cle"), str):
        raise InvalidManifest("publie_le and cle are required")
    public_key_text = m.get("cle_publique")
    if public_key_text is not None:
        if not isinstance(public_key_text, str) or not public_key_text.strip():
            raise InvalidManifest("cle_publique: non-empty base64 expected")
        try:
            import base64
            if len(base64.b64decode(public_key_text.strip(), validate=True)) != 32:
                raise InvalidManifest("cle_publique: 32 bytes expected")
        except InvalidManifest:
            raise
        except Exception:
            raise InvalidManifest("cle_publique: invalid base64") from None
    machines = m.get("machines")
    if machines is not None and (not isinstance(machines, list) or not machines or not all(
            isinstance(x, str) and RE_MACHINE.match(x) for x in machines)):
        raise InvalidManifest("machines: expected a list of machine names, or omitted")
    cibles = m.get("cibles")
    if not isinstance(cibles, dict) or not cibles:
        raise InvalidManifest("cibles: at least one required")
    for cible, c in cibles.items():
        if cible not in TARGETS:
            raise InvalidManifest(f"unknown target: {cible!r}")
        if not isinstance(c, dict) or c.get("fichier") != file_of(cible) \
                or not isinstance(c.get("sha256"), str) or not RE_SHA256.match(c["sha256"]) \
                or isinstance(c.get("taille"), bool) or not isinstance(c.get("taille"), int) \
                or c["taille"] <= 0 or not isinstance(c.get("signature"), str) \
                or not c["signature"]:
            raise InvalidManifest(f"target {cible}: requires fichier, sha256, taille, signature")
    return m


def served_manifest(m: Mapping[str, Any], base: str) -> dict:
    """The manifest as `GET /v2/onboarding/agora/versions` returns it: the file
    name (a storage detail) gives way to the binary's URL."""
    out = {k: v for k, v in m.items() if k != "cibles"}
    out["cibles"] = {
        cible: {"url": f"{base}/v2/onboarding/agora/{m['version']}/{cible}",
                "sha256": c["sha256"], "taille": c["taille"], "signature": c["signature"]}
        for cible, c in m["cibles"].items()}
    return out


# -- the bootstrap script -----------------------------------------------------------------

RE_BASE = re.compile(r"^https?://[A-Za-z0-9.-]+(:[0-9]{1,5})?\Z")


def _unix_case(m: Mapping[str, Any]) -> str:
    return "\n".join(f"  {cible}) sha='{c['sha256']}' ;;"
                     for cible, c in m["cibles"].items() if not cible.startswith("windows-"))


def script_unix(base: str, m: Optional[Mapping[str, Any]]) -> str:
    """The Linux and macOS bootstrap script (`curl … | sh -s -- <code>`). No
    secret; the hashes of the current version are written into it. Without a
    published version, a script that says so and exits with an error. `base` is
    already checked (`RE_BASE`): it goes into the script between single
    quotes."""
    if m is None:
        return (f"#!/bin/sh\necho \"agora: no client version is published on "
                f"{base}.\" >&2\nexit 1\n")
    return f"""#!/bin/sh
# Agora host connector bootstrap. No secrets in the URL: pass the
# installation code as a script argument (sh -s -- <code>).
# Downloads this machine's binary into ~/.agora/bin/, verifies its
# sha256 digest, then hands off to: agora installer.
set -eu
URL='{base}'
VERSION='{m["version"]}'
code="${{1:-}}"
case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) echo "agora: unsupported OS: $(uname -s)" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "agora: unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac
target="$os-$arch"
case "$target" in
{_unix_case(m)}
  *) echo "agora: no $VERSION binary published for $target" >&2; exit 1 ;;
esac
umask 077
dest="$HOME/.agora/bin"
mkdir -p "$dest"
chmod 700 "$HOME/.agora"
tmp="$dest/agora.download"
trap 'rm -f "$tmp"' EXIT
curl -fsS "$URL/v2/onboarding/agora/$VERSION/$target" -o "$tmp"
if command -v sha256sum >/dev/null 2>&1; then
  got=$(sha256sum "$tmp" | cut -d' ' -f1)
else
  got=$(shasum -a 256 "$tmp" | cut -d' ' -f1)
fi
if [ "$got" != "$sha" ]; then
  echo "agora: unexpected digest for $target $VERSION, refusing binary" >&2
  exit 1
fi
chmod 755 "$tmp"
if [ -f "$dest/agora" ]; then mv -f "$dest/agora" "$dest/agora.precedent"; fi
mv -f "$tmp" "$dest/agora"
trap - EXIT
if [ -n "$code" ]; then
  set -- --url "$URL" --code "$code"
else
  set -- --url "$URL"
fi
# When invoked via `curl | sh`, stdin is the script pipe: the binary
# could not prompt the user (and never opens a tty itself). Restore
# /dev/tty when available so interactive setup can run.
if (: </dev/tty) 2>/dev/null; then
  exec "$dest/agora" installer "$@" </dev/tty
fi
exec "$dest/agora" installer "$@"
"""


def script_windows(base: str, m: Optional[Mapping[str, Any]]) -> str:
    """The Windows bootstrap script (PowerShell, `irm … | scriptblock`), same
    flow as `script_unix`. Not battle-tested: no Windows host available."""
    if m is None:
        return (f"Write-Error \"agora: no client version is published on {base}.\"\nexit 1\n")
    case = "\n".join(f"  '{cible}' = '{c['sha256']}'"
                    for cible, c in m["cibles"].items() if cible.startswith("windows-"))
    return f"""# Agora host connector bootstrap for Windows. No secrets in the URL:
# pass the installation code as a script argument.
param([string]$Code = '')
$ErrorActionPreference = 'Stop'
# Disabling the progress bar lets PowerShell 5.1 download at full speed.
$ProgressPreference = 'SilentlyContinue'
$Url = '{base}'
$Version = '{m["version"]}'
$Digests = @{{
{case}
}}
switch ($env:PROCESSOR_ARCHITECTURE) {{
  'AMD64' {{ $Target = 'windows-amd64' }}
  'ARM64' {{ $Target = 'windows-arm64' }}
  default {{ throw "agora: unsupported architecture: $env:PROCESSOR_ARCHITECTURE" }}
}}
if (-not $Digests.ContainsKey($Target)) {{ throw "agora: no $Version binary published for $Target" }}
$Dest = Join-Path $env:USERPROFILE '.agora\\bin'
New-Item -ItemType Directory -Force -Path $Dest | Out-Null
$Tmp = Join-Path $Dest 'agora.download'
$Exe = Join-Path $Dest 'agora.exe'
Invoke-WebRequest -UseBasicParsing -Uri "$Url/v2/onboarding/agora/$Version/$Target" -OutFile $Tmp
$Got = (Get-FileHash -Algorithm SHA256 -Path $Tmp).Hash.ToLower()
if ($Got -ne $Digests[$Target]) {{
  Remove-Item -Force $Tmp
  throw "agora: unexpected digest for $Target $Version, refusing binary"
}}
if (Test-Path $Exe) {{ Move-Item -Force $Exe (Join-Path $Dest 'agora.exe.precedent') }}
Move-Item -Force $Tmp $Exe
if ($Code) {{ & $Exe installer --url $Url --code $Code }} else {{ & $Exe installer --url $Url }}
"""
