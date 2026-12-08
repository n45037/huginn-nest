# Flock

Status: draft, v1. Normative for the public flock directory: the flock
well-known document, nest registration and listing updates, search and detail,
abuse reports, admin moderation, verification, and the trust boundary between a
flock and a nest. Schemas define the bytes; this document defines the behavior
that schemas cannot express. Shared REST conventions live in
[`conventions.md`](conventions.md). Nest discovery lives in
[`conventions.md`](conventions.md) and the nest OpenAPI document.

All IDs, keys, signatures, challenges, tokens, hostnames, and addresses in
examples are test-only values. Never use them outside fixtures and
documentation.

## 1. Scope and trust model

A flock is a public, replaceable directory of Huginn nests. It stores only
public nest metadata and never sits in the message, media, authentication, or
authorization path.

- A flock MUST NOT authenticate users, issue nest tokens, proxy message or media
  traffic, or act as a certificate authority for a nest.
- A listing is a discovery hint. A client MUST verify the nest directly over
  TLS before trusting it for identity, messages, or media.
- A flock MUST NOT be required to use a nest. Direct nest URLs and invite links
  work without any flock.
- A client MAY ship with a default flock URL and MUST support configuring
  multiple independent flocks.
- v1 flocks are independent directories. Federation is out of scope and the
  flock well-known document advertises `features.federation` as false.

The flock owns only the directory record: which nests are listed, their public
metadata snapshot, health, reports, and moderation state. The nest owns its
identity key, well-known document, and all user-facing behavior.

## 2. Discovery and well-known

`GET /.well-known/huginn-flock.json` is public, unauthenticated, and returns the
flock well-known document (`schemas/flock/well-known.yaml`):

```json
{
  "spec_version": "1.0.0-rc.1",
  "flock": {
    "name": "Example Flock",
    "description": "A test-only public directory.",
    "public_url": "https://flock.example.test",
    "software": {
      "name": "huginn-flock",
      "version": "0.1.0"
    }
  },
  "api": {
    "versions": ["v1"],
    "base_url": "https://flock.example.test/api/v1"
  },
  "features": {
    "reports": true,
    "federation": false
  },
  "limits": {
    "max_tags": 10,
    "health_check_interval_ms": 300000,
    "report_max_length": 2000
  }
}
```

Rules:

- `spec_version` is the protocol spec version the flock implements. Clients
  treat an unknown value as a hint and continue if the API version is supported.
- `api.versions` lists supported REST path versions, highest first. v1 is `v1`.
- `api.base_url` is the absolute base URL for the versioned REST API, including
  the `/api/v1` path.
- `features.reports` gates the public report endpoint. When it is false, the
  endpoint MUST return `404 not_found`. `features.federation` is false in v1.
- `limits` is optional and informational. `max_tags` bounds listing tags,
  `health_check_interval_ms` is the advertised health-check period, and
  `report_max_length` bounds report details.
- The document is served over HTTPS and MUST NOT require authentication or set
  cookies.

A flock URL MUST be an absolute HTTPS URL with no query or fragment. A client
MUST reject a flock whose well-known document is missing, malformed, or
advertises no supported API version.

## 3. Nest identity and canonical URL

Flock registration uses the nest's Ed25519 identity key. The key is the raw
32-byte Ed25519 public key, base64url without padding, exactly as in the auth
conventions. The private key stays on the nest.

The nest well-known document advertises the key in `public_key`. When
`features.flock_registration` is true, `public_key` is required. The key is
public and MUST NOT be confused with a user key or a nest access token.

The flock stores and signs over a canonical nest URL:

- It MUST be an absolute `https` URL, or `http` only for loopback development.
- The scheme and host are lowercase.
- A default port (`:443` for HTTPS, `:80` for HTTP) is removed.
- Userinfo, query strings, fragments, dot segments, and a trailing slash are
  forbidden.
- The host is an ASCII hostname or IP literal. Internationalized hostnames MUST
  be supplied in punycode form in v1.
- The path MAY be non-root when a nest is hosted under a subpath.
- The maximum length is 2048 characters.

The canonical URL is the listing URL and the base for
`{url}/.well-known/huginn` verification. A flock MUST reject a non-canonical URL
with `400 invalid_request`. It MUST NOT silently rewrite a URL, because the
signature covers the exact submitted bytes.

`nest.id` is an opaque `nst_` ULID. It is not derived from the public key in v1.
The binding between the key and the ID is established by the well-known
document served at the canonical URL over TLS and by the signature over the
registration challenge.

## 4. Challenge and signature flow

Every mutating nest operation uses a fresh challenge:

1. The nest calls `POST /api/v1/challenges` with its `nest_id`, the intended
   `action` (`register`, `update`, or `delete`), and the canonical `url`.
2. The flock validates the fields, rate-limits the request, and returns a
   43-character base64url challenge, its `expires_at`, and the bound fields.
3. The nest builds the canonical byte string below and signs it with its
   Ed25519 private key.
4. The nest submits the signed action to the register, update, or delete
   endpoint.
5. The flock verifies the signature, consumes the challenge, and applies the
   action.

Canonical signing bytes are the UTF-8 encoding of:

```text
huginn-flock-v1\n
{action}\n
{nest_id}\n
{url}\n
{challenge}\n
{timestamp}
```

The literal `\n` is one LF byte (`0x0A`). There is no trailing newline.
`{action}`, `{nest_id}`, `{url}`, `{challenge}`, and `{timestamp}` are the exact
strings carried in the request. `{challenge}` is the ASCII base64url string, not
its decoded bytes. `{timestamp}` is RFC 3339 UTC with millisecond precision from
`docs/conventions.md`, for example `2026-12-08T12:00:00.000Z`.

A signed action carries:

```json
{
  "nest_id": "nst_01ARZ3NDEKTSV4RRFFQ69G5FAV",
  "action": "register",
  "url": "https://nest.example.test",
  "public_key": "11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo",
  "challenge": "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8",
  "timestamp": "2026-12-08T12:00:00.000Z",
  "signature": "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8gISIjJCUmJygpKissLS4vMDEyMzQ1Njc4OTo7PD0-Pw"
}
```

Rules:

- A challenge is valid for 300 seconds, is single-use, and is bound to the
  requested `action`, `nest_id`, and canonical `url`.
- The flock MUST verify the signature before consuming the challenge. A failed
  signature does not consume it; a valid signature consumes it before the
  action proceeds.
- An expired, reused, unknown, or field-mismatched challenge returns
  `401 challenge_expired`.
- A bad Ed25519 signature returns `401 invalid_signature`.
- The signed `timestamp` MUST be within 300 seconds of the flock's clock,
  including clock skew. The challenge expiry is authoritative.
- The `action` in the body MUST match the endpoint and the challenge.
- The `nest_id` and `url` in the body MUST match the path and the challenge.
- `public_key` is the verification key. For register and update it MUST match
  the `public_key` in the fetched well-known document.
- Challenge issuance and signed actions are rate-limited per source, nest, and
  URL. A flock MUST bound outstanding challenges per nest.

The flock MUST NOT accept a signature over a different canonical string, a
different URL, or a different action. There is no bearer authorization for nest
registration; possession of the nest key is the authorization.

## 5. Registration, update, and delete

### 5.1 Register

`POST /api/v1/nests` with a signed action whose `action` is `register`.

The flock:

1. Validates the body and rate limits.
2. Verifies the signature and consumes the challenge.
3. Fetches and verifies the nest well-known document at
   `{url}/.well-known/huginn` (section 6).
4. Requires the document to match the signed `nest_id`, canonical `url`, and
   `public_key`.
5. Creates the listing from the well-known snapshot with status `listed` and
   returns `201`.

Registration fails with `409 conflict` when a record already exists for the
`nest_id`, including a delisted record. A deleted record may be registered
again with a new challenge. The first successful response is authoritative for
the initial listing snapshot.

Registration is synchronous. A failure to fetch or validate the well-known
document returns `422 verification_failed` and creates no record. The nest may
request a new challenge and retry.

### 5.2 Update

`PUT /api/v1/nests/{nest_id}` with a signed action whose `action` is `update`.

The flock verifies the signature, consumes the challenge, fetches the
well-known document, and replaces the listing snapshot. A successful update sets
`status` to `listed`, refreshes `verified_at` and `last_seen_at`, and returns
`200`.

- The path `nest_id` MUST equal the body `nest_id`.
- An unknown `nest_id` returns `404 not_found`.
- A delisted record returns `404 not_found` to the public API. Only an admin can
  relist it.
- A verification failure returns `422 verification_failed` and leaves the
  previous listing unchanged, including its status and timestamps.
- An update does not create a missing listing. Use register.

### 5.3 Delete

`DELETE /api/v1/nests/{nest_id}` with a signed action whose `action` is
`delete`.

The signed action is carried in the request body. Intermediaries MUST forward
the body; the flock MUST reject a delete without it. The flock verifies the
signature and consumes the challenge, then removes the listing and returns
`204`.

- Delete is idempotent after signature verification: it returns `204` whether
  or not a record existed.
- A delisted record cannot be owner-deleted. It returns `409 conflict` so that
  moderation cannot be bypassed by deleting and re-registering. An admin may
  purge or relist it.
- Delete does not fetch the well-known document. A nest that is offline can
  still remove its listing.
- Deleting a listing does not delete reports; reports reference the nest ID and
  remain for moderation history.

## 6. Well-known verification and SSRF

A flock fetches `{url}/.well-known/huginn` and validates the nest discovery
document. This fetch is attacker-controlled and MUST be treated as untrusted.

Mandatory fetch constraints:

- HTTPS is required, with certificate and hostname validation. Insecure TLS
  verification MUST NOT be configurable for production. Loopback HTTP may be
  enabled only in test configurations.
- Resolve the hostname and reject the request if any resolved address is
  loopback, private, link-local, multicast, unspecified, reserved, or a cloud
  metadata address. The same check applies to IPv4-mapped IPv6 addresses.
- Connect to a validated address. Re-validate after every redirect to prevent
  DNS rebinding.
- Follow at most two redirects. Each target MUST satisfy the same scheme, host
  resolution, and address checks. A redirect to a non-public address is a
  verification failure.
- Bound the connection and total fetch time. A flock SHOULD use a 5-second total
  deadline and MUST use a finite deadline.
- Bound the response body to 64 KiB. A larger document is invalid.
- Require a JSON content type and a parseable JSON object.
- Do not forward cookies, authorization headers, or client headers to the nest.
- Do not download icons, embeds, attachments, or any resource other than the
  well-known document.

Validation rules:

- `nest.id` MUST equal the signed `nest_id`.
- `nest.public_url` MUST equal the signed canonical `url` after the same
  canonicalization rules.
- `public_key` MUST equal the signed `public_key`.
- `spec_version`, `api.versions`, `gateway.versions`, and `features` MUST
  validate against the nest well-known schema.
- `api.versions` and `gateway.versions` MUST be non-empty.

A failure of any rule returns `422 verification_failed`. The flock MUST NOT
list a nest whose well-known document is invalid, unreachable, or
mismatched. It MUST NOT follow a well-known document to a different nest
identity.

### 6.1 Key rotation

A nest may rotate its identity key. The new `public_key` MUST be published in
`/.well-known/huginn` before the signed update is submitted. The flock verifies
the update against the key in the fetched document and replaces the listing
only when `nest.id`, `nest.public_url`, and `public_key` all match the signed
action. After the update, the old key MUST NOT authorize a registration,
update, delete, or listing. A key that is not present in the document is a
`422 verification_failed`.

The flock stores a snapshot of the public fields. It never proxies or re-hosts
nest content. Health checks repeat the same fetch and validation and update
`last_seen_at`, `verified_at`, and `status`.

## 7. Listing representation and status

A listing (`schemas/flock/listing.yaml`) contains only public metadata derived
from the nest well-known document:

- `nest_id`, canonical `url`, `name`, nullable `description`, nullable
  `icon_url`, `tags`, `spec_version`, `public_key`, nested `api` and `gateway`
  versions and URLs, `features`, optional `limits`, and optional `software`.
- `status`, `verified_at`, `last_seen_at`, `created_at`, and `updated_at` are
  flock-managed.

Status values:

| Status | Meaning | Public visibility |
|---|---|---|
| `listed` | Last verification and health check succeeded | Visible |
| `unreachable` | The last health check failed but the record is retained | Visible with status |
| `delisted` | An admin removed the listing from public view | Hidden; admin only |

- The default health-check interval is 300 seconds. A flock SHOULD advertise
  its actual interval in `limits.health_check_interval_ms`.
- A health check failure MUST NOT delete a listing. The default transition is
  three consecutive failures before `listed` moves to `unreachable`. A single
  successful check moves `unreachable` back to `listed` and refreshes
  `last_seen_at`.
- `unreachable` records remain visible in public search and detail with their
  status; clients decide whether to show them. `delisted` records remain hidden.
  A flock MAY make the failure threshold configurable, but the default is part
  of the v1 behavior.
- A delisted record is never shown by the public list or detail endpoints and is
  never restored by a health check or a nest update. Only an admin may relist
  it.
- Timestamps are the flock's observation times, not the nest's. `verified_at`
  is the last successful full well-known validation; `last_seen_at` is the last
  successful fetch.

## 8. Search and detail

### 8.1 List and search

`GET /api/v1/nests` returns a paged list of `listed` and `unreachable` records.
Delisted records are excluded.

Query parameters:

- `q`: optional text, 1 to 200 characters after trimming. Matches the listing
  name and description case-insensitively. Implementations SHOULD use
  full-text search; ranking is not normative.
- `tag`: optional, repeatable. A listing matches only when it carries every
  supplied tag (AND). Tags are lowercase slugs.
- `feature`: optional, repeatable. A listing matches only when every supplied
  feature flag is true.
- `api_version`: optional REST API version such as `v1`. A listing matches when
  its `api.versions` contains the value.
- `sort`: `name` (default), `last_seen`, or `created`.
- `limit`: 1 to 100; default 50.
- `cursor`: opaque cursor from the previous page.

Ordering:

- `name` sorts by case-insensitive name ascending, then `nest_id` ascending.
- `last_seen` sorts by `last_seen_at` descending, then `nest_id` ascending.
- `created` sorts by `created_at` descending, then `nest_id` ascending.

A cursor is bound to the endpoint and the exact filter set. Reusing it with
different filters or after it expires returns `400 invalid_cursor`. The
response envelope is `{items, page}` from the common pagination schema.

### 8.2 Detail

`GET /api/v1/nests/{nest_id}` returns one `listed` or `unreachable` record.
An unknown or delisted `nest_id` returns `404 not_found`. The response MUST NOT
reveal whether a hidden record exists.

## 9. Reports

`POST /api/v1/nests/{nest_id}/reports` files an abuse report against a publicly
visible listing. Reports are public input and do not require an account.

Request body:

```json
{
  "reason": "spam",
  "details": "The listing description is unrelated to the nest."
}
```

- `reason` is a lowercase snake_case token, 1 to 64 characters. Known v1 values
  are `spam`, `harassment`, `illegal_content`, `impersonation`, `malware`, and
  `other`. The field is open: a flock MUST accept an unknown reason token rather
  than reject the report.
- `details` is optional, nullable, and limited to 2000 characters. It is
  untrusted user input: the flock MUST NOT render it as HTML, execute it, or
  include it in public responses.
- A report against an unknown or delisted listing returns `404 not_found`.
- Success returns `201` with a `FlockReport` whose `status` is `open`. The
  response MUST NOT contain the reporter's address, account, or hash.
- Report creation is rate-limited per source and per listing. A flock SHOULD
  limit one open report per source and listing per 24 hours and SHOULD require a
  proof-of-work or CAPTCHA at the edge when abuse is detected.
- The flock MAY store a salted hash of the reporter's source address for abuse
  control. It MUST NOT store or log the raw address for this purpose and MUST
  NOT expose the hash through the API.
- Reports are retained when a listing is deleted or delisted so moderation
  history survives.
- The default report retention is 180 days after the last status change. Open
  reports are retained until resolved or dismissed. A flock MAY retain reports
  longer, but it MUST NOT expose reporter identity after deletion.
- v1 has no public or admin audit-log endpoint. Implementations keep an
  internal audit trail; exposing it would be an additive API in a later
  version.

Report IDs use the `rpt_` prefix. Report status is `open`, `resolved`, or
`dismissed`.

## 10. Admin moderation

Admin endpoints are under `/api/v1/admin` and require an operator-issued bearer
token:

```http
Authorization: Bearer <flock-admin-token>
```

- The token is issued out of band by the flock operator. It is not a nest access
  token, a user token, or a refresh token, and a nest token MUST NOT authorize
  an admin endpoint.
- v1 defines one operator admin capability that may list, delist, relist, and
  moderate reports. An implementation MAY support narrower tokens (read-only or
  reports-only) as long as a full admin capability exists and every endpoint
  checks its own requirement.
- A missing or invalid token returns `401 unauthorized`. A valid token without
  the required admin capability returns `403 forbidden`.
- Admin responses are never public and MUST NOT be cached by shared caches.
- Admin endpoints SHOULD be additionally restricted by network policy. The
  protocol requires authentication even when network restrictions exist.
- Implementations SHOULD record an audit entry for every admin action with the
  token identifier, action, target, reason, and time. v1 does not expose an
  audit-log endpoint.

### 10.1 List records

`GET /api/v1/admin/nests` lists listings for moderation. The optional `status`
filter accepts `listed`, `unreachable`, or `delisted`; absent means all
statuses. Pagination uses the common envelope.

### 10.2 Delist and relist

`PATCH /api/v1/admin/nests/{nest_id}` with:

```json
{
  "listed": false,
  "reason": "Repeated impersonation reports."
}
```

- `listed: false` sets `status` to `delisted` and removes the record from public
  list and detail immediately. It is idempotent.
- `listed: true` sets `status` to `listed` and schedules a health check. If the
  check fails, the status may become `unreachable`. It is idempotent.
- `reason` is optional, nullable, and limited to 500 characters. It is stored
  for audit and is not exposed publicly.
- An unknown `nest_id` returns `404 not_found`.
- Delisting does not delete reports or the record. A delisted nest cannot
  re-register or owner-delete its record.

### 10.3 Reports

`GET /api/v1/admin/reports` lists reports. The optional `status` filter accepts
`open`, `resolved`, or `dismissed`; the optional `nest_id` filter narrows to one
listing. Pagination uses the common envelope.

`PATCH /api/v1/admin/reports/{report_id}` with:

```json
{
  "status": "resolved"
}
```

The status may move between `open`, `resolved`, and `dismissed`; `open` reopens
a closed report. An unknown report ID returns `404 not_found`.

## 11. Security

- Flock registration proves possession of the nest identity key. It does not
  prove that the nest is trustworthy, well operated, or the same entity as a
  previous listing. Clients treat every listing as a hint.
- A flock MUST validate TLS, the signature, the challenge binding, the
  well-known document, and the URL before listing a nest.
- A flock MUST NOT accept a signature that omits the URL or action. Reusing a
  challenge across actions or URLs is forbidden.
- Challenge values, signatures, and admin tokens are sensitive while valid.
  They MUST NOT appear in URLs, logs, error messages, or public responses.
- The flock MUST apply SSRF protections from section 6 to every fetch of a
  nest-controlled URL, including redirects and health checks.
- The flock MUST apply size and rate limits before fetching or parsing a
  well-known document.
- The flock MUST NOT trust a `Location` header, HTML, JavaScript, or any content
  from a nest. It reads only the JSON well-known document.
- Reports and admin tokens are not a channel for end-user authentication. A
  flock MUST NOT issue tokens that a nest would accept.
- Fixtures and examples MUST NOT contain real keys, tokens, signatures, source
  addresses, or private data.

## 12. Failure handling and rate limits

| Condition | Response |
|---|---|
| Malformed body, non-canonical URL, bad enum | `400 invalid_request` |
| Cursor expired or filter mismatch | `400 invalid_cursor` |
| Missing or invalid admin token | `401 unauthorized` |
| Bad signature | `401 invalid_signature` |
| Challenge expired, used, unknown, or mismatched | `401 challenge_expired` |
REST codes and statuses are defined in [`errors.md`](errors.md). This table maps
flock behavior to the shared codes.

| Admin token lacks capability | `403 forbidden` |
| Unknown or delisted listing | `404 not_found` |
| Registration for an existing record | `409 conflict` |
| Owner delete of a delisted record | `409 conflict` |
| Body over the JSON limit | `413 payload_too_large` |
| Non-JSON content type | `415 unsupported_media_type` |
| Well-known fetch, match, or schema failure | `422 verification_failed` |
| Rate limit exceeded | `429 rate_limited` with `Retry-After` |
| Unexpected flock failure | `500 internal` |
| Flock temporarily unavailable | `503 unavailable` |

A nest-side outage is not a flock outage. A failed well-known fetch returns
`422 verification_failed`, not `503`.

## 13. Versioning and replaceability

- Flock REST endpoints live under `/api/v1`. v1 is additive-only.
- The flock well-known document advertises `spec_version` and API versions.
  Clients choose the highest version they support and treat unknown listing
  fields as ignorable.
- A flock MAY expire cursors. A list walk MUST remain stable short of concurrent
  changes.
- Federation, cross-flock search, and cross-flock moderation are not part of v1.
  Adding them later requires an additive field or a new major version; it MUST
  NOT change the meaning of existing fields.
- Because a flock is replaceable, a client MUST NOT hard-code a single flock as
  the only discovery path. Direct URLs, invite links, and manually configured
  flocks remain first-class.
- A published flock contract version is immutable. Changes follow
  [`compatibility.md`](compatibility.md).
