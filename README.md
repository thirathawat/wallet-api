# Wallet API

[![Go CI][ci-badge]][ci]

A Go service for creating, listing, replacing and deleting wallets in
PostgreSQL. Look up a wallet by ID or page through wallets by user and type.

[OpenAPI contract][spec] · [Production guide](docs/production.md) ·
[Contributing](CONTRIBUTING.md)

## Run locally

Install Git and Docker with the Compose plugin. Start both services and
fetch the first page of wallets.

```sh
git clone https://github.com/thirathawat/wallet-api.git
cd wallet-api
docker compose up --build --wait
curl -fsS http://127.0.0.1:1323/api/v1/wallets
```

Compose waits until the API can read the wallet table. A fresh volume contains
six wallets. Try [Swagger UI][ui] without a token. The API listens on host
port `1323` and PostgreSQL on `15432`. Both bind to loopback. Never enter
production credentials in the local UI.

Use `docker compose down` to stop the services. The database volume survives
restarts. Compose loads the schema and sample rows only on first startup.

### Run the Go process on the host

Use Go 1.27.5 or later. Stop the containerized API first if it owns port
`1323`. These commands start only PostgreSQL in Compose and export the local
settings to the current shell.

```sh
docker compose stop api
docker compose up --wait postgres
set -a
. ./.env.example
set +a
go run .
```

If the database port is busy, copy `.env.example` to `.env`, choose a free
`POSTGRES_PORT` there and source `.env` instead. Compose reads `.env`
automatically. Press Ctrl+C to stop the Go process.

## Wallet endpoints

All wallet routes start with `/api/v1`. In responses, `id` is a string such as
`"7"` and `userId` is a number such as `3`. Use the wallet ID in the item URL.
Each GET also supports HEAD.

| Method | Path | Success |
| --- | --- | --- |
| GET | `/wallets` | 200 with a page of wallets |
| GET | `/users/{id}/wallets` | 200 with a page for one user |
| GET | `/wallets/{id}` | 200 with one wallet |
| POST | `/wallets` | 201 with the created wallet and a Location header |
| PUT | `/wallets/{id}` | 204 after a full replacement |
| DELETE | `/wallets/{id}` | 204 after deletion |

### Create, read, replace and delete one wallet

The following example uses curl with `--json` support and jq. It changes only
the wallet it creates. Run it against the local server.

```sh
base=http://127.0.0.1:1323/api/v1/wallets
body='{"userId":3,"userName":"Sam","walletName":"Travel","walletType":"Savings","balance":12.34}'
created=$(curl -fsS --json "$body" "$base")
id=$(printf '%s\n' "$created" | jq -er '.data.id')
curl -fsS "$base/$id"
updated=$(printf '%s\n' "$body" | jq '.balance = 25.75')
curl -fsS -i -X PUT --json "$updated" "$base/$id"
curl -fsS "$base/$id"
curl -fsS -i -X DELETE "$base/$id"
curl -sS -i "$base/$id"
```

The last request returns `404`. A replacement keeps the wallet ID and
creation time. Both writes require five fields. The user ID and balance must
be nonzero. Negative values are valid. Use `Savings`, `Credit Card` or
`Crypto Wallet` for the wallet type.

Send the balance as a JSON number. POST echoes the submitted amount.
PostgreSQL stores `decimal(10,2)` and rounds ties away from zero. A nonzero
amount can round to zero. Its absolute value must be below `99999999.995`
before rounding. Creation times use UTC.

### Filter and page through wallets

```sh
curl -fsS 'http://127.0.0.1:1323/api/v1/users/1/wallets?walletType=Credit%20Card'
curl -fsS 'http://127.0.0.1:1323/api/v1/wallets?pageSize=2'
```

Lists follow ascending numeric wallet IDs. Set `pageSize` to a nonnegative
32-bit integer. Omitting it or sending zero selects 50 wallets. The server
caps valid values above 1,000 at 1,000.

Pass `data.nextPageToken` as `pageToken` with the same user and type filter.
You may change the page size. Stop when the response omits the token. Each
page reads the current database state.

## Request and response formats

*   Read a single wallet from `data` and a list from `data.items`. Empty lists
    contain `[]`. Every JSON envelope carries `apiVersion` set to `v1`.
*   Use `userId`, `userName`, `walletName`, `walletType` and `createdAt`.
    The request body also accepts `user_id`, `user_name`, `wallet_name` and
    `wallet_type` as aliases. Send each field once, using one spelling.
    The `walletType` filter takes precedence over `wallet_type`.
*   Send one uncompressed UTF-8 object with `Content-Type: application/json`.
    The body limit is 64 KiB. Unsupported media or content coding returns
    `415`, an oversized body returns `413` and invalid input returns `400`.
    PUT replaces every editable field. A PUT with `Content-Range` returns
    `400` without writing anything.
*   Read `error.code` and `error.message` on failure. To request
    [RFC 9457 problem details][problem], send
    `Accept: application/problem+json`. Database diagnostics stay private.
*   A request that times out while uploading the body returns `408`.
    Database timeouts and temporary outages return `503`. A write may already
    have committed. Check its outcome before retrying. A repeated POST can
    create another wallet.

### Conditional requests

The API evaluates [HTTP preconditions][conditions] on requests that would
otherwise succeed. A missing wallet still returns `404`. The API does not
issue entity tags. Only `*` matches an existing representation.

| Header | Existing resource |
| --- | --- |
| `If-Match: *` | Proceed with the request. |
| `If-Match: "tag"` | Return `412` without applying the method. |
| `If-None-Match: *` | Return `304` for GET or HEAD and `412` for writes. |
| `If-None-Match: "tag"` | Proceed with the request. |

## Verify changes

Run `make test` for vet and race-enabled unit tests. With a local database
running and its variables exported, run `make integration`. See the
[contributor guide](CONTRIBUTING.md) for linting, vulnerability checks and
OpenAPI exports.

## Deploy

Follow the [production runbook](docs/production.md) before starting the
release image. Production requires HTTPS, verified PostgreSQL TLS and a
trusted service token. That token permits access to **all wallets**.

See [Security](SECURITY.md) to report an issue privately.

[ci-badge]: https://github.com/thirathawat/wallet-api/actions/workflows/go-ci.yml/badge.svg?branch=main
[ci]: https://github.com/thirathawat/wallet-api/actions/workflows/go-ci.yml
[conditions]: https://www.rfc-editor.org/rfc/rfc9110.html#section-13
[ui]: http://127.0.0.1:1323/swagger/index.html
[spec]: internal/swagger/openapi.yaml
[problem]: https://www.rfc-editor.org/rfc/rfc9457.html#section-3
