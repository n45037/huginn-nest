# Flock registration

Status: v1. The nest signs its own listing with the nest identity key. A flock
is optional discovery; direct nest URLs and invites never depend on one.

The wire contract lives in the vendored
[`spec/docs/flock.md`](../spec/docs/flock.md). This document covers the nest-side
operator surface only.

## What the nest sends

1. Fetch `{flock_url}/.well-known/huginn-flock.json`, require `api.versions` to
   contain `v1`, and use the advertised `api.base_url` on the same origin.
2. `POST {base}/challenges` with `nest_id`, `action`, and the canonical nest
   `url` (`[public_url]`, no trailing slash).
3. Sign exactly
   `huginn-flock-v1\n{action}\n{nest_id}\n{url}\n{challenge}\n{timestamp}`
   with `data/nest_ed25519.key`. The timestamp is UTC with millisecond
   precision.
4. `POST {base}/nests` for `register`, `PUT {base}/nests/{nest_id}` for
   `update`, or `DELETE {base}/nests/{nest_id}` with the signed body for
   `delete`.

The flock fetches `{public_url}/.well-known/huginn` and verifies the nest ID,
public key, and canonical URL. A failed verification returns
`422 verification_failed` and creates or changes nothing.

## CLI

```bash
nest flock register --url https://flock.example.com
nest flock update   --url https://flock.example.com
nest flock delete   --url https://flock.example.com
nest flock status   --url https://flock.example.com
```

The commands load the same `HUGINN_CONFIG` and data directory as `serve`; stop
is not required. They print the resulting listing or `{"found":false}` for a
missing status. `update` is the normal action after changing nest name,
description, icon, tags, or public URL. `register` fails with `409 conflict` when
the listening already exists; `delete` is a signed owner removal.

## Private admin page

Enable the admin listener:

```toml
[admin]
enabled = true
host = "127.0.0.1"
port = 9090
token = "a-long-random-token"
```

Open `http://127.0.0.1:9090/flock`. The page is served only by the private admin
listener, never by the public API. It shows the nest ID and public URL, keeps
entered flock URLs in browser storage, and offers register, update, delete, and
status actions. The admin token is kept in `sessionStorage`; the nest private
key never reaches the browser.

On a remote host, reach the page through an SSH tunnel:

```bash
ssh -L 9090:127.0.0.1:9090 user@nest-host
```

Do not publish the admin port through a reverse proxy. If the listener is bound
beyond loopback, the existing admin validation requires a token of at least 16
characters; the token is compared in constant time but is not a substitute for
transport encryption.

## Requirements and failure modes

- `public_url` must be the exact canonical HTTPS URL clients use. The flock
  fetches it directly and compares it to the signed `url`.
- The flock must be able to reach `/.well-known/huginn`; a firewalled nest
  cannot be listed.
- Keep the host clock synchronized. The signed timestamp must be within 300
  seconds of the flock clock.
- A delisted record cannot be re-registered or owner-deleted. Only a flock
  administrator can relist it.
- HTTP flock URLs are accepted only for loopback hosts in `env = "development"`.
  Production requires HTTPS.
- Registration does not expose the nest private key, user tokens, messages, or
  media to the flock.
