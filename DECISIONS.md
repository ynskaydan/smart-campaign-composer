# DECISIONS

Architecture Decision Records for Smart Campaign Composer.

Format of each entry: Context, Options, Decision, Why, Consequences, AI contribution.

"AI" means Claude (Claude Code session). "Owner" means the developer.
The session exports are in `ai-sessions/`.

---

## D-01 Technology

**Status:** Accepted.

### Context
The case requires Vue.js for the frontend and Go or PHP for the backend.
The database, queue and libraries are the developer's choice.
The worker, rate limiter and live dashboard need concurrency and streaming.

### Options
- Backend: Go or PHP.
- SQL access: sqlc only, sqlc + squirrel, or sqlc + a compiler written by hand.
- Live transport: polling, SSE or WebSocket.
- Model: fixed in code, or from configuration.

### Decision
- Backend: Go. HTTP: `net/http` + `chi`.
- Database: PostgreSQL. Access: `pgx` + `sqlc` for static queries.
- Segment compiler: written by hand, with a placeholder counter. No query builder.
- Migrations: `goose`, in a separate `migrate` service (D-09).
- LLM: `anthropic-sdk-go` **v2.9.0** (pinned, see "SDK version" below). `internal/llm` gives two concrete types: Anthropic and mock. Each consumer package defines its own small interface. There is no shared `LLMClient` interface (D-11). The mock is used in tests and when no API key is set.
- Model: from `ANTHROPIC_MODEL`. Default: `claude-sonnet-5-5`. `.env.example` contains both `ANTHROPIC_API_KEY` and `ANTHROPIC_MODEL`.
- `ANTHROPIC_MODEL` is checked against an allowlist: `claude-sonnet-5-5`, `claude-opus-5-5`. Any other value fails at startup.
- Frontend: Vue 3 + Vite + TypeScript + Pinia. Tests: Vitest.
- npm dependencies are resolved with a 14-day cooldown (`npm install --before=<date>`). `package-lock.json` pins them.
- Live updates: SSE. The frontend reads it with `fetch` and a stream reader, not `EventSource`. Done.

### Why
- The worker and rate limiter model fits goroutines.
- sqlc gives compile-time type checks for static queries.
- The segment compiler emits fixed SQL fragments per predicate. A query builder adds little value there.
- The safety comes from the allow list and placeholders, not from a library.
- SSE is one-way (server to client). The dashboard needs only that direction.
- Model choice is configuration, not code.
- The allowlist stops an untested model from running silently.

### Consequences
- There are two query styles: sqlc for static queries; the segment compiler's WHERE fragment for dynamic queries.
- The fan-out `INSERT ... SELECT` is dynamic. The audience function in `delivery` builds it with the segment compiler's WHERE fragment, not with sqlc (D-11). It needs its own tests.
- The mock LLM must be visible in the UI and in `/readyz` (D-09).
- Verified in SDK source v2.9.0 and v2.15.0 (`message.go`): `OutputConfigParam` has `Format JSONOutputFormatParam` and `Effort OutputConfigEffort`. `JSONOutputFormatParam` has `Schema map[string]any`. Streamed text arrives as `TextDelta{Text}`.
- The model is configurable, but some request parameters are not valid on every model. Requests send only parameters valid on both allowlisted models (D-05).
- A new model needs an allowlist change and a test run.
- **SDK version.** v2.9.0 was released on 2026-11-10. It is the newest v2 release that is at least 14 days old, the same cooldown as npm. Every v2 release from v2.0.0 to v2.15.0 and v1.84.0 have the types that we use. `OutputConfigParam` is identical in v2.9.0 and v2.15.0. The v2.10.0 to v2.15.0 changelogs list no Messages API change. Move to a newer release only with the owner.
- **Client uses only what the app passes.** `anthropic.NewClient` reads `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_PROFILE` and `ANTHROPIC_BASE_URL` by default. A stray `ANTHROPIC_BASE_URL` would send the key to another host. `llm.NewAnthropic` passes `WithoutEnvironmentDefaults`, the key and a fixed base URL. A test sets the variables and checks that they have no effect.
- v2.9.0 sends the API key as `Authorization: Bearer`, not `x-api-key`. The live API accepted it (see Verification log).
- `EventSource` cannot send an `Authorization` header (D-12). It cannot send a POST body (the content generate route, D-05). The frontend reads SSE with `fetch`, reconnects by hand and gets a full snapshot (D-09). Done.

### AI contribution
- AI listed "Go or PHP" and the live transport (polling, SSE, WebSocket) as open questions. The owner selected the stack.
- The first version of this decision included squirrel. The reason given was "segment queries are dynamic, so squirrel is necessary".
- AI said this reason was wrong: dynamic queries make *a compiler* necessary, not squirrel. AI gave counterpoints for keeping squirrel.
- The owner removed squirrel and agreed that the original reason was wrong.
- AI verified the SDK types. The owner chose the pinned version, the model configuration and the allowlist.
- AI listed the options for the SDK version and checked the types in the module zips. The owner chose v2.9.0 (14-day cooldown).
- The owner asked whether `NewClient` reads environment variables. It does. AI changed the client to ignore them and added tests.
- **Later change (D-11).** AI found that a single `LLMClient` interface conflicts with the rule "the consumer defines the interface". The owner replaced it with concrete types in `llm` and one interface per consumer.
- External review (claude.ai chat, findings B1–B8, N1–N5) found that `EventSource` cannot send `Authorization` or a POST body, and found the self-reference in the SDK version note. The owner decided the changes.

---

## D-02 Delivery queue

**Status:** Accepted.

### Context
Delivery must be asynchronous. Idempotency and retry are required. The rate limit is 100 msg/s per channel.

### Options
- Q1: PostgreSQL table with `FOR UPDATE SKIP LOCKED`.
- Q2: Redis (Streams or asynq) + PostgreSQL for state.
- Q3: Dedicated broker (RabbitMQ; alternatives NATS JetStream, Kafka).

Claim model inside Q1:
- (a) Keep the row lock open during the provider HTTP call.
- (b) Lease: a short claim transaction sets `lease_until`, commits, then makes the HTTP call. A reaper releases expired leases.

### Decision
- Q1, with claim model (b).
- The claim transaction sets `lease_until = now + http_timeout + margin` and increments `lease_version` (bigint on the row).
- HTTP client timeout: 5 s. Lease: 30 s.
- **Lease fencing.** Every status change of a claimed row uses `WHERE id = ? AND lease_version = ?`.
- **Lease lost.** A fenced update that changes 0 rows means the lease was lost. The worker logs it and drops the result. It changes nothing.
- The outcome counter `deliveries_total` changes only when the fenced update changes 1 row. The request counter `provider_requests_total` counts HTTP requests and does not depend on it (D-09).
- The reaper releases expired leases.
- A requeue after a 429 pause (D-08) is an ownership change. It increments `lease_version`, like the reaper release and the shutdown release.
- The reaper changes the owner, so it increments `lease_version`. It does not change `deadline_at` or `attempts`: a crash is not the fault of the message. It increments `reap_count`. A row at the reap limit fails (see Consequences).
- A claim takes only rows of an approved campaign. A reaped, released or retried row of a cancelled campaign ends as `cancelled`, not `retry_scheduled` (D-06).
- **Invariant:** `lease_version` increments on every ownership change: claim, reaper release, graceful-shutdown release, and requeue during a 429 pause (D-08). Fencing depends on this one rule.
- A retry is safe because the idempotency key does not change (D-07).
- The migration path to Q2/Q3 for millions of messages is documented in README.

### Why
- One infrastructure component.
- Delivery state and the queue change in one transaction. There is no dual write.
- The unique constraint gives idempotency directly.
- Q1 is sufficient for 100 msg/s per channel.
- Claim model (a) holds one database connection per in-flight message. At 100 msg/s and 1 s latency, that is about 100 connections per channel.
- A worker can outlive its lease (GC pause, slow database write, CPU starvation). Without fencing, the reaper releases the row, a second worker claims it, and both workers write a status.
- One version rule for every ownership change keeps fencing in one mechanism. An extra `status = 'in_flight'` condition would split it into two.

### Consequences
- **Reap limit.** Each reaper release increments `reap_count` on the row. At `reap_count + 1 >= REAP_LIMIT` the reaper sets `failed` with `last_error = 'reap_limit'`. Else it sets `retry_scheduled`. A cancelled campaign wins: the row ends as `cancelled`. `REAP_LIMIT` is a worker setting, default 5, range 1 to 1000. The limit is passed as a query parameter. A row whose result write always fails (a permanent database error, for example a provider `message_id` with a NUL character, which PostgreSQL `text` rejects) no longer loops: it fails after `REAP_LIMIT` releases. The reaper counts `deliveries_total{result="failed"}` only for rows it sets to `failed` (`RETURNING`). A stale worker is fenced out by the `lease_version` increment, so it cannot change the row later. The review found the loop (NUL in `message_id`). The owner chose not to strip the character and added the limit.
- The reap limit counts crashes and slow writes, not message errors. A healthy row that loses its lease 5 times (for example a worker that crashes in a loop) also fails. This is the intended stop. The provider may have accepted the message before the failure. The row then shows `failed`, and the provider idempotency key stops a duplicate (D-07).
- The reaper is a required component. Without it, a worker crash leaves rows in `in_flight` forever.
- Polling adds database load. This is acceptable at seed scale (D-10).
- A worker crash after the provider call and before the status write causes a retry. D-07 makes that retry safe.
- Fencing protects the row state. It does not stop the stale worker's HTTP call. The provider idempotency key (D-07) stops the duplicate delivery: the second call gets a replay `200`.
- Dashboard counts come from `GROUP BY status` on delivery rows, not from incremental counters. A lost lease cannot double-count.
- A version counter needs no UUID generation and makes the claim order visible in the row.
- If a release did not change `lease_version`, the stale worker's update would still match `WHERE id = ? AND lease_version = ?` until the next claim. The invariant prevents this.

### AI contribution
- AI proposed Q1, Q2 and Q3 with trade-offs. The owner selected Q1.
- AI found that D-02 did not choose between claim models (a) and (b), and that (a) exhausts the connection pool. The owner selected (b).
- AI raised the missing HTTP client timeout. The owner set the values (5 s, 30 s).
- **Missed by AI.** AI proposed lease + reaper without fencing. The owner found the stale-worker race and added lease fencing.
- AI raised the double-count risk of a lost lease. The owner chose dashboard counts from `GROUP BY status`.
- AI proposed "lease lost" handling, Prometheus counters only on a 1-row change, and a unique token per claim (UUID or counter). The owner accepted the first two and chose a `lease_version` counter.
- AI found the reaper gap while applying the `lease_version` decision and gave two fixes. The owner chose the increment on release and wrote the invariant for all ownership changes.

---

## D-03 Segment rule and validation

**Status:** Accepted.

### Context
Claude produces a segment rule from the brief. LLM output must never run as SQL.
Consent per channel must be enforced.

### Options
- S1: Closed JSON rule language, compiled to parameterized SQL.
- S2: Fixed catalog of segment templates with parameters.
- S3: Expression language with a real parser (CEL, or a SQL WHERE parser with an AST allow list).

Call mechanism:
- M1: Forced `tool_choice` + `strict: true`. Valid only on models that accept forced tool use. Claude Opus 5.5, Sonnet 5.5, Fable 5.1/5.2 and Mythos 5.1/5.2 reject it with a 400 error.
- M2: `tool_choice: auto` + `strict: true` + an instruction naming the tool. The backend checks that a call was made and retries if not.
- M3: Structured outputs (`output_config.format`) with no tool.

### Decision
- S1 with domain predicates, not raw columns.
- Call mechanism: **M3, structured outputs.**
- Predicate `abandoned_cart{days}`. Meaning: the user has at least one `cart_add` in the last N days, and no `purchase` after the latest `cart_add`.
- City comes from a fixed enum list. Only relative dates are allowed.
- The output schema has an `unsupported` branch with a reason. If the model returns it, the UI shows the reason and no rule.
- An empty rule is blocked. At least 1 predicate is required.
- The readable rule text is generated by the backend from the rule tree, not by the LLM.
- The backend adds the consent filter. The LLM does not control consent.
- The 0-recipient check runs in the approval transaction on the created rows. One channel with 0 rows: warning, and that channel is dropped. All channels with 0 rows: block.
- More than 50% of the users who have consent on that channel: warning.
- The segment call does not stream. Effort: `medium`. No `thinking` parameter (D-05).
- Index on `events (user_id, type, occurred_at)`.
- **Predicates (first release):** `abandoned_cart{days}`, `city_in{cities}`, `purchased_within{days}`, `no_purchase_within{days}`.
- **Rule shape:** an AND of predicates. Each type is used at most once. At most 10 predicates. `days` is 1 to 365. OR inside a list is allowed only for `city_in`. A free AND/OR tree needs a recursive schema and the API rejects recursion.
- **Contradiction block.** `purchased_within{a}` with `no_purchase_within{b}` and `a <= b` always matches 0 users. The validator blocks it. `purchased_within{60}` with `no_purchase_within{30}` is valid (lapsed buyers).
- **Repair loop (as D-05).** Decode or validation errors go back to the model with the error list. Maximum 2 repair attempts, then `ErrNeedsReview`. A repair call is a new single-turn request with the brief, the previous output as quoted data and the errors. It does not replay an assistant turn. API errors, `refusal` and `max_tokens` do not use a repair attempt.
- The rule text joins predicates with "ve". Cities inside `city_in` are joined with "veya".
- The audience function is one query with fixed fragments (`delivery.AudienceQuery`). The preview count and the fan-out use it.
- The preview API returns warning codes only: `channel_empty` (per channel), `all_empty` and `over_half` (per channel, more than 50% of the consented users). The frontend owns the text.

### Why
- LLM output never becomes SQL.
- Domain predicates reduce the space for semantic errors. They give most of the safety of S2 with part of the flexibility of S1.
- One combined predicate removes the ambiguity of a `ref` between two predicates.
- Structured outputs are the feature built for schema-conformant JSON. The system does not need tool semantics.
- M3 works on the models that reject forced tool use.
- The `unsupported` branch lets the model refuse. Without it, the model must pick the nearest valid rule.
- A rule text written by the LLM can disagree with the rule it produced. Text generated from the tree cannot disagree.
- Consent is a rule that the LLM must not control.
- Effort `medium`: correctness matters, the call does not stream, and the latency is acceptable.

### Consequences
- New kinds of briefs need new predicates in code.
- The 50% warning does not catch every semantic error (for example, an inverted condition at 20%). The human check of the generated rule text and the count is the main guard.
- Verified: structured outputs and strict tool use share one JSON Schema subset. `minLength`, `maxLength`, `minimum`, `maximum`, `oneOf` and recursive schemas are not supported and return a 400. The backend checks `days` bounds and enum membership.
- The output is a discriminated union: `kind: "rule"` or `kind: "unsupported"`, using `anyOf`.
- Verified: `anyOf` is not allowed in the same schema object as `type` or `properties`. The `anyOf` must be in its own schema object, for example the value of a `result` property. A root-level `anyOf` is not verified in the docs.
- Verified: the live API accepts our segment schema on Sonnet 5.5 and Opus 5.5. Owner run of `make test-api`, 2026-11-28 (see Verification log).
- Verified: the output can fail to match the schema when `stop_reason` is `refusal` or `max_tokens`.
- **`stop_reason` check before parsing.** Any value other than `end_turn` means no parse. `refusal`: the UI shows the reason. `max_tokens`: an error that does not use a repair attempt.

### AI contribution
- AI proposed S1, S2 and S3 with trade-offs. The owner selected S1 and added domain predicates, the city enum, relative dates only, the 0-recipient block, the 50% warning and the backend consent filter.
- AI found that a forced call removes the "cannot express" path. The owner added the `unsupported` branch.
- AI found the ambiguity of `no_event_after{ref}` and suggested considering one combined `abandoned_cart{days}` predicate. The owner adopted it and wrote the exact meaning.
- AI found: the 50% warning misses an inverted rule; the denominator was undefined; an empty rule selects everyone; the 0-recipient check ran at two times. The owner accepted these and chose the denominator, the empty-rule block and the per-channel drop rule.
- AI proposed backend-generated rule text and the events index. The owner accepted both.
- AI listed options for the predicate list, AND-only or AND/OR, and the preview endpoint. The owner chose the 4 predicates, AND only and generate + preview endpoints.
- AI noted that a nested AND/OR tree needs recursion, which the API rejects. The owner found the `purchased_within` / `no_purchase_within` contradiction, and asked for the repair loop to follow D-11. AI added both.
- **Correction.** In review round 2, AI said "a forced tool_choice is not compatible with extended thinking". Verification showed this is true only for manual extended thinking (`thinking.type: "enabled"`).
- **Missed in review, found in verification.** AI did not see during the review that current models reject a forced `tool_choice` (400). AI listed M1, M2 and M3. The owner chose M3.
- The owner chose effort `medium` for the segment call.
- AI proposed the `kind` discriminator and the `stop_reason` check. The owner accepted both, chose `anyOf`, and defined the handling of `refusal` and `max_tokens`.
- External review (claude.ai chat, findings B1–B8, N1–N5) found that the claim "an integration test confirms the schema" was not true. The owner changed it to "not verified". The owner run of `make test-api` on 2026-11-28 verified it.

---

## D-04 SMS and email subject length

**Status:** Accepted.

### Context
The case says: SMS at most 160 characters, email subject at most 80 characters. Turkish characters (`ş ğ ı İ`) are not in the GSM-7 basic set and force UCS-2 (70 characters per segment).
`{{first_name}}` changes the length per recipient.

### Options
- Count runes, GSM-7 septets or bytes.
- Check the template only, or the rendered message.
- Estimate the name length, or use real audience data.

### Decision
- The SMS limit is 160 runes.
- The email subject limit is 80 runes. It has the same two check points as SMS. Encoding and segments do not apply to email.
- The UI shows the encoding (GSM-7 or UCS-2) and the segment count as a warning.
- The segment estimate counts GSM-7 extension characters (`€ [ ] { }` and others) as 2.
- The limit is checked at two points: at generation, on the template; at approval, with the longest `first_name` in the audience.
- An empty `first_name` uses a fallback value: `Müşterimiz` (10 runes).
- **Name budget at generation.** `{{first_name}}` counts as the longest `first_name` of the kept users in the channel audience. The query is the audience function (`delivery.MaxFirstNameRunes`). The budget is never below the fallback length. The prompt tells the model the budget.
- The segment estimate replaces `{{first_name}}` with a GSM-7 name of the budget length.
- Grapheme counting is out of scope.
- The UCS-2 estimate counts UTF-16 code units. A non-BMP emoji counts 2 (`content.EstimateSMS`, table test).
- The approval check uses max(longest `first_name`, fallback length), not only the longest `first_name` (`content.EffectiveLimits`, `campaign.Approve`).

### Why
- The case says 160 characters. The system obeys that rule as written.
- The marketer must see the real cost of UCS-2.
- The audience is known at approval, so the check uses real data, not an estimate.

### Consequences
- A message of 160 runes with Turkish characters is valid, but costs 3 UCS-2 segments. The UI warning shows this.
- Emoji with ZWJ count as several runes. The limit check is stricter than the visible length.
- One long name in the audience reduces the budget for the whole campaign. The seed has names of 29 runes.
- The audience can change between generation and approval. The approval check uses the data at approval.
- A name with Turkish letters can force UCS-2 at send time. The estimate does not see this.
- **Known limitation.** A row with an empty `first_name` gets the fallback `Müşterimiz`. It contains `ş`, so it forces UCS-2. The segment estimate does not count the fallback. The length check does count it (`content.EffectiveLimits`). An unconditional UCS-2 warning would show on every template with `{{first_name}}`, so it was dropped.
- 3GPP TS 23.038 has a Turkish national language shift table. It can send some Turkish letters in GSM-7. Out of scope.

### AI contribution
- AI raised the encoding question (GSM-7 vs. UCS-2) and the question of checking before or after personalization.
- AI raised GSM-7 extension characters and grapheme counting (F13). The owner decided the estimate rule and put graphemes out of scope.
- The check with the longest `first_name` in the audience is the owner's idea. AI did not propose it.
- AI found that D-04 set only the SMS limit, while the case also limits the email subject to 80 characters. The owner added the 80-rune subject limit.
- AI found that D-04 did not say what `{{first_name}}` counts as at generation. AI listed a fixed estimate and the longest name in the audience. The owner chose the longest name in the audience.
- External review (claude.ai chat, findings B1–B8, N1–N5) found that the fallback `Müşterimiz` forces UCS-2 and that the approval check and the estimate did not count it. It also raised the UTF-16 count and the 3GPP shift table. The owner decided the changes.

---

## D-05 Content generation and validation

**Status:** Accepted.

### Context
Claude writes SMS and email content. Output must be structured and validated in the backend.
The LLM can change facts (discount value), invent URLs, or use unknown variables.

### Options
- Validate schema only, or schema + facts.
- Free text, or separate fact fields.
- Unlimited repair loop, a fixed repair budget, or no repair.
- After the repair budget: hard error, or a review state.
- Thinking control: send no `thinking` parameter and set only effort; map `thinking` per model; or make thinking and effort configuration values.

### Decision
- Content uses structured outputs (`output_config.format`) with an output schema.
- Claude returns facts in separate fields (for example `discount_percent`).
- The backend checks that the content contains this value and no other percentage or URL.
- Accepted formats of the value: `%30`, `30%`, `yüzde 30`.
- A different percentage in LLM output: block, then repair. In a human edit: warning only.
- Only allowed variables.
- Validation errors go back to Claude. Maximum 2 repair attempts.
- An API error (for example 429 or 529) does not use a repair attempt (F8).
- The Claude call passes the request context. A closed tab cancels the call (F7).
- **Repair budget exhausted: state `needs_review`.** The UI shows the last output with the validation errors marked. The marketer edits by hand (same validator) or regenerates with feedback. The approve button stays disabled.
- The email body is plain text. The backend escapes it into an HTML template.
- LLM output and text edited by the marketer are never rendered with `v-html`.
- The JSON streams as text deltas. The backend parses partial JSON and sends per-field SSE events.
- Streaming is for UX only. The approve button stays disabled until the content is valid.
- Text edited by the marketer passes the same validator.
- **Thinking control.** Requests do not send the `thinking` parameter. They send only `output_config.effort`. Manual extended thinking (`budget_tokens`) is not used.
- Content call: effort `low`. Segment call: effort `medium` (D-03).
- An integration test confirms that structured output streams as `text_delta`.
- **Discount field.** `discount_percent` is an integer 0..100. `0` means no discount. Then the text must contain no percentage.
- **Discount integrity.** Outside 0..100 or missing: block in both modes. The database has `CHECK (discount_percent BETWEEN 0 AND 100)`. In `needs_review`, an out-of-range LLM value is stored as NULL. NULL blocks in both modes.
- **Human edit of the discount.** `PUT …/content` takes `discount_percent` (required). The marketer can fix a discount that the LLM invented. Outside 0..100 returns `422 invalid_discount`.
- **Brief cross-check.** The brief has percentages: `discount_percent` must be one of them. The brief has no percentage: `discount_percent` must be `0`. Block from the LLM, warning from a human.
- **Normalization.** The fact and URL checks read an NFKC copy of the text (`golang.org/x/text`). `％４０` and `﹪40` become `%40`. A decomposed `yüzde` becomes composed. Zero-width characters (U+200B, U+200C, U+200D, U+2060, U+FEFF, soft hyphen) are removed. The stored text does not change. The variable check reads the original text. Arabic `٪` and Arabic-Indic digits are not mapped (known limitation).
- **Percentage detection.** Broad: `% 30`, `30 %`, `yüzde30` and `yuzde 30` are found. Only `%30`, `30%` and `yüzde 30` are accepted formats. A found value in another format is `percent_format`. A sign takes the number that touches it, first after, then before (`50% 30 gün` is 50). A number across a space counts only when no number touches the sign. Every number of a range counts: `%30-50`, `30–40%` and `yüzde 30-40` read 30 and the other number.
- **Brief percentages.** `content.BriefPercents` reads the brief with the same detection. The validator and the mock LLM use it.
- **URL.** A scheme, `www.`, a domain or an IPv4 address. Domain labels can hold any letter (`mağaza.com`). The TLD is ASCII letters. A domain must not touch a letter or a digit on either side, so `10.000 TL` and `Merhaba.Bugün` are not URLs. An IP must not have a letter or a digit before it, or a digit or a dot after it. A dot or a dash before a domain or an IP is allowed (`...ornek.com`, `-ornek.com`). Block from the LLM (hallucination risk), warning from a human (a real campaign link on purpose).
- Detection stays heuristic. README lists this as a known limitation. New findings of this kind go under that line. There are no more detection rounds in this step.
- **Modes.** Facts (missing discount, other percentage, wrong format, brief cross-check) and URLs: block from the LLM, warning from a human. Discount range, variables, length and empty fields block in both modes.
- **Campaign row.** The content step creates the campaign row. `POST /api/campaigns` validates the client rule again before it saves. Generation, read and approval use only the stored rule.
- **`content_source`** (`llm` or `human`) records who wrote the content last. Read and approval run the validator in that mode. A `needs_review` campaign with LLM content always shows a blocking issue (`invalid_output` when the stored fields pass, for example after broken JSON).
- **Status after a save.** Valid LLM content: `draft`. Repair budget used: `needs_review` with the last output. Human edit without a blocking issue: `draft`, else `needs_review`.
- **Partial JSON parser.** Own small parser in `content`. No dependency. It emits the decoded prefix of each string field. It holds back a split escape, `\uXXXX`, surrogate pair or UTF-8 rune. It is for the UX only. The final output is decoded with `encoding/json`.
- **SSE events** of `POST /api/campaigns/{id}/content/generate`: `attempt`, `field`, `issues`, then one of `done`, `needs_review`, `refused`, `conflict`, `error`. A stale version or a status that is not editable returns `409` before the stream, with no LLM call.
- The HTML template of the email body is built in the send step.

### Why
- Schema validation does not catch semantic errors.
- Separate fact fields make the facts checkable.
- The repair limit prevents an endless loop.
- `needs_review` keeps the work. The marketer does not start again after a failed repair.
- A marketer can write "%100 memnuniyet" on purpose, so a human edit gets a warning, not a block.
- `v-html` with LLM output is an XSS path. Text edited by the marketer is also untrusted input, so it is the same XSS path.
- Text deltas are simpler to parse than tool input deltas.
- Effort is one parameter that works on both allowlisted models at all levels. There is no 400 risk from a model-specific `thinking` value.
- Effort `low` for content: the call streams and the user sees the latency. Validation and repair catch errors.

### Consequences
- The fact check depends on regex patterns for Turkish number formats. These need table-driven tests.
- Strict schemas cannot enforce the 160 or 80 character limits (`maxLength` is not supported). The backend validator is the only length check.
- Verified: structured outputs "stream like normal responses" (docs, "Feature compatibility"). The docs do not say directly that the JSON arrives as `text_delta`. This follows from the output being a normal text block. `TestAPIContentStreamsTextDelta` confirmed it on Sonnet 5.5 and Opus 5.5 (2026-11-28, see Verification log).
- Thinking stays on (adaptive) on both models. Effort controls its depth. The measured latency per model is in README ("LLM latency").
- With thinking on, the stream can contain `thinking` blocks before the text block. The partial parser reads only the text block.
- `refusal` or `max_tokens` can produce output that does not match the schema. The backend checks `stop_reason` first, with the same rules as D-03.
- **`content_source` trade-off.** `content_source` is per campaign, not per field. `PUT …/content` sends all fields. A save makes the marketer the owner of all fields. Then the fact and URL blocks become warnings. Variables, length, discount range and empty fields still block in human mode. Warnings stay visible. The approval screen lists all warnings (done).

**Thinking facts, verified in the live docs:**

| Model | `type: "disabled"` | Turn off up-front thinking | Effort levels | Default effort |
|---|---|---|---|---|
| Claude Sonnet 5.5 | 400 error | `thinking: {type: "between_tools"}`, only at effort `high` or below | all five | `high` |
| Claude Opus 5.5 | 400 error | Not possible ("Always on") | all five | `medium` |

Sources: "Thinking troubleshooting" (per-model table, error texts) and "Effort" ("Recommended effort levels").

### AI contribution
- AI raised hallucinated facts, unknown variables and the repair loop with a maximum count.
- The owner designed the separate fact fields, the "no other percentage or URL" rule, the repair budget of 2, the plain-text body and the `needs_review` state.
- AI found the partial-JSON problem of streaming. The owner chose per-field SSE events, and later structured outputs with text deltas.
- AI found the format variants and the "%100 memnuniyet" false rejection (F12). The owner chose the three formats and the block/warning split.
- AI raised F7, F8 and F9. The owner accepted them and resolved F9 with `needs_review`.
- The XSS risk in the email preview (`v-html`) was found by the owner. AI missed it.
- AI found later that the `v-html` rule covered only LLM output, not text edited by the marketer. The owner extended the rule.
- **Source correction.** The earlier thinking facts came from the SDK reference bundled with Claude Code. The owner asked for live-doc verification. The live docs confirm them. They also add that `between_tools` is limited to effort `high` or below.
- AI found that the thinking parameter is model-specific and listed three options. The owner chose "effort only", the effort levels per call and the allowlist (D-01).
- AI proposed the `text_delta` integration test. The owner accepted it.
- AI listed options for the campaign row (now or at approval) and the partial parser (library or own). The owner chose the row now with a second rule validation, and the own parser.
- AI proposed to compute issues on read. The owner found that the two validator modes make this inconsistent and added `content_source`.
- AI proposed the brief cross-check for a brief with a percentage. The owner extended it: no percentage in the brief means `discount_percent` 0.
- The `security-reviewer` agent found gaps in percentage and URL detection, and that a human edit could keep an LLM discount that is not in the brief. The owner found the root: the marketer could not edit `discount_percent`. The owner chose the editable field, the range block in both modes, the CHECK, NULL instead of -1, the human warning for the cross-check and the URL block/warning split.
- Review round 2 found a sign-number bug, fullwidth forms and domains with Turkish letters. The owner chose one NFKC step instead of more regex, letters in domain labels, and the same brief reader for the mock. The owner approved `golang.org/x/text` as a direct dependency.
- Review round 3 found a regression of the NFKC step (`…ornek.com`), ranges (`%30-50`) and zero-width characters. The owner chose to fix all three and closed the detection work.
- External review (claude.ai chat, findings B1–B8, N1–N5) found the `content_source` trade-off: one source per campaign, not per field. The owner decided to document it.

---

## D-06 Approval and snapshot

**Status:** Accepted.

### Context
The marketer approves the audience and the content. A double click or two tabs can dispatch twice.
Data and consent can change between approval and send.

### Options
- Freeze the audience at approval, or evaluate it again at send time.
- Allow edits after approval, or not.
- Stale preview: show the real count after approval, or block above a threshold.

### Decision
- At approval, all delivery rows are created in one transaction.
- Optimistic locking on the campaign state.
- **Stale preview.** The approve request carries `expected_sms` and `expected_email`. The server compares each with the real row count of that channel inside the approval transaction. Any difference returns `409` and rolls back. The `approvals` row stores both values. The UI shows the new count and asks for approval again.
- Consent is checked again at send time.
- **Scheduled send.** Approval can set a later due time for all rows. The audience is still frozen at approval (D-13).
- "Last 30 days" is calculated at approval in the `Europe/Istanbul` timezone.
- Content cannot be edited after approval. Only cancel is supported.
- Every query that changes campaign content uses `WHERE id = $1 AND version = $2 AND status IN ('draft','needs_review')` and sets `version = version + 1`. A stale or late write changes 0 rows.
- Cancel stops unclaimed rows. In-flight rows complete.
- **Cancel and retry.** An in-flight row can fail with a retryable error after the cancel. The fenced retry update then ends the row as `cancelled`, so it does not return to the queue. The reaper and the shutdown release follow the same rule. The claim takes only rows of an approved campaign.
- Terminal condition: no rows in `pending`, `in_flight` or `retry_scheduled`.
- The approval record stores who approved and when. `approved_by` is `marketer` (one token user, D-12).
- **Approval order.** `campaign.Approve` runs in one transaction. It locks the campaign row, then checks in this order: version (`409 version_conflict`), status `draft` (`409 not_approvable`), content exists (`422 no_content`), content validation with the longest `first_name` (`422 blocked`), row creation, counts (`409 count_mismatch`), all channels empty (`422 all_empty`). Any error rolls back. Nothing is written.
- **No content.** A new draft has no content. `content_source` is NULL. Approval blocks it (`no_content`).
- **Channel with 0 rows.** The approval succeeds with the warning `channel_empty` for that channel. The channel has no rows (D-03).
- **Cancel.** `campaign.Cancel` runs in one transaction. A draft, a campaign in `needs_review` and an approved campaign can be cancelled. A cancelled campaign returns `409 not_cancellable`. The rows in `pending` and `retry_scheduled` become `cancelled`. In-flight rows complete.

### Why
- What the marketer approved is what gets sent.
- The marketer approves the real count.
- Exact match is the simplest and strictest rule.
- Seed events are relative to `now()` at seed time. No event is 25–35 days old. During a review session, the 30-day boundary does not move across an event. A rare false `409` is a safe failure: the UI shows the new count and asks again.
- Windows other than 30 days (for example 60) do not have this gap. They are not protected.
- A user who opts out after approval is still protected.
- Optimistic locking stops a second dispatch on a double click.

### Consequences
- One transaction for all rows is acceptable at seed scale. At millions it needs batching (D-10).
- A cancel does not stop messages already in flight.
- **Known limitation.** The name-length check and the row creation are separate statements in one `READ COMMITTED` transaction. A user with a longer `first_name` who joins the audience between them is not checked. Reason: no api or worker code writes `users` or `consents`. The seed is the only writer. README lists this limitation. Upgrade path: if a new feature adds user or consent edits, check the longest `first_name` on the inserted `deliveries` rows after `CreateRows`. Do not use `REPEATABLE READ`: a lock wait can end with a `40001` error, and the risk does not justify that path.
- At scale, data changes between preview and approval. An exact match then causes frequent `409` responses. A tolerance is needed at scale (D-10).

### AI contribution
- AI raised snapshot timing, timezone, double dispatch, edits during send, cancel semantics, stale preview (F15) and the terminal condition (F10).
- AI listed "a user opts out during the send" as a risk. AI did not propose a mitigation. The owner specified the re-check at send time.
- The owner chose optimistic locking, the timezone, the no-edit rule and the `expected_count` + 409 mechanism. AI proposed the cancel semantics; the owner accepted them.
- AI found that a percentage rule fails for small counts. The owner removed the 10% rule and chose an exact match.
- External review (claude.ai chat, findings B1–B8, N1–N5) found that "seed data is static" was not a correct reason. The owner replaced it with the relative-date seed and the 25–35 day gap.

---

## D-07 Idempotency

**Status:** Accepted.

### Context
The case says: the same message is not sent to the same person twice.
Queues are at-least-once. A provider timeout is ambiguous: the message may have been delivered.

### Options
- At-least-once (retry on ambiguity) or at-most-once (no retry on ambiguity).
- Key as a hash or as a readable string.
- Key scope: per campaign, or across campaigns.
- Provider key storage: memory, or persistent.

### Decision
- Key: `c{campaign_id}:u{user_id}:{channel}`, for example `c42:u1001:sms`. Unique constraint in the database.
- The same key is sent to the provider.
- A duplicate key at the provider returns `200` with the original `message_id` and the header `Idempotent-Replayed: true`. The worker maps it to `SENT`.
- On an ambiguous result (timeout), retry with the same key: at-least-once delivery + an idempotent receiver.
- **Provider key storage.** The mock provider stores keys in its own persistent store: a separate database in the same PostgreSQL instance. Retention: 24 hours. It shares no tables with the main app.
- Fan-out removes duplicate recipients. Phone is normalized to E.164. Email is lowercase and trimmed.
- On a duplicate, the lowest `user_id` is kept and its `first_name` is used.
- One opt-out among the duplicate records blocks the send.
- "Same message" means same campaign + user + channel. Cross-campaign dedupe is out of scope.
- **Dedupe is per channel.** SMS groups users by `phone_e164`. Email groups users by `email_norm`. Both are generated columns of `users`. The database holds the only normalization.
- In each group, the opt-out check uses all users of the group. One `opted_out` blocks the send for that recipient.
- The kept user is the lowest `user_id` among the group users that match the segment and are `opted_in` on that channel. Its `first_name` is used.
- `deliveries` has `UNIQUE (campaign_id, channel, recipient)`. The database rejects a duplicate recipient.
- **Provider contract.** `POST /v1/sms` with `{to, text}`. `POST /v1/email` with `{to, subject, text, html}`: the email carries the plain-text part and the HTML part. Header `Idempotency-Key`. `200` or `202` with `{message_id}` is sent. `200` with `Idempotent-Replayed: true` is sent. `429` with `Retry-After` pauses the channel (D-08). `5xx`, a timeout, a connection error and a `2xx` without `message_id` are retried with the same key. Every other `4xx` and every `3xx` is a permanent failure. `provider.Client` implements the contract. The mock provider must follow it.
- A `2xx` without `message_id` is ambiguous: the message may be delivered. The worker retries. The provider replays by key.
- A `message_id` longer than 255 characters is cut to 255. The message is sent. The id is only stored.
- **Mock provider.** `internal/mockprovider`. The store has two tables: `messages` (primary key = idempotency key, so one message per key) and `requests` (one row per valid request, with the arrival time before the injected delay). A request with a bad body or without a key gets `400` and is not counted.
- **Fault injection (seeded, D-09).** The fault of a request is a pure function of `(seed, key, n)`. `n` is the attempt number of the key at the mock. Order and concurrency do not change it. Faults: `429` + `Retry-After` (nothing stored), `503` after the delay (nothing stored), and **lost response**: the mock stores the message, then drops the connection without an answer. A lost response is the ambiguous case of this decision. The retry gets `200` + `Idempotent-Replayed: true`. A client that gives up before the delay ends leaves no message. Env: `MOCK_SEED`, `MOCK_RATE_5XX`, `MOCK_RATE_429`, `MOCK_RATE_LOST`, `MOCK_DELAY_MIN`, `MOCK_DELAY_MAX`, `MOCK_RETRY_AFTER`. Defaults: 5 % `503`, 0.2 % `429`, 1 % lost, delay 50–300 ms. The `429` rate is low on purpose: one `429` pauses the whole channel (D-08).
- **`GET /v1/stats`** on the mock: `received`, `unique_keys`, `replays`, and counts per result and per channel. No double send means `unique_keys` equals the number of `sent` rows, because the primary key allows one message per key. The compose network only reaches it (no host port): `docker compose exec mockprovider wget -qO- localhost:8081/v1/stats`.

### Why
- No retry on a timeout means a lost message. A lost message is worse than a duplicate.
- The provider key stops the duplicate.
- A persistent key store allows a restart test and makes the mock behave like a real external service.
- A readable key is easier to debug than a hash, and the composite unique constraint already enforces uniqueness.
- The conservative consent rule protects a person who opted out on any record.

### Consequences
- Key retention (24 h) is longer than the retry budget (15 min, D-08). A retry always finds its key.
- Not all real providers support idempotency keys. With such a provider, the duplicate risk is accepted. This is documented.
- A cloned campaign gets a new key. The same person can receive the same text again.
- `net/http` treats a request with an `Idempotency-Key` header as replayable. On a reused connection it can repeat the request by itself after a lost response. The worker then sees the replay `200` and not the failure. This is safe because of the key. Tests must not assert the attempt count of a lost response. They assert the provider counters (B6, `TestWorkerLostResponseGetsReplay`).

### AI contribution
- AI raised the key definition and the duplicate-vs-lost trade-off. The owner chose at-least-once with an idempotent receiver.
- AI found the conflict between D-07 and D-08: a duplicate rejected with a 4xx would be marked as a permanent failure. The owner designed the `200` + `Idempotent-Replayed` response.
- AI raised the dedupe tie-break, the consent conflict and normalization. The owner decided all three rules.
- AI proposed the readable key. The owner accepted it.
- AI raised key storage in the mock and cross-campaign duplicates. The owner chose the persistent store with 24 h retention and put cross-campaign dedupe out of scope.
- The owner asked for the B6 test (the provider stores the message, the response is lost, the retry gets a replay) and for `GET /v1/stats`. AI built the mock, the lost-response fault and both. AI found by test and by Go source that `net/http` can repeat the request itself, so the B6 test does not assert `attempts`. AI chose a low default `429` rate, because a `429` every second would keep the channel paused (D-08).

---

## D-08 Rate limit and retry

**Status:** Accepted.

### Context
At most 100 msg/s per channel. The mock provider returns 5xx, 429 and delays.

### Options
- Limiter: fixed window, sliding window or token bucket.
- Scope: per process or global.
- Retry-After: per message or per channel.
- Retry budget: number of attempts, time, or both.

### Decision
- Global limit per channel. Retries count toward it.
- Token bucket (`golang.org/x/time/rate`) at **95/s**, burst size 1.
- The rate test measures at the **mock provider**, because the contract applies there. Assertion: at most 100 requests in any 1-second window.
- Per channel: one dispatcher goroutine takes tokens; a pool of N goroutines makes the HTTP calls.
- One active dispatcher per channel across instances: PostgreSQL advisory lock (leader election).
- On 429: pause the whole channel bucket until `Retry-After`. Parse seconds and HTTP date. Cap at 5 minutes.
- 5xx and timeout: retry. **No attempt count.** The only limit is a time budget of 15 minutes per message.
- The budget starts at the first 5xx or timeout failure of the message, not at row creation.
- Column `deadline_at`, set once at the first failure: `deadline_at = COALESCE(deadline_at, now() + interval '15 minutes')`. No separate start column.
- A 429 does not start the budget. 429 pauses after the budget has started count toward it.
- If the next backoff ends after the deadline, one final attempt is scheduled at the deadline. The row does not fail early.
- Exponential backoff with full jitter. Floor 1 s, cap 60 s.
- After an outage, rows are processed in `next_attempt_at` order. No extra rule for load during an outage.
- Other 4xx: permanent failure. Exception: the idempotent replay in D-07 returns `200`.
- **Lock loss (option C).** An advisory lock belongs to one database session. If that session drops, PostgreSQL frees the lock. A second leader can then start while the old dispatcher still sends. Fix: the dispatcher holds the lock on a dedicated connection (`platform.ConnectLock`, not a pool connection, TCP keepalive 5 s). It claims rows on that same connection, one row per token. The claim SQL calls `holds_advisory_lock(ns, key)` for its own backend. A dead connection makes the claim fail, and the dispatcher stops at once. A connection without the lock claims 0 rows.
- **Idle queue.** A claim that finds no row is followed by a wait of 500 ms (`delivery.IdleWait`). Without it, every token of an idle channel runs a claim query (about 95 per second).
- A 429 sets the retry time of the row to `now + Retry-After`. It also pauses the limiter of the process.
- **After a 429 is known, no new request starts on that channel until the pause ends.** Requests already on the wire complete. `Worker.handle` checks the pause right before `Send`. A paused channel requeues the row with `RequeueLease`: `next_attempt_at` is the end of the pause, `lease_version` increments (D-02), `attempts` and `last_error` do not change, because no request went out. A 429 that becomes known between the check and the start of one request does not stop that one request.

### Why
- The contract is 100/s at the provider. 95/s leaves a margin for timing variance between token issue and arrival.
- If retries do not count, the real rate goes above 100/s.
- A token bucket with burst size 1 cannot exceed rate + 1 in any 1-second window at token issue.
- One synchronous dispatcher limits throughput to 1 / latency. The pool removes that limit.
- A 429 means the provider is overloaded as a whole. A per-message pause does not reduce the load.
- An attempt count ends retries after about 1 minute. A 2-minute outage then fails messages. A time budget covers the outage.
- Jitter prevents a thundering herd after an outage.
- The advisory lock keeps the "one infrastructure component" rule of D-02.
- A budget that starts at row creation can expire rows at the end of a large backlog before their first attempt (100 000 rows at 95/s ≈ 17.5 min).
- A 429 is not the message's fault, so it does not start the budget.
- A final attempt at the deadline uses the full budget.
- During an outage, new messages fail too, so a separate rule for new messages adds no value.

### Consequences
- The mock provider records the request time at arrival, before its injected delay. Otherwise the test measures the delay, not the rate.
- **Known limitation.** 429 pauses after the budget has started count toward it. Each pause is at most 5 minutes, so a 429 storm can use up a message's budget.
- During an outage, all affected rows retry about every 30 s (mean of full jitter at the 60 s cap). The limiter caps the total at 95/s.
- A message that always gets a 5xx retries for 15 minutes (about 20 attempts). No circuit breaker (out of scope).
- `COALESCE` makes the update idempotent. A second failure does not move the deadline.
- Fairness between campaigns is out of scope. One large campaign can use all the capacity.
- **Lock-loss bound.** After a lock loss the old leader cannot claim. Rows that it already holds finish. The tokens of the old and the new leader come from disjoint time ranges, so any 1 s window holds about 95 + 2 grants. Network jitter moves arrivals. The margin to the contract is 5. `TestWorkerFailover` checks at most 100 requests in any 1 s window at the provider.
- **Known limitation.** The 429 pause is per process. A new leader does not know the pause of the old one. It gets a 429 and pauses again. The retry time of the row (`now + Retry-After`) limits the effect.
- **Measured throughput** (`make measure`, mock provider with a fixed 1 s delay, no faults, one channel, 2026-11-29, Docker on the owner's machine). Pool 32: 29.7 requests/s in steady state, 30.5 sends/s overall. Pool 128: 91.4 requests/s in steady state, 86.1 sends/s overall, at most 96 requests in any 1 s window. The rule: sends/s ≈ min(95, pool ÷ latency). With a 1 s latency the default pool of 32 gives about 32 sends/s per channel, below the 95/s limit. A pool of about 100 or more reaches the limit. The default stays 32 (owner decision). The numbers depend on the machine.

### AI contribution
- The owner designed the token bucket, the global scope, the retry counting, the backoff and the error classes.
- AI found that the claim "a token bucket does not burst at a window edge" was false for a large burst size. The owner set burst size 1 and the unit test.
- AI found the throughput limit of a single synchronous dispatcher. The owner added the goroutine pool.
- AI found that a per-message Retry-After does not reduce load, and that Retry-After can be an HTTP date or exceed the cap. The owner chose the channel pause, both formats and the 5-minute cap.
- AI found that the first retry budget (5 attempts) was too short for an outage.
- **Missed by AI.** The owner's revision (6 attempts + 15 minutes) still ended in about 1 minute. AI noted the duration in the draft ("less than about 2 minutes") but did not say that the outage problem was still open. The owner found it and removed the attempt count.
- AI raised the difference between token issue and arrival at the provider. The owner set 95/s and moved the test to the provider.
- AI proposed the advisory lock in place of Redis. The owner accepted it.
- AI raised the budget start point, 429 pauses within the budget, the deadline case and the retry load during an outage. The owner decided all four: start at the first 5xx or timeout, 429 pauses count after the start (known limitation), one final attempt at the deadline, and no extra outage rule.
- AI proposed arrival-time measurement in the mock. The owner accepted it.
- AI raised the need for a column to store the budget start. The owner chose `deadline_at` with `COALESCE`.

---

## D-09 Observability and operations

**Status:** Accepted.

### Context
The case requires `/metrics`, `/health` and a live delivery dashboard. Setup is `docker compose up`.

### Options
- Metrics format: Prometheus or JSON.
- Health: one endpoint, or separate liveness and readiness.
- Migrations: at app start, or in a separate service.

### Decision
- Prometheus exposition format on `/metrics`. No Prometheus server in compose.
- Index on `deliveries (campaign_id, status)` for the dashboard `GROUP BY status`.
- `/healthz` (liveness) and `/readyz` (database check, and a flag when the mock LLM is active). `/health` is an alias of `/healthz`, because `case.md` names `/health`.
- SSE for the dashboard: no write timeout on the SSE route, heartbeat comments, a full snapshot on reconnect.
- The frontend reads SSE with `fetch`, not `EventSource`. It reconnects by hand and gets a full snapshot. Done.
- **Dashboard stream.** `GET /api/campaigns/{id}/stream` (bearer token, D-12). Event `stats` with a full snapshot: `campaign_id`, `campaign_status`, `counts` (all 7 delivery statuses, zero filled), `total`, `at`. The first event comes at once. Then one event per tick (1 s). A comment line `: ping` every 15 s keeps idle connections open. An unknown campaign gets `404` before the stream starts. The cap is 64 streams (`503` `too_many_streams`). A slow client gets the newest snapshot, not a queue. Each write has a 10 s deadline, because the route has no server write timeout. The route sends codes and counts only.
- **Shutdown order.** `Broadcaster.Run` ends first. It closes every stream. Then `http.Server.Shutdown` runs, so it does not wait for open streams.
- One aggregation per tick, sent to all SSE clients.
- No `campaign_id` label in Prometheus. Per-campaign data goes through SSE.
- **Metrics.** `deliveries_total{channel,result}` (result: `sent`, `retry`, `failed`, `skipped`), `provider_requests_total{channel,class}` (class: `sent`, `retry`, `rate_limited`, `permanent`), `provider_request_duration_seconds{channel}` and `dispatcher_leader{channel}`. The worker serves `/metrics` and `/healthz` on `WORKER_METRICS_ADDR` (default `:8082`, bound to `127.0.0.1` in compose). The api serves its own `/metrics` (Go and process metrics). Both are open like `/healthz`.
- **Outcome vs request.** `deliveries_total` counts outcomes of rows. It changes only when the fenced update changes 1 row (D-02), so a stale worker cannot count an outcome. `provider_requests_total` and the duration histogram count HTTP requests. `Worker.handle` records them right after `Sender.Send` returns, before any fenced update and independent of it. The provider client does not know the metrics (D-11). A stale worker did make its request, so the request counter counts it. The outcome counter does not count its result. `TestWorkerLostLeaseChangesNothing` checks both: 2 requests, 1 outcome.
- The mock LLM shows a visible "MOCK LLM" banner.
- **Mock failure triggers (owner decision, 2026-11-29).** A fixed marker in the brief makes the mock return `refused`, `needs_review` or a timeout, per call: `[[mock:segment-refused]]`, `[[mock:content-timeout]]` and so on. A reviewer can reach these states without an API key. Only the mock reads markers. README lists them.
- Failure injection in the mock provider is seedable.
- **Graceful shutdown:** drain for 10 s, then release the remaining leases. The worker service has `stop_grace_period: 15s`.
- **Migrations:** a separate `migrate` service. App services use `depends_on: condition: service_completed_successfully`.

### Why
- Prometheus is the industry standard.
- Liveness and readiness answer different questions.
- Go's `http.Server.WriteTimeout` cuts long-lived SSE connections.
- A `campaign_id` label gives unbounded cardinality.
- Seeded failure injection makes tests deterministic.
- A separate migrate service runs migrations once. App replicas do not race.
- The 10 s drain is longer than the 5 s HTTP timeout, so in-flight calls can finish.
- Docker's default stop grace period is 10 s, then it sends SIGKILL. 15 s leaves time for the lease release after the drain.

### Consequences
- The dashboard runs `GROUP BY status` on every SSE tick. The index keeps this query cheap at seed scale.
- A reviewer reads `/metrics` directly or points their own Prometheus at it.
- A lease that is not released expires after 30 s. The reaper recovers the row, so a kill does not lose messages.
- **Frontend server: the Vite dev server stays (owner decision, 2026-11-29).** Both streams pass through its proxy without buffering (see Verification log). A static build needs an nginx config for SSE (`proxy_buffering off`, no read timeout, no gzip on the route). That is one more service and one more place for a buffering error. The dev server is not for production. README lists this as a limitation.

### AI contribution
- The owner chose Prometheus, the two health endpoints, SSE and seeded failure injection.
- AI had raised flaky tests from random failure injection.
- AI raised F1–F6 and F11. The owner accepted them.
- AI gave F4 and F5 as "or" options. The owner removed the choices and set the drain time and the migrate service.
- AI found the conflict between the 10 s drain and Docker's 10 s default grace period. The owner set `stop_grace_period: 15s`.
- AI proposed the dashboard index. The owner accepted it and clarified the `/metrics` wording.
- External review (claude.ai chat, findings B1–B8, N1–N5) found that `EventSource` cannot send `Authorization` or a POST body. The owner chose `fetch` with a manual reconnect.

---

## D-10 Scale

**Status:** Accepted.

### Context
The business context says millions of messages per day. The seed data has a few thousand users.

### Options
- Design for seed scale and document the path to millions.
- Design for millions now.

### Decision
- The design is correct at seed scale.
- The path to millions is documented in README: Q2/Q3 queue, a Redis or broker-side limiter, batched fan-out.

### Why
- Unnecessary complexity is a negative in the evaluation.
- The migration path shows scale thinking.

### Consequences
- One transaction for fan-out, database polling and one dispatcher per channel are seed-scale choices.

### AI contribution
- AI raised the unclear scale target. The owner decided.

---

## D-11 Project structure and module boundaries

**Status:** Accepted.

### Context
D-01 to D-10 set the technology and the behavior. They do not set the folder layout or the import rules.
The approval transaction (D-06) changes the campaign state and creates delivery rows. It crosses two packages.
The segment rule and the content come from LLM calls, but their validation must be testable without the LLM.

### Options
Approval transaction:
- A: `campaign` owns the full transaction and writes the delivery rows.
- B: `campaign` opens the transaction. `delivery` creates the rows in that transaction.
- C: a separate `approval` package with a unit-of-work layer.

LLM interface:
- One shared `LLMClient` interface (first version of D-01).
- Concrete types in `llm`. Each consumer defines its own interface.

### Decision
Layout:
```
backend/                 one Go module
  cmd/{api,worker,mockprovider,seed}
  internal/{segment,content,campaign,delivery,llm,provider,
            httpapi,mockprovider,metrics,platform,store}
  db/{migrations,queries,sqlc.yaml}
  tests/integration/
frontend/                Vue 3 + Vite + TypeScript + Pinia
```
- The frontend folder is `frontend/`, not `web/`. The name pairs with `backend/`.
- Migrations: `goose` in the `migrate` compose service. There is no `cmd/migrate`.
- sqlc input: `db/queries/`. sqlc output: `internal/store/`. Generated code.
- Test data is in the package that uses it, for example `internal/llm/testdata/`.
- `platform`: config, pgx pool, logger, advisory lock helper, transaction helper `platform.WithTx(ctx, fn)`.
- `provider`: HTTP client to the SMS and email provider. `mockprovider`: the mock provider service.

Module rules:
- `segment` and `content` are pure. They do not import the database, HTTP or the Anthropic SDK directly. They do I/O only through interfaces that they define.
- `content` defines `content.Streamer` and owns its repair loop (D-05). `segment` defines `segment.Completer` and owns its repair loop (D-03).
- `segment` returns only the WHERE fragment and its args. It does not run SQL.
- `delivery` does not import `llm`.
- Only `llm` imports the Anthropic SDK.
- App packages never import `mockprovider`. They call it over HTTP only.
- Test exception: `tests/integration/` may import `mockprovider` and start its handler in process (`httptest`). The tests still call it over HTTP, like the worker does. This gives the tests the fault hook and the arrival times. App code does not use this.
- HTTP handlers are only in `httpapi`.
- The consumer package defines the interface. `llm` gives concrete types: Anthropic and mock (D-01).
- Packages take `pgx.Tx` for transactional work. There is no unit-of-work layer.

Approval transaction: option B.
- `campaign` opens the transaction with `platform.WithTx`.
- `delivery.CreateRows(ctx, tx, ...)` writes the rows and returns the counts per channel.
- One internal audience function in `delivery` gives both the preview `COUNT` and the fan-out `INSERT ... SELECT`.

Mock provider database (D-07):
- Migrations are in `internal/mockprovider/migrations/`, embedded with `go:embed`.
- The mock provider applies them at startup. The `migrate` service does not know about them.
- `Migrate` takes an advisory lock, records applied files in `schema_migrations` and runs in one transaction. It needs no new dependency.
- The mock has its own database, so its fixed queries are in `internal/mockprovider/store.go` with `$n` placeholders. sqlc covers the app database only.

SSE broadcaster (D-09):
- A non-handler type in `httpapi` (`Broadcaster`). Each tick it calls an injected snapshot function and sends the result to all clients of that campaign. `cmd/api` builds the function from `campaign.Service.Get` and `delivery.Stats()`.

### Why
- Pure `segment` and `content` can be tested with table-driven tests and a fake. No database and no server is necessary.
- An interface in the consumer is small and matches what that package uses.
- Option B: each package writes only its own tables. The D-07 rules (dedupe, opt-out, key format) stay with the delivery rows.
- Option C adds a layer that seed scale does not need (D-10).
- Two separate audience queries can disagree. Then the `expected_count` check (D-06) fails because of the code, not because of a data change. One function prevents this.
- `delivery` without `llm` keeps the send path independent of the LLM.
- The mock provider acts as an external service. The app must not depend on its code or its schema (D-07).
- Handlers in one package keep HTTP code out of the domain packages.

### Consequences
- `platform.WithTx` is the only entry point for a transaction.
- Each LLM consumer has its own fake in unit tests. The mock in `llm` serves the app when no API key is set.
- A new predicate changes `segment` only. The audience function does not change.
- `delivery.Stats()` runs the `GROUP BY status` query (D-02, D-09).
- There are two migration sets with two runners: goose for the app, embedded migrations for the mock provider.

### AI contribution
- The owner designed the layout and the first five module rules.
- AI's first folder map in CLAUDE.md was a guess. It had `cmd/migrate`, `frontend/` and wrong `db/` paths. The owner gave the planned layout.
- AI compared the guess with the plan and found these gaps:
  - (a) The sqlc output package was not named. The owner chose `internal/store/`.
  - (b) "Pure" packages conflicted with the LLM calls in segment generation and in the repair loop. The owner defined "pure" and gave the repair loop to `content`.
  - (c) The consumer-interface rule conflicted with the single `LLMClient` in D-01. The owner changed D-01.
  - (d) The mock provider migrations had no location. The owner chose embedded migrations applied at startup.
  - (e) The SSE broadcaster had no location. The owner put it in `httpapi`.
  - (f) `platform` had no definition. The owner accepted AI's list.
  - (g) The structure had no DECISIONS.md entry. This entry closes the gap.
- AI listed options A, B and C for the approval transaction and recommended B. The owner chose B. The owner added `platform.WithTx`, the `pgx.Tx` parameters and one audience function for the count and the fan-out.
- The owner moved test data into the package that uses it.
- External review (claude.ai chat, findings B1–B8, N1–N5) found that the doc named a `Generator` interface that does not exist in the code. The owner chose the real names (`content.Streamer`, `segment.Completer`) and the note that `segment` owns its repair loop.

---

## D-12 API authentication

**Status:** Accepted.

### Context
`POST /api/segments/generate` is the first route that spends money on the paid API. Without authentication, any client that can reach port 8080 can use the key.
The case brief has no authentication requirement. The out-of-scope list sets "one user with a simple token".

### Options
- No authentication now. Add it with the campaign step.
- One static bearer token on `/api/*`.

### Decision
- `Authorization: Bearer <APP_TOKEN>` on every `/api/*` route. Constant-time compare. The scheme is case-insensitive.
- An empty `APP_TOKEN` fails at startup, and the middleware rejects every request when the token is empty.
- `/healthz` and `/readyz` stay open. `/metrics` stays open (D-09).
- Compose uses `dev-token` when `APP_TOKEN` is not set. This is for local development only.
- Compose binds the API port to `127.0.0.1`. The public default token is then not reachable from the network.
- At startup the api logs a warning when `ANTHROPIC_API_KEY` is set and `APP_TOKEN` is `dev-token`.
- `POST /api/segments/generate` has a 60 s timeout for the whole request, including repair calls. A timeout returns `504 llm_timeout`.
- `POST /api/campaigns/{id}/content/generate` has a 90 s timeout for the whole request, including repair calls (3 streamed calls). A timeout sends the SSE event `error` with code `llm_timeout`.

### Why
- The paid route must not be open from the first commit.
- One token matches the one-user scope. Real user accounts are out of scope.

### Consequences
- The token does not limit cost. A rate limit per token is out of scope. The 60 s timeout bounds the time of one request.
- The frontend sends the token. A browser app cannot keep a shared secret. This is accepted for the case.
- The SSE routes need the token too. `EventSource` cannot send it, so the frontend reads SSE with `fetch` (D-01). Done: the frontend sends the token on every request and asks for it in a dialog after a 401.

### AI contribution
- AI proposed to add authentication later. The owner asked whether it should come now, and AI agreed because the generate route calls the paid API.
- The `security-reviewer` agent found that the public default token and an open port together let a network user spend a real key. The owner chose both fixes: bind to `127.0.0.1` and log a startup warning. The owner added the 60 s timeout.
- External review (claude.ai chat, findings B1–B8, N1–N5) found that `EventSource` cannot send the bearer token. The owner chose `fetch` for SSE.

---

## D-13 Scheduled send

**Status:** Accepted.

### Context
`docs/case.md` lists scheduled send as a bonus. The marketer picks a time. The campaign sends then.
D-06 freezes the audience at approval and checks `expected_sms` and `expected_email`. A schedule must not weaken this.

### Options
- Freeze the audience at approval. Rows get a due time. The existing claim filter holds them.
- Evaluate the audience at the send time. A scheduler loop creates the rows later.

### Decision
- **Freeze at approval.** Approval creates all rows in one transaction (D-06, unchanged). `next_attempt_at` of every row is the scheduled time. `ClaimOne` takes only rows with `next_attempt_at <= now()` (D-08), so no scheduler loop and no new state exist.
- `approvals.scheduled_at` stores the time. NULL input means send now: the insert uses `COALESCE($n, now())`, and `now()` is the transaction start, so the rows and the record hold the same value.
- **Input.** `POST …/approve` takes the optional `scheduled_local`, `YYYY-MM-DDTHH:MM` (a `datetime-local` value). The backend reads it in `Europe/Istanbul` (D-06). The frontend does no zone math.
- **Range.** Up to one minute in the past counts as now. More than that, or more than 30 days ahead: `422 invalid_schedule`. A bad format: `400 bad_schedule`. The check runs before the transaction, so a bad value writes nothing.
- **Consent** is checked again at send time (D-03, D-06, unchanged).
- **Cancel** before the time moves all rows to `cancelled` (D-06, unchanged). Content stays frozen.
- **Deadline.** `deadline_at` starts at the first 5xx (D-08). Waiting for the schedule does not use the 15 minute budget.
- **Display.** The view and the live snapshot carry `scheduled_at` (UTC). The dashboard shows the time in Istanbul until it passes.

### Why
- The audience that the marketer approved is the audience that gets the message. D-06 and the 409 check keep their meaning.
- No new component: no scheduler loop, no leader election, no new state.
- One time zone for the whole app avoids a mismatch between the browser and the server.

### Consequences
- **Known limitation.** "Last N days" is evaluated at approval, not at the send time. A message scheduled for next week uses today's audience.
- A user who opts out between approval and send time is protected by the send-time consent check (D-06).
- A scheduled campaign holds its rows for up to 30 days. Rows count as `pending` on the dashboard.
- A worker that is down at the due time sends after it starts. There is no "too late" rule.
- At scale, the rows of a far-future campaign stay in the table and in the claim index (D-10).

### AI contribution
- AI proposed both options. The owner chose the freeze at approval.
- AI proposed the 1 minute tolerance and the 30 day horizon. The owner approved the plan that contains them.

---

## D-14 A/B variants

**Status:** Accepted.

### Context
`docs/case.md` lists A/B variants as a bonus. The marketer tests two versions of the content on two halves of the audience.
D-05 has one content set for each campaign. D-07 has one row for each recipient and channel. D-06 freezes the rows at approval.

### Options
- Keep the content columns on `campaigns`. Add a second set of columns for variant B.
- Move the content to a table with one row for each (variant, language). The number of sets can grow.
- Let the marketer choose the split percent.
- Fixed 50/50 split.

### Decision
- **Table `campaign_contents`.** Primary key `(campaign_id, variant, lang)`. Columns `sms_text`, `email_subject`, `email_body`. The columns of `campaigns` are dropped. A copy migration gives each campaign with content one row `(a, tr)`. `discount_percent` and `content_source` stay on `campaigns`: one fact for all sets (D-05).
- **`campaigns.ab_enabled`.** `false`: every row is variant `a`. `true`: fixed 50/50. The marketer sets no percent. `PUT …/settings` changes it with the D-06 guard (`version`, `draft` or `needs_review`, `version + 1`). The status does not change.
- **Assignment.** The fan-out insert of D-07 adds one fixed SQL expression. `md5(campaign_id:user_id)`, first 8 hex digits as a number, even gives `a`, odd gives `b`. Only `$n` values change. There is no random value, so a repeat gives the same split. The same user gets the same variant on SMS and email. The variant is the one of the kept user of the dedupe group (D-07).
- **The split is not exact.** The hash gives about 50/50. The counts can differ a little.
- **Idempotency and counts.** The key does not change (D-07). `expected_sms` and `expected_email` stay per channel (D-06). The approval result adds `variants`: counts per variant and channel. It reads them from `deliveries` in the same transaction. There is no second audience query.
- **Content generation.** One call writes all required sets. The schema is a flat object of strings. The names come from a fixed table (`sms_text_a_tr`, …) plus `discount_percent`. It uses no keyword that the API rejects (D-05). Variant B uses a different angle. The facts and the discount stay the same.
- **Validation.** `Validate` runs for each set. The rules do not change. An issue carries `variant` and `lang`. The repair prompt names the set of each issue. Maximum 2 repairs (D-05). `discount_percent` is one fact: its issues come once, without a set.
- **Required sets.** Without A/B: `a`. With A/B: `a` and `b`. A required set that has no texts blocks the approval with `422 blocked` and the code `missing_set`. Stored sets that are not required stay in the table. They are not shown and not sent. A content save replaces all sets in one transaction.
- **Worker.** The worker picks the set with `deliveries.variant`. A missing set is a permanent failure with `last_error = "no content set"`. Approval validation makes this case impossible.
- **Dashboard.** `Stats` groups by `status, variant`. The snapshot adds `by_variant`. The total does not change. There is no new Prometheus label (D-09).

### Why
- A table with a set key can hold more languages later without a new column.
- A fixed expression in the insert keeps D-07: one audience function and one transaction.
- A hash is repeatable and needs no state. A fixed split removes a control that needs validation and an explanation.
- One call for all sets keeps the facts and the discount equal in both variants.

### Consequences
- **Known limitation.** There is no engagement data. The mock provider has no opens or clicks. The dashboard shows delivery counts only. There is no winner selection.
- The split is not exact. A small campaign can have an uneven split.
- A call with two variants writes more text. Measured with `make test-api` (owner run, 2026-11-30, README "LLM latency"). 6 texts (variant a in two languages): Sonnet 5.5 first text delta 2.2 s, full stream 4.8 s. Opus 5.5 1.5 s and 4.8 s. 12 texts (A/B): Sonnet 5.5 2.9 s and 8.7 s. Opus 5.5 7.2 s and 13.6 s.
- Counts per variant come after the approval (approval result and live screen). The approval screen shows the previews of each variant and a note. It cannot show the counts before, because the rows do not exist yet.
- Turning A/B on for a campaign that has content for `a` only needs a new generation or a manual edit of `b`.
- The old migration data is kept: each campaign with content has the set `(a, tr)`.

### AI contribution
- AI proposed the table, the hash assignment, the flat schema with a fixed name table and the `missing_set` code.
- The owner chose the fixed 50/50 split (changed on 2026-11-30 from a percent set by the marketer), the full matrix of sets and the deterministic assignment.

---

## D-15 Content in the language of the user

**Status:** Accepted.

### Context
`docs/case.md` lists content in the language of the user as a bonus. D-14 added the table `campaign_contents` with a language column. D-04 and D-05 fix the Turkish rules: the fallback name and the discount formats.

### Options
- Detect the language of a user from the text or the city.
- Store the language on the user. Write one set of texts for each language.
- Generate the language that the audience needs at generation time.
- Always require both languages.

### Decision
- **Languages:** `tr` and `en`. `users.language` and `deliveries.lang` are `text NOT NULL DEFAULT 'tr'` with a CHECK. An old row is Turkish.
- **Audience.** The audience query selects `u.language` of the kept user (D-07: lowest `user_id` of the dedupe group). The fan-out writes it to `deliveries.lang`. There is still one audience function.
- **Required sets.** Always `tr` and `en`, for variant `a` and, with A/B, for `b`: 2 or 4 sets. The audience can change between generation and approval, so a fixed list avoids a race. A language with 0 recipients sends nothing. A missing set blocks the approval with `missing_set` (D-14).
- **One call.** With A/B: 4 sets of 3 fields, 12 strings, in one call. The prompt says to write each set in the language of its field suffix. The brief stays data.
- **Validation for each language.** `tr`: `%30`, `30%`, `yüzde 30` (D-05, no change). `en`: `30%` and `30 percent`. Detection also finds the word `percent` after a number. A found value in a format of the other language is `percent_format`. The severity rules of D-05 do not change: block from the LLM, warning from a human.
- **`lang_mismatch`.** An `en` text has `ş ğ ı İ` (or `Ş Ğ`) outside `{{first_name}}`. It is a heuristic and a warning in both modes. It never blocks.
- **Fallback name.** `tr` "Müşterimiz", `en` "Customer". The name budget for the length check is the longest of both fallbacks (D-04). The SMS estimate does not change. A Turkish name in an English SMS can force UCS-2. The existing warning covers it.
- **Worker.** It picks the set with (`variant`, `lang`) of the row and renders the fallback name of that language. A missing set is a permanent failure with `last_error = "no content set"`. No text of another language goes to the user.
- **Dashboard.** `Stats` groups by `status, variant, lang`. The snapshot adds `by_lang`. The approval result adds `languages`: counts per language and channel, read in the same transaction as the rows.
- **Seed.** About 15 % of the users get `en` and an English first name. The draw uses its own seeded generator after all other data, so the other seed data does not change. An old volume has only `tr` users: the README tells the owner to run `docker compose down -v`.

### Why
- A stored language is simple, repeatable and visible. No guess from a text.
- A fixed list of required sets keeps the approval check independent of the audience of the moment.
- One call keeps the facts and the discount equal in all sets.

### Consequences
- **Known limitation.** The language is a profile field. A user with a wrong profile language gets the wrong text. There is no per-message language choice.
- A dedupe group with mixed languages gets the language of the kept user. The other user of the group gets nothing on that channel anyway (D-07).
- **One call is enough.** The generation writes 12 strings with A/B in one call. Measured (owner run of `make test-api`, 2026-11-30): Sonnet 5.5 first text delta 2.9 s, full stream 8.7 s. Opus 5.5 7.2 s and 13.6 s. The content request has a 90 s timeout for the call and its 2 repairs (D-12). The worst case is 3 calls of about 13.6 s, about 41 s. This is under the timeout. So one call for each language is not needed.
- Counts per language come after the approval (approval result and live screen). The approval screen shows the previews of every set and a note. It cannot show the counts before, because the audience query is not run for each language.
- The marketer must have a text for a language that no user has. This is the price of the fixed list.
- `lang_mismatch` has false positives (a loan word) and false negatives (a Turkish text with no special letter). It checks `ş ğ ı İ Ş Ğ` only, not `ü ö ç`, and it does not check a Turkish set that holds English text.
- **Known limitation.** The percent detection reads digits. It finds `30%`, `30 percent` and `30 per cent`. It does not find a spelled number ("fifty percent") or "pct". The same gap exists in Turkish ("elli yüzde"). A wrong discount in such a form passes the D-05 block when another field has the right one. The brief cross-check on `discount_percent` still applies.
- A third language needs a new table entry, a fallback name, format rules and a migration for the CHECK.

### AI contribution
- AI proposed the stored language, the fixed list of required sets, the format rules and `lang_mismatch`.
- The owner chose the two languages, the full matrix of sets and the fixed required list (see the plan, "Owner decisions").

---

## Out of scope (listed in README, "Skipped scope")

Multi-tenancy, İYS, quiet hours, delivery receipts (DLR), circuit breaker, adaptive throttling, pause/resume, cross-campaign dedupe, fairness between campaigns, grapheme counting.

Auth: one user with a simple token (D-12). Cost limit per token.

**AI contribution:** AI raised multi-tenancy, İYS, quiet hours, DLR, circuit breaker and pause/resume as open questions or risks. The owner put them out of scope and chose the auth model.

---

## Verification log

| Claim | Result | Source |
|---|---|---|
| A forced `tool_choice` is not compatible with extended thinking. | **Partly true.** True for manual extended thinking (`type: "enabled"`). Adaptive thinking does not block it; a forced call skips thinking. | platform.claude.com, "Define tools" → "Forcing tool use" |
| Some current models reject a forced `tool_choice`. | **True.** Claude Fable 5.2, Mythos 5.2, Opus 5.5, Sonnet 5.5, Fable 5.1, Mythos 5.1 return 400. | Same page |
| `anthropic-sdk-go` supports strict tool schemas. | **True.** `ToolParam.Strict param.Opt[bool]`. | SDK source `message.go`, v2.9.0 and v2.15.0 |
| Structured outputs work on Sonnet 5.5 and Opus 5.5. | **True.** Both are in the page's `supportedModels`. | platform.claude.com, "Structured outputs" |
| Structured outputs work with streaming. | **True.** "Stream structured outputs like normal responses." The docs do not state that JSON arrives as `text_delta`. The live test confirmed it (2026-11-28, row below). | "Structured outputs" → "Feature compatibility" |
| Output can fail the schema. | **True** for `stop_reason` `refusal` and `max_tokens`. | "Structured outputs" → "Invalid outputs" |
| Schema subset limits apply to structured outputs. | **True.** "Both JSON outputs and strict tool use share these limitations." | "Structured outputs" → "JSON Schema limitations" |
| Thinking can be disabled on Sonnet 5.5 / Opus 5.5. | **No** with `type: "disabled"` (400 on both). Sonnet 5.5: `between_tools` turns off up-front thinking at effort `high` or below. Opus 5.5: always on. `low` effort is supported on both. | "Thinking troubleshooting"; "Effort" |
| Go SDK has the structured-output types. | **True.** `OutputConfigParam.Format JSONOutputFormatParam{Schema map[string]any}`. | SDK source `message.go`, v2.15.0 |
| Segment schema (`anyOf` inside `result`) is accepted by the live API. | **True.** Sonnet 5.5 and Opus 5.5. 4 cases, 1 call each, no repair. Case brief: `kind=rule`, both models gave the same rule text. Birthday brief: `kind=unsupported`. Time per case: Sonnet 2.80 s and 1.93 s, Opus 1.54 s and 1.62 s. (The 2026-11-27 run returned 400 "credit balance too low" and did not check the schema.) | `TestAPISegmentSchemaAccepted`, `make test-api`, owner run, 2026-11-28 |
| The live API accepts the key sent as `Authorization: Bearer`. | **True.** No 401 on 2026-11-27 (billing 400 comes after authentication). All calls succeeded on 2026-11-28. | `make test-api`, owner runs, 2026-11-27 and 2026-11-28 |
| `NewClient` reads environment variables. | **True.** `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_PROFILE`, `ANTHROPIC_BASE_URL`. `option.WithoutEnvironmentDefaults()` turns this off. | SDK source v2.9.0, `client.go` and `option/requestoption.go` |
| SDK v2.9.0 sends the API key as `Authorization: Bearer`. | **True.** `option.WithAPIKey` sets the `authorization` header. | SDK source v2.9.0, `option/requestoption.go`; unit test with a fake server |
| `OutputConfigParam{Effort, Format}`, `JSONOutputFormatParam{Schema, Type}`, `StopReasonRefusal` and `RefusalStopDetails` exist from v2.0.0 to v2.15.0 and in v1.84.0. | **True.** `OutputConfigParam` is identical in v2.9.0 and v2.15.0. | Module zips from proxy.golang.org, `message.go` |
| v2.10.0 to v2.15.0 change the Messages API. | **No.** The changelogs list Admin API, sessions, tools and docs changes. | `CHANGELOG.md` in the v2.15.0 module zip |
| v2.9.0 age. | Released 2026-11-10. v2.15.0 was released 2026-11-24. | proxy.golang.org `.info` |
| `golangci-lint` v2.15.0 age. | Released 2026-10-16. It is the latest v2 release (42 days old on 2026-11-27). | proxy.golang.org `.info` |
| `govulncheck` on the new dependencies. | `GO-2026-6975` in `go.opentelemetry.io/otel@v1.33.0` (via the SDK). Fixed in v1.47.0 (released 2026-10-02). The code does not call it. `make vuln` exits 0, so CI passes. No bump. | `make vuln`, exit code checked, 2026-11-27 |
| SDK v2.9.0 has a streaming Messages call. | **True.** `Messages.NewStreaming` returns `*ssestream.Stream[MessageStreamEventUnion]`. An SSE `error` event ends the stream with an error. | SDK source v2.9.0, `message.go`, `packages/ssestream/ssestream.go` |
| The stream gives the stop reason and the refusal explanation. | **True.** `message_delta` has `delta.stop_reason` and `delta.stop_details.explanation` (`MessageStreamEventUnionDelta`). | SDK source v2.9.0, `message.go` |
| The SDK has a partial JSON parser that the app can use. | **No.** Nothing exported for text deltas. | SDK source v2.9.0 |
| Content schema accepted and structured output streams as `text_delta`. | **True.** 1 call per model, `stop_reason` `end_turn`, joined deltas decode. Sonnet 5.5: 62 deltas, 57 field events, 4.01 s total. Opus 5.5: 52 deltas, 48 field events, 6.68 s total. Time to first delta and `discount_percent` were not logged in this run (the log printed a pointer). The test now logs both. | `TestAPIContentStreamsTextDelta`, `make test-api`, owner run, 2026-11-28 |
| `golang.org/x/text` for NFKC. | Already in the module graph (indirect via pgx) at v0.41.0, released 2026-08-11. Latest v0.44.0, released 2026-11-09. Maintained by the Go team. Now direct, same version. Owner approved. | proxy.golang.org `.info`, `go list -m -versions` |
| `pg_try_advisory_lock(int, int)` in `pg_locks`. | **True.** `classid` is the first int, `objid` the second, `objsubid` is 2. A second session cannot take the lock. The lock is free after the first session closes. PostgreSQL 18.7. | `TestTryLockIsExclusiveAndMapsToPgLocks` |
| `sqlc` knows the `pg_locks` view. | **No.** `relation "pg_locks" does not exist`. The claim calls the SQL function `holds_advisory_lock` (migration `20261129100000`). | `make generate` |
| `golang.org/x/time/rate` can run on a simulated clock. | **True.** `Limiter.ReserveN(t, n)` and `Reservation.DelayFrom(t)` take an explicit time. v0.16.0 was released on 2026-08-19. Owner approved. | proxy.golang.org `.info`, `internal/delivery/limiter_test.go` |
| `prometheus/client_golang` version. | The owner approved v1.25.0 (2026-10-08). v1.25.0 needs `golang.org/x/text` v0.42.0 (2026-09-08), and the owner pinned v0.41.0 (D-05). The code uses **v1.24.1** (2026-07-24, older than 14 days), so `x/text` stays v0.41.0. New indirect modules: `client_model`, `common`, `procfs`, `perks`, `xxhash`, `goautoneg`, `x/crypto`, `x/sys`, `protobuf`. `x/sync` moved to v0.23.0. The owner confirmed v1.24.1 on 2026-11-28. | `go get` output, proxy.golang.org `.info` |
| `govulncheck` with the new dependencies. | `make vuln` exits 0. No vulnerability in called code. It reports 1 vulnerability in an imported package that the code does not call. | `make vuln`, 2026-11-28 |
| `govulncheck` with the new dependencies, `-show verbose`. | `Symbol Results: No vulnerabilities found.` Your code is affected by 0 vulnerabilities. 1 vulnerability in an imported package that the code does not call: `GO-2026-6975`, memory allocation amplification in W3C baggage parsing, `go.opentelemetry.io/otel@v1.33.0`, fixed in v1.47.0. The module comes through the Anthropic SDK. It is the same finding as in the earlier row. | `govulncheck@v1.9.0 -show verbose ./...`, 2026-11-28 |
| Race detector on `internal/delivery` and `tests/integration`. | **Clean.** No `DATA RACE`. `make test-race` runs `go test -race` in a Debian golang image with `CGO_ENABLED=1` (the Alpine test image has no C compiler). | `make test-race`, 2026-11-28 |
| Go `net/http` repeats a request that has an `Idempotency-Key` header. | **True, on a reused connection.** `isReplayable` returns true for such a request. `shouldRetryRequest` returns false for a fresh connection and goes on for a reused one. After a lost response the transport can send the request again before the worker sees an error. | Go 1.27.4 source, `net/http/request.go` and `transport.go` |
| The mock provider with seed 1 and the compose defaults (5 % `503`, 1 % lost) sends a whole campaign. | **True.** 151 rows (77 SMS, 74 email) all `sent`. The mock holds 151 unique keys for the campaign. 7 rows needed a retry. One lost response ended as a replay. The SSE stream showed `draft`, then `approved` with 151 `sent`. | `docker compose up`, approve through the API, `GET /v1/stats`, 2026-11-29 |
| The Vite dev proxy does not buffer a POST event stream. | **True.** Playwright through `localhost:5173` read partial field text of `POST /api/campaigns/{id}/content/generate` while the stream ran. It also read 11 different progress values in about 6 s from `GET /api/campaigns/{id}/stream` (935 rows). The owner kept the dev server (D-09). | Playwright run, 2026-11-29 |
| LLM latency per model with adaptive thinking on. | **Measured, one run.** Content stream, first text delta and full stream: Sonnet 5.5 1.3 s and 3.4 s. Opus 5.5 4.4 s and 7.2 s. Segment rule: Sonnet 5.5 2.6 s. Opus 5.5 3.6 s (2 API calls). Both models ended with `end_turn`. | `make test-api`, owner run, 2026-11-29 |
| PostgreSQL `('x' \|\| 'ffffffff')::bit(32)::bigint` is a non-negative number. | **True.** It gives 4294967295. `'x80000001'` gives an odd number. So the A/B parity check (D-14) never sees a negative value. | `TestVariantHashBitCast`, `make test`, 2026-11-30 |
| The SQL assignment of the A/B variant (D-14) equals the Go value of `crypto/md5`. | **True.** 300 users on two channels, every stored variant equals the Go value. About half of the rows are `b`. | `TestABAssignmentEqualsGoHash`, `make test`, 2026-11-30 |
| The live API accepts the A/B content schema (6 text fields and `discount_percent`) and streams it as `text_delta`. | Superseded by the 12-field row. | `make test-api`, 2026-11-30 |
| The English percent formats (D-15): `30%` and `30 percent` are accepted. `%30`, `yüzde 30`, `30 %` and `30  percent` are `percent_format`. `30 percent` is `percent_format` in Turkish. | **True.** Table-driven tests. | `TestValidateEnglishPercentFormats`, `TestValidateTurkishRejectsEnglishWord`, `make test`, 2026-11-30 |
| The fan-out writes the language of the kept user in a dedupe group with mixed languages (D-15). | **True.** Both orders tested: kept Turkish with dropped English, and kept English with dropped Turkish. | `TestFanOutLanguageOfKeptUserInMixedGroup`, `make test`, 2026-11-30 |
| The worker sends the English text and the English fallback name to an English row (D-15). | **True.** An empty first name gives "Customer" in English and "Müşterimiz" in Turkish. A missing English set fails with "no content set" and no request. | `TestWorkerSendsTheLanguageOfTheRow`, `TestWorkerMissingLanguageSetIsPermanentFailure`, `make test`, 2026-11-30 |
| The live API accepts the schema with 12 text fields and `discount_percent` and streams it as `text_delta`. | **True.** Sonnet 5.5 and Opus 5.5. 1 call each, no repair, `end_turn`, 12 fields streamed. First delta 2.91 s and 7.17 s. Full stream 8.71 s and 13.55 s (README, "LLM latency"). The 2 set call (6 texts) also passed: first delta 2.22 s and 1.54 s, full stream 4.83 s and 4.82 s. | `TestAPIContentABStreamsTextDelta`, `make test-api`, owner run, 2026-11-30 |
