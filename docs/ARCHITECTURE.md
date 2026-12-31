# KeeLan Architecture & Protocol (v1)

## 1. Design Principles

1. **Zero-Knowledge**: `keelan-server` and `KeeLan` clients never read or store your KeePass master password.
2. **LAN-only & Pinned TLS 1.3**: No ports exposed to the Internet. Clients validate the local IPv4 subnet and pin the server's exact X.509 certificate.
3. **Atomic Consistency (CAS)**: Writes require `If-Match: "<base_sha256>"` (or `*` for initial upload), protected by a per-database mutex with `fsync` + atomic `rename()`.
4. **Multi-User Isolation**: Each user has an independent 192-bit bearer token in `/data/config/users.json` and isolated storage under `/data/users/<user>/`.
5. **Data Safety**: Previous versions are archived automatically in `history/<db>/` (default 50 versions), KDBX magic bytes (`03 d9 a2 9a`) are validated before write, and `409 Conflict` uploads are preserved in `conflicts/<db>/` for merging via `keelan resolve` (`keepassxc-cli merge`).

## 2. Onboarding & Pairing

- **Open LAN Registration (`POST /v1/register`)**:
  New users on the LAN can register an unused username (case-insensitive uniqueness, rate-limited per IP, capped by `KP_MAX_USERS`) over pinned TLS 1.3 after confirming the server's 8-character TLS verify code. Existing usernames always return `409 Conflict`.
- **Self-Service Device Pairing (`POST /v1/me/pair`)**:
  Any authenticated user can generate a 5-minute single-use PIN (`XXXX-XXXX`), compact QR PNG, and pairing URI (`keelan://pair?h=<host>&f=<sha256_b64url>&t=<token_b64url>&s=<subnet>`) for their own account. Active PINs are stored per-user so multiple users can pair concurrently.
- **Optional Server Admin Web UI (`/admin`)**:
  Mounted only when `KP_ADMIN_PASSWORD` is configured. Protected by constant-time SHA-256 password verification, per-IP login rate limiting, in-memory `HttpOnly; Secure; SameSite=Strict` session cookies, strict CSP, and `X-Requested-With` / `Sec-Fetch-Site` anti-CSRF checks. Admin cannot read or download user vaults.

## 3. HTTP v1 Endpoints

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/v1/health` | Fast LAN reachability probe (`ok`, `version`, `allow_register`) |
| `GET` | `/v1/cert` | Server public X.509 DER certificate |
| `POST` | `/v1/register` | Register a brand-new user when Open LAN Registration is enabled (`409` if exists) |
| `POST` | `/v1/pair/exchange` | Exchange a single-use per-user PIN for bearer token + subnet |
| `GET` | `/v1/me` | Authenticated user identity |
| `POST` | `/v1/me/pair` | Self-service: issue a 5-minute PIN + QR PNG + URI for the authenticated user |
| `GET` | `/v1/vaults` | List authenticated user's databases |
| `GET` | `/v1/vaults/{id}/meta` | Database metadata (`sha256`, `size`, `modified_at`, `updated_by`, `conflicts_count`) |
| `GET` | `/v1/vaults/{id}` | Download `.kdbx` (`ETag`, supports `If-None-Match`) |
| `PUT` | `/v1/vaults/{id}` | Atomic CAS upload (`If-Match`, `X-Device-Name`), returns `409 Conflict` on mismatch |
| `GET/POST` | `/v1/vaults/{id}/conflicts` | List or upload conflict copies |
| `GET/DELETE` | `/v1/vaults/{id}/conflicts/{name}` | Download or remove resolved conflict |
| `GET` | `/admin` | *(Opt-in via `KP_ADMIN_PASSWORD`)* Embedded Server Admin Web UI |
| `POST` | `/admin/api/login` / `logout` | *(Opt-in)* Admin session login (rate-limited) and logout |
| `GET` | `/admin/api/status` | *(Opt-in)* Server status, registration toggle state, and user vault summaries |
| `POST` | `/admin/api/settings` | *(Opt-in)* Toggle `allow_register` ON/OFF (persisted to `config/settings.json`) |
| `POST/DELETE` | `/admin/api/users` / `{name}` | *(Opt-in)* Pre-create or remove users |
| `POST` | `/admin/api/users/{name}/pair` | *(Opt-in)* Issue a 5-minute recovery PIN + QR PNG for a user |
| `POST` | `/admin/api/users/{name}/rotate-token` | *(Opt-in)* Revoke/rotate a user's bearer token and return fresh pairing credentials |
