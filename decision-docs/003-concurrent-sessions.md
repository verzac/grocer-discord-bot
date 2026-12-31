# Concurrent sessions per user (one per device)

Author: verzac (github.com/verzac), drafted with Claude Code

Amends [002-intent-tokens.md](002-intent-tokens.md).

## Why is this important?
1. `POST /auth/token` used to delete every session and intent token of the user. Signing in on a second device (for example an iPad) signed the first one out, and only one device could use Siri. 002 recorded this as the "One device per user" limitation.
2. Goal: one Discord user can stay signed in, and use Siri, on several devices at once, with no GroceryApp change. App versions already installed must keep working.

## Design
- **One session per login:** each `POST /auth/token` creates a new `user_sessions` row and keeps the user's other rows. It deletes only the user's expired sessions (`refresh_token_expiry` in the past) and expired intent tokens.
- **Session ID in the access JWT:** the JWT carries the `user_sessions` ID in a `sid` claim, set at login and on refresh. The server needs it to tell which device a request comes from: refresh finds the session from the refresh token, but logout and mint only have the JWT. Sending the refresh token in those requests instead would need an app change, and installed apps send no body. Demo login and `/.test/issue-jwt` issue JWTs without `sid`.
- **Logout:** with a `sid`, `POST /auth/logout` deletes only that session and its intent token. Without `sid` (JWTs issued before this change, demo, test route), it deletes all of the user's sessions and intent tokens, as before.
- **One intent token per session:** `intent_tokens.session_id` has a unique index, and minting upserts on it, so a new token replaces only that session's old one. Minting with a `sid` uses that session (scoped to the user); without `sid` it uses the user's newest session. `Upsert` refuses a token without a session ID, because SQLite treats NULLs in a unique index as distinct and the upsert would add a row instead of replacing one.
- **Refresh:** rotates only its own session.
- **Which Discord token:** guild lookups are per user (and cached per user), so they use the newest session that has a Discord token. Only when Discord rejects that session's refresh token (an `oauth2.RetrieveError` with 400 or 401) do they try older sessions. Other errors (5xx, 429, network) return at once, so a Discord outage does not cause one refresh call per session. A decrypt error stays a 500.
- **Migration 000015:** adds `intent_tokens.session_id`, fills it with each user's session (before this change a user had at most one, so `MAX(id)` is that one), makes the `discord_user_id` index non-unique, and adds the unique index on `session_id`. A token whose user had no session keeps a NULL `session_id` until it expires.

## Rollback
The previous code does not work with the new schema: its upsert relies on the unique index on `intent_tokens.discord_user_id`, which 000015 removes. Revert the schema to version 14 with `000015_intent_tokens_per_session.down.sql` (for example `migrate -path db/changelog -database sqlite3://<db> goto 14`) before deploying an older version. The down migration keeps each user's newest intent token.

## Known limitations
- **No session cap:** every login adds a `user_sessions` row. Rows are removed only by that device's logout, or as expired rows when the same user logs in again.
- **JWTs without `sid` mint for the newest session:** during the 15 minutes after deploy, a device holding a pre-deploy JWT can mint a token on another device's session, replacing that device's Siri token until it mints again.
- **Siri requests do not check the session:** intent-token auth checks the token's hash, expiry and guilds, not that its session still exists. Tokens are revoked only by being deleted (logout, expiry cleanup).

- **Mint and logout race:** if a logout of a session lands between mint's session lookup and its upsert, the new intent token is saved for a session that no longer exists. No later logout deletes it, so it stays valid until it expires (30 days). The window is a few milliseconds. The foreign-key follow-up below closes it.
- **Full-row session saves:** refresh and Discord token rotation both save the whole `user_sessions` row (`UpdateSession`, a GORM `Save`) from a copy loaded earlier. If a Discord token rotation (about once a week per user, when the stored Discord access token has expired) overlaps a refresh of the same session, the later save writes back the other's stale columns: the device is signed out at its next refresh, or a rotated-away Discord refresh token is restored and Discord rejects it. With several devices this is more likely than before, because any device's or Siri's guild lookup can rotate the newest session's Discord token. Also, when the row no longer exists, `Save` inserts it again, so a refresh or rotation that races a logout brings the logged-out session back. `master` had both problems with a single session.

## Follow-ups
Each of these is a separate PR.
- **Revoke a lost device:** a user cannot sign out another device. Login no longer revokes other sessions, so a lost device that stays online keeps refreshing its session (each refresh extends it by 7 days) and keeps re-minting its intent token. Fix: add `POST /auth/logout?all=true`, which deletes all of the user's sessions and intent tokens, and a button for it in the app.
- **Intent tokens of expired sessions:** the expired-session cleanup at login keeps those sessions' intent tokens, which stay valid for up to 30 days and which no device can revoke any more (for example after the app cleared its tokens locally and signed in again). Fix: delete a session's intent token when the session is cleaned up, or have intent-token auth require that the token's session still exists.
- **Session cap:** keep only the newest N sessions per user at login, and delete the rest along with their intent tokens.
- **Column-only session updates:** replace `UpdateSession` with `UpdateRefreshToken(id, hash, expiry)` (reports whether a row was updated) and `UpdateDiscordTokens(id, encAccess, encRefresh, expiry)`, each writing only its own columns with `Updates`, and return 401 from refresh when the session is gone. This fixes the full-row saves limitation above.
- **Foreign key from intent tokens to sessions:** SQLite enforces foreign keys only when each connection enables them (`_foreign_keys=1` in the DSN), and this app does not, so the existing `REFERENCES` clauses (migrations 000002 to 000005) are not enforced. Fix: audit the existing foreign keys and data, enable enforcement, then add `session_id REFERENCES user_sessions(id) ON DELETE CASCADE` to `intent_tokens`. A mint for a deleted session then fails at insert (map it to 401), and logout no longer needs to delete the token itself. Cascade also deletes intent tokens of expired sessions at cleanup, which settles the follow-up above. SQLite cannot drop a column with a foreign key, so its down migration has to rebuild the table.
