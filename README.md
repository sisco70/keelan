![KeeSync](docs/icons/keesync-banner.svg)

[![Version](https://img.shields.io/github/v/tag/sisco70/keesync?label=version&color=2e7d32)](https://github.com/sisco70/keesync/releases)
[![Go](https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Android](https://img.shields.io/badge/Android-14%2B-3DDC84?logo=android&logoColor=white)](https://developer.android.com/)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Support on Ko-fi](https://img.shields.io/badge/Support%20on-Ko--fi-FF5E5B?logo=ko-fi&logoColor=white)](https://ko-fi.com/sisco70)

Fast, battery-efficient, local-network synchronization for **KeePass (`.kdbx`)** databases across **Android (KeePassDX)**, **Ubuntu 24+**, and **macOS 26+ (KeePassXC)** using a lightweight, multi-user self-hosted server.

- **Zero-Knowledge & LAN-only**: never asks for or stores your KeePass master password; works strictly on your local network over **TLS 1.3** with strict **X.509 certificate pinning**.
- **Permanent Android SAF URIs**: implements a custom Android `DocumentsProvider` (`content://net.guarnie.keesync.documents/document/<db>.kdbx`) with atomic staging writes — eliminating the broken-SAF issue common with file-sync apps on KeePassDX.
- **Zero battery outside Wi-Fi**: on Android, cellular/offline access is 100% local with zero network traffic; pending edits sync automatically on Wi-Fi reconnect plus a battery-friendly 30-minute Wi-Fi check.
- **Atomic consistency (CAS) & automatic backups**: every upload checks `If-Match: <sha256>` under a per-database mutex, archives previous versions in `history/`, validates KDBX headers, and isolates concurrent edits in `conflicts/` for safe merging via `keepassxc-cli merge`.
- **Multi-user support**: isolated per-user storage and independent bearer tokens, hot-reloaded without restarting the server.

---

## Overview

![KeeSync Architecture](docs/architecture.svg)

---

## Quick Start

### 1. Install and Start the Server (`keesync-server`)

On first start, `keesync-server` automatically generates:
- a **10-year ECDSA P-256 TLS certificate** (with SANs for your LAN IP, `.local`, and `.lan` hostnames),
- a **192-bit bearer token**,
- a **compact QR code** (~129 chars, saved to `<data>/config/pair-qr-<user>.png`), and
- a **single-use 5-minute pairing PIN** (`XXXX-XXXX`).

Choose the deployment option that fits your server:

#### Option A — Docker / Docker Compose *(Linux, Proxmox VM, Raspberry Pi, TrueNAS)*

- Copy `server/.env.example` to `server/.env` and set **`KP_ADVERTISE_HOST`**, **`KP_LAN_SUBNET`**, and **`KP_DATA_PATH`**.
- Build and start the container in the background:

```shell
cd server
cp .env.example .env
docker compose up -d --build
```

- Print the pairing **QR code**, **URI**, **8-character PIN**, and **server verify code**:

```shell
docker logs keesync-server
```

#### Option B — Synology NAS *(Container Manager — GUI, no SSH required)*

- **Create folders** in **File Station** inside the `docker` shared folder:
  - `/docker/keesync` *(persistent data: databases, history, conflicts, TLS cert, users)*
  - `/docker/keesync-app` *(copy the contents of this repository's `server/` folder here)*
- **Create the project** in **Container Manager → Project → Create**:
  - **Project name**: `keesync`
  - **Path**: `/docker/keesync-app` → choose **Use existing `docker-compose.yml`**.
  - Set **`KP_ADVERTISE_HOST`** (your NAS LAN IP/hostname), **`KP_LAN_SUBNET`**, **`KP_DEFAULT_USER`**, and volume `/volume1/docker/keesync:/data` (in the Compose editor or via a `.env` file in `/docker/keesync-app`).
  - Click **Next → Done** (leave *Web Portal* unchecked). Container Manager builds and starts `keesync-server` automatically.
- **Pair your devices**:
  - Open **File Station → `docker/keesync/config/pair-qr-<user>.png`** and scan the QR code from your screen, **or**
  - Open **Container Manager → Container → `keesync-server` → Log** to copy the pairing URI, PIN (`XXXX-XXXX`), and verify code.
- **Manage users from GUI**: open **Container Manager → Container → `keesync-server` → Action → Open Terminal → Create → Launch with command** and run `/keesync-server -add-user <username>` or `/keesync-server -pair-pin -user <username>`.
- **Firewall & backup** *(optional)*: if **DSM Firewall** is enabled, allow **TCP 8443** for your LAN subnet only (never port-forward on your router), and include `/volume1/docker/keesync` in **Hyper Backup**.

#### Option C — Static Binary without Docker *(Proxmox LXC, Debian/Ubuntu/Alpine)*

- Build the standalone static binary (~7 MB, zero runtime dependencies, ~15 MB RAM):

```shell
make server
```

- Copy `server/dist/keesync-server` to `/usr/local/bin/keesync-server` on the server, create `/var/lib/keesync`, and add a `systemd` unit (`/etc/systemd/system/keesync-server.service`):

```ini
[Unit]
Description=KeeSync Local-Network Sync Server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/keesync-server
Environment=KP_DATA_DIR=/var/lib/keesync
Environment=KP_ADVERTISE_HOST=192.168.1.50:8443
Environment=KP_LAN_SUBNET=192.168.1.0/24
Environment=KP_DEFAULT_USER=default
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
```

- Enable, start, and view the initial pairing PIN/URI:

```shell
sudo systemctl daemon-reload
sudo systemctl enable --now keesync-server
journalctl -u keesync-server -n 40
```

#### Multi-User Management *(hot-reloaded, no restart needed)*

```shell
docker exec keesync-server /keesync-server -add-user maria       # create user + print QR & PIN
docker exec keesync-server /keesync-server -pair -user maria     # reprint compact QR & URI
docker exec keesync-server /keesync-server -pair-pin -user maria # issue a new 5-minute PIN
docker exec keesync-server /keesync-server -list-users           # list configured users
```

*(Without Docker, run `/usr/local/bin/keesync-server` directly with `KP_DATA_DIR=/var/lib/keesync` and the same flags.)*

---

### 2. Install Clients

#### Ubuntu 24+ *(Desktop / Laptop)*

- **Includes**: `keesync` background daemon & CLI, `systemd --user` unit, and native **`keesync-ui`** desktop app.
- **Build & install** the `.deb` package:

```shell
make install-deb
```

- **Pair & use**:
  - Open **KeeSync** from your applications menu (or run `keesync-ui`), pair via **8-character PIN** (confirming the server verify code) or **pairing URI**, and select your local KeePass folder.
  - Open your synced `.kdbx` files in **KeePassXC** — the background daemon keeps them synchronized automatically.

#### macOS 26+ *(Desktop / Laptop)*

- **Prerequisites**: Go 1.26+ and Xcode Command Line Tools (`xcode-select --install`).
- **Build** the `.dmg` bundle on your Mac:

```shell
make dmg
```

- **Install & pair**:
  - Mount `desktop/packaging/macos/dist/keesync_<version>_macos_arm64.dmg`.
  - Drag **KeeSync.app** to **Applications** and open it: the bundled `launchd` background daemon (`net.guarnie.keesync`) is registered and started automatically without `sudo`.
  - *(If macOS reports the downloaded ad-hoc signed app as "damaged", clear the browser quarantine flag once: `xattr -dr com.apple.quarantine /Applications/KeeSync.app`.)*
  - Pair with your server in **KeeSync** and open your synced `.kdbx` files in **KeePassXC**.

#### Android 14+ *(Phone / Tablet)*

- **Build** the debug APK (uses the bundled Gradle 9.9 wrapper; output in `android/app/build/outputs/apk/debug/app-debug.apk`):

```shell
make apk
```

- **Install** on your device using either method:
  - **Via ADB (USB or Wireless Debugging)**: enable *Developer Options → USB Debugging*, connect your phone, verify with `adb devices`, and run:
    ```shell
    make install-android
    ```
  - **Manual install**: copy `android/app/build/outputs/apk/debug/app-debug.apk` to your phone and open it from your file manager.
- **Pair & open in KeePassDX**:
  - Open **KeeSync**, scan the server's **compact QR code** (or enter the **8-character PIN** + server verification code).
  - In **KeePassDX**, choose **Open existing database → KeeSync → `<db>.kdbx`** (permanent SAF URI).

---

### 3. Import an Existing `.kdbx` Database

Always import existing KeePass databases **from a paired client (Desktop or Android)** — **do not** copy `.kdbx` files manually into the server's `users/` directory, because `keesync-server` validates KDBX headers and maintains atomic SHA-256 metadata (`meta.json`) and `history/` snapshots through the HTTP API.

- **From Desktop (`keesync-ui` on Ubuntu / macOS)**:
  - Pair with your server, open the **`⋮`** menu on the database card (e.g. `main.kdbx`), and choose **Import from .kdbx** *(or copy your file into the configured local KeePass folder as `<id>.kdbx` and click **Force sync** / run `keesync sync`)*.
- **From Android (`KeeSync`)**:
  - Pair with your server, tap **`⋮` → Import from .kdbx** on the database card, and select your existing `.kdbx` file. KeeSync imports it locally and uploads it to the server automatically on your home Wi-Fi.
- **Sync to other devices**:
  - Once uploaded from one client, all other paired devices pull it automatically (or you can add additional databases via **`+`** in the app).

---

## Server Environment Variables

| Variable | Default | Description |
| :--- | :--- | :--- |
| `KP_DATA_DIR` | `/data` | Persistent storage root (`config/`, `users/`). |
| `KP_LISTEN_ADDR` | `:8443` | HTTPS listen address (`8443` is the default client port). |
| `KP_ADVERTISE_HOST` | `192.168.1.50:8443` | Comma-separated LAN IPs or hostnames (`.local`, `.lan`) embedded in certificate SANs. |
| `KP_LAN_SUBNET` | `192.168.1.0/24` | Home Wi-Fi CIDR used by Android for zero-battery offline detection. |
| `KP_DEFAULT_USER` | `default` | Initial username created on first startup. |
| `KP_MAX_HISTORY` | `50` | Maximum historical `.kdbx` snapshots kept per user/database. |
| `KP_MAX_BODY_MB` | `100` | Maximum upload size in MiB. |
| `KP_TOKEN` | *(auto-generated)* | Optional fixed bearer token for the default user. |

---

## Conflict Resolution

If a database is edited offline on Android and simultaneously modified on desktop, the server rejects the overwrite (`409 Conflict`) and saves the conflicting copy under `conflicts/`. On Ubuntu or macOS, run:

```shell
keesync resolve
```

This invokes **`keepassxc-cli merge`** (KeePassXC's official merge engine), pushes the merged database, and removes the resolved conflict from the server.

---

## Building and Testing

The single source of truth for the release version is [`VERSION`](VERSION) (Semantic Versioning: `MAJOR.MINOR.PATCH`).

```shell
make help             # list all targets
make version          # print current version
make bump-patch       # increment patch version (X.Y.Z -> X.Y.Z+1)
make bump-minor       # increment minor version (X.Y.Z -> X.Y+1.0)
make bump-major       # increment major version (X.Y.Z -> X+1.0.0)
make tag              # create annotated git tag v<version>
make test             # run Go unit & race tests (server + desktop)
make server           # build static keesync-server Linux binary
make deb              # build Ubuntu .deb (keesync + keesync-ui)
make dmg              # build macOS .dmg (keesync + KeeSync.app on macOS)
make apk              # build Android 14+ debug APK (Gradle 9.9 + Java 25)
make apk-release      # build signed Android 14+ release APK
make all              # test and build everything
```

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the HTTP v1 API and protocol specification.

---

## Support

If you find KeeSync useful and would like to support its development, you can buy me a coffee on Ko-fi:

[![Buy me a coffee on Ko-fi](https://img.shields.io/badge/Buy%20me%20a%20coffee-Ko--fi-FF5E5B?style=for-the-badge&logo=ko-fi&logoColor=white)](https://ko-fi.com/sisco70)

---

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
