# Contributing to Wallet API

Use Go 1.27.5 or later, Docker Compose and golangci-lint v2.14.0. Start from
the [local setup](README.md#run-locally). Use the sample credentials only
with the local database.

## Check a change

Add a regression test that exercises the behavior before editing the code.
Keep the test independent of other tests and local wallet data. Use the
standard Go testing package and compare decoded values.

The optional [pre-commit hook](.pre-commit-config.yaml) runs
`go vet -tags=integration ./...` for changes to Go files, module metadata
and the OpenAPI document. You can run it locally with `prek run --all-files`.

Run the following commands from the repository root. The integration tests
create temporary objects in isolated PostgreSQL sessions.

```sh
docker compose up --wait postgres
set -a
. ./.env.example
set +a
make test
make integration
make lint
make vuln
```

Use your local `.env` in place of `.env.example` if you changed the database
port. Stop the development services with `docker compose down` when finished.

## Update the API contract

Edit [the OpenAPI source](internal/swagger/openapi.yaml) when you change
a request, response or status code. Run `make generate` to export
`docs/swagger.json` and `docs/swagger.yaml`. Git ignores these exports.
Check the local Swagger UI and add a test that exercises the registered route.

## Submit a pull request

Keep the change focused and name the behavior it affects. Include the tests
you ran and explain any client or database migration required. Follow the
[Google Go Style Guide][style]. If you have gstyle installed with a compatible
Go toolchain, run `gstyle check --base main --t3=off` on your branch.

Never include tokens, private keys or real wallet records in a pull request.
Use the [private reporting process](SECURITY.md) for security issues.

[style]: https://google.github.io/styleguide/go/
