# Security policy

## Report a vulnerability

Use [GitHub's private reporting form][report] for security issues. Describe
the affected revision and the behavior you observed. Include a minimal
example using synthetic data. Keep credentials, personal data and production
logs out of the report.

Please do not post security details in a public issue or pull request.

## Deployment boundaries

The production API trusts a service token that can access every wallet.
Keep that token in a secrets manager and use it only over verified HTTPS.
The local Compose setup allows anonymous requests and contains sample
credentials. Follow the [production guide](docs/production.md) for deployment
and token rotation.

[report]: https://github.com/thirathawat/wallet-api/security/advisories/new
