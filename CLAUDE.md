# makostudio-cli

`mako`, a Go command line for Mako Studio (the app is in `../makostudio`). JSON output by default, for scripts and AI agents.

## Commands

```bash
make build    # ./build/mako
make check    # fmt, vet, lint, tests with the race detector
make tidy
make package  # release files in dist/, then installs and runs the npm package
```

## Structure

- `cmd/mako/main.go`: version, web address, Ctrl-C handling
- `internal/cli/root.go`: root command, error output
- `internal/cli/commands/`: command groups, with related ones sharing a file (`make.go`, `texts.go`, `entities.go`); `run.go` sends and waits for jobs; `App` in `app.go` holds everything tests swap out
- `internal/cli/commands/exit.go`: exit codes and error codes. `examples.go`: the examples in `--help`
- `skills/`: the agent skill built into `mako`, which `mako skill install` saves. `internal/cli/docs_test.go` runs every command in it, `README.md` and the examples through the real flags
- `internal/mako/`: API client (`client.go`) and one file per resource
- `internal/common/config/`: settings file, keychain, and `runs/` beside the settings file (`runs.go`): each job is saved there before it is sent, prompt text included and token never, and removed once the server accepts or refuses it. After a lost answer it stays, so `mako jobs resume` can repeat it under the same `Idempotency-Key`; a refused resume keeps it
- `pkg/output/`: json, text, table, csv
- `npm/`: the main npm package. `mako.js` starts the binary from a platform package, which `scripts/build-release.sh` generates

## Rules

- The API contract is `../makostudio/docs/cli-api.md`. Match it; don't guess. `GET /api/cli/me` returns `apiVersion`, checked against `mako.APIVersion`.
- Results go to stdout. Errors go to stderr as JSON. Notes and prompts go to stderr.
- `mako auth login` is the only way to log in. It uses the browser and follows RFC 8628 (`internal/mako/login.go`). Never ask people to create or copy a token. `MAKO_TOKEN` still works, but the README leaves it out.
- Logging in again revokes the login it replaces, unless jobs are still queued.
- Tokens live in the system keychain or `MAKO_TOKEN`. Never a flag, a file, a log or an error message.
- A saved token is only sent to the address it was saved with. API calls refuse redirects; downloads follow them but drop the token when the origin changes.
- Never retry a write without an `Idempotency-Key`: it could charge the user twice.
- Paid commands need confirmation or `--yes`. Consent flags are separate and `--yes` never covers them.
- Exit codes are a promise once released: never change what a number means. The list is in `README.md` and the skill's `references/errors.md`. After something may have been paid for, a failure must exit with 13, never with a code that looks safe to retry.
- `--dry-run` uploads nothing. It sends stand-in file addresses, and only to the price check.
- When a command, flag or code changes, update the skill too.
- Models, limits and prices come from the server. Never hardcode them.
- Tests use `httptest` and an in-memory keychain. Never touch the real keychain, the real home folder or a live server.
- GitHub Actions are pinned to full commit SHAs.
- Pushing a `v*` tag publishes to npm and GitHub, and a version can never be reused. Follow `docs/RELEASING.md`. Versions live only in the tag and `CHANGELOG.md`; `npm/package.json` stays at 0.0.0.
- Add user-facing changes under `## [Unreleased]` in `CHANGELOG.md`.
