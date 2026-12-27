# Intent tokens for Siri add-grocery

Author: verzac (github.com/verzac), drafted with Claude Code

## Why is this important?
1. The iOS app is adding a Siri App Intent ("Hey Siri, add to GroceryApp" → item). It runs in Swift, outside the React Native runtime, and must be able to `POST /groceries` while the phone is locked, without opening the app.
2. The normal session can't be shared with Swift:
   - The access JWT lasts 15 minutes (`auth.DefaultAccessTokenTTL`). A Siri invocation hours after the app was last opened will almost always hold an expired JWT.
   - `POST /auth/refresh` rotates the refresh token and the old one stops working. If Swift and JS both hold the refresh token, whichever refreshes second presents a revoked token and the user is logged out. Coordinating the two runtimes (shared keychain lock, single writer) is fragile and fails silently on a locked device.
3. Therefore, the app mints a dedicated **intent token** from JS (where the session lives) and hands it to Swift. Swift only presents it; it never refreshes anything.

## Design
- **Endpoint:** `POST /auth/intent-token`, authenticated with the normal Bearer JWT. No `X-Guild-ID`, no body. The session named by the JWT's `sid` claim (or, without `sid`, any session of the user) must still exist in `user_sessions`: an access JWT stays valid for up to 15 minutes after logout, and without this check it could mint a token after the user logged out. The check runs again after the upsert, and the token is deleted if the session was logged out in between. Returns `201 {"intent_token": "gbi_...", "expires_in": 2592000}`.
- **Scope:** the token is accepted only on `POST /groceries`. The auth middleware rejects it with `403` on every other method/path before looking it up. That includes `/auth/intent-token`, so an intent token cannot mint another one, and `/auth/logout`. A leaked token can add grocery entries to guilds the user is in. It cannot read, delete, or change anything.
- **Guild checks:** the request still sends `X-Guild-ID`. The same user-in-guild and bot-in-guild checks as the JWT path run (one shared helper), so revoking the user's guild membership or kicking the bot still blocks the token.
- **Lifetime:** fixed 30 days from minting, not extended on use. The app re-mints from JS while it has a live session. If a device is lost without a logout, expiry bounds the damage only once that device stops refreshing its session; see Follow-ups.
- **One token per session:** a user may be signed in on several devices, each with its own `user_sessions` row; the access JWT names its row in the `sid` claim. `intent_tokens.session_id` has a unique index, and minting is a single upsert (`INSERT ... ON CONFLICT (session_id) DO UPDATE`). The new token replaces only that session's old one, atomically, and concurrent mints from the same session leave exactly one row, the last write. Other devices' tokens are untouched. A JWT without `sid` (issued before this change, or by the test route) mints for the user's newest session. Migration 000015 linked each existing token to its user's session; a token whose user had no session keeps a NULL `session_id` until it expires.
- **Kill switch:** setting `DISABLE_INTENT_TOKENS=true` turns the feature off without a deploy, only a restart. `POST /auth/intent-token` returns `403 "Intent tokens are disabled."`, and a `gbi_` token on `POST /groceries` returns `401 "Invalid token."` before any database lookup. Stored rows are kept, so unsetting the variable restores tokens that have not expired. To revoke them permanently as well, delete the rows from `intent_tokens`. An environment variable was chosen over a runtime row in `global_flags` because an emergency switch can tolerate a restart, and it avoids a database read or cache on every intent token request.
- **Demo accounts excluded:** `POST /auth/intent-token` returns `403` for the demo user (`DEMO_USER_DISCORD_ID`), whether it authenticated through `/auth/demo-login` or a real Discord login. The demo account is shared across devices and demo sessions are meant to be short (no refresh token), so a 30-day token for it doesn't fit. The check runs at mint time only; the app should hide the Siri feature for demo sessions.
- **Revocation:** `POST /auth/logout` deletes the token of the caller's session (all of the user's tokens when the JWT has no `sid`). `POST /auth/token` (new login) no longer revokes other devices' tokens; it only deletes the user's expired tokens. `POST /auth/refresh` does not touch them, since refresh happens constantly and must not break Siri. There is no `DELETE` endpoint; logout or re-mint covers it.
- **Storage:** only the SHA-256 hex hash of the full plaintext token is stored (`intent_tokens.token_hash`, unique index), the same scheme as refresh tokens. A database leak does not yield usable tokens.
- **Rate limiting:** the token lookup runs inside the existing rate limiter keyed by client IP, so floods of invalid `gbi_` tokens are limited before they reach the database. Once the token is found, the request identifier becomes the Discord user ID and the request also counts against the per-user limit it shares with the user's JWT requests.

## Why the `gbi_` prefix?
1. **Routing:** both token types arrive as `Authorization: Bearer ...`. JWTs always start with `eyJ` (base64 of `{"`), so a `gbi_` prefix tells the middleware which verifier to use without trying JWT parsing first and without a new header or auth scheme.
2. **Log redaction:** a fixed prefix makes the token easy to match and mask in logs and crash reports.
3. **Secret scanning:** a distinctive prefix plus fixed-length base64url body (`gbi_[A-Za-z0-9_-]{43}`) can be registered as a custom secret-scanning pattern, so a token committed or pasted somewhere is detectable.

## Known limitations
- **No session cap:** every login adds a `user_sessions` row. Rows are removed only by that device's logout, or as expired rows when the same user logs in again.

## Follow-ups
Each of these is a separate PR.
- **Revoke a lost device:** a user cannot sign out another device. Login no longer revokes other sessions, so a lost device that stays online keeps refreshing its session (each refresh extends it by 7 days) and keeps re-minting its intent token. Fix: add `POST /auth/logout?all=true`, which deletes all of the user's sessions and intent tokens, and a button for it in the app.
- **Intent tokens of expired sessions:** the expired-session cleanup at login keeps those sessions' intent tokens, which stay valid for up to 30 days and which no device can revoke any more (for example after the app cleared its tokens locally and signed in again). Fix: delete a session's intent token when the session is cleaned up.
- **Session cap:** keep only the newest N sessions per user at login, and delete the rest along with their intent tokens.
