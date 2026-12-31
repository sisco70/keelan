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

echo "Building keelan daemon/CLI for linux/$ARCH..."
(cd "$DESKTOP_DIR" && CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o "$STAGE_DIR/usr/bin/keelan" ./cmd/keelan)
chmod 0755 "$STAGE_DIR/usr/bin/keelan"

echo "Building keelan-ui (Wails v3 native GTK/WebKitGTK) for linux/$ARCH..."
(cd "$DESKTOP_DIR" && CGO_ENABLED=1 go build -tags "production,gtk3" -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o "$STAGE_DIR/usr/bin/keelan-ui" ./cmd/keelan-ui)
chmod 0755 "$STAGE_DIR/usr/bin/keelan-ui"

cp "$SCRIPT_DIR/keelan.service" "$STAGE_DIR/usr/lib/systemd/user/keelan.service"
cp "$SCRIPT_DIR/keelan.desktop" "$STAGE_DIR/usr/share/applications/keelan.desktop"
cp "$SCRIPT_DIR/keelan.svg" "$STAGE_DIR/usr/share/icons/hicolor/scalable/apps/keelan.svg"
chmod 0644 "$STAGE_DIR/usr/lib/systemd/user/keelan.service" \
           "$STAGE_DIR/usr/share/applications/keelan.desktop" \
           "$STAGE_DIR/usr/share/icons/hicolor/scalable/apps/keelan.svg"

cat > "$STAGE_DIR/DEBIAN/control" <<EOF
Package: keelan
Version: ${VERSION}
Section: utils
Priority: optional
Architecture: ${ARCH}
Depends: libgtk-3-0t64 | libgtk-3-0, libwebkit2gtk-4.1-0
Replaces: kp-sync, keesync
Conflicts: kp-sync, keesync
Maintainer: KeeLan <noreply@guarnie.net>
Description: Fast LAN-only KeePass (.kdbx) sync daemon, CLI, and native GUI
 Includes keelan (silent systemd --user background daemon & CLI) and keelan-ui
 (native GTK/WebKitGTK desktop interface matching KeeLan Android).
EOF

cat > "$STAGE_DIR/DEBIAN/prerm" <<'EOF'
#!/usr/bin/env bash
set -e
if [ "$1" = "remove" ] || [ "$1" = "purge" ]; then
  pkill -x keelan >/dev/null 2>&1 || true
  pkill -x keelan-ui >/dev/null 2>&1 || true
  for home_dir in /home/* /root; do
    rm -f "$home_dir/.config/systemd/user/default.target.wants/keelan.service" 2>/dev/null || true
  done
fi
EOF
chmod 0755 "$STAGE_DIR/DEBIAN/prerm"

mkdir -p "$DIST_DIR"
DEB_PATH="$DIST_DIR/keelan_${VERSION}_${ARCH}.deb"
dpkg-deb --build --root-owner-group "$STAGE_DIR" "$DEB_PATH"
rm -rf "$STAGE_DIR"
echo "Built $DEB_PATH"
