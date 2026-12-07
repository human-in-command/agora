#!/bin/sh
# Agora container entrypoint:
# 1. Initializes /data/agora.yaml from agora.example.yaml on first run.
# 2. Generates an instance Ed25519 signing key (/data/ed25519.pem) if absent.
# 3. Signs & publishes prebuilt Go host binaries into /data/poste/ if not yet published,
#    so `curl <url>/api/v3/installer | sh` works immediately after `docker compose up -d`.
set -eu

DATA="${AGORA_DATA:-/data}"
CFG="${AGORA_CONFIG:-$DATA/agora.yaml}"
KEY="$DATA/ed25519.pem"
POSTE_DIR="$DATA/poste"
DIST_DIR="/opt/agora/poste-dist"
VER="${AGORA_VERSION:-0.1.0}"
VER="${VER#v}"

mkdir -p "$DATA/pieces" "$POSTE_DIR"

if [ ! -f "$CFG" ]; then
  cp /app/agora.example.yaml "$CFG"
  if [ -n "${AGORA_PUBLIC_URL:-}" ]; then
    python3 - "$CFG" "$AGORA_PUBLIC_URL" <<'PY'
import sys
from pathlib import Path
p, url = Path(sys.argv[1]), sys.argv[2].strip()
txt = p.read_text(encoding="utf-8")
txt = txt.replace('  url_publique: ""', f'  url_publique: "{url}"', 1)
p.write_text(txt, encoding="utf-8")
PY
  fi
  if [ -n "${AGORA_PASSKEY_RP_ID:-}" ]; then
    python3 - "$CFG" "$AGORA_PASSKEY_RP_ID" <<'PY'
import sys
from pathlib import Path
p, rp = Path(sys.argv[1]), sys.argv[2].strip()
txt = p.read_text(encoding="utf-8")
txt = txt.replace('  passkey_rp_id: ""', f'  passkey_rp_id: "{rp}"', 1)
p.write_text(txt, encoding="utf-8")
PY
  fi
fi

if [ ! -f "$KEY" ]; then
  echo "agora-entrypoint: generating Ed25519 host-signing key in $KEY" >&2
  python3 /app/tools/agora-publier --cle "$KEY" creer-cle >/dev/null
fi

should_publish() {
  [ -d "$DIST_DIR" ] && [ -n "$(ls -A "$DIST_DIR" 2>/dev/null || true)" ] || return 1
  [ ! -f "$POSTE_DIR/manifeste.json" ] && return 0
  python3 - "$POSTE_DIR/manifeste.json" "$VER" <<'PY'
import json, re, sys
from pathlib import Path

def parse_ver(v):
    nums = [int(x) for x in re.findall(r"\d+", str(v or ""))]
    return tuple(nums) if nums else (0,)

try:
    cur = json.loads(Path(sys.argv[1]).read_text(encoding="utf-8")).get("version", "")
except Exception:
    sys.exit(0)
sys.exit(0 if parse_ver(sys.argv[2]) > parse_ver(cur) else 1)
PY
}

if should_publish; then
  echo "agora-entrypoint: publishing signed host connector binaries ($VER) into $POSTE_DIR" >&2
  python3 /app/tools/agora-publier --cle "$KEY" --dest "$POSTE_DIR" publier "$VER" --depuis "$DIST_DIR"
fi

exec python3 -m sentinel_agora.v2
