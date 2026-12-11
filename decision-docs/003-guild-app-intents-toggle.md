# Per-server opt-in for app intents

Author: verzac (github.com/verzac), drafted with Claude Code

## Why is this important?
1. Intent tokens (see `002-intent-tokens.md`) let GroceryApp's Siri and Shortcuts actions add groceries to any server the user is in. Server admins had no say in this; the only control was the global `DISABLE_INTENT_TOKENS` kill switch.
2. Admins need to decide per server whether app intents may add items, from Discord or from the app.

## Design
- **Flag:** `guild_configs.enable_app_intents`, `boolean DEFAULT false`. The API calls it `app_intents_enabled`, and the Discord option is `/config set app_intents`. It is named after app intents rather than Siri because the same token serves Shortcuts and any later App Intent.
- **Opt-in:** off by default, for existing servers too. A server without a `guild_configs` row counts as off. On release, existing Siri users get `403` until an admin turns it on. The positive column with a `false` default also suits the code: several places build a `models.GuildConfig{...}` literal and save it, and their zero value is the default.
- **Check at use, not at mint:** `POST /auth/intent-token` is not tied to a server, so it is unchanged. `AuthMiddleware` checks the flag for intent-token requests after the existing user-in-guild and bot-in-guild checks, and returns `403 "App intents are disabled for this server."`. It lives in the middleware with the other intent-token rules, so routes later allowed for intent tokens are covered too. JWT and Basic requests are not affected. The cost is one `guild_configs` read per intent-token request, with no cache, so a change applies to the next request.
- **Endpoint:** `GET /guild-config` and `PATCH /guild-config`, with the server chosen by `X-Guild-ID` (Bearer) or the API client's scope (Basic), like the other server-scoped routes. The path is `/guild-config` rather than `/config` so that a later per-user settings endpoint is unambiguous. `PATCH` takes a separate DTO (not `models.GuildConfig`), so clients cannot set columns such as `grohere_message_id`. Only `app_intents_enabled` is writable for now; unknown fields are rejected with `400` instead of being ignored, so a client sending a field this server does not support finds out. `GET` also returns `use_ephemeral` and `use_grobulk_replace` (read-only) and `can_edit`.
- **Who can change it:** Administrator in the server, the same rule as `/config` in Discord. For the API, administrator status comes from the `permissions` field of Discord's `GET /users/@me/guilds` (`owner` is treated as Administrator), the response the auth middleware already fetches and caches for the membership check, so the check adds no Discord call. Basic (API client) credentials cannot `PATCH`: an API client secret can be held by someone who is not an admin.

## Known limitations
- **Permission lag:** the guild list is cached for 60 seconds, so a user who loses Administrator can still change the setting for up to a minute.
- **No audit trail** beyond an info log line (`guildID`, `userID`, new value) on each `PATCH`.

## Related fix
`!grohere`/`/grohere` saved the server config with `ON CONFLICT ... UpdateAll` from a fresh struct. In GORM v1.21 that overwrites every non-key column without a default tag, so attaching a grohere message reset `use_ephemeral`, `use_grobulk_append` and `last_announcement_version`, and it would have reset `enable_app_intents` too. It now updates only `grohere_channel_id`, `grohere_message_id` and `updated_at`.
