![KeeLan](docs/icons/keelan-banner.svg)

[![Version](https://img.shields.io/github/v/tag/sisco70/keelan?label=version&color=2e7d32)](https://github.com/sisco70/keelan/releases)
[![Go](https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Android](https://img.shields.io/badge/Android-14%2B-3DDC84?logo=android&logoColor=white)](https://developer.android.com/)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Support on Ko-fi](https://img.shields.io/badge/Support%20on-Ko--fi-FF5E5B?logo=ko-fi&logoColor=white)](https://ko-fi.com/sisco70)

Fast, battery-efficient, local-network synchronization for **[KeePass](https://keepass.info/) (`.kdbx`)** databases across **Android ([KeePassDX](https://www.keepassdx.com/))**, **Ubuntu / Linux**, **macOS**, and **Windows 10/11 ([KeePassXC](https://keepassxc.org/))** using a lightweight, multi-user self-hosted server.

- **Zero-Knowledge & LAN-only**: never asks for or stores your KeePass master password; works strictly on your local network over **TLS 1.3** with strict **X.509 certificate pinning**.
- **Consistent native UI across all platforms**: clean desktop apps (Go + Wails v3) for **Ubuntu**, **macOS**, and **Windows** with one-click background daemon control, plus a native **Android 14+** app (Kotlin + Material 3) with permanent SAF URIs (`content://net.guarnie.keelan.documents/document/<db>.kdbx`) for KeePassDX.
- **Zero battery outside Wi-Fi**: on Android, cellular/offline access is 100% local with zero network traffic; pending edits sync automatically on Wi-Fi reconnect plus a battery-friendly 30-minute Wi-Fi check.
- **Atomic consistency (CAS) & automatic backups**: every upload checks `If-Match: <sha256>` under a per-database mutex, archives previous versions in `history/`, validates KDBX headers, and isolates concurrent edits in `conflicts/` for safe merging via `keepassxc-cli merge`.
- **Multi-user support**: isolated per-user storage and independent bearer tokens, hot-reloaded without restarting the server.

---

## Clients at a Glance

Download pre-built installers and signed APKs directly from **[GitHub Releases](https://github.com/sisco70/keelan/releases)** — no terminal commands required on any platform.

![KeeLan Android Light & Dark](docs/screenshots/android-showcase.png)

*Shown above: **Android 14+** (Material 3 Light & Dark). The **Ubuntu / Linux**, **macOS**, and **Windows 10/11** desktop apps mirror the exact same clean layout and workflow, adding a one-click **Start / Stop daemon** toggle.*

| Platform | Package | Highlights |
| :--- | :--- | :--- |
| **Android 14+** | `keelan-<ver>.apk` | Signed release APK · QR / PIN pairing · permanent SAF URIs for **KeePassDX** |
| **Ubuntu / Linux** | `keelan_<ver>_amd64.deb` | Native GTK / WebKitGTK UI · `systemd --user` daemon · **KeePassXC** |
| **macOS 26+** | `keelan_<ver>_macos_arm64.dmg` | Drag-and-drop `KeeLan.app` · auto `launchd` daemon · **KeePassXC** |
| **Windows 10 / 11** | `keelan_<ver>_windows_amd64_setup.exe` | Per-user installer (no UAC) · silent background daemon · **KeePassXC** |

---

## Architecture

![KeeLan Architecture](docs/architecture.svg)

---

## Quick Start

### 1. Install and Start the Server (`keelan-server`)

On first start, `keelan-server` automatically generates:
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
docker logs keelan-server
```

#### Option B — Synology NAS *(Container Manager — GUI, no SSH required)*

- **Create folders** in **File Station** inside the `docker` shared folder:
  - `/docker/keelan` *(persistent data: databases, history, conflicts, TLS cert, users)*
  - `/docker/keelan-app` *(copy the contents of this repository's `server/` folder here)*
- **Create the project** in **Container Manager → Project → Create**:
  - **Project name**: `keelan`
  - **Path**: `/docker/keelan-app` → choose **Use existing `docker-compose.yml`**.
  - Set **`KP_ADVERTISE_HOST`** (your NAS LAN IP/hostname), **`KP_LAN_SUBNET`**, **`KP_DEFAULT_USER`**, and volume `/volume1/docker/keelan:/data` (in the Compose editor or via a `.env` file in `/docker/keelan-app`).
  - Click **Next → Done** (leave *Web Portal* unchecked). Container Manager builds and starts `keelan-server` automatically.
- **Pair your devices**:
  - Open **File Station → `docker/keelan/config/pair-qr-<user>.png`** and scan the QR code from your screen, **or**
  - Open **Container Manager → Container → `keelan-server` → Log** to copy the pairing URI, PIN (`XXXX-XXXX`), and verify code.
- **Manage users from GUI**: open **Container Manager → Container → `keelan-server` → Action → Open Terminal → Create → Launch with command** and run `/keelan-server -add-user <username>` or `/keelan-server -pair-pin -user <username>`.
- **Firewall & backup** *(optional)*: if **DSM Firewall** is enabled, allow **TCP 8443** for your LAN subnet only (never port-forward on your router), and include `/volume1/docker/keelan` in **Hyper Backup**.

#### Option C — Static Binary without Docker *(Proxmox LXC, Debian/Ubuntu/Alpine)*

- Build the standalone static binary (~7 MB, zero runtime dependencies, ~15 MB RAM):

```shell
make server
```

- Copy `server/dist/keelan-server` to `/usr/local/bin/keelan-server` on the server, create `/var/lib/keelan`, and add a `systemd` unit (`/etc/systemd/system/keelan-server.service`):

```ini
[Unit]
Description=KeeLan Local-Network Sync Server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/keelan-server
Environment=KP_DATA_DIR=/var/lib/keelan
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
sudo systemctl enable --now keelan-server
journalctl -u keelan-server -n 40
```

#### Multi-User Management *(hot-reloaded, no restart needed)*

```shell
docker exec keelan-server /keelan-server -add-user maria       # create user + print QR & PIN
docker exec keelan-server /keelan-server -pair -user maria     # reprint compact QR & URI
docker exec keelan-server /keelan-server -pair-pin -user maria # issue a new 5-minute PIN
docker exec keelan-server /keelan-server -list-users           # list configured users
```

*(Without Docker, run `/usr/local/bin/keelan-server` directly with `KP_DATA_DIR=/var/lib/keelan` and the same flags.)*

---

### 2. Install Clients

#### Ubuntu 24+ *(Desktop / Laptop)*

- **Install from GitHub Releases**: download `keelan_<version>_amd64.deb` from [GitHub Releases](https://github.com/sisco70/keelan/releases) and install it (`sudo apt install ./keelan_<version>_amd64.deb`) — or build locally with `make install-deb`.
- **Includes**: `keelan` background daemon & CLI, `systemd --user` unit, and native **`keelan-ui`** desktop app.
- **Pair & use**:
  - Open **KeeLan** from your applications menu, pair via **8-character PIN** (confirming the server verify code) or **pairing URI**, and select your local KeePass folder.
  - Start/stop the background daemon directly from the UI; open your synced `.kdbx` files in **KeePassXC**.

#### macOS 26+ *(Desktop / Laptop)*

- **Install from GitHub Releases**: download `keelan_<version>_macos_arm64.dmg` from [GitHub Releases](https://github.com/sisco70/keelan/releases) — or build locally on your Mac with `make dmg`.
- **Install & pair**:
  - Mount the `.dmg`, drag **KeeLan.app** to **Applications**, and open it: the bundled `launchd` background daemon (`net.guarnie.keelan`) is registered and started automatically without `sudo`.
  - *(If macOS reports the downloaded ad-hoc signed app as "damaged", clear the browser quarantine flag once: `xattr -dr com.apple.quarantine /Applications/KeeLan.app`.)*
  - Pair with your server in **KeeLan** and open your synced `.kdbx` files in **KeePassXC**.

#### Windows 10 / 11 *(Desktop / Laptop)*

- **Install from GitHub Releases**: download `keelan_<version>_windows_amd64_setup.exe` from [GitHub Releases](https://github.com/sisco70/keelan/releases) and run the installer *(per-user, no administrator rights required; if SmartScreen prompts, click **More info → Run anyway**)*.
- **Pair & sync**:
  - Open **KeeLan** from the Start Menu and pair via **8-character PIN** or **Pairing URI**.
  - Start or stop the silent background sync daemon directly from the **Start daemon / Stop daemon** button in the UI (no terminal commands needed).
  - Open your synced `.kdbx` files in **KeePassXC** from `%USERPROFILE%\KeePass`.

#### Android 14+ *(Phone / Tablet)*

- **Install from GitHub Releases**: download the signed `keelan-<version>.apk` from [GitHub Releases](https://github.com/sisco70/keelan/releases) (or track updates automatically with **Obtainium** using `https://github.com/sisco70/keelan`) — or build locally with `make apk` / `make apk-release`.
- **Pair & open in KeePassDX**:
  - Open **KeeLan**, grant Local Network access when prompted on Android 17+, and scan the server's **compact QR code** (`pair-qr-<user>.png`) or enter the **8-character PIN** + server verification code.
  - In **KeePassDX**, choose **Open existing database → KeeLan → `<db>.kdbx`** (permanent SAF URI).

---

### 3. Import an Existing `.kdbx` Database

Always import existing KeePass databases **from a paired client (Desktop or Android)** — **do not** copy `.kdbx` files manually into the server's `users/` directory, because `keelan-server` validates KDBX headers and maintains atomic SHA-256 metadata (`meta.json`) and `history/` snapshots through the HTTP API.

- **From Desktop (`keelan-ui` on Ubuntu / macOS / Windows)**:
  - Pair with your server, open the **`⋮`** menu on the database card (e.g. `main.kdbx`), and choose **Import from .kdbx** *(or copy your file into the configured local KeePass folder as `<id>.kdbx` and click **Force sync** / run `keelan sync`)*.
- **From Android (`KeeLan`)**:
  - Pair with your server, tap **`⋮` → Import from .kdbx** on the database card, and select your existing `.kdbx` file. KeeLan imports it locally and uploads it to the server automatically on your home Wi-Fi.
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

If a database is edited offline on Android and simultaneously modified on desktop, the server rejects the overwrite (`409 Conflict`) and saves the conflicting copy under `conflicts/`. On Ubuntu, macOS, or Windows, run:

```shell
keelan resolve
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
make server           # build static keelan-server Linux binary
make deb              # build Ubuntu .deb (keelan + keelan-ui)
make dmg              # build macOS .dmg (keelan + KeeLan.app on macOS)
make apk              # build Android 14+ debug APK (Gradle 9.9 + Java 25)
make apk-release      # build signed Android 14+ release APK
make all              # test and build everything
```

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the HTTP v1 API and protocol specification.

---

## Support

If you find KeeLan useful and would like to support its development, you can buy me a coffee on Ko-fi:

[![Buy me a coffee on Ko-fi](https://img.shields.io/badge/Buy%20me%20a%20coffee-Ko--fi-FF5E5B?style=for-the-badge&logo=ko-fi&logoColor=white)](https://ko-fi.com/sisco70)

---

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
