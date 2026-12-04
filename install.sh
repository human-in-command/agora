#!/usr/bin/env bash
# Agora v2 — host installation (service copy, venv, systemd unit).
# Subsequent deployments use tools/agora-mettre-en-service (see README).
# Database and operator account are not created here: see README.md.
set -euo pipefail

SERVICE_DIR="$(cd "$(dirname "$0")" && pwd)"
SERVICE_NAME="sentinel-agora"
SYSTEMD_DIR="/etc/systemd/system"
CONFIG="${SERVICE_DIR}/agora.yaml"

# Actual user when running under sudo
REAL_USER="${SUDO_USER:-$(whoami)}"

echo "=== Sentinel Agora v2 — installation ==="

# [1/5] root
if [ "$EUID" -ne 0 ]; then
    echo "Erreur : lancer avec sudo"
    echo "  sudo bash $0"
    exit 1
fi

# [2/5] configuration
if [ ! -f "$CONFIG" ]; then
    echo "Erreur : configuration absente ($CONFIG)"
    exit 1
fi

# [3/5] system packages, then service copy and its venv (the service never
# runs directly from the git working tree; see README).
# poppler-utils (pdfinfo, pdftoppm) is required for PDF previews.
echo "[3/5] paquets systeme, copie de service et venv..."
apt-get install -y --no-install-recommends poppler-utils
sudo -H -u "$REAL_USER" "${SERVICE_DIR}/tools/agora-mettre-en-service" --depot "$SERVICE_DIR" preparer main
COPIE="$(getent passwd "$REAL_USER" | cut -d: -f6)/.local/share/sentinel-agora/service"

# [4/5] systemd unit, read from the service copy (runs `python -m sentinel_agora.v2`)
echo "[4/5] unite systemd..."
ln -sfn "${COPIE}/systemd/${SERVICE_NAME}.service" "${SYSTEMD_DIR}/${SERVICE_NAME}.service"
systemctl daemon-reload
systemctl enable "${SERVICE_NAME}.service"
systemctl restart "${SERVICE_NAME}.service"

# [5/5] verification
echo "[5/5] verification..."
sleep 2
if systemctl is-active --quiet "${SERVICE_NAME}"; then
    echo "  -> ${SERVICE_NAME} tourne"
else
    echo "  -> ATTENTION : ${SERVICE_NAME} n'a pas demarre. Voir : journalctl -u ${SERVICE_NAME} -n 30"
fi

echo ""
echo "Commandes utiles :"
echo "  systemctl status ${SERVICE_NAME}"
echo "  journalctl -u ${SERVICE_NAME} -f"
echo "  curl -fsS http://localhost:7820/v2/health"
echo "  curl -fsS http://localhost:7820/v2/onboarding"
echo ""
echo "Premiere installation (base neuve) : premier utilisateur, puis operateur : voir README.md."
