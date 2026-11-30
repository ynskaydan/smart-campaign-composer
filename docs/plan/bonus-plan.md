# Bonus plan: A/B variants and content in the user's language

**Status:** Plan. Not built.
**Date:** 2026-11-30.
**Source:** `docs/case.md`, section "Bonus".

Scheduled send is built (D-13). This file holds the two phases that are not built.
Order: Phase 2 first. Phase 3 uses the table that Phase 2 adds.

## Owner decisions

- Languages: `tr` and `en`.
- A/B split: fixed 50/50. The marketer does not set a percent. (Changed on 2026-11-30: earlier the marketer set the percent.)
- Content sets: full matrix. One set for each (variant, language).
- A/B assignment is deterministic. No random value.

Each phase adds one decision entry to `DECISIONS.md` (D-14, D-15) and rows to the Verification log.
The owner approves each text.

---

## Phase 2: A/B variants (D-14)

### Data model

New migration. Never edit an old migration.

- New table `campaign_contents`:
  `campaign_id`, `variant` (`a` or `b`), `lang` (`tr` or `en`), `sms_text`, `email_subject`, `email_body`.
  Primary key `(campaign_id, variant, lang)`.
- Copy migration: each campaign with content gets one row `(a, tr)`.
- Drop `campaigns.sms_text`, `email_subject`, `email_body`.
  Drop the constraints `campaigns_content_source_set` and the subject/body check.
- `discount_percent` and `content_source` stay on `campaigns`. One fact for all sets (D-05).
- `campaigns.ab_enabled boolean NOT NULL DEFAULT false`.
  `false` means no A/B: every row is variant `a`. `true` means a fixed 50/50 split.
- `deliveries.variant text NOT NULL DEFAULT 'a' CHECK (IN ('a','b'))`.
- Phase 2 uses `lang = 'tr'` only.

### Assignment

- The fan-out insert (D-07) adds one fixed SQL expression.
  `CASE WHEN NOT $n::boolean THEN 'a' WHEN <hash> % 2 = 0 THEN 'a' ELSE 'b' END`.
- `<hash>` is the md5 of `campaign_id:user_id`, first 8 hex digits, as a number.
  The SQL text is fixed. Only `$n` values change.
- The split is 50/50 by the hash. It is not exact. The counts per variant can differ a little.
- The same user gets the same variant on SMS and email.
- The idempotency key does not change (D-07). One variant for each user and channel.
- The expected counts of D-06 stay per channel.
  The approval result adds counts per variant. It reads them from `deliveries` in the same transaction.
  There is no second audience query.
- Test: the Go test computes the same hash with `crypto/md5`. Check the bit cast in a PostgreSQL test.

### Settings

- `PUT /api/campaigns/{id}/settings` with `version` and `ab_enabled`.
- Guard from D-06: `version`, status `draft` or `needs_review`, `version + 1`.
- Required sets: variants (`a`, and `b` when `ab_enabled`) times languages (`tr`).
- Changing `ab_enabled` after content exists makes a set missing or extra. The marketer generates again.

### Content generation

- `content.Set{Variant, Lang}`. One `Content` for each set. `Generate` takes the list of required sets.
- Output schema: a flat object of strings.
  Names come from a fixed table: `sms_text_a_tr`, `email_subject_a_tr`, `email_body_a_tr`, `sms_text_b_tr`, and so on. Plus `discount_percent`.
  The schema still has no `minLength`, `maxLength`, `anyOf` or recursion.
- Prompt: variant B uses a different angle. The facts and the discount stay the same.
- `partial.go`: the stream fields become an argument of the parser.
  The SSE `field` event adds `variant` and `lang`.
- `Validate` runs for each set. `Issue` gets `variant` and `lang`.
  The repair prompt names the set of each issue. Maximum 2 repairs (D-05).
- A missing set at approval: `422 blocked` with the code `missing_set`.
- `PUT …/content` takes `sets` and `discount_percent`.
- The mock LLM returns all requested sets.
- New `apitest` test: the larger schema streams as `text_delta`.

**Checkpoint:** the owner runs `make test-api` before the frontend work. The agent does not run it.

### Worker

- The worker cache maps campaign id to a map of set to content.
- `BuildMessage` picks the set with `row.Variant`.
- A missing set is a permanent failure with `last_error = "no content set"`.
  Approval validation makes this case impossible.

### Dashboard

- `Stats` groups by `status, variant`. The snapshot adds `by_variant`. The total does not change.
- No new Prometheus label (D-09). No `campaign_id` label.
- Out of scope: opens, clicks, conversions and winner selection. The mock provider has no engagement data.

### Frontend

- ContentScreen: A/B toggle (50/50, no split control), one tab for each variant, issues for each tab.
- ApproveScreen: preview of each variant, counts per variant.
- LiveScreen: status bars per variant.

### Tests

- Table-driven: schema builder, validation per set, issue labels, repair prompt.
- Partial parser with dynamic fields.
- PostgreSQL:
  - `ab_enabled`: both variants exist, each about half. Assignment equals the Go md5 value.
  - Not `ab_enabled`: all rows are `a`.
  - The same user has the same variant on both channels.
  - The copy migration keeps old content.
- Worker test: a `b` row gets the text of variant B.
- The lost-lease test still proves no counter and no status change.
- Vitest: toggle, tabs, live counts per variant.

---

## Phase 3: Content in the user's language (D-15)

### Data

- New migration:
  `users.language text NOT NULL DEFAULT 'tr' CHECK (IN ('tr','en'))`.
  `deliveries.lang text NOT NULL DEFAULT 'tr'`.
- Seed (`cmd/seed/generate.go`): about 15% of users get `en`. Use the seeded RNG. Add English first names for them.
  An old volume stays all `tr`. The README tells the user to run `docker compose down -v`.
- The audience query selects `u.language`.
  The fan-out writes the language of the kept user (D-07: lowest `user_id`).
  There is still one audience function.

### Content

- Required languages: always `tr` and `en`.
  Reason: the audience can change between generation and approval. A fixed list avoids this race.
  A language with 0 recipients sends nothing.
- With A/B: 2 variants times 2 languages is 4 sets of 3 fields. This is 12 strings in one call.
  Measure the latency. Add the result to README "LLM latency".
  If it is too slow, a later step can use one call for each language.
- Prompt: write each set in the language of its field suffix. The brief stays data.
- Validator for each language:
  - `tr`: `%30`, `30%`, `yüzde 30` (D-05, no change).
  - `en`: `30%`, `30 percent`. Detection also finds `percent`. A found value in another format is `percent_format`.
  - Warning `lang_mismatch`: an `en` text has `ş ğ ı İ` outside `{{first_name}}`. This is a heuristic. It is a warning in both modes.
- `FallbackName` for each language: `tr` "Müşterimiz", `en` "Customer".
  The name budget is the maximum of both fallbacks (D-04).
- The SMS estimate does not change.
  A Turkish name in an English SMS can force UCS-2. The existing warning covers it.

### Worker and dashboard

- `BuildMessage` picks the set with (`variant`, `lang`) and the fallback name with `lang`.
- The approval result and the live snapshot add counts per language.

### Frontend

- ContentScreen tabs: A-TR, A-EN, B-TR, B-EN. B shows only with A/B.
- ApproveScreen and LiveScreen: counts per language.

### Tests

- Table-driven: English percent formats and `lang_mismatch`.
- Render with the English fallback name.
- PostgreSQL: the fan-out `lang` is the language of the kept user in a dedupe group with mixed languages.
- Seed test: the `en` share is inside a range. It is the same for a fixed seed.
- Vitest: four tabs.

---

## Critical files

- `backend/db/migrations/` (new files), `backend/db/queries/campaigns.sql`, `deliveries.sql`, then `make generate`.
- `backend/internal/delivery/`: `rows.go`, `audience.go`, `render.go`, `worker.go`.
- `backend/internal/campaign/`: `approve.go`, `campaign.go`.
- `backend/internal/content/`: `schema.go`, `prompt.go`, `partial.go`, `validate.go`, `generate.go`.
- `backend/internal/httpapi/`: `approve.go`, `campaigns.go`, `live.go`.
- `backend/internal/llm/`: `mock_content.go`, `mock_triggers.go`, `anthropic_api_test.go`.
- `backend/cmd/seed/generate.go`.
- `frontend/src/`: `api/types.ts`, `screens/ContentScreen.vue`, `ApproveScreen.vue`, `LiveScreen.vue`.

## Verification (each phase)

1. `make lint`, `make test`, `make test-race`.
2. `make generate` gives no diff.
3. `docker compose down -v && docker compose up`. Run the brief end to end in the UI through the Vite proxy.
   - Phase 2: A/B on gives about 50/50 rows per variant. The mock provider receives the text of B for `b` rows.
   - Phase 3: `en` users receive English text. The dashboard shows counts per language.
4. Phase 2: the owner runs `make test-api`.
5. `security-reviewer` on the diff. No commit with a BLOCK finding. The owner decides the commit.
