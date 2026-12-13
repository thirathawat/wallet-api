# Deploy the wallet API in production

Restrict access to trusted services. Anyone with the bearer token can read,
create, change, and delete **every wallet**. The API does not enforce ownership
by user ID. Keep the token out of browsers, mobile apps, and logs.

Before you start, get the release image, access to PostgreSQL, a certificate
for the API hostname, and access to your secrets manager. Keep the previous
image and its configuration available for rollback.

## Prepare PostgreSQL

The API never runs migrations. Use a separate migration role and confirm the
target database and schema before making changes.

*   For an empty database, run
    [migrations/001_wallets.sql](../migrations/001_wallets.sql) once. Check
    that the transaction committed and `user_wallet` is empty. Skip
    `init.sql`, which inserts sample wallets.
*   For an existing database, verify that you have a recoverable backup.
    Compare the `wallet_type` enum and `user_wallet` columns with the schema
    file. Do not replay the file over existing objects. Check separately
    for an index on `user_wallet (user_id, id)`. If it is missing, schedule the
    index build as a separate change to avoid blocking writes during rollout.

Before deploying against existing data, check the creation times using
a read-only session in the target schema.

```sql
SELECT count(*) AS missing_creation_times
FROM user_wallet
WHERE created_at IS NULL;
```

Stop the rollout if the count exceeds zero. Restore missing times from
verified records before enforcing `NOT NULL`. Confirm that existing timestamps
represent UTC and the default is `CURRENT_TIMESTAMP AT TIME ZONE 'UTC'`.
A timezone change alone cannot repair previously stored wall times. Plan
changes to existing data and constraints separately from the application
release.

Give the API role `CONNECT` on the database, `USAGE` on the schema, and
`SELECT`, `INSERT`, `UPDATE`, and `DELETE` on `user_wallet`. Grant `USAGE` on
`user_wallet_id_seq` so inserts can allocate IDs. Check that the role's
`search_path` resolves the table and enum in the intended schema.

The connection pool allows up to 10 connections per running instance.
Budget for overlapping instances during a rollout and transient connections
used to cancel queries.

## Configure the release

Use the image built from the [Dockerfile](../Dockerfile). The Compose file and
`.env.example` are for local development. Compose switches off authentication
and TLS.

*   Set `APP_ENV=production` explicitly. The image sets `HTTP_ADDR=:1323`.
    Outside the image, the binary defaults to local mode and listens on
    `127.0.0.1:1323` unless you override those settings.
*   Inject `API_BEARER_TOKEN` and `POSTGRES_PASSWORD` from your secrets manager
    at runtime. For the first deployment, generate separate random secrets
    there. Use a URL-safe Base64 token without whitespace and set the API
    role's password to match `POSTGRES_PASSWORD`.
*   Mount the API certificate chain and matching private key read-only. Set
    `TLS_CERT_FILE` and `TLS_KEY_FILE` to their paths inside the container.
    Check that the container user `65532:65532` can read both files.
*   Set `POSTGRES_HOST`, `POSTGRES_PORT`, `POSTGRES_DB_NAME`, and
    `POSTGRES_USER` for the API role. Use a single hostname covered by the
    database certificate. The API verifies the certificate chain and hostname.
    Leave `PGSERVICE` unset. A service file, multiple hosts or a Unix socket
    cannot supply the verified production destination.
*   Leave `POSTGRES_SSL_ROOT_CERT` at its default of `system` for a trusted
    public certificate authority (CA). For a private CA, mount its root
    certificate read-only and set this variable to the mounted path.

Both the API listener and PostgreSQL connection require TLS 1.2 or later.
Each instance accepts one token and reads it at startup. Coordinate token
rotation with callers so they send the right token to each instance.

## Verify the release before routing traffic

Start one instance outside the traffic pool. The API checks PostgreSQL at
startup with a five-second timeout. If the process exits, inspect the JSON
logs on standard error for configuration, database, or certificate errors.

Run these checks over HTTPS using the API hostname and certificate validation.

1.  Send `GET /healthz` without a token. Expect `204` while the server is
    running. Use this endpoint for liveness even during a database outage.
2.  Send `GET /readyz` without a token. Expect `204` when the API can read the
    wallet columns. A `503` means the query failed or exceeded two seconds.
    Keep the instance out of rotation and check connectivity, schema, and
    privileges. Readiness does not test writes or sequence access.
3.  Send `GET /api/v1/wallets?pageSize=1` without a token. Expect `401`.
    Repeat from a trusted service with the token in the `Authorization` header
    using the `Bearer` scheme. Expect `200` even when the table is empty.
4.  Check that `GET /swagger/index.html` returns `404`. If Swagger is available
    or the unauthenticated wallet request succeeds, check `APP_ENV` immediately.

Route traffic only after all checks pass. Monitor readiness, HTTP status
codes and request durations as you replace the remaining instances.
Production request logs record the method, route pattern, status and elapsed
milliseconds. Wallet operations have a five-second context deadline. Check
PostgreSQL connectivity, lock waits and server health if `503` responses rise.

## Stop or roll back a release

Remove the instance from rotation, then send `SIGTERM`. Allow more than
15 seconds before forcing termination. The server gives active requests up to
15 seconds to finish before it closes connections and the database pool.

If the rollout fails, pause it and restore the previous compatible image and
configuration. Repeat the checks before restoring traffic. Keep production
authentication and TLS enabled throughout the rollback.

Rolling back the image leaves committed writes intact. Check whether a timed-out
create request committed before retrying it to avoid duplicate wallets. If data
needs repair, pause writes and reconcile changes since the backup before any
restore. Restoring an older backup can discard newer balances and wallets.
