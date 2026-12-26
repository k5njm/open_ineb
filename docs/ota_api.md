# Beni (`LZ100`) Firmware OTA API Specification

Recovered from `libapp.so` (`com.mondorobotics.mondo.app` v1.0.85 via `blutter`, updated from v1.0.200 `libapp.so` and live `V26.12.22.61` transition bundle audit).

## Base URLs

- **Production:** `https://global-api.mondorobotics.com`
- **Pre-production:** `https://global-apipre.mondorobotics.com`
- **Test:** `https://global-apitest.mondorobotics.com`, `https://us-apitest.mondorobotics.com`

> All `/app/v1/files/*` endpoints require an authenticated Mondo user session (`HTTP 401 {"message":"Unauthorized"}` without credentials).

---

## 1. Account Authentication Endpoints

1. `GET /account/v1/rsa/pub-key` — Returns PEM RSA public key (`data.public_key`).
2. `POST /account/v1/verify/pwd` — Body: `{"account", "password", "region", "scene": "login"}` where `password` is Base64-encoded **RSA-OAEP (SHA-256 + MGF1-SHA256)**. Returns `data.flow_token`.
3. `POST /account/v1/login` — Body: `{"flow_token"}`. Returns `data.access_token`, `data.refresh_token`, `data.expires_in`, `data.uuid`.

---

## 2. Query Latest Firmware Package

**Endpoint:** `POST /app/v1/files/package/latest`  
*(Related: `POST /app/v1/files/package/list` — passing empty strings for `board_id`, `batch_id`, and `mondo_partition_size` lists all visible packages)*

### Observed Hardware Profiles

| `product_code` | `board_id` | `batch_id` | `mondo_partition_size` | Notes |
| :--- | :--- | :--- | :--- | :--- |
| `lz110` | `0x3001` | `lz100-PRE-20260601-001` | `1GB` | Production Beni firmware (`V26.11.19.01` `.plain.unsign`; **`V26.12.22.61+` ships as a `transition_bundle` (`schema=1`) with SK3-encrypted `.secure.sign` payloads**, ~1.12 GB) |
| `sisyphus` | `0x2005` | `unsigned` | `1GB` | Earlier dev/mass `plain.unsign.zip` builds (6 modules, ~773 MB) |

### Request (`GetLatestPackageReq`)

| JSON Field | Required | Notes |
| :--- | :---: | :--- |
| `board_id` | Yes | Default fallback in app: `"0x2005"` |
| `batch_id` | Yes | Default fallback in app: `"unsigned"`; runtime value from Zenoh `/cmd/common/get_crypto_info_rsp` (`CommonGetCryptoInfoRspData.batch_id`) |
| `mondo_partition_size` | Yes | Default fallback in app: `"1GB"`; runtime value from Zenoh `/cmd/common/get_partition_size_rsp` |
| `product_code` | Optional | Product identifier (e.g. `lz110`) |
| `device_sn` | Optional | Robot serial number (from battery bay label or `/cmd/robot/sn_rsp`) |
| `firmware_version` | Optional | Currently installed firmware version |
| `package_type` | Optional | Integer package type filter (`1` = production release, `2` = test) |
| `package_name` | Optional | Package name filter |
| `app_build_number` | Optional | Companion app build number string (e.g. `"1000200"` for v1.0.200) |
| `os_version` | Optional | Phone OS version (e.g. `"Android 15"`) |
| `platform` | Optional | Client OS string (`"android"` or `"ios"`) |
| `transition_bundle_schema` | **Required for `V26.12.22.61+`** | Integer (`1` in v1.0.200). Omitting this when the latest release is a two-stage transition bundle causes the server to return `base.code = 20008`, `msg = "firmware bundle requires a supported client"`. |

### Response (`GetLatestPackageRsp`)

Envelope: `{ "base": { "code", "msg", "timestamp" }, "data": { ... } }`

Data fields:
- `package_id`, `package_name`, `package_version`, `package_status`, `status_name`
- `package_type`, `package_type_name`, `product_code`
- `board_id`, `batch_id`, `mondo_partition_size`
- `file_size`, `sha256`, `firmware_count`
- **`oss_path`** — Passed as `sub_path` to `getDownloadUrl`
- `release_note`, `description`, `operator`, `create_time`, `publish_time`, `milestone`
- **`transition_package`** (`bool`) & **`transition_bundle`** (`{ schema, bootstrap: { entry, sha256, size, version, original_filename }, normal: { entry, sha256, size, version, original_filename } }`) — Present on two-stage updates such as `V26.12.22.61` (`U3过渡包`), where the downloaded ZIP contains `bundle-manifest.json`, `bootstrap.user_ota.zip` (`.plain.unsign` live `md_upgrade` swap), and `normal.user_ota.zip` (`.secure.sign` SK3-encrypted payload).
- **`module_versions`** — List of `{ module_code, version }` entries across X5, A3, and MCUs.
- `compatibility` (`AppFirmwareCompatibility`: `rule_id`, `rule_revision`, `kind`, `firmware_version`, `target_firmware_version`, `app_update`)

---

## 3. Resolve Presigned Download URL

**Endpoint:** `POST /app/v1/files/getDownloadUrl`

### Request
- `type` (integer): `1` = firmware packages (`mondo-package-manager`), `3` = `device-data/prod`, `4` = `hms` catalogs.
- `sub_path` (string): The `oss_path` string returned by `/app/v1/files/package/latest` or `/list`.

### Response (`GetDownloadUrlResp` → `DownloadUrlData`)
- `download_url` — Presigned AWS S3 (`us-west-1`) or Alibaba Cloud OSS URL
- `method` — HTTP method (e.g. `GET`)
- `expiration` — URL expiration timestamp
- `signed_headers` — Required signed HTTP headers for OSS request
- `full_path` — Full OSS object path

---

## 4. Device-Bound Security Envelope & Local Installation

Before installing on the robot, the app fetches a device-bound key envelope and pushes the package over Beni's local Wi-Fi AP (`192.168.7.1`):

1. **Cloud Key Envelope (`SK3` / `V26.12.22.61+`):**
   - `/app/v1/user-device/{sn}/security/ota-key-envelope/challenge`
   - `/app/v1/user-device/{sn}/security/ota-key-envelope` — Returns a **675-byte** device-bound binary envelope (`/blackbox/firmware/ota-device-envelope.bin`), signed by Mondo's `ota-k1` RSA-4096 key and ECDH-wrapped to that robot's factory P-256 TrustZone identity key.
   - Inside `normal.user_ota.zip`, `ota-security.bin` (`OTAD` v3 descriptor) + `ota-security.bin.signature` (512-byte RSA-4096) + `[extensions.x5_bsp].signature_hex` (512-byte RSA-4096) authenticate all 64 KiB chunked AES-256-GCM `.secure.sign` payloads.
2. **Local Upload (Phone → Beni):**
   - `POST http://192.168.7.1:8080/v2/upgrades/{uuid}/upload`
   - `POST http://192.168.7.1:8080/v2/upgrades/{uuid}/cancel-upload`
   - `POST /security/ota-key-envelope` (`application/octet-stream`, 675 bytes) on `md_upgrade` (`V26.12.22.61+`)
3. **Zenoh Orchestration:**
   - Command: `/cmd/ota/upgrade_control_req` / `/cmd/ota/upgrade_control_rsp`
   - Progress: `/status/ota/upgrade_progress`
