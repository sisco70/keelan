# CHANGELOG


### 0.4.0
- Added **Open LAN Registration** (`POST /v1/register`, enabled by default via `KP_ALLOW_REGISTER=true`) for brand-new usernames with case-insensitive uniqueness (`409 Conflict` for existing accounts), per-IP rate limiting, and `KP_MAX_USERS` cap.
- Added **Self-Service Device Pairing** (`POST /v1/me/pair`) with concurrent per-user `PinManager` and **Pair device** live QR + 5-minute PIN countdown modal in both **Desktop (`keelan-ui`)** and **Android** clients, plus clean **New user / Existing user** onboarding tabs.
- Added optional **Server Admin Web UI** (`/admin`, opt-in via `KP_ADMIN_PASSWORD`) embedded in `keelan-server` (`go:embed`, zero external assets) with rate-limited login, `HttpOnly; Secure; SameSite=Strict` sessions, anti-CSRF checks, persistent Open Registration toggle, user storage overview, Recovery PIN/QR, token revocation, and user deletion.
- Added automatic LAN IPv4 / CIDR subnet detection in `keelan-server` and interactive 1-command Linux server installer (`server/install-server.sh`) with SHA-256 verification, custom `--host`/`--subnet` flags, hardened `systemd` unit, upgrades, and `--uninstall`.
- Added automated multi-arch (`linux/amd64`, `linux/arm64`) Docker image publishing to **GitHub Container Registry** (`ghcr.io/sisco70/keelan-server:latest`) in `.github/workflows/release.yml`, Gradle CI caching, and silenced the harmless `libandroidx.graphics.path.so` strip notice in `android/app/build.gradle.kts`.
- Rewrote `README.md` with clear separation of the 3 server installation channels (Docker Compose, Synology Container Manager GUI, Linux `install-server.sh`), client/server uninstall instructions, and updated `docs/ARCHITECTURE.md`.

### 0.3.2
- Fixed duplicate macOS Dock icons when running the background daemon: renamed the bundled macOS daemon binary inside `KeeLan.app/Contents/MacOS/` from `keelan` to `keelan-daemon` (avoiding a case-insensitive APFS filename collision with the `KeeLan` GUI executable), added `ProcessType=Background` to the LaunchAgent plist, and auto-reloaded updated LaunchAgents on startup.
- Persisted **Stop daemon** across macOS reboots (`launchctl unload -w`).
- Disabled `autocapitalize`, `autocorrect`, `spellcheck`, and `autocomplete` on desktop UI text inputs (server host, PIN, folder path, pairing URI) so macOS WKWebView no longer auto-capitalizes hostnames.

### 0.3.1
- Removed legacy backwards-compatibility code (`kp-sync`/`keesync` `.deb` `Replaces`/`Conflicts`, legacy single-DB config/state migration fields, and legacy verbose pairing URI parameters).
- Updated GitHub Actions in `.github/workflows/release.yml` to Node 24-native versions (`checkout@v7`, `setup-go@v7`, `setup-java@v6`, `upload-artifact@v7`, `download-artifact@v8`, `action-gh-release@v3`) and configured `cache-dependency-path` for `server/go.sum` and `desktop/go.sum`.
- Updated the Android Light & Dark showcase screenshot (`docs/screenshots/android-showcase.png`) with the **KeeLan** branding.

### 0.3.0
- Renamed the project from **KeeSync** to **KeeLan** across server (`keelan-server`), desktop (`keelan`, `keelan-ui`), Android (`net.guarnie.keelan`), pairing URIs (`keelan://pair?...`), config directories (`~/.config/keelan/`), packaging, CI/CD, and documentation.
- Added `keesync` to `Replaces`/`Conflicts` in the Ubuntu `.deb` package (`desktop/packaging/ubuntu/build-deb.sh`) for seamless upgrades from previous `keesync` installations.
- Improved `make apk-release` to prompt securely for the Android keystore password when neither `KEELAN_STORE_PASSWORD` nor `~/.config/keelan/keystore.properties` is set.
- Added direct KeePass client links in `README.md`.

### 0.2.0
- Added full **Windows 10 / 11** desktop support: silent background sync daemon (`keelan-daemon.exe` with `CREATE_NO_WINDOW` and per-user `HKCU\...\Run` auto-start managed directly from the UI), automatic `keepassxc-cli.exe` detection, multi-resolution `keelan.ico`, per-user **Inno Setup** installer (`desktop/packaging/windows/`), and `build-windows` CI job in `.github/workflows/release.yml`.
- Improved clean daemon teardown on uninstall across all three desktop OSes: Windows (`CurUninstallStepChanged` removes the `Run` registry entry), Ubuntu (`DEBIAN/prerm` stops processes and removes the `systemd --user` symlink), and macOS (`KeepAlive → PathState` stops `launchd` automatically when `KeeLan.app` is moved to Trash).
- Refreshed `README.md` with a prominent **Clients at a Glance** section featuring a Light & Dark Android Material 3 showcase (`docs/screenshots/android-showcase.png`), a GitHub Releases platform table, and an updated `docs/architecture.svg` covering Linux, macOS, and Windows (Go + Wails 3).

### 0.1.7
- Added an **About** dialog (version, clear description, author, license, client/protocol info, and clickable GitHub + Ko-fi icon pills) to both Desktop (`keelan-ui`) and Android (`MainActivity.kt`), plus `keelan about` in the CLI, and removed the floating bottom-right Ko-fi pill from the main screens.
- Wired build-time version injection (`-X main.version=${VERSION}`) into `keelan-ui` in `build-deb.sh` and `build-dmg.sh`.
- Added an automatic macOS Gatekeeper quarantine-removal note (`xattr -dr com.apple.quarantine /Applications/KeeLan.app`) to GitHub Release notes in `.github/workflows/release.yml`.

### 0.1.6
- Upgraded desktop GUI (`keelan-ui`) from Wails v2 to **Wails `v3.2.0`** (`application.New`, Wails v3 service bindings, native `Dialog`/`Browser` managers, `/wails/runtime.js` ES module calls, and `-tags gtk3` for Ubuntu 24+ WebKitGTK 4.1).
- Documented macOS Gatekeeper quarantine removal (`xattr -dr com.apple.quarantine /Applications/KeeLan.app`) for ad-hoc signed GitHub Release `.dmg` builds in `README.md`.

### 0.1.5
- Simplified macOS `.dmg` layout to standard drag-and-drop (`KeeLan.app` + `Applications` only), bundling `keelan` inside `KeeLan.app/Contents/MacOS/` and removing loose helper scripts/files.
- Added native Retina macOS app icon (`KeeLan.icns` generated from `desktop/packaging/macos/icon.png`) to `KeeLan.app`.
- Added automatic `~/Library/LaunchAgents/net.guarnie.keelan.plist` registration and startup in `keelan-ui` on macOS (no `sudo` or manual installer script required).

### 0.1.4
- Fixed Synology DSM ACL preservation in `keelan-server` (`server/internal/store/store.go`): skipped redundant `fchmod(0600)` after `os.CreateTemp` so non-root host backups (e.g. `rsync`) can read `vault.kdbx`, `meta.json`, and `history/` files without `Permission denied`.
- Replaced the D2 diagram pipeline with a lightweight standalone adaptive light/dark vector `docs/architecture.svg` (removing `docs/architecture.d2`, `docs/polish-svg.py`, unused icons, and `make docs`).
- Updated `desktop/packaging/ubuntu/build-deb.sh` and `desktop/packaging/macos/build-dmg.sh` to clean previous `dist/` artifacts before each build and always remove temporary staging directories via `trap ... EXIT`.

### 0.1.3
- Added Android 17 (API 37) `ACCESS_LOCAL_NETWORK` permission declaration and runtime request flow (`AndroidManifest.xml`, `MainActivity.kt`), automatically resuming QR, PIN, and URI pairing immediately after permission is granted.
- Added signed Android release APK support in `android/app/build.gradle.kts` (reading credentials from `~/.config/keelan/keystore.properties` or `KEELAN_*` environment variables outside the repository) and `apk-release` / `install-android-release` targets in `Makefile`.
- Added GitHub Actions release workflow (`.github/workflows/release.yml`) to automatically test, build, and publish `keelan-server` (`linux/amd64`, `linux/arm64`), Ubuntu `.deb`, macOS `.dmg`, signed Android APK, and `SHA256SUMS` on `v*` tags.

### 0.1.2
- Added Semantic Versioning targets to `Makefile` (`version`, `bump-patch`, `bump-minor`, `bump-major`, `tag`) wired into `keelan-server -version`, `keelan` CLI/packages, and Android `versionName` / monotonically increasing `versionCode`.
- Added a lightweight bottom-right **Support on Ko-fi** pill in both the Android app (`MainActivity.kt`) and the desktop Wails UI (`keelan-ui`).
- Switched `README.md` to 100% pure Markdown with a horizontal adaptive light/dark logo banner (`docs/icons/keelan-banner.svg`), a single adaptive D2 architecture diagram (`docs/architecture.svg` with `make docs`), and dedicated Quick Start sections for Docker, Synology NAS, static binary (`systemd`), Ubuntu, macOS, and Android.
- Fixed `keelan-ui` build (`isDaemonActive`), Dockerfile `COPY` JSON syntax, OkHttp 5 non-null response bodies, `defer Close()` error handling in `desktop/internal/client`, and redundant sync/Kotlin compiler warnings.
- Added English package and API comments across server, desktop, and Android source files.

### 0.1.1
- Updated Go toolchain to `1.26+` across server and desktop.
- Added Gradle Wrapper (`9.9.4`) to `android/` and made `Makefile` portable by removing local environment script dependencies.
- Updated Android dependencies (`AGP 9.5.3`, `Kotlin 2.5.0`, `Compose BOM 2026.12.00`, `OkHttp 5.5.1`, `AndroidX Core 1.20.0`, `Lifecycle 2.11.1`, `Activity Compose 1.13.1`, `WorkManager 2.12.0`, `Coroutines 1.11.0`) and bumped `compileSdk` to `37.2` and `targetSdk` to `37`.
- Added `.github/FUNDING.yml` and Ko-fi support links, D2 architecture diagram source (`docs/architecture.d2` + `docs/icons/`), and Synology NAS Container Manager GUI setup instructions.

### 0.1.0
- Initial KeeLan release: self-hosted LAN-only multi-user `keelan-server` (TLS 1.3 + X.509 certificate pinning, atomic CAS uploads, `history/` backups, `conflicts/` isolation, QR/PIN pairing), Android 14+ app with custom SAF `DocumentsProvider` for KeePassDX, and Ubuntu/macOS desktop daemon, CLI (`keepassxc-cli merge`), and native Wails v2 UI for KeePassXC.
