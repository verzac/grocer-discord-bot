# GroceryBot (GroBot)

A Discord bot that maintains grocery lists per-guild, using Go, discordgo, GORM, SQLite, and Echo v4. The `/docs` subfolder is an independent Docusaurus site.

## Repository docs

- `docs/`: the public Docusaurus site, deployed when it changes on `master`.
- `product-docs/`: PRDs, written before implementation. Numbered `NNN-title.md`. Listed in `.ignore`, so ripgrep-based searches skip it. When working on a feature that has a PRD here, open it by path.
- `decision-docs/`: records of shipped designs and why they were chosen. Numbered `NNN-title.md`.

## Pull requests

- Format PR titles as semantic commits: `type(optional-scope): summary`, e.g. `feat(api): add new thingy to foo`. Types: `feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `build`, `ci`, `chore`.
- Use `.github/PULL_REQUEST_TEMPLATE.md` for the PR body. GitHub does not apply it to PRs created through the API, so read the file and fill in every section following its comments.
- If the why of the change is missing or unclear, ask the human before opening the PR. Do not infer it from the diff.

## Code style

- Avoid generics in utilities that interact with discordgo, such as event handler wrappers. discordgo matches handlers by their exact function type and only logs an error when none matches, so write the concrete event types out, even if that repeats a few lines.

## Cursor Cloud specific instructions

### Go bot (main service)

- **Run**: `go run main.go` or `make air` (hot-reload via `air -c .air.toml`; requires `air` on PATH — add `$(go env GOPATH)/bin` to PATH).
- **Build**: `go build -o tmp/main main.go` (CGO required for SQLite — gcc must be installed).
- **Lint/vet**: `go vet ./...` and `golangci-lint run` (v2; CI runs it on PRs)
- **Tests**: Unit tests run with `go test ./...` and need no tokens or network. E2E tests are behind build tags, so `go test ./...` skips them; see the E2E section below. CI does not run the unit tests.
- The bot **panics on startup** if `GROCER_BOT_TOKEN` is not set. A valid Discord bot token is required for the bot to stay running.
- SQLite DB is embedded — no external database process needed. Migrations run automatically from `db/changelog/` on startup.
- The REST API starts on `:8080` (in a goroutine) before Discord connects. With an invalid token, the process exits almost immediately after API starts (~250ms window).
- Environment variables are loaded from `.env` via `godotenv`. See `README.md` for the full list.
- Optional: set `N8N_API_JWT` and `N8N_WEBHOOK_INGREDIENTS` (webhook URL) together so `/ingredients` can fetch recipes via n8n. The command is always registered; if those are missing, users get a “not configured yet” reply instead.
- The `db/gorm.db` file is auto-created on first run; the `db/` directory must exist.

### Docs site (`/docs`)

- Uses **yarn** (lockfile: `yarn.lock`).
- **Dev server**: `cd docs && yarn start` (port 3000).
- **Build**: `cd docs && yarn build`.
- No tests for the docs site.

### API docs and release versioning

- When releasing a new or changed REST API endpoint, update `openapi.yaml` with the route, request/response schemas, auth requirements, and errors.
- For API endpoint releases, bump `openapi.yaml` `info.version` to the release line. Example: git tag `v2.15.0` should use `version: v2.15.x`.
- Release images get their runtime version from the pushed git tag. Create and push an annotated `vMAJOR.MINOR.PATCH` tag to trigger `.github/workflows/release.yml`.
- GitHub Actions handles release publishing and docs deployment. Do not describe local docs builds as part of the release process; local builds are only optional verification.

### E2E tests

There are two suites: Discord E2E tests (build tag `integration`) and REST API E2E tests (build tag `api`). Seeding the API client needs the `sqlite3` CLI, and `make full_e2e_api` also needs `curl`.

- `make full_e2e` runs both: it deletes `db/gorm.db`, builds and starts the bot, runs the Discord tests, seeds the API client, runs the API tests (even if the Discord tests failed), then stops the bot.
- CI (`.github/workflows/e2e.yml`) runs `make full_e2e` on pushes to `master` only, not on PRs.

Discord E2E tests:

- Require env vars: `GROCER_BOT_TOKEN`, `E2E_BOT_TOKEN`, `E2E_CHANNEL_ID`, `E2E_GROCER_BOT_ID`, `E2E_GUILD_ID`.
- Run alone with `make e2e` (bot must be running).

REST API E2E tests:

- Require only a valid `GROCER_BOT_TOKEN` (the bot exits without one), not the other `E2E_*` Discord vars.
- `make full_e2e_api` runs them alone from scratch: it builds and starts the bot on its own database (`db/e2e_api.db`, recreated each run, so `db/gorm.db` is untouched), waits for the API, seeds the API client, runs the tests and stops the bot.
- To run them against a bot you already started: `make e2e_api_seed`, then `E2E_API_HEADER="Basic ZTJlLWFwaTplMmUtYXBpLXNlY3JldA==" make e2e_api`. The bot must have finished starting (it creates the `api_clients` table), and the seed writes to `GROCER_BOT_DSN` (default `db/gorm.db`), so set the same value the bot uses. The seed is safe to rerun.
- The tests delete every grocery in the `e2e-api` test guild before and after the run.
- Intent token tests are skipped unless `E2E_API_BEARER_TOKEN` (an access JWT for a user who logged in through `/auth/token`) and `E2E_API_GUILD_ID` are set. `TestIntentTokenRevokedOnLogout` also needs `E2E_API_BEARER_ALLOW_LOGOUT=1`, because it logs that user out.
- `E2E_API_BASE_URL` overrides the default `http://localhost:8080`.

### PATH note

`air` installs to `$(go env GOPATH)/bin` (typically `/home/ubuntu/go/bin`). This directory must be on PATH for `make air` to work. Add it in your shell if not already present:
```
export PATH="$PATH:$(go env GOPATH)/bin"
```
