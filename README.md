![KeeLan](docs/icons/keelan-banner.svg)

[![Version](https://img.shields.io/github/v/tag/sisco70/keelan?label=version&color=2e7d32)](https://github.com/sisco70/keelan/releases)
[![Go](https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Android](https://img.shields.io/badge/Android-14%2B-3DDC84?logo=android&logoColor=white)](https://developer.android.com/)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Support on Ko-fi](https://img.shields.io/badge/Support%20on-Ko--fi-FF5E5B?logo=ko-fi&logoColor=white)](https://ko-fi.com/sisco70)

Fast, battery-efficient, local-network synchronization for **[KeePass](https://keepass.info/) (`.kdbx`)** databases across **Android ([KeePassDX](https://www.keepassdx.com/))**, **Ubuntu / Linux**, **macOS**, and **Windows 10/11 ([KeePassXC](https://keepassxc.org/))** using a lightweight, multi-user self-hosted server.

- **Zero-Knowledge & LAN-only**: never asks for or stores your KeePass master password; works strictly on your local network over **TLS 1.3** with strict **X.509 certificate pinning**.
- **Self-service onboarding**: new users on the LAN register their own username directly from any client (existing accounts remain protected), and add additional devices independently via live **QR code + 5-minute PIN** on Desktop and Android.
- **Optional Server Admin Web UI (`/admin`)**: enabled via `KP_ADMIN_PASSWORD` to toggle open registration ON/OFF, inspect user storage, issue recovery PINs, revoke tokens, or remove users — with zero access to vault contents.
- **Zero battery outside Wi-Fi**: on Android, cellular/offline access is 100% local with zero network traffic; pending edits sync automatically on Wi-Fi reconnect plus a battery-friendly 30-minute Wi-Fi check.
- **Atomic consistency (CAS) & automatic backups**: every upload checks `If-Match: <sha256>` under a per-database mutex, archives previous versions in `history/`, validates KDBX headers, and isolates concurrent edits in `conflicts/` for safe merging via `keepassxc-cli merge`.

---

## Server & Clients at a Glance

Download pre-built installers, static server binaries, and signed APKs from **[GitHub Releases](https://github.com/sisco70/keelan/releases)** — or pull the multi-arch server container from **[GitHub Container Registry](https://github.com/sisco70/keelan/pkgs/container/keelan-server)**.

![KeeLan Android Light & Dark](docs/screenshots/android-showcase.png)

*Shown above: **Android 14+** (Material 3 Light & Dark). The **Ubuntu / Linux**, **macOS**, and **Windows 10/11** desktop apps mirror the exact same layout and workflow, adding a one-click **Start / Stop daemon** toggle.*

| Component | Package / Image | Highlights |
| :--- | :--- | :--- |
| **Server (`keelan-server`)** | `ghcr.io/sisco70/keelan-server:latest` · `keelan-server_<ver>_linux_{amd64,arm64}` | Single Go binary (`FROM scratch`, ~15 MB RAM) · TLS 1.3 · CAS · optional `/admin` Web UI |
| **Android 14+** | `keelan-<ver>.apk` | Signed release APK · Self-register / QR / PIN · permanent SAF URIs for **KeePassDX** |
| **Ubuntu / Linux** | `keelan_<ver>_amd64.deb` | Native GTK / WebKitGTK UI · `systemd --user` daemon · **KeePassXC** |
| **macOS 26+** | `keelan_<ver>_macos_arm64.dmg` | Drag-and-drop `KeeLan.app` · auto `launchd` daemon · **KeePassXC** |
| **Windows 10 / 11** | `keelan_<ver>_windows_amd64_setup.exe` | Per-user installer (no UAC) · silent background daemon · **KeePassXC** |

---

## Architecture

![KeeLan Architecture](docs/architecture.svg)

---

## 1. Install the Server (`keelan-server`)

On first start, `keelan-server` automatically generates a **10-year ECDSA P-256 TLS certificate** (with SANs for your LAN IP, `.local`, and `.lan` hostnames), auto-detects your LAN IP and CIDR subnet if not specified, and prints its **TLS verification code** (`XXXX-XXXX`).

Choose the installation method for your environment:

### Option A — Docker / Docker Compose *(Linux, Proxmox VM, Raspberry Pi, TrueNAS)*

Uses the pre-built multi-arch image (`linux/amd64` + `linux/arm64`) from GitHub Container Registry.

Create a `docker-compose.yml` (or copy [`server/docker-compose.yml`](server/docker-compose.yml)):

```yaml
services:
  keelan-server:
    image: ghcr.io/sisco70/keelan-server:latest
    container_name: keelan-server
    restart: unless-stopped
    ports:
      - "8443:8443" # LAN only — never port-forward on your router
    environment:
      - KP_ADVERTISE_HOST=192.168.1.50:8443 # your server LAN IP or .lan/.local hostname
      - KP_LAN_SUBNET=192.168.1.0/24        # your LAN CIDR
      - KP_ALLOW_REGISTER=true              # allow new users on the LAN to self-register
      - KP_ADMIN_PASSWORD=                  # optional: set a strong password to enable /admin
    volumes:
      - ./data:/data
    read_only: true
    security_opt:
      - no-new-privileges:true
    mem_limit: 64m
```

- **Start:** `docker compose up -d && docker logs keelan-server`
- **Upgrade:** `docker compose pull && docker compose up -d`
- **Uninstall:** `docker compose down` *(remove `./data` manually if you also want to delete stored vaults and certificates)*.

### Option B — Synology NAS *(Container Manager — GUI, no SSH)*

Pulls `ghcr.io/sisco70/keelan-server:latest` directly from GitHub Container Registry:

1. In **File Station**, create a persistent data folder: `/docker/keelan`.
2. In **Container Manager → Project → Create**:
   - **Project name**: `keelan`
   - **Path**: `/docker/keelan` → choose **Create `docker-compose.yml`** and paste the Compose snippet from **Option A**, setting `KP_ADVERTISE_HOST` (e.g. `diskstation.lan:8443`), `KP_LAN_SUBNET` (e.g. `192.168.0.0/24`), optional `KP_ADMIN_PASSWORD`, and volume `/volume1/docker/keelan:/data`.
   - Click **Next → Done** (leave *Web Portal* unchecked).
3. *(Optional)*: if **DSM Firewall** is enabled, allow **TCP 8443** for your LAN subnet only, and include `/volume1/docker/keelan` in **Hyper Backup**.
- **Upgrade:** open the `keelan` project in Container Manager and update/recreate the image.
- **Uninstall:** delete the `keelan` project in Container Manager *(vault data in `/docker/keelan` is preserved until you delete the folder in File Station)*.

### Option C — Linux without Docker *(Proxmox LXC, Debian/Ubuntu, Raspberry Pi)*

Run the interactive 1-command installer (downloads the verified `amd64`/`arm64` static binary, auto-detects your LAN IP and subnet as editable defaults, configures a hardened `systemd` service, and starts `keelan-server`):

```shell
curl -fsSL https://raw.githubusercontent.com/sisco70/keelan/main/server/install-server.sh | sudo bash
```

- **Custom IP / subnet / options via flags** *(non-interactive)*:
  ```shell
  curl -fsSL https://raw.githubusercontent.com/sisco70/keelan/main/server/install-server.sh \
    | sudo bash -s -- --yes --host keelan.lan:8443 --subnet 10.20.0.0/16 --admin-password "your-strong-password"
  ```
- **Upgrade:** re-run the installer command (updates only the binary and preserves `/etc/keelan/server.env` and `/var/lib/keelan`).
- **Uninstall:**
  ```shell
  curl -fsSL https://raw.githubusercontent.com/sisco70/keelan/main/server/install-server.sh | sudo bash -s -- --uninstall
  ```
  *(Stops and removes the `systemd` unit and `/usr/local/bin/keelan-server`; `/var/lib/keelan` and `/etc/keelan` are preserved until you remove them manually.)*

---

## 2. Install Clients

### Ubuntu / Linux *(Desktop / Laptop)*
- **Install:** download `keelan_<version>_amd64.deb` from [GitHub Releases](https://github.com/sisco70/keelan/releases) and run:
  ```shell
  sudo apt install ./keelan_<version>_amd64.deb
  ```
  *(Or build locally with `make install-deb`.)*
- **Use:** open **KeeLan** from your applications menu, start/stop the `systemd --user` background daemon from the UI, and open your synced `.kdbx` files in **KeePassXC**.
- **Uninstall:** `sudo apt remove keelan` *(automatically stops the daemon and removes the `systemd --user` autostart link; remove `~/.config/keelan` manually to clear local config)*.

### macOS 26+ *(Desktop / Laptop)*
- **Install:** download `keelan_<version>_macos_arm64.dmg` from [GitHub Releases](https://github.com/sisco70/keelan/releases), mount it, drag **KeeLan.app** to **Applications**, and open it. The bundled `launchd` background daemon (`keelan-daemon`) is registered and started automatically without `sudo`.
  - *(If macOS reports the ad-hoc signed app as "damaged", run once in Terminal: `xattr -dr com.apple.quarantine /Applications/KeeLan.app`.)*
- **Use:** open your synced `.kdbx` files in **KeePassXC**. Quit the UI anytime with `⌘Q` — the background daemon continues syncing silently with no Dock icon.
- **Uninstall:** move **KeeLan.app** to Trash (`launchd` stops the daemon automatically). To also remove the plist and config:
  ```shell
  launchctl unload -w ~/Library/LaunchAgents/net.guarnie.keelan.plist 2>/dev/null || true
  rm -f ~/Library/LaunchAgents/net.guarnie.keelan.plist
  rm -rf ~/Library/Application\ Support/keelan
  ```

### Windows 10 / 11 *(Desktop / Laptop)*
- **Install:** download and run `keelan_<version>_windows_amd64_setup.exe` from [GitHub Releases](https://github.com/sisco70/keelan/releases) *(per-user installer, no administrator rights required; if SmartScreen prompts, click **More info → Run anyway**)*.
- **Use:** open **KeeLan** from the Start Menu, control the silent background daemon with **Start daemon / Stop daemon**, and open your synced `.kdbx` files in **KeePassXC** from `%USERPROFILE%\KeePass`.
- **Uninstall:** uninstall **KeeLan** from *Windows Settings → Apps* *(automatically stops `keelan-daemon.exe` and removes its `HKCU\...\Run` autostart entry)*.

### Android 14+ *(Phone / Tablet)*
- **Install:** download the signed `keelan-<version>.apk` from [GitHub Releases](https://github.com/sisco70/keelan/releases) (or track updates automatically with **Obtainium** using `https://github.com/sisco70/keelan`).
- **Use:** grant Local Network access when prompted on Android 17+, connect to your server, and in **KeePassDX** choose **Open existing database → KeeLan → `<db>.kdbx`** (permanent SAF URI).

---

## 3. Connect Devices & Manage Users

### First Device *(New User)*
1. Open **KeeLan** on Desktop or Android and select **New user**.
2. Enter your **Server** (`keelan.lan` or IP) and choose a **Username** (e.g. `alex`).
3. Confirm the server's **TLS verification code** (`XXXX-XXXX`). KeeLan creates your isolated account and starts syncing immediately. Existing usernames are always rejected (`409 Conflict`).

### Additional Devices *(Self-Service)*
1. On any already-paired Desktop or Android device, click **Pair device** (or **Pair**) in the top bar.
2. KeeLan displays a **QR code**, a **5-minute single-use PIN** with live countdown, and a **Copy URI** button for your own account.
3. On your new device, select **Existing user** and scan the QR code or enter the PIN.

### Server Admin Web UI *(Optional)*
When `KP_ADMIN_PASSWORD` is configured on the server, open `https://<server>:8443/admin` in any browser on your LAN:

![KeeLan Server Admin Web UI](docs/screenshots/admin-web.png)

- **Toggle Open LAN Registration (ON/OFF)** at any time (persisted across restarts).
- **View users**, vault counts, and storage usage *(vault contents remain zero-knowledge)*.
- **Issue a Recovery PIN / QR** if a user loses all their devices, **Revoke** a user's token immediately, **Delete** a user, or pre-create users manually.

*(Server CLI flags `-add-user`, `-pair-pin`, `-pair`, and `-list-users` are also available.)*

---

## 4. Import an Existing `.kdbx` Database

Always import existing KeePass databases **from a paired client (Desktop or Android)** — do not copy `.kdbx` files directly into the server's `users/` directory, because `keelan-server` validates KDBX headers and maintains atomic SHA-256 metadata (`meta.json`) and `history/` snapshots through the HTTP API.

- **Desktop (`keelan-ui`)**: open the **`⋮`** menu on a database card and choose **Import from .kdbx** *(or copy your file into the local KeePass folder as `<id>.kdbx` and click **Force sync**)*.
- **Android (`KeeLan`)**: tap **`⋮` → Import from .kdbx** on the database card and pick your existing `.kdbx` file.
- **Sync to other devices**: once uploaded from one client, all other paired devices pull it automatically (add extra databases via **`+`**).

---

## Server Environment Variables

| Variable | Default | Description |
| :--- | :--- | :--- |
| `KP_DATA_DIR` | `/data` | Persistent storage root (`config/`, `users/`). |
| `KP_LISTEN_ADDR` | `:8443` | HTTPS listen address (`8443` is the default client port). |
| `KP_ADVERTISE_HOST` | *(auto-detected LAN IP)* | Comma-separated LAN IPs or hostnames (`.local`, `.lan`) embedded in certificate SANs. |
| `KP_LAN_SUBNET` | *(auto-detected CIDR)* | LAN CIDR used by Android for zero-battery offline detection. |
| `KP_ALLOW_REGISTER` | `true` | Allow new users on the LAN to self-register (`POST /v1/register`). |
| `KP_MAX_USERS` | `50` | Maximum number of users allowed to register. |
| `KP_ADMIN_PASSWORD` | *(disabled)* | Password to enable the optional `/admin` Web UI. |
| `KP_MAX_HISTORY` | `50` | Maximum historical `.kdbx` snapshots kept per user/database. |
| `KP_MAX_BODY_MB` | `100` | Maximum upload size in MiB. |
| `KP_DEFAULT_USER` | *(none)* | Optional pre-created user on startup. |
| `KP_TOKEN` | *(auto-generated)* | Optional fixed bearer token for `KP_DEFAULT_USER`. |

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
make dmg              # build macOS .dmg (keelan-daemon + KeeLan.app on macOS)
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
