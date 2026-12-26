# Contributing to atlas

Thanks for taking the time to help. Issues and pull requests are welcome in English or Korean.

## Before you start

- Bugs and ideas: open an issue first for anything bigger than a small fix, so we can agree on the approach.
- Security problems: **do not** open a public issue — see [SECURITY.md](SECURITY.md).
- Be kind: this project follows the [Code of Conduct](CODE_OF_CONDUCT.md).

## Development setup

Prerequisites: Go 1.26+ (`go.mod`), Node.js 22+ with npm, git. `make build` needs macOS (`lipo`); `make linux` builds Linux binaries anywhere.
The design packages (`@forgen-team/*`, formerly `@wooo-jin/*`) are vendored in `web/vendor/` until they are published to the public npm registry — no registry token or `.npmrc` is needed.

```sh
cd web && npm ci && cd ..
make test     # go vet + go test + web typecheck, lint, vitest
make build    # dist/atlas (macOS universal binary with the UI embedded)
```

## Pull requests

- One topic per pull request; keep unrelated refactors out.
- Add or update tests with the change. `make test` must pass (CI runs it on macOS and Ubuntu).
- Never commit real tokens, customer data, personal data or company code — not in tests, fixtures or screenshots. Use fake values (`example.com`, `acme`, `.invalid`).
- Describe what changed and how you checked it (commands, screenshots for UI changes).

## License

By contributing you agree that your contributions are licensed under the [MIT License](LICENSE).
