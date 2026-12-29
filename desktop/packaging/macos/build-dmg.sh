#!/usr/bin/env bash
set -euo pipefail

VERSION="${1:-$(cat "$(cd "$(dirname "$0")/../../.." && pwd)/VERSION" 2>/dev/null || echo 0.1.0)}"
DEFAULT_ARCH="$(uname -m)"
if [ "$DEFAULT_ARCH" = "x86_64" ]; then DEFAULT_ARCH="amd64"; else DEFAULT_ARCH="arm64"; fi
ARCH="${2:-$DEFAULT_ARCH}"

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
DESKTOP_DIR="$(cd "$SCRIPT_DIR/../.." && pwd)"
DIST_DIR="$SCRIPT_DIR/dist"
STAGE_DIR="$DIST_DIR/dmg_root_${VERSION}_${ARCH}"

rm -rf "$DIST_DIR"
trap 'rm -rf "$STAGE_DIR"' EXIT
mkdir -p "$STAGE_DIR"

echo "Building keesync daemon/CLI for darwin/$ARCH..."
(cd "$DESKTOP_DIR" && CGO_ENABLED=0 GOOS=darwin GOARCH="$ARCH" go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o "$STAGE_DIR/keesync" ./cmd/keesync)
chmod 0755 "$STAGE_DIR/keesync"

# Build native Wails v2 KeeSync.app bundle when running on macOS
if [ "$(uname -s)" = "Darwin" ]; then
  echo "Building native KeeSync.app (Wails v2 WKWebView) for darwin/$ARCH..."
  APP_BUNDLE="$STAGE_DIR/KeeSync.app"
  mkdir -p "$APP_BUNDLE/Contents/MacOS" "$APP_BUNDLE/Contents/Resources"

  (cd "$DESKTOP_DIR" && CGO_ENABLED=1 CGO_LDFLAGS="-framework UniformTypeIdentifiers" GOOS=darwin GOARCH="$ARCH" go build -tags "desktop,production" -trimpath -ldflags="-s -w" -o "$APP_BUNDLE/Contents/MacOS/KeeSync" ./cmd/keesync-ui)
  chmod 0755 "$APP_BUNDLE/Contents/MacOS/KeeSync"

  cat > "$APP_BUNDLE/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>CFBundleName</key>
    <string>KeeSync</string>
    <key>CFBundleDisplayName</key>
    <string>KeeSync</string>
    <key>CFBundleIdentifier</key>
    <string>net.guarnie.keesync</string>
    <key>CFBundleVersion</key>
    <string>${VERSION}</string>
    <key>CFBundleShortVersionString</key>
    <string>${VERSION}</string>
    <key>CFBundleExecutable</key>
    <string>KeeSync</string>
    <key>CFBundlePackageType</key>
    <string>APPL</string>
    <key>NSHighResolutionCapable</key>
    <true/>
    <key>LSMinimumSystemVersion</key>
    <string>14.0</string>
</dict>
</plist>
EOF

  # Ad-hoc sign so macOS Gatekeeper runs the locally built app cleanly
  codesign --force --deep --sign - "$APP_BUNDLE" 2>/dev/null || true
  ln -s /Applications "$STAGE_DIR/Applications"
else
  echo "Note: running on $(uname -s) — packaging CLI/daemon only. Run this script on macOS to also bundle KeeSync.app."
fi

cp "$SCRIPT_DIR/net.guarnie.keesync.plist" "$STAGE_DIR/net.guarnie.keesync.plist"

cat > "$STAGE_DIR/install-daemon.command" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
echo "Installing keesync CLI/daemon to /usr/local/bin/keesync..."
sudo mkdir -p /usr/local/bin
sudo cp "$HERE/keesync" /usr/local/bin/keesync
sudo chmod 0755 /usr/local/bin/keesync

AGENT_DIR="$HOME/Library/LaunchAgents"
mkdir -p "$AGENT_DIR"
cp "$HERE/net.guarnie.keesync.plist" "$AGENT_DIR/net.guarnie.keesync.plist"
launchctl unload "$AGENT_DIR/net.guarnie.keesync.plist" 2>/dev/null || true
launchctl load -w "$AGENT_DIR/net.guarnie.keesync.plist"

echo "Done! KeeSync background daemon is running."
echo "Drag KeeSync.app to Applications and open it to pair with your server."
EOF
chmod 0755 "$STAGE_DIR/install-daemon.command"

mkdir -p "$DIST_DIR"
DMG_PATH="$DIST_DIR/keesync_${VERSION}_macos_${ARCH}.dmg"
rm -f "$DMG_PATH"

if command -v hdiutil >/dev/null 2>&1; then
  hdiutil create -volname "KeeSync ${VERSION}" -srcfolder "$STAGE_DIR" -ov -format UDZO "$DMG_PATH"
elif command -v genisoimage >/dev/null 2>&1; then
  genisoimage -V "KeeSync ${VERSION}" -D -R -apple -no-pad -o "$DMG_PATH" "$STAGE_DIR"
else
  echo "Neither hdiutil (macOS) nor genisoimage (Linux) found; staged files are in $STAGE_DIR"
  exit 1
fi

rm -rf "$STAGE_DIR"
echo "Built $DMG_PATH"
