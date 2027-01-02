# PRD: `/grosort`

Author: verzac (github.com/verzac), drafted with Claude Code

Status: Draft

## Problem
Entries are listed in the order they were added, so related items end up far apart (milk at #2, cheese at #14). In the store, users have to scan the whole list for each section.

## Summary
`/grosort`, `!grosort` and `POST /groceries/sort` group a grocery list's entries by store section, with near-duplicates next to each other, and rewrite the stored list in that order. The grouping is done by OpenAI, called directly from the bot. Only servers with a Patreon tier can use it. All three entry points call one sort service.

## Command
```
/grosort [label]
!grosort
!grosort:<label>
```
`label` is the existing list-label option. Without it, the default list is sorted.

## Non-goals (v1)
- Section headers, or storing a category per entry.
- Sorting automatically when items are added.
- Undo, or restoring the original add order.
- Merging or deduplicating entries.
- A sort button in the iOS app (the API endpoint is in scope).

## Functional requirements
- **FR1. Access:** only servers with an active registration entitlement (any tier). Other servers get a reply pointing to `/gropatron`, and no LLM call is made.
- **FR2. Grouping:** each store section (produce, dairy, meat, bakery, frozen, household, ...) is contiguous. Within a section, near-duplicates ("milk", "milk 2L") are next to each other.
- **FR3. Entry text is never changed:** the model returns only an ordering of entry indices, through a structured-output schema. The result is rejected, and nothing is written, unless it contains every input index exactly once. No entry may be dropped, added, renamed or merged.
- **FR4. In-place rewrite:** the list's entries are deleted and re-inserted in the new order in one transaction. `item_desc`, `updated_by_id`, `grocery_list_id` and `created_at` are copied over. Entry IDs change.
- **FR5. List changed during the sort:** if the list's entries differ between the read and the write (an add, remove or edit while the LLM was running), nothing is written, and the reply asks the user to run the command again.
- **FR6. Only the target list is affected:** entries in other lists are not touched.
- **FR7. Later additions:** items added after a sort go to the end. Running `/grosort` again regroups them.
- **FR8. Response:** the interaction is deferred. The final reply confirms the sort and shows the list in the `/grolist` format. It follows `use_ephemeral`.
- **FR9. `/grohere`:** attached messages for the list are updated after every sort, whichever entry point started it.
- **FR10. Fewer than 2 entries:** the reply says there is nothing to sort. No LLM call and no write.
- **FR11. OpenAI not configured:** if `OPENAI_API_KEY` is unset, the command stays registered and replies "not configured yet".
- **FR12. Read order:** no change to read queries. All readers, the API included, get the sorted order from SQLite's existing implicit rowid order. `openapi.yaml` keeps "unordered".
- **FR13. LLM failure:** on a timeout, a non-2xx response, unparseable output or a context/output limit, the list is left unchanged and the reply is an error.
- **FR14. No app-imposed entry cap:** the only limit is the tier's existing `MaxGroceryEntry`.
- **FR15. Monitoring:** CloudWatch metrics for entry count, LLM latency, and outcome (`ok`, `invalid_permutation`, `llm_error`, `list_changed`, `rate_limited`), tagged by source (`slash`, `text`, `api`). Failures are also tagged with the list-size range.
- **FR16. `!grosort`:** same behaviour as the slash command. `/grohelp` and the README command list are updated.
- **FR17. Rate limit:** 5 sorts per list per hour, shared across slash, text and API. LLM calls count towards it whatever their outcome. Sorts rejected by FR1, FR10 or FR11 don't count. Blocked calls reply with when the next sort is allowed.
- **FR18. `POST /groceries/sort`:**
  - **Body:** `{ "grocery_list_id": null | <int> }`. `null` sorts the default list.
  - **Auth:** Basic, or a Bearer JWT with `X-Guild-ID`. Intent tokens (`gbi_`) get 403.
  - FR1 to FR17 apply.
  - `openapi.yaml` gets the route and its schemas, and `info.version` is bumped to the release line.

  | Code | Meaning |
  |---|---|
  | `200` | The list's entries in sorted order, with new IDs, in the same `GroceryEntry` schema as `GET /grocery-lists` |
  | `400` | Invalid body |
  | `401` | `UnauthorizedError` |
  | `402` | The server has no Patreon entitlement (FR1) |
  | `403` | `ForbiddenError`, including intent tokens |
  | `404` | The list isn't in this guild |
  | `409` | The list changed during the sort (FR5) |
  | `422` | Fewer than 2 entries (FR10) |
  | `429` | Rate limited (FR17); `Retry-After` gives the seconds until the next sort is allowed |
  | `501` | OpenAI key not set (FR11) |
  | `502` | LLM error or invalid permutation (FR3, FR13) |
  | `503` | `BotNotReadyError` |

  402 is used instead of 403 because `openapi.yaml` documents 403 as intentionally ambiguous. A distinct code lets clients show an upsell. Clients can also check ahead with `GET /registrations`.

## Consequences
- **Stale IDs in the app:** after a sort, a delete from an app screen that hasn't refreshed returns 404. The app asks the user to refresh and try again.
- **Some data changes on every sort:** `updated_at` is reset on sorted entries, and the original add order is lost after the first sort.
- **Reliance on implicit order:** the sorted order holds because SQLite returns these queries in rowid order, including scans of the `guild_id` index, and re-inserted entries get new, higher rowids. A schema change such as a composite index involving `grocery_list_id` could change that order without any error.
- **Privacy:** the README privacy policy must say that `/grosort` sends the text of the sorted list's entries to OpenAI. Check OpenAI's current API data-retention terms before writing it.
- **Config and network:** a new `OPENAI_API_KEY` env var, and production must be able to reach `api.openai.com`.

## Success metrics
- `/grosort` invocations per week per Patreon server.
- FR3 plus FR13 failure rate under 2%.
- FR5 abort rate.
- How list size is distributed across sorts (FR15).

## Task breakdown
One PR per task. When a task's PR merges, tick its box and add the PR link. Task 5 is a PR in `verzac/grocer-app`; the rest are in this repository.

- [ ] **1. OpenAI integration.** Depends on: none. PR: none yet.
  - Add the `openai-go` SDK and `OPENAI_API_KEY` config. If the key is unset, the service reports "not configured" (FR11).
  - Add a client interface in `services/openai` for a structured-output call, with a fake for unit tests, so the tests need no network.
- [ ] **2. Sort service.** Depends on: 1. PR: none yet.
  - Entry point: `Sort(ctx, guildID, groceryListID *uint, source)`.
  - Order of steps:
    1. entitlement check (FR1)
    2. rate limit (FR17)
    3. stop if the list has fewer than 2 entries (FR10)
    4. LLM call
    5. check the permutation is valid (FR3)
    6. delete and re-insert in one transaction, checking against the IDs read at load (FR4, FR5)
    7. update `/grohere` (FR9)
    8. emit metrics (FR15)
  - `ReplaceItemsInGroceryList` is transactional but has no snapshot check, so it needs extending or a sibling method.
  - Returns typed errors that callers map to replies and status codes.
  - Unit tests use the fake LLM client and SQLite.
  - Includes `decision-docs/004-grosort.md`, recording the design as built.
- [ ] **3. `!grosort` / `/grosort`.** Depends on: 2. PR: none yet.
  - Add `handlers/grosort.go` and register the slash command in `handlers/slash/commands.go`. Slash commands are routed to the `!` handlers, so one handler covers both.
  - Defer the response (FR8) and map the service's errors to replies.
  - Update `/grohelp` and add a Discord E2E test.
- [ ] **4. `POST /groceries/sort`.** Depends on: 2. PR: none yet.
  - Add the route with the FR18 status codes and the `Retry-After` header.
  - Update `openapi.yaml` and bump its version.
  - Add API E2E tests.
- [ ] **5. App: stale-ID message (`grocer-app`).** Depends on: 4. PR: none yet.
  - When a delete gets a 404, show a message asking the user to refresh and try again.
- [ ] **6. Docs and privacy.** Depends on: 3, 4, 5. PR: none yet.
  - README privacy policy line about OpenAI, the command list, and the docs site page.
