# KeeSync

[![Release](https://img.shields.io/github/v/release/sisco70/keesync?include_prereleases)](https://github.com/sisco70/keesync/releases)
[![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Android](https://img.shields.io/badge/Android-14%2B-3DDC84?logo=android&logoColor=white)](https://developer.android.com/)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

Fast, battery-efficient, local-network synchronization for **KeePass (`.kdbx`)** databases across **Android (KeePassDX)**, **Ubuntu 24+**, and **macOS 26+ (KeePassXC)** using a lightweight, multi-user self-hosted server.

- **Zero-Knowledge & LAN-only**: never asks for or stores your KeePass master password; works strictly on your local network over **TLS 1.3** with strict **X.509 certificate pinning**.
- **Permanent Android SAF URIs**: implements a custom Android `DocumentsProvider` (`content://net.guarnie.keesync.documents/document/<db>.kdbx`) with atomic staging writes — eliminating the broken-SAF issue common with file-sync apps on KeePassDX.
- **Zero battery outside Wi-Fi**: on Android, cellular/offline access is 100% local with zero network traffic; pending edits sync automatically on Wi-Fi reconnect plus a battery-friendly 30-minute Wi-Fi check.
- **Atomic consistency (CAS) & automatic backups**: every upload checks `If-Match: <sha256>` under a per-database mutex, archives previous versions in `history/`, validates KDBX headers, and isolates concurrent edits in `conflicts/` for safe merging via `keepassxc-cli merge`.
- **Multi-user family support**: isolated per-user storage and independent bearer tokens, hot-reloaded without restarting the server.

---

## At a Glance

```text
┌─────────────────────────────────────────────────────────────────────────┐
│                          LOCAL NETWORK (LAN)                            │
│                                                                         │
│   ┌────────────────────────┐      TLS 1.3 + Certificate Pinning         │
│   │  keesync-server        │◄───────────────────────────────────────┐   │
│   │  (Docker / Proxmox LXC │      REST v1 + Atomic CAS (SHA-256)    │   │
│   │   / Synology / Linux)  │◄─────────────────────────┐             │   │
│   │  • /data/users/<user>/ │                          │             │   │
│   │  • history/ & conflicts│                          │             │   │
│   └────────────────────────┘                          │             │   │
│                                                       │             │   │
│   ┌───────────────────────────────┐    ┌──────────────┴──────────┐  │   │
│   │  Android 14–16 (Kotlin)       │    │ Ubuntu 24+ / macOS 26+  │  │   │
│   │  • Custom DocumentsProvider   │    │ • keesync silent daemon │  │   │
│   │    └─► KeePassDX (stable URI) │    │   (systemd / launchd)   │  │   │
│   │  • Multi-DB + Import/Export   │    │ • keesync-ui native GUI │  │   │
│   │  • Compact QR & Short PIN     │    │   (Wails v2 WebView)    │  │   │
│   └───────────────────────────────┘    └─────────────────────────┘  │   │
└─────────────────────────────────────────────────────────────────────────┘
```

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

#### Multi-User Family Management (hot-reloaded, no restart needed)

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
make apk              # build Android 14-16 APK (Gradle 9.3.1 + Java 25)
make all              # test and build everything
```

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the HTTP v1 API and protocol specification.

---

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
