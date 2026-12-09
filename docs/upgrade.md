# Upgrade and rollback

The nest is a single binary plus a data directory. Upgrades are forward-only:
newer binaries may apply additive SQLite migrations, and an older binary must
not be pointed at a migrated database.

## Before upgrading

1. Read the target release notes and `docs/compatibility.md`.
2. Confirm where the data lives: `HUGINN_DATA_DIR` or `data_dir` (default
   `./data`). It contains `nest.db`, `nest_ed25519.key`, `auth_ed25519.key`,
   and `attachments/`.
3. Take a verified backup:

   ```bash
   nest backup /secure/backups/nest-$(date +%F).tar.gz
   ```

   The archive contains private keys and attachments. Store it with the same
   care as the data directory; anyone with the archive can impersonate the nest
   and its users.

4. Record the current state:

   ```bash
   nest version
   nest db status
   nest db integrity
   ```

5. Keep the previous binary and the backup until the new version has served
   traffic successfully.

## Upgrade procedure

### Binary

1. Stop the old process with `SIGTERM` and wait for it to exit. Shutdown drains
   requests, closes gateway sessions with `4011`, stops workers, and closes the
   database.
2. Replace the binary.
3. Start it against the same data directory. Migrations apply before the
   listener accepts traffic.
4. Verify:

   ```bash
   curl -fsS http://127.0.0.1:8080/readyz
   curl -fsS http://127.0.0.1:8080/api/v1/nest
   nest db status
   ```

5. Check the release's `Huginn-Spec-Version` response header and the advertised
   `features` and `limits`.

### Docker compose

1. Pull or rebuild the image.
2. Recreate only the nest service; keep the data volume:

   ```bash
   docker compose pull
   docker compose up -d --no-deps nest
   docker compose logs --tail=50 nest
   ```

3. Run the health checks from the deployment guide. Do not remove the volume
   during an upgrade.

## Database migrations

- Migrations are embedded and run in lexical order, each in its own transaction.
- `nest db status` lists applied and pending migrations.
- `nest db integrity` must print `integrity ok` and `foreign_keys ok` before
  declaring success.
- There is no down-migration path.

## Rollback

Rollback means restoring the pre-upgrade backup, not running an older binary
against a newer schema.

1. Stop the nest.
2. Move the failed data directory aside (do not delete it until the restore is
   verified).
3. Restore into an empty directory:

   ```bash
   nest restore /secure/backups/nest-YYYY-MM-DD.tar.gz --into /srv/huginn/data
   ```

4. Start the previous binary with that data directory.
5. Verify `/readyz`, `/api/v1/nest`, `nest db status`, and `nest db integrity`.

`nest restore` verifies every archive entry hash before extraction and refuses
non-empty targets. It also restores `nest_ed25519.key` and
`auth_ed25519.key`, so the restored nest keeps its identity and existing access
tokens remain valid until their normal expiry/rotation.

## Zero-downtime expectations

The nest is a single process with in-memory gateway sessions and voice state.
A restart closes gateway connections with `4011`; clients reconnect and resume
where the protocol allows, or refetch. There is no multi-node rolling upgrade in
v1. Schedule upgrades with that in mind and keep the restart short.
