# ADR 0004 — Ed25519 challenge-response and rotating tokens

Status: accepted
Date: 2026-12-08
Supersedes: none

## Context

Users must keep one portable identity across self-hosted nests without a central
account service. A password would require a secret database and recovery flow
at every nest. A bearer-only key would put the private key on the wire on every
request.

## Decision

- A user identity is an Ed25519 key pair. The raw 32-byte public key is encoded
  as unpadded base64url (43 characters).
- Login is a challenge-response over the exact UTF-8 bytes
  `HUGINN-AUTH-V1\n<nest_id>\n<challenge>`, with LF separators and no trailing
  newline.
- Challenges are 32 random bytes, valid for 60 seconds, single-use, and bound
  to the public key and nest.
- Registration creates the account once; verification authenticates an existing
  account. An unknown key returns `404 not_registered`.
- REST and gateway authentication use short-lived access tokens and rotating
  refresh tokens. Refresh reuse revokes the token family.
- The private key never leaves the client. Servers store only the public key and
  token hashes.
- Nest identity keys follow the same Ed25519 encoding and are advertised in the
  nest well-known document for flock verification.

### Key rotation

A nest rotates its identity key by publishing the new `public_key` in
`/.well-known/huginn` first, then signing the flock update with the new key.
The flock verifies the signed action against the key in the fetched document.
After the update, the old key MUST NOT authorize a registration, update, delete,
or listing. A rotated key that is not advertised in the document is rejected.
User key rotation is not part of v1; a user creates a new identity and is
treated as a new account.

## Consequences

- No server needs a password database or a recovery secret.
- Replay protection depends on challenge expiry, single-use consumption, and
  nest binding.
- Token theft is bounded by short access lifetimes and refresh rotation.
- Losing a private key loses the account; recovery is a client and operator
  concern, not a wire feature.

## References

- [Protocol conventions: authentication](../conventions.md)
- [Flock: registration and verification](../flock.md)
- [Errors](../errors.md)
