#!/usr/bin/env python3
"""leak_gate.py: prevent secrets, private data, or unwanted binaries from leaving this repository.

    python3 tools/leak_gate.py check [--rev REV | --range A..B] [--ci] [--terms FILE]
    python3 tools/leak_gate.py pre-push [REMOTE [URL]]
    python3 tools/leak_gate.py commit-msg FILE [--ci] [--terms FILE]
    python3 tools/leak_gate.py install-hook [--force]

Checks every blob added or modified by pushed commits (plus commit author, committer, and message),
a full tree (`check --rev`), or a commit range (`check --range`).

1. Generic rules (always active, including `--ci`):
   - Forbidden filenames (databases, env files, keys, local notes, configs, logs, media, PDFs).
   - Allowed binary assets only under `web/pwa/icons/`, `web/fonts/`, `web/vendor/`,
     `docs/screenshots/`, and `site/assets/`, capped at 2 MiB (third-party bundled assets under
     `web/vendor/` skip size, image metadata, and text checks; documentation files such as
     `PROVENANCE.md` remain text-checked).
   - Image metadata stripping check (PNG tEXt/zTXt/iTXt/eXIf, JPEG Exif/XMP/comment, WebP EXIF/XMP).
   - Secret and LAN patterns (private keys, GitHub tokens, AWS keys, long Bearer secrets,
     every RFC1918 range and IPv6 unique local fc00::/7 addresses, numbered internal
     thread/message references).
   - Commit-message-only rules: reject `Co-Authored-By:` trailers (case-insensitive) in
     commit messages without affecting file blobs.
2. Machine identity (outside `--ci`):
   - Current OS username (len >= 4, checked in paths and files), home directory path, and hostname
     (len >= 4 and not `localhost`), detected at runtime and never stored.
3. Owner personal terms (outside `--ci`, or when `--terms` is passed):
   - Unversioned regex file (`--terms`, `$ODEA_PERSONAL_TERMS_FILE`, or
     `~/.config/odea-publication/personal-terms.txt`), one rule per line:
     `label<TAB>regex[<TAB>files]` (`files` restricts matching to paths and file contents).

Public exceptions are listed one by one in `tools/leak-gate-allow.txt` (`glob<TAB>exact text`).
Findings print `path:line [category]` or `commit <sha> <field> [category]`, never the matched value.
Exit codes: 0 clean, 1 findings, 2 error.
"""
from __future__ import annotations

import argparse
import fnmatch
import getpass
import os
import re
import socket
import subprocess
import sys
import unicodedata

HERE = os.path.dirname(os.path.abspath(__file__))
ALLOW_PATH = "tools/leak-gate-allow.txt"
ALLOW_FILE = os.path.join(HERE, "leak-gate-allow.txt")

# ---------------------------------------------------------------- rule 1: generic (always active)
SECRET_PATTERNS: tuple[tuple[str, re.Pattern[str]], ...] = (
    ("private key", re.compile(r"-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----")),
    ("github token", re.compile(r"\b(?:ghp|gho|ghs|ghu|github_pat)_[A-Za-z0-9_]{20,}\b")),
    ("aws key", re.compile(r"\bAKIA[0-9A-Z]{16}\b")),
    ("bearer secret", re.compile(r"\bBearer\s+[A-Za-z0-9._-]{24,}\b")),
    # Static LAN rule: full RFC1918 quads (10/8, 172.16/12, 192.168/16) and IPv6 unique local
    # fc00::/7 addresses. A quad needs four octets with no word char or dot touching either
    # end, so version numbers and dotted build ids ("10.1.2", "2.10.0.0.1", "10.1.2.3.4")
    # never match.
    ("lan address", re.compile(
        r"(?<![\w.])(?:"
        r"10\.\d{1,3}\.\d{1,3}\.\d{1,3}"
        r"|192\.168\.\d{1,3}\.\d{1,3}"
        r"|172\.(?:1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3}"
        r")(?!\w)(?!\.\d)"
    )),
    ("lan address", re.compile(
        r"(?<![\w:])[fF][cdCD][0-9A-Fa-f]{2}(?::[0-9A-Fa-f]{0,4}){1,7}\b(?<!:)"
    )),
)

# Numbered internal thread/message references (4+ digits for threads, 5+ digits for messages).
THREAD_REFS: tuple[tuple[str, re.Pattern[str]], ...] = (
    ("thread reference", re.compile(r"\bfils?\s+(?:n°\s*)?[1-9]\d{3,}\b", re.IGNORECASE)),
    ("message reference", re.compile(r"\bmsgs?\s*(?:n°\s*)?[1-9]\d{4,}\b", re.IGNORECASE)),
)

# Commit-message-only patterns (never applied to file blobs so code, tests, and docs
# mentioning these rules are not blocked).
COMMIT_MESSAGE_PATTERNS: tuple[tuple[str, re.Pattern[str]], ...] = (
    ("co-authored-by-trailer", re.compile(r"^\s*co-authored-by\s*:", re.IGNORECASE | re.MULTILINE)),
)

# Git scissors line inserted by `git commit -v` (everything from this line onward is ignored).
COMMIT_MSG_SCISSORS_RE = re.compile(r"^#\s*-+\s*>8\s*-+\s*$")

FORBIDDEN_FILES: tuple[str, ...] = (
    "*.db",
    "*.db-wal",
    "*.db-shm",
    "*.sqlite",
    "*.sqlite3",
    "*.env",
    ".env*",
    "*.pem",
    "*.key",
    "AGENT.local.md",
    "CLAUDE.local.md",
    ".mcp.json",
    "agora.yaml",
    "odea.yaml",
    "annuaire.yaml",
    "*.log",
    "*.jsonl",
    "*.mp4",
    "*.pdf",
)

ASSET_EXTENSIONS: frozenset[str] = frozenset({
    ".png",
    ".jpg",
    ".jpeg",
    ".webp",
    ".gif",
    ".ico",
    ".woff2",
    ".ttf",
    ".woff",
    ".eot",
})

ASSET_PREFIXES: tuple[str, ...] = (
    "web/pwa/icons/",
    "web/fonts/",
    "web/vendor/",
    "docs/screenshots/",
    "site/assets/",
)

VENDOR_PREFIX = "web/vendor/"
VENDOR_SKIP_EXTENSIONS: frozenset[str] = ASSET_EXTENSIONS | frozenset({
    ".js",
    ".mjs",
    ".cjs",
    ".css",
    ".svg",
    ".map",
})
ASSET_MAX_BYTES = 2 * 1024 * 1024  # 2 MiB
MIN_IDENTITY_LEN = 4
MIN_HOME_LEN = 6


def image_metadata(data: bytes) -> list[str]:
    """Return kinds of text/EXIF metadata embedded in a PNG, JPEG, or WebP image."""
    found: list[str] = []
    if data.startswith(b"\x89PNG\r\n\x1a\n"):
        i = 8
        while i + 8 <= len(data):
            length = int.from_bytes(data[i:i + 4], "big")
            kind = data[i + 4:i + 8]
            if kind in (b"tEXt", b"zTXt", b"iTXt", b"eXIf"):
                found.append("png " + kind.decode("ascii"))
            if kind == b"IEND":
                break
            i += 12 + length
    elif data.startswith(b"\xff\xd8"):
        i = 2
        while i + 2 <= len(data):
            if data[i] != 0xFF:
                break
            while i < len(data) and data[i] == 0xFF:
                i += 1
            if i >= len(data):
                break
            marker = data[i]
            i += 1
            if marker in (0xD9, 0xDA):  # EOI or SOS: no more metadata segments
                break
            if marker == 0x01 or 0xD0 <= marker <= 0xD8:  # standalone markers without length
                continue
            if i + 2 > len(data):
                break
            length = int.from_bytes(data[i:i + 2], "big")
            if length < 2:
                break
            segment = data[i + 2:i + length]
            if marker == 0xE1 and segment.startswith(b"Exif"):
                found.append("jpeg Exif")
            elif marker == 0xE1 and segment.startswith(b"http://ns.adobe.com/xap"):
                found.append("jpeg XMP")
            elif marker == 0xFE:
                found.append("jpeg comment")
            i += length
    elif data[:4] == b"RIFF" and data[8:12] == b"WEBP":
        i = 12
        while i + 8 <= len(data):
            kind = data[i:i + 4]
            length = int.from_bytes(data[i + 4:i + 8], "little")
            if kind in (b"EXIF", b"XMP "):
                found.append("webp " + kind.decode("ascii").strip())
            i += 8 + length + (length & 1)
    return found


def check_file_kind(path: str, data: bytes) -> tuple[list[str], bool]:
    """Check filename, allowed asset directories, size, image metadata, and binary content.

    Returns (findings, should_check_text).
    """
    segments = path.split("/")
    name = segments[-1]
    ext = os.path.splitext(name)[1].lower()
    in_testdata = "testdata" in segments[:-1]
    if any(
        fnmatch.fnmatch(name, pattern)
        for pattern in FORBIDDEN_FILES
        if not (in_testdata and pattern == "*.jsonl")
    ):
        return ["forbidden file"], False
    if path.startswith(VENDOR_PREFIX) and ext in VENDOR_SKIP_EXTENSIONS:
        # Skip size, image metadata, and text checks for third-party vendor bundles.
        return [], False
    if ext in ASSET_EXTENSIONS:
        if not path.startswith(ASSET_PREFIXES):
            return ["asset outside allowed directories"], False
        if len(data) > ASSET_MAX_BYTES:
            return [f"asset over {ASSET_MAX_BYTES} bytes"], False
        return ["image metadata: " + k for k in image_metadata(data)], False
    if b"\x00" in data[:8192]:
        return ["binary file"], False
    return [], True


# ---------------------------------------------------------------- rules 2-3: runtime identity & terms
def normalize(text: str) -> str:
    """Fold case and strip combining accents for normalized comparisons."""
    if text.isascii():
        return text.casefold()
    decomposed = unicodedata.normalize("NFKD", text)
    return "".join(c for c in decomposed if not unicodedata.combining(c)).casefold()


def _word_boundary_regex(token: str) -> re.Pattern[str]:
    return re.compile(r"(?<![a-z0-9])" + re.escape(token) + r"(?![a-z0-9])")


def _hostname_context_regex(host: str) -> re.Pattern[str]:
    escaped = re.escape(host)
    return re.compile(
        rf"(?:://{escaped}(?:(?![a-z0-9-])|$)"
        rf"|(?<![a-z0-9.-]){escaped}:[0-9]+"
        rf"|[a-z0-9._~-]/{escaped}/"
        rf"|/{escaped}/[a-z0-9._-])"
    )


class Blacklist:
    """In-memory runtime blacklist (machine identity + personal terms). Never prints its values."""

    def __init__(
        self,
        username: str = "",
        hostname: str = "",
        home_paths: tuple[str, ...] | list[str] = (),
        terms: tuple[tuple[str, re.Pattern[str], bool], ...] | list[tuple[str, re.Pattern[str], bool]] = (),
    ) -> None:
        u = normalize((username or "").strip())
        self.username_rx = _word_boundary_regex(u) if len(u) >= MIN_IDENTITY_LEN else None

        h = normalize((hostname or "").strip())
        self.hostname_rx = (
            _hostname_context_regex(h) if len(h) >= MIN_IDENTITY_LEN and h != "localhost" else None
        )

        homes: set[str] = set()
        for raw in home_paths:
            p = normalize((raw or "").strip().rstrip("/\\"))
            if len(p) >= MIN_HOME_LEN:
                homes.add(p)
                if "\\" in p:
                    homes.add(p.replace("\\", "/"))
        self.home_paths = tuple(sorted(homes))
        self.terms = list(terms)

    def __repr__(self) -> str:
        return (
            f"<Blacklist username={int(self.username_rx is not None)} "
            f"hostname={int(self.hostname_rx is not None)} "
            f"homes={len(self.home_paths)} terms={len(self.terms)}>"
        )


def check_line(line: str, bl: Blacklist | None = None, metadata: bool = False) -> set[str]:
    """Return finding categories for one line of text (never the matched values).

    When `metadata` is True (commit author, committer, or message), username and `files`-only
    personal terms are skipped.
    """
    found: set[str] = set()
    for label, rx in SECRET_PATTERNS:
        if rx.search(line):
            found.add(label)
    for label, rx in THREAD_REFS:
        if rx.search(line):
            found.add(label)
    if bl is None:
        return found

    norm = normalize(line)
    for home in bl.home_paths:
        if home in norm:
            found.add("local home path")
            break
    if bl.hostname_rx is not None and bl.hostname_rx.search(norm):
        found.add("local hostname")
    if not metadata and bl.username_rx is not None and bl.username_rx.search(norm):
        found.add("local username")
    for label, rx, files_only in bl.terms:
        if not (metadata and files_only) and rx.search(line):
            found.add(label)
    return found


def check_path(path: str, bl: Blacklist | None = None) -> set[str]:
    """Return finding categories for a repository-relative file path."""
    return check_line(path, bl, metadata=False)


def read_allowances(text: str) -> list[tuple[str, str]]:
    """Parse `glob<TAB>exact text` entries from `tools/leak-gate-allow.txt`."""
    out: list[tuple[str, str]] = []
    for line in text.splitlines():
        if line.strip() and not line.lstrip().startswith("#"):
            glob, _, exact = line.partition("\t")
            if exact:
                out.append((glob.strip(), exact.split("\t")[0]))
    return out


def check_blob(
    path: str,
    data: bytes,
    bl: Blacklist | None = None,
    allowances: tuple[tuple[str, str], ...] | list[tuple[str, str]] = (),
) -> list[tuple[int, str]]:
    """Return [(line_number, category)] for one blob (0 = path or file-level finding)."""
    out: list[tuple[int, str]] = [(0, c) for c in sorted(check_path(path, bl))]
    kind, is_text = check_file_kind(path, data)
    out += [(0, c) for c in kind]
    if not is_text:
        return out
    text = data.decode("utf-8", errors="replace")
    erase = [exact for glob, exact in allowances if fnmatch.fnmatch(path, glob)]
    if path == ALLOW_PATH:
        erase = [exact for _, exact in read_allowances(text)]
    for no, line in enumerate(text.splitlines(), 1):
        for exact in erase:
            line = line.replace(exact, " ")
        out += [(no, c) for c in sorted(check_line(line, bl, metadata=False))]
    return out


def strip_commit_msg_comments(text: str) -> str:
    """Strip git comment lines (`#...`) and everything from the scissors line (`>8`) onward."""
    kept: list[str] = []
    for line in text.splitlines():
        if COMMIT_MSG_SCISSORS_RE.match(line):
            break
        if line.startswith("#"):
            continue
        kept.append(line)
    return "\n".join(kept)


def check_commit_message(
    message: str,
    bl: Blacklist | None = None,
) -> list[str]:
    """Return sorted unique finding categories for a commit message."""
    found: set[str] = set()
    for line in (message or "").splitlines() or [""]:
        found |= check_line(line, bl, metadata=True)
        for label, rx in COMMIT_MESSAGE_PATTERNS:
            if rx.search(line):
                found.add(label)
    return sorted(found)


def check_commit(
    sha: str,
    fields: list[tuple[str, str]],
    bl: Blacklist | None = None,
) -> list[tuple[str, str]]:
    """Return sorted unique [(field, category)] for commit metadata."""
    del sha
    out: list[tuple[str, str]] = []
    for field, value in fields:
        if field == "message":
            out += [(field, c) for c in check_commit_message(value, bl)]
        else:
            for line in (value or "").splitlines() or [""]:
                out += [(field, c) for c in sorted(check_line(line, bl, metadata=True))]
    return sorted(set(out))


def run_commit_msg(path: str, say, bl: Blacklist | None = None) -> int:
    """Check a commit message file (as passed to git's `commit-msg` hook)."""
    try:
        with open(path, encoding="utf-8", errors="replace") as fh:
            raw = fh.read()
    except OSError as err:
        say(f"leak gate: cannot read commit message file ({path}): {err}")
        return 2
    cleaned = strip_commit_msg_comments(raw)
    findings = check_commit_message(cleaned, bl)
    if findings:
        say(f"leak gate: commit message blocked ({len(findings)} finding(s)):")
        for cat in findings:
            if cat == "co-authored-by-trailer":
                say("  commit-msg [co-authored-by-trailer]: remove Co-Authored-By trailers from the commit message")
            else:
                say(f"  commit-msg [{cat}]")
        return 1
    return 0


def read_terms(text: str) -> list[tuple[str, re.Pattern[str], bool]]:
    """Parse `label<TAB>regex[<TAB>files]` rules from a personal terms file."""
    terms: list[tuple[str, re.Pattern[str], bool]] = []
    for no, line in enumerate(text.splitlines(), 1):
        if not line.strip() or line.lstrip().startswith("#"):
            continue
        parts = line.split("\t")
        if len(parts) < 2:
            raise ValueError(f"terms file, line {no}: `label<TAB>regex[<TAB>files]` expected")
        try:
            rx = re.compile(parts[1])
        except re.error as err:
            raise ValueError(f"terms file, line {no}: bad regex ({err})") from err
        label = parts[0].strip() or "personal term"
        files_only = len(parts) > 2 and parts[2].strip() == "files"
        terms.append((label, rx, files_only))
    return terms


def default_terms_path(env: dict[str, str] | None = None) -> str:
    """Resolve the default unversioned personal terms file path."""
    env_map = os.environ if env is None else env
    if env_map.get("ODEA_PERSONAL_TERMS_FILE"):
        return env_map["ODEA_PERSONAL_TERMS_FILE"]
    home = os.path.expanduser("~")
    odea_path = os.path.join(home, ".config", "odea-publication", "personal-terms.txt")
    if os.path.exists(odea_path):
        return odea_path
    legacy_path = os.path.join(home, ".config", "agora-publication", "personal-terms.txt")
    return legacy_path if os.path.exists(legacy_path) else odea_path


def machine_identity() -> dict[str, object]:
    """Detect current OS username, short hostname, and home directory at runtime."""
    try:
        user = getpass.getuser()
    except Exception:
        user = ""
    host = socket.gethostname().split(".")[0]
    home = os.path.expanduser("~")
    return {"username": user, "hostname": host, "home_paths": [home]}


def build_blacklist(
    ci: bool,
    terms_arg: str | None,
    say,
    env: dict[str, str] | None = None,
) -> Blacklist | None:
    """Build the runtime blacklist for rules 2 and 3, or None when running pure CI mode."""
    if ci and not terms_arg:
        say("leak gate: CI mode, generic rules only (no machine identity, no personal terms)")
        return None

    username = ""
    hostname = ""
    home_paths: list[str] = []
    if not ci:
        ident = machine_identity()
        username = str(ident["username"])
        hostname = str(ident["hostname"])
        home_paths = list(ident["home_paths"])  # type: ignore[arg-type]

    terms_path = terms_arg or default_terms_path(env)
    terms: list[tuple[str, re.Pattern[str], bool]] = []
    if os.path.exists(terms_path):
        try:
            with open(terms_path, encoding="utf-8") as fh:
                terms = read_terms(fh.read())
        except (OSError, ValueError) as err:
            raise SystemExit(f"leak gate: {err} ({terms_path})") from err
    elif terms_arg:
        raise SystemExit(f"leak gate: terms file not found ({terms_path})")
    else:
        say(f"leak gate: no personal terms file ({terms_path})")

    return Blacklist(username=username, hostname=hostname, home_paths=home_paths, terms=terms)


# ---------------------------------------------------------------- git helpers
def git(root: str, *args: str, data: bytes | None = None) -> bytes:
    proc = subprocess.run(["git", "-C", root, *args], input=data, capture_output=True)
    if proc.returncode != 0:
        err = proc.stderr.decode(errors="replace").strip()
        raise SystemExit(f"leak gate: git {' '.join(args[:2])} failed: {err}")
    return proc.stdout


def tree_blobs(root: str, rev: str) -> dict[str, list[str]]:
    """Return {blob_sha: [paths]} for all blobs in a tree."""
    out: dict[str, list[str]] = {}
    for entry in git(root, "ls-tree", "-r", "-z", "--full-tree", rev).split(b"\0"):
        if entry:
            meta, path = entry.split(b"\t", 1)
            _mode, kind, sha = meta.split()
            if kind == b"blob":
                out.setdefault(sha.decode(), []).append(path.decode("utf-8", errors="replace"))
    return out


def commit_blobs(root: str, commits: list[str]) -> dict[str, list[str]]:
    """Return {blob_sha: [paths]} for blobs added or modified by the given commits."""
    out: dict[str, list[str]] = {}
    for sha in commits:
        raw = git(
            root,
            "diff-tree",
            "-r",
            "-z",
            "-m",
            "--root",
            "--no-commit-id",
            "--no-renames",
            "--diff-filter=d",
            sha,
        ).split(b"\0")
        for meta, path in zip(raw[0::2], raw[1::2]):
            fields = meta.lstrip(b":").split()
            if len(fields) >= 4 and fields[1] != b"160000":
                out.setdefault(fields[3].decode(), []).append(path.decode("utf-8", errors="replace"))
    return out


def read_blobs(root: str, shas) -> dict[str, bytes]:
    """Read {sha: bytes} in one `git cat-file --batch` call."""
    sha_list = list(shas)
    raw = git(root, "cat-file", "--batch", data=("\n".join(sha_list) + "\n").encode())
    out: dict[str, bytes] = {}
    i = 0
    for sha in sha_list:
        end = raw.index(b"\n", i)
        size = int(raw[i:end].split()[2])
        out[sha] = raw[end + 1:end + 1 + size]
        i = end + 1 + size + 1
    return out


def commit_fields(root: str, sha: str) -> list[tuple[str, str]]:
    raw = git(
        root,
        "show",
        "-s",
        "--format=%an%x00%ae%x00%cn%x00%ce%x00%B",
        sha,
    ).decode("utf-8", errors="replace")
    an, ae, cn, ce, message = raw.split("\0", 4)
    return [
        ("author", f"{an} <{ae}>"),
        ("committer", f"{cn} <{ce}>"),
        ("message", message),
    ]


def run_checks(
    root: str,
    blobs: dict[str, list[str]],
    commits: list[str],
    bl: Blacklist | None,
    say,
) -> int:
    allowances: list[tuple[str, str]] = []
    if os.path.exists(ALLOW_FILE):
        with open(ALLOW_FILE, encoding="utf-8") as fh:
            allowances = read_allowances(fh.read())
    findings: list[str] = []
    contents = read_blobs(root, blobs) if blobs else {}
    for sha, paths in blobs.items():
        for path in sorted(set(paths)):
            findings += [
                f"{path}:{no} [{cat}]"
                for no, cat in check_blob(path, contents[sha], bl, allowances)
            ]
    for sha in commits:
        findings += [
            f"commit {sha[:12]} {field} [{cat}]"
            for field, cat in check_commit(sha, commit_fields(root, sha), bl)
        ]
    findings = sorted(set(findings))
    if findings:
        say(f"leak gate: {len(findings)} finding(s), push/check blocked:")
        for line in findings[:100]:
            say("  " + line)
        if len(findings) > 100:
            say(f"  ... and {len(findings) - 100} more")
        return 1
    say(f"leak gate: clean ({len(blobs)} file(s), {len(commits)} commit(s))")
    return 0


def parse_pre_push(text: str) -> list[tuple[str, str]]:
    """Parse `pre-push` stdin lines into [(local_sha, remote_sha)], skipping deleted refs."""
    out: list[tuple[str, str]] = []
    for line in text.splitlines():
        parts = line.split()
        if len(parts) == 4 and set(parts[1]) != {"0"}:
            out.append((parts[1], parts[3]))
    return out


def pushed_commits(root: str, remote: str | None, refs: list[tuple[str, str]]) -> list[str]:
    commits: list[str] = []
    for local, remote_sha in refs:
        if remote:
            args = ["rev-list", local, "--not", f"--remotes={remote}"]
        else:
            args = ["rev-list", local, "--not", "--remotes"]
        if (
            set(remote_sha) != {"0"}
            and subprocess.run(
                ["git", "-C", root, "cat-file", "-e", remote_sha],
                capture_output=True,
            ).returncode
            == 0
        ):
            args.append(remote_sha)
        for sha in git(root, *args).decode().split():
            if sha not in commits:
                commits.append(sha)
    return commits


HOOK = """#!/bin/sh
# Installed by tools/leak_gate.py install-hook: block pushes with leaks or forbidden binaries.
if [ "${ODEA_SKIP_LEAK_GATE:-}" = "1" ]; then
  echo "pre-push: leak gate skipped (ODEA_SKIP_LEAK_GATE=1)" >&2
  exit 0
fi
root=$(git rev-parse --show-toplevel) || exit 2
if command -v python3 >/dev/null 2>&1; then py=python3; else py=python; fi
exec "$py" "$root/tools/leak_gate.py" pre-push "$@"
"""

COMMIT_MSG_HOOK = """#!/bin/sh
# Installed by tools/leak_gate.py install-hook: block commits with forbidden trailers or leaks.
if [ "${ODEA_SKIP_LEAK_GATE:-}" = "1" ]; then
  echo "commit-msg: leak gate skipped (ODEA_SKIP_LEAK_GATE=1)" >&2
  exit 0
fi
root=$(git rev-parse --show-toplevel) || exit 2
if command -v python3 >/dev/null 2>&1; then py=python3; else py=python; fi
exec "$py" "$root/tools/leak_gate.py" commit-msg "$1"
"""

MANAGED_HOOKS: tuple[tuple[str, str], ...] = (
    ("pre-push", HOOK),
    ("commit-msg", COMMIT_MSG_HOOK),
)


def install_hook(root: str, force: bool, say) -> int:
    hooks = git(root, "rev-parse", "--git-path", "hooks").decode().strip()
    hooks = hooks if os.path.isabs(hooks) else os.path.join(root, hooks)
    os.makedirs(hooks, exist_ok=True)
    to_write: list[tuple[str, str]] = []
    for name, content in MANAGED_HOOKS:
        path = os.path.join(hooks, name)
        if os.path.exists(path):
            with open(path, encoding="utf-8", errors="replace") as fh:
                current = fh.read()
            if current == content:
                say(f"leak gate: hook already installed ({path})")
                continue
            if not force:
                say(f"leak gate: {path} exists and is not this hook; pass --force to replace it")
                return 2
        to_write.append((path, content))
    for path, content in to_write:
        with open(path, "w", encoding="utf-8") as fh:
            fh.write(content)
        os.chmod(path, 0o755)
        say(f"leak gate: hook installed ({path})")
    return 0


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        prog="leak_gate.py",
        description=(__doc__ or "").splitlines()[0],
    )
    sub = parser.add_subparsers(dest="action", required=True)
    for name in ("check", "pre-push"):
        sub_parser = sub.add_parser(name)
        sub_parser.add_argument(
            "--ci",
            action="store_true",
            help="generic rules only (no machine identity, no default personal terms)",
        )
        sub_parser.add_argument(
            "--terms",
            help="personal terms file (default: $ODEA_PERSONAL_TERMS_FILE or ~/.config/odea-publication/personal-terms.txt)",
        )
        if name == "check":
            group = sub_parser.add_mutually_exclusive_group()
            group.add_argument(
                "--rev",
                default=None,
                help="check the whole tree of this revision (default: HEAD)",
            )
            group.add_argument(
                "--range",
                help="check blobs added/modified by commits in A..B, plus commit metadata",
            )
        else:
            sub_parser.add_argument("remote", nargs="?", default=None)
            sub_parser.add_argument("url", nargs="?", default=None)
    commit_msg_parser = sub.add_parser("commit-msg")
    commit_msg_parser.add_argument(
        "file",
        help="path to the commit message file (as passed by git commit-msg hook)",
    )
    commit_msg_parser.add_argument(
        "--ci",
        action="store_true",
        help="generic rules only (no machine identity, no default personal terms)",
    )
    commit_msg_parser.add_argument(
        "--terms",
        help="personal terms file (default: $ODEA_PERSONAL_TERMS_FILE or ~/.config/odea-publication/personal-terms.txt)",
    )
    install_parser = sub.add_parser("install-hook")
    install_parser.add_argument("--force", action="store_true")

    args = parser.parse_args(argv)

    def say(text: str) -> None:
        print(text, file=sys.stderr)

    if args.action == "commit-msg":
        bl = build_blacklist(ci=True, terms_arg=args.terms, say=say) if args.terms else None
        return run_commit_msg(args.file, say, bl)

    root = subprocess.run(
        ["git", "rev-parse", "--show-toplevel"],
        capture_output=True,
        text=True,
    ).stdout.strip()
    if not root:
        say("leak gate: not inside a git work tree")
        return 2

    if args.action == "install-hook":
        return install_hook(root, args.force, say)

    bl = build_blacklist(args.ci, args.terms, say)
    if args.action == "pre-push":
        if sys.stdin.isatty():
            return run_checks(root, tree_blobs(root, "HEAD"), [], bl, say)
        refs = parse_pre_push(sys.stdin.read())
        commits = pushed_commits(root, args.remote, refs)
        return run_checks(root, commit_blobs(root, commits), commits, bl, say)

    if args.range:
        commits = git(root, "rev-list", args.range).decode().split()
        return run_checks(root, commit_blobs(root, commits), commits, bl, say)
    return run_checks(root, tree_blobs(root, args.rev or "HEAD"), [], bl, say)


if __name__ == "__main__":
    sys.exit(main())
