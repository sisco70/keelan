#!/usr/bin/env bash
set -euo pipefail

# KeeLan Server — Interactive Linux Installer & Updater (systemd, no Docker required)
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/sisco70/keelan/main/server/install-server.sh | sudo bash
#   sudo bash install-server.sh [--version v0.4.0] [--yes] [--uninstall]

REPO="sisco70/keelan"
BIN_PATH="/usr/local/bin/keelan-server"
ENV_DIR="/etc/keelan"
ENV_FILE="$ENV_DIR/server.env"
UNIT_FILE="/etc/systemd/system/keelan-server.service"
SERVICE_USER="keelan"

VERSION="${KEELAN_VERSION:-}"
OPT_PORT=""
OPT_HOST=""
OPT_SUBNET=""
OPT_DATA_DIR=""
OPT_ADMIN_PASSWORD=""
OPT_ALLOW_REGISTER=""
NON_INTERACTIVE=0
UNINSTALL=0

while [ $# -gt 0 ]; do
  case "$1" in
    --version)        VERSION="${2:-}"; shift 2 ;;
    --port)           OPT_PORT="${2:-}"; shift 2 ;;
    --host)           OPT_HOST="${2:-}"; shift 2 ;;
    --subnet)         OPT_SUBNET="${2:-}"; shift 2 ;;
    --data-dir)       OPT_DATA_DIR="${2:-}"; shift 2 ;;
    --admin-password) OPT_ADMIN_PASSWORD="${2:-}"; shift 2 ;;
    --allow-register) OPT_ALLOW_REGISTER="${2:-}"; shift 2 ;;
    --yes|-y)         NON_INTERACTIVE=1; shift ;;
    --uninstall)      UNINSTALL=1; shift ;;
    -h|--help)
      cat <<'HELP'
Usage: sudo bash install-server.sh [options]
  --version vX.Y.Z         Install a specific release tag (default: latest)
  --port PORT              HTTPS listen port (default: 8443)
  --host HOST:PORT         LAN advertise IP/hostname(s), comma-separated
  --subnet CIDR            LAN CIDR subnet (e.g. 192.168.1.0/24 or 10.20.0.0/16)
  --data-dir PATH          Persistent data directory (default: /var/lib/keelan)
  --admin-password PASS    Optional password to enable the /admin Web UI
  --allow-register BOOL    Allow new users to self-register on LAN (default: true)
  --yes, -y                Accept defaults/flags without interactive prompts
  --uninstall              Stop and remove keelan-server service & binary (keeps data)
HELP
      exit 0
      ;;
    *) echo "Unknown option: $1" >&2; exit 1 ;;
  esac
done

if [ "$(id -u)" -ne 0 ]; then
  echo "Error: please run as root (e.g. sudo bash $0)" >&2
  exit 1
fi

if [ "$UNINSTALL" -eq 1 ]; then
  echo "Stopping and removing keelan-server service..."
  systemctl disable --now keelan-server.service 2>/dev/null || true
  rm -f "$UNIT_FILE" "$BIN_PATH"
  systemctl daemon-reload 2>/dev/null || true
  echo "Removed $BIN_PATH and $UNIT_FILE."
  echo "Data and config were preserved in /var/lib/keelan and $ENV_DIR."
  exit 0
fi

# Detect architecture
RAW_ARCH="$(uname -m)"
case "$RAW_ARCH" in
  x86_64|amd64)  ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) echo "Error: unsupported architecture '$RAW_ARCH' (supported: amd64, arm64)" >&2; exit 1 ;;
esac

# Require curl and sha256sum
for cmd in curl sha256sum systemctl; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "Error: required command '$cmd' not found." >&2
    exit 1
  fi
done

# Resolve latest release version if not provided
if [ -z "$VERSION" ]; then
  echo "Fetching latest KeeLan release from GitHub..."
  VERSION="$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" \
    | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
  if [ -z "$VERSION" ]; then
    echo "Error: could not determine latest release tag. Pass --version vX.Y.Z explicitly." >&2
    exit 1
  fi
fi
VER_NO_V="${VERSION#v}"
ASSET="keelan-server_${VER_NO_V}_linux_${ARCH}"
BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

echo "Downloading ${ASSET} (${VERSION})..."
curl -fsSL "${BASE_URL}/${ASSET}" -o "${TMP_DIR}/${ASSET}"
curl -fsSL "${BASE_URL}/SHA256SUMS" -o "${TMP_DIR}/SHA256SUMS"

echo "Verifying SHA-256 checksum..."
(cd "$TMP_DIR" && grep " ${ASSET}$" SHA256SUMS | sha256sum -c -)

install -m 0755 "${TMP_DIR}/${ASSET}" "$BIN_PATH"
echo "Installed ${BIN_PATH} ($("$BIN_PATH" -version 2>/dev/null || echo "$VERSION"))."

# If already configured, simply restart the service (upgrade path)
if [ -f "$ENV_FILE" ] && [ -f "$UNIT_FILE" ]; then
  echo "Existing configuration detected in ${ENV_FILE} — preserving settings and restarting service..."
  systemctl daemon-reload
  systemctl restart keelan-server.service
  systemctl status keelan-server.service --no-pager -l | head -n 15 || true
  echo "Upgrade complete!"
  exit 0
fi

# Auto-detect LAN IPv4 and CIDR subnet
DETECTED_IP=""
DETECTED_SUBNET=""
if command -v ip >/dev/null 2>&1; then
  DEF_DEV="$(ip -4 route show default 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="dev"){print $(i+1); exit}}')"
  if [ -n "$DEF_DEV" ]; then
    CIDR="$(ip -4 -o addr show dev "$DEF_DEV" scope global 2>/dev/null | awk '{print $4; exit}')"
    if [ -n "$CIDR" ]; then
      DETECTED_IP="${CIDR%%/*}"
      PREFIX="${CIDR##*/}"
      # Compute /24 network base for common private LANs
      IFS=. read -r a b c d <<< "$DETECTED_IP"
      if [ "$PREFIX" = "24" ]; then
        DETECTED_SUBNET="${a}.${b}.${c}.0/24"
      else
        DETECTED_SUBNET="${a}.${b}.${c}.0/${PREFIX}"
      fi
    fi
  fi
fi
DETECTED_IP="${DETECTED_IP:-192.168.1.50}"
DETECTED_SUBNET="${DETECTED_SUBNET:-192.168.1.0/24}"

prompt_val() {
  local label="$1" def="$2" varname="$3" val=""
  if [ "$NON_INTERACTIVE" -eq 1 ] || [ ! -r /dev/tty ]; then
    val="$def"
  else
    printf "%s [%s]: " "$label" "$def" > /dev/tty
    IFS= read -r val < /dev/tty || true
    val="${val:-$def}"
  fi
  printf -v "$varname" '%s' "$val"
}

prompt_secret() {
  local label="$1" varname="$2" val=""
  if [ "$NON_INTERACTIVE" -eq 1 ] || [ ! -r /dev/tty ]; then
    val=""
  else
    printf "%s: " "$label" > /dev/tty
    IFS= read -rs val < /dev/tty || true
    printf "\n" > /dev/tty
  fi
  printf -v "$varname" '%s' "$val"
}

echo ""
echo "=== KeeLan Server Setup ==="
if [ -n "$OPT_PORT" ]; then KP_PORT="$OPT_PORT"; else prompt_val "HTTPS port" "8443" KP_PORT; fi
if [ -n "$OPT_HOST" ]; then KP_ADVERTISE_HOST="$OPT_HOST"; else prompt_val "LAN advertise host (IP or .lan/.local hostname)" "${DETECTED_IP}:${KP_PORT}" KP_ADVERTISE_HOST; fi
if [ -n "$OPT_SUBNET" ]; then KP_LAN_SUBNET="$OPT_SUBNET"; else prompt_val "LAN subnet (CIDR)" "${DETECTED_SUBNET}" KP_LAN_SUBNET; fi
if [ -n "$OPT_DATA_DIR" ]; then KP_DATA_DIR="$OPT_DATA_DIR"; else prompt_val "Persistent data directory" "/var/lib/keelan" KP_DATA_DIR; fi
if [ -n "$OPT_ALLOW_REGISTER" ]; then KP_ALLOW_REGISTER="$OPT_ALLOW_REGISTER"; else prompt_val "Allow new users to self-register on LAN (true/false)" "true" KP_ALLOW_REGISTER; fi
if [ -n "$OPT_ADMIN_PASSWORD" ]; then KP_ADMIN_PASSWORD="$OPT_ADMIN_PASSWORD"; else prompt_secret "Optional Admin Web UI password (leave empty to disable /admin)" KP_ADMIN_PASSWORD; fi

# Create dedicated system user
if ! id -u "$SERVICE_USER" >/dev/null 2>&1; then
  useradd --system --no-create-home --shell /usr/sbin/nologin "$SERVICE_USER" 2>/dev/null \
    || adduser --system --no-create-home --group "$SERVICE_USER" 2>/dev/null || true
fi

mkdir -p "$KP_DATA_DIR" "$ENV_DIR"
chown -R "${SERVICE_USER}:${SERVICE_USER}" "$KP_DATA_DIR"
chmod 0700 "$KP_DATA_DIR"

cat > "$ENV_FILE" <<EOF
KP_DATA_DIR=${KP_DATA_DIR}
KP_LISTEN_ADDR=:${KP_PORT}
KP_ADVERTISE_HOST=${KP_ADVERTISE_HOST}
KP_LAN_SUBNET=${KP_LAN_SUBNET}
KP_ALLOW_REGISTER=${KP_ALLOW_REGISTER}
KP_MAX_USERS=50
KP_ADMIN_PASSWORD=${KP_ADMIN_PASSWORD}
KP_MAX_HISTORY=50
EOF
chmod 0600 "$ENV_FILE"

cat > "$UNIT_FILE" <<EOF
[Unit]
Description=KeeLan Local-Network Sync Server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=${SERVICE_USER}
Group=${SERVICE_USER}
EnvironmentFile=${ENV_FILE}
ExecStart=${BIN_PATH}
Restart=on-failure
RestartSec=3
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=${KP_DATA_DIR}

[Install]
WantedBy=multi-user.target
EOF
chmod 0644 "$UNIT_FILE"

systemctl daemon-reload
systemctl enable --now keelan-server.service
sleep 2

echo ""
echo "=== KeeLan Server Started ==="
journalctl -u keelan-server.service -n 20 --no-pager -o cat || true
echo ""
echo "Users can now open KeeLan (Desktop or Android), select 'New user', and register directly with server '${KP_ADVERTISE_HOST}'."
if [ -n "$KP_ADMIN_PASSWORD" ]; then
  echo "Server Admin Web UI enabled at: https://${KP_ADVERTISE_HOST}/admin"
fi
