<!--
Hello! These notes are for whoever writes the PR, human or agent. They are hidden once the PR is posted, so you can leave them in.

Title: use the semantic commit format, `type(optional-scope): summary`. Example: `feat(api): add new thingy to foo`
Types: feat, fix, refactor, perf, test, docs, build, ci, chore. If several fit, pick the one users notice most.

Short answers are fine. If a section doesn't apply, write "None" or "N/A" and a few words on why. If you don't know, say so.
Describe the whole PR, not only the last commit.
-->

## Why

<!--
Use bullet points. What problem does this solve, or what is it for? Who has that problem? Link the issue or `decision-docs/` record if there is one.

Agents: use reasons someone gave you or wrote down, and don't guess them from the diff.
If the why is missing or unclear, ask before opening the PR. If nobody can answer, write "Unknown" and the open question.
-->

-

## Changes

### New changes

<!-- Use bullet points. What behaves differently now? Features, bug fixes, changed wording, new commands or endpoints. One per bullet, as a user or API caller would notice it. -->

-

### Other changes

<!--
Use bullet points. What changed without affecting behavior? Refactors, renames, tests, docs, tooling, dependency bumps.
If a refactor changes behavior, put that part under "New changes".
-->

-

## Safety and scope

<!--
Who could notice this change? Commands affect people in Discord. The REST API affects GroceryApp on Android and iOS, Siri (iOS only), and API key users.
People on older versions of the app keep calling the API, so check that they still work with changed endpoints.
Mention smaller groups too if they matter: Patreon servers, demo accounts, servers using `!grohere`.
-->

- **Affected surfaces:** <!-- Discord commands / REST API / docs site / none -->
- **Affected users and flows:** <!-- e.g. "everyone who uses /gro", "iOS users who use Siri" -->
- **What breaks if this is wrong:** <!-- the worst realistic outcome, e.g. "the bot doesn't start", "grocery lists are lost" -->

**Rollback:**

<!--
If this breaks in production, how do we undo it?

Not part of a bot release (docs, tests, CI, or local tooling): just write "N/A".
Code only: revert on `master`, push a new version tag, and approve the production deploy.
Database migration: there are no down migrations, so a revert doesn't undo the schema or data change. Keep the migration file when you revert.
Without it, the bot panics on startup because the database has a migration it can't find. The same goes for deploying an older version,
unless `DISABLE_MIGRATION=true` is set. Also say whether the older code still works with the new schema.

Also mention anything else a revert won't undo, such as changed or deleted data, issued tokens, or messages already sent.
-->

-

**Kill switch / feature flag:**

<!--
Can we turn this off without shipping a new version? Say why or why not.
If yes: what is it called, where is it set, and what do users see when it's off?
If no: why is that OK? For example, "small fix, so a revert and a new release is fast enough".

Existing switches are environment variables and need a restart. For an example, see `DISABLE_INTENT_TOKENS` in `decision-docs/002-intent-tokens.md`.
Consider one if the change adds an endpoint that the app depends on, calls an outside service, or includes a migration.
-->

-

## Deployment checklist

<!--
Write Yes or No and a short reason, then tick the box to show you've checked it. A tick doesn't mean "Yes".

New release: needed for anything that changes the running bot or API. Merging to `master` doesn't deploy it. Pushing a `vMAJOR.MINOR.PATCH` tag does, after approval.
If endpoints changed, update `openapi.yaml` and its `info.version` too.
Merging changes in `docs/` or `openapi.yaml` publishes grocerybot.net straight away, so hold back a blog post if the feature isn't live yet.

Database migration: any new file in `db/changelog/`. Migrations run by themselves when the bot starts.

User announcement: usually Yes for new features, changed or removed commands, or breaking API changes. If Yes, add a sentence or two we could post.
To show it in the bot, change `AnnouncementMessage` and increase `CurrentAnnouncementVersion` in `services/announcement/`. A blog post goes in `docs/blog/`.

Agents: don't push version tags or trigger deploys unless asked to.
-->

- [ ] **Needs a new release?** <!-- No, and why / Yes, with major, minor or patch -->
- [ ] **Includes a database migration?** <!-- No / Yes, with what it changes -->
- [ ] **Needs a user announcement?** <!-- No, and why / Yes, with draft text -->
- [ ] **Anything else to do before or after merge?** <!-- e.g. add production env vars, change Discord settings, release a matching GroceryApp version -->
