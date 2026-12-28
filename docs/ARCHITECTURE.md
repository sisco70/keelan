# KeeSync Architecture & Protocol (v1)

## 1. Design Principles

1. **Zero-Knowledge**: `keesync-server` and `KeeSync` clients never read or store your KeePass master password.
2. **LAN-only & Pinned TLS 1.3**: No ports exposed to the Internet. Clients validate the local IPv4 subnet and pin the server's exact X.509 certificate.
3. **Atomic Consistency (CAS)**: Writes require `If-Match: "<base_sha256>"` (or `*` for initial upload), protected by a per-database mutex with `fsync` + atomic `rename()`.
4. **Multi-User Isolation**: Each family member has an independent 192-bit bearer token in `/data/config/users.json` and isolated storage under `/data/users/<user>/`.
5. **Data Safety**: Previous versions are archived automatically in `history/<db>/` (default 50 versions), KDBX magic bytes (`03 d9 a2 9a`) are validated before write, and `409 Conflict` uploads are preserved in `conflicts/<db>/` for merging via `keesync resolve` (`keepassxc-cli merge`).

## 2. Compact Pairing URI & Short PIN

- **Compact QR / URI (~129 chars)**:
  `keesync://pair?h=<host>&f=<sha256_b64url>&t=<token_b64url>&s=<subnet>`
  *(Port `8443` is implicit when omitted; works with IPv4, `.local`, `.lan`, or bare hostnames.)*
- **Short PIN (headless / manual)**:
  Single-use 8-character PIN (`XXXX-XXXX`, 5-minute TTL, max 5 attempts) exchanged via `POST /v1/pair/exchange` after visual verification of the 8-character server fingerprint code.

## 3. HTTP v1 Endpoints

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/v1/health` | Fast LAN reachability probe |
| `GET` | `/v1/cert` | Server public X.509 DER certificate |
| `POST` | `/v1/pair/exchange` | Exchange single-use PIN for user token + subnet |
| `GET` | `/v1/vaults` | List authenticated user's databases |
| `GET` | `/v1/vaults/{id}/meta` | Database metadata (`sha256`, `size`, `modified_at`, `updated_by`, `conflicts_count`) |
| `GET` | `/v1/vaults/{id}` | Download `.kdbx` (`ETag`, supports `If-None-Match`) |
| `PUT` | `/v1/vaults/{id}` | Atomic CAS upload (`If-Match`, `X-Device-Name`), returns `409 Conflict` on mismatch |
| `GET/POST` | `/v1/vaults/{id}/conflicts` | List or upload conflict copies |
| `GET/DELETE` | `/v1/vaults/{id}/conflicts/{name}` | Download or remove resolved conflict |
