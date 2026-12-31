#!/usr/bin/env bash
set -euo pipefail

VERSION="${1:-$(cat "$(cd "$(dirname "$0")/../../.." && pwd)/VERSION" 2>/dev/null || echo 0.1.0)}"
ARCH="${2:-amd64}"
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
DESKTOP_DIR="$(cd "$SCRIPT_DIR/../.." && pwd)"
DIST_DIR="$SCRIPT_DIR/dist"
STAGE_DIR="$DIST_DIR/pkg_${VERSION}_${ARCH}"

rm -rf "$DIST_DIR"
trap 'rm -rf "$STAGE_DIR"' EXIT
mkdir -p "$STAGE_DIR/DEBIAN" \
         "$STAGE_DIR/usr/bin" \
         "$STAGE_DIR/usr/lib/systemd/user" \
         "$STAGE_DIR/usr/share/applications" \
         "$STAGE_DIR/usr/share/icons/hicolor/scalable/apps"

echo "Building keesync daemon/CLI for linux/$ARCH..."
(cd "$DESKTOP_DIR" && CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o "$STAGE_DIR/usr/bin/keesync" ./cmd/keesync)
chmod 0755 "$STAGE_DIR/usr/bin/keesync"

echo "Building keesync-ui (Wails v3 native GTK/WebKitGTK) for linux/$ARCH..."
(cd "$DESKTOP_DIR" && CGO_ENABLED=1 go build -tags "production,gtk3" -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o "$STAGE_DIR/usr/bin/keesync-ui" ./cmd/keesync-ui)
chmod 0755 "$STAGE_DIR/usr/bin/keesync-ui"

cp "$SCRIPT_DIR/keesync.service" "$STAGE_DIR/usr/lib/systemd/user/keesync.service"
cp "$SCRIPT_DIR/keesync.desktop" "$STAGE_DIR/usr/share/applications/keesync.desktop"
cp "$SCRIPT_DIR/keesync.svg" "$STAGE_DIR/usr/share/icons/hicolor/scalable/apps/keesync.svg"
chmod 0644 "$STAGE_DIR/usr/lib/systemd/user/keesync.service" \
           "$STAGE_DIR/usr/share/applications/keesync.desktop" \
           "$STAGE_DIR/usr/share/icons/hicolor/scalable/apps/keesync.svg"

cat > "$STAGE_DIR/DEBIAN/control" <<EOF
Package: keesync
Version: ${VERSION}
Section: utils
Priority: optional
Architecture: ${ARCH}
Depends: libgtk-3-0t64 | libgtk-3-0, libwebkit2gtk-4.1-0
Replaces: kp-sync
Conflicts: kp-sync
Maintainer: KeeSync <noreply@guarnie.net>
Description: Fast LAN-only KeePass (.kdbx) sync daemon, CLI, and native GUI
 Includes keesync (silent systemd --user background daemon & CLI) and keesync-ui
 (native GTK/WebKitGTK desktop interface matching KeeSync Android).
EOF

cat > "$STAGE_DIR/DEBIAN/prerm" <<'EOF'
#!/usr/bin/env bash
set -e
if [ "$1" = "remove" ] || [ "$1" = "purge" ]; then
  pkill -x keesync >/dev/null 2>&1 || true
  pkill -x keesync-ui >/dev/null 2>&1 || true
  for home_dir in /home/* /root; do
    rm -f "$home_dir/.config/systemd/user/default.target.wants/keesync.service" 2>/dev/null || true
  done
fi
EOF
chmod 0755 "$STAGE_DIR/DEBIAN/prerm"

mkdir -p "$DIST_DIR"
DEB_PATH="$DIST_DIR/keesync_${VERSION}_${ARCH}.deb"
dpkg-deb --build --root-owner-group "$STAGE_DIR" "$DEB_PATH"
rm -rf "$STAGE_DIR"
echo "Built $DEB_PATH"
