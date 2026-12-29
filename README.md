<!--suppress HtmlDeprecatedAttribute -->
<div align="center">
  <img src="desktop/packaging/ubuntu/keesync.svg" alt="KeeSync" width="96" height="96" />

  <h1>KeeSync</h1>

  <p>
    Fast, battery-efficient, local-network synchronization for <strong>KeePass (<code>.kdbx</code>)</strong> databases across <strong>Android (KeePassDX)</strong>, <strong>Ubuntu 24+</strong>, and <strong>macOS 26+ (KeePassXC)</strong> using a lightweight, multi-user self-hosted server.
  </p>

  <p>
    <a href="https://github.com/sisco70/keesync/releases"><img src="https://img.shields.io/github/v/tag/sisco70/keesync?label=version&color=2e7d32" alt="Version" /></a>
    <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white" alt="Go" /></a>
    <a href="https://developer.android.com/"><img src="https://img.shields.io/badge/Android-14%2B-3DDC84?logo=android&logoColor=white" alt="Android" /></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-blue.svg" alt="License" /></a>
    <a href="https://ko-fi.com/sisco70"><img src="https://img.shields.io/badge/Support%20on-Ko--fi-FF5E5B?logo=ko-fi&logoColor=white" alt="Support on Ko-fi" /></a>
  </p>
</div>

- **Zero-Knowledge & LAN-only**: never asks for or stores your KeePass master password; works strictly on your local network over **TLS 1.3** with strict **X.509 certificate pinning**.
- **Permanent Android SAF URIs**: implements a custom Android `DocumentsProvider` (`content://net.guarnie.keesync.documents/document/<db>.kdbx`) with atomic staging writes — eliminating the broken-SAF issue common with file-sync apps on KeePassDX.
- **Zero battery outside Wi-Fi**: on Android, cellular/offline access is 100% local with zero network traffic; pending edits sync automatically on Wi-Fi reconnect plus a battery-friendly 30-minute Wi-Fi check.
- **Atomic consistency (CAS) & automatic backups**: every upload checks `If-Match: <sha256>` under a per-database mutex, archives previous versions in `history/`, validates KDBX headers, and isolates concurrent edits in `conflicts/` for safe merging via `keepassxc-cli merge`.
- **Multi-user support**: isolated per-user storage and independent bearer tokens, hot-reloaded without restarting the server.

---

## Overview

<!--suppress HtmlDeprecatedAttribute -->
<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/architecture-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="docs/architecture-light.svg" />
    <img alt="KeeSync Architecture" src="docs/architecture-light.svg" width="840" />
  </picture>
</p>

---

## Quick Start

### 1. Start the Server (`keesync-server`)

Runs on **Synology NAS** (*Container Manager*), **Proxmox** (Docker VM/LXC or directly as a static binary in a lightweight LXC without Docker), **Raspberry Pi**, **TrueNAS**, or any Linux host:

```shell
cd server
cp .env.example .env   # set KP_ADVERTISE_HOST, KP_LAN_SUBNET, KP_DATA_PATH
docker compose up -d --build
```

On first start, `keesync-server` automatically generates a 10-year ECDSA P-256 TLS certificate (with SANs for your IP, `.local`, and `.lan` hostnames), a 192-bit bearer token, a **compact QR code** (~129 chars), and a **single-use 5-minute pairing PIN** (`XXXX-XXXX`).

> **Proxmox LXC (without Docker):** copy the static `keesync-server` binary (~7 MB, zero dependencies) into a minimal Debian/Alpine LXC and run it via `systemd` (~15 MB RAM total).

#### Synology NAS (Container Manager — GUI, no SSH required)

1. In **File Station**, create two folders inside the `docker` shared folder:
   - `/docker/keesync` *(persistent data: databases, history, conflicts, TLS cert, users)*
   - `/docker/keesync-app` *(copy the contents of this repository's `server/` folder here)*
2. Open **Container Manager → Project → Create**:
   - **Project name**: `keesync`
   - **Path**: `/docker/keesync-app` → choose **Use existing `docker-compose.yml`**.
   - In the Compose editor (or by uploading a `.env` file in `/docker/keesync-app`), set your NAS IP/hostname (`KP_ADVERTISE_HOST`), your home subnet (`KP_LAN_SUBNET`), your username (`KP_DEFAULT_USER`), and the volume path `/volume1/docker/keesync:/data`.
   - Click **Next → Done** (leave *Web Portal* unchecked). Container Manager will build and start `keesync-server` automatically.
3. **Pair your devices**:
   - Open **File Station → `docker/keesync/config/pair-qr-<user>.png`** and scan the compact QR code directly from your screen, **or**
   - Open **Container Manager → Container → `keesync-server` → Log** to view the pairing URI, 8-character PIN (`XXXX-XXXX`), and server verify code.
4. **Add users or issue a new PIN (GUI)**: open **Container Manager → Container → `keesync-server` → Action → Open Terminal → Create → Launch with command** and run:
   - `/keesync-server -add-user <username>`
   - `/keesync-server -pair-pin -user <username>`
5. *(Optional)* If **DSM Firewall** is enabled, allow **TCP 8443** for your LAN subnet only (never port-forward on your router), and include `/volume1/docker/keesync` in **Hyper Backup**.

#### Multi-User Management (hot-reloaded, no restart needed)

```shell
docker exec keesync-server /keesync-server -add-user maria       # create user + print QR & PIN
docker exec keesync-server /keesync-server -pair -user maria     # reprint compact QR & URI
docker exec keesync-server /keesync-server -pair-pin -user maria # issue a new 5-minute PIN
docker exec keesync-server /keesync-server -list-users           # list configured users
```

### 2. Install Clients

- **Ubuntu 24+** (`.deb` includes `keesync` daemon/CLI, `systemd --user` unit, and native `keesync-ui` desktop app):
  ```shell
  make install-deb
  ```
- **macOS 26+** (clone on your Mac with Go + Xcode Command Line Tools):
  ```shell
  make dmg
  ```
  Mount `desktop/packaging/macos/dist/keesync_0.1.0_macos_arm64.dmg`, drag **KeeSync.app** to Applications, and run `install-daemon.command`.
- **Android 14–16**:
  ```shell
  make install-android
  ```
  Scan the server's compact QR code with your phone camera (or pair with the 8-character PIN + server verification code). Then in **KeePassDX**, choose *Open existing database → KeeSync → `<db>.kdbx`*.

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

The single source of truth for the release version is [`VERSION`](VERSION) (`0.1.0`).

```shell
make help             # list all targets
make test             # run Go unit & race tests (server + desktop)
make server           # build static keesync-server Linux binary
make deb              # build Ubuntu .deb (keesync + keesync-ui)
make dmg              # build macOS .dmg (keesync + KeeSync.app on macOS)
make apk              # build Android 14-16 APK (Gradle 9.9 + Java 25)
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
