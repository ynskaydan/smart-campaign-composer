# CLAUDE.md — Smart Campaign Composer

Case brief: `docs/case.md`. Decisions and reasons: `DECISIONS.md` (D-01 … D-12).
Read the related D-xx entry before you change a design. Do not change a decision without the owner.

## Commands

- `docker compose up` — full stack: db, migrate, seed, api, worker, mock provider, frontend. No `.env` needed.
- `make test` — Go tests (unit + PostgreSQL, `campaign_test` database) and frontend tests (Vitest). Runs inside Docker. Mock LLM. No API key.
- `make test-api` — real Claude API tests only. Build tag `apitest`. Needs `ANTHROPIC_API_KEY` in your shell. Spends tokens. Last pass: 2026-11-29, Sonnet 5.5 and Opus 5.5.
- `make measure` — throughput of one channel against the mock provider, pool 32 and 128, 1 s delay. Build tag `measure`. It only logs. Result in README.
- `make test-race` — `go test -race` on `internal/delivery`, `internal/httpapi` and `tests/integration`. Debian image, `CGO_ENABLED=1`. Not part of `make test`. Run it before a commit that changes the worker.
- `make generate` — run `sqlc generate` (Docker).
- `make migrate` — run app goose migrations through the `migrate` compose service.
- `make lint` — `golangci-lint` (config `backend/.golangci.yml`), `vue-tsc` and `vite build`. CI runs it. A `//nolint` needs a reason.

## Folder map (D-11)

- `backend/` — one Go module. `frontend/` — Vue 3 + Vite + TS + Pinia.
- `cmd/{api,worker,mockprovider,seed}` — entry points. No `cmd/migrate`.
- `internal/segment` — rule schema, validator, WHERE fragment + args, rule text from tree, `Completer` interface. `segment` owns its repair loop. Pure.
- `internal/content` — `Streamer` interface, repair loop, fact and length checks. Pure.
- `internal/campaign` — campaign state, approval transaction.
- `internal/delivery` — audience function, `CreateRows`, claim, workers, reaper, limiter, retry, `Stats()`.
- `internal/llm` — concrete Anthropic and mock types. The only package that imports the SDK.
- `internal/provider` — HTTP client to the provider. `internal/mockprovider` — mock provider. Own database. Migrations in `migrations/`, `go:embed`, applied at startup.
- `internal/httpapi` — all HTTP handlers and the SSE broadcaster.
- `internal/metrics` — Prometheus. `internal/platform` — config, pgx pool, logger, advisory lock, `WithTx`.
- `internal/store` — sqlc output (generated). `db/queries/` — sqlc input. `db/migrations/` — app goose files. `db/sqlc.yaml`.
- `<package>/testdata/` — test data in the package that uses it. `tests/integration/` — PostgreSQL tests.

Module rules:
- `segment` and `content` do not import db, HTTP or SDK packages. I/O only through interfaces they define.
- The consumer package defines the interface. There is no shared `LLMClient`.
- `delivery` does not import `llm`.
- No app package imports `mockprovider`. Call it over HTTP. It shares no tables with the app (D-07).
- HTTP handlers only in `httpapi`.
- Transactions: `platform.WithTx`. Packages take `pgx.Tx`. No unit-of-work layer.
- Approval: `campaign` opens the transaction. `delivery.CreateRows(ctx, tx, ...)` writes rows and returns counts per channel.
- Preview count and fan-out use the same audience function in `delivery`. Do not write a second audience query. Preview counts can run in one `REPEATABLE READ` transaction (one snapshot).
- Only `segment.Compile` and `segment.All` create a `segment.Fragment`. A `Fragment{` literal elsewhere can carry a value in SQL text.
- Static queries: sqlc. Dynamic SQL (segment WHERE fragment, fan-out): `segment` + the audience function only.

## Invariants

- LLM output never becomes SQL. Rule JSON → validator → segment compiler with placeholder counter (D-03).
- An empty rule is blocked. One channel with 0 rows: warning, channel dropped. All channels with 0 rows: block (D-03).
- The backend adds the consent filter. The LLM does not control consent. Consent is checked again at send time (D-03, D-06).
- `lease_version` increments on every ownership change: claim, reaper release, shutdown release, requeue during a 429 pause. Every status update of a claimed row uses `WHERE id = $1 AND lease_version = $2`. 0 rows changed = lease lost: log, drop, change nothing (D-02).
- `deliveries_total` (outcomes) changes only when the fenced update changes 1 row. `provider_requests_total` counts HTTP requests, so it counts a stale worker's request too (D-09). Dashboard counts come from `GROUP BY status` (D-02).
- Idempotency key `c{campaign_id}:u{user_id}:{channel}` never changes between retries. The same key goes to the provider (D-07).
- Fan-out dedupe is per channel: `phone_e164` for SMS, `email_norm` for email. Kept user: lowest `user_id` among group users that match the segment and are `opted_in` on that channel. Its `first_name` is used. One opt-out in the group blocks the send (D-07).
- Retries count toward the 95/s token bucket, burst 1. One dispatcher per channel (advisory lock) (D-08).
- The dispatcher claims rows on the connection that holds its advisory lock. A claim on another connection returns 0 rows. A claim error stops the dispatcher. A claim takes only rows of an approved campaign (D-08, D-06).
- `deadline_at` is set once: `COALESCE(deadline_at, now() + interval '15 minutes')`. A 429 does not start it. If the next backoff ends after it, schedule one final attempt at the deadline (D-08).
- A 429 pauses the whole channel until `Retry-After` (seconds or HTTP date, max 5 min). Other 4xx: permanent failure, except the idempotent replay `200` (D-08).
- Check `stop_reason` before parsing LLM output. Only `end_turn` is parsed. API errors (429, 529) do not use a repair attempt. Max 2 repair attempts, then `needs_review` (D-03, D-05).
- `ANTHROPIC_MODEL` must be in the allowlist. Else fail at startup (D-01).
- SMS limit: 160 runes. Email subject: 80 runes. Check at generation (template) and at approval (longest `first_name`) (D-04).
- Rule text shown to the user is generated from the rule tree, not by the LLM (D-03).
- Approval creates all delivery rows in one transaction. `expected_sms` or `expected_email` mismatch → `409` + rollback (D-06).
- After approval, content cannot change. Only cancel. The campaign state uses optimistic locking (D-06).
- Every query that changes campaign content uses `WHERE id = $1 AND version = $2 AND status IN ('draft','needs_review')` and sets `version = version + 1` (D-06).
- NULL `phone_e164` means no recipient on `sms`. NULL `email_norm` means no recipient on `email`. Fan-out skips these users (D-07).
- A migration on main never changes. Add a new file.
- Time calculations for segments use `Europe/Istanbul` (D-06).
- The schedule input `scheduled_local` is parsed in `Europe/Istanbul`. Approval sets `next_attempt_at` of every row. No scheduler loop exists (D-13).
- The mock LLM is visible: UI banner and `/readyz` flag (D-09).
- `/api/*` needs `Authorization: Bearer $APP_TOKEN`. An empty token rejects every request. `/healthz` and `/readyz` are open. Compose binds the API to `127.0.0.1`. The api logs a warning when a real key is set and the token is `dev-token` (D-12).
- The preview API returns warning codes only (`channel_empty`, `all_empty`, `over_half`). The frontend owns the text.

## Forbidden patterns

- SQL built with string concat, `+`, `fmt.Sprintf` or `strings.Builder` with values. Only fixed fragments + `$n` placeholders.
- LLM output used as SQL, as a column name, or as an operator. Map enums to fixed fragments in code.
- `v-html` with LLM output or with text the marketer edits (D-05). Email body is plain text, escaped by the backend.
- Hand edits to `internal/store/`. Change `db/queries/*.sql` and run `make generate`.
- Schema keywords the API rejects: `minLength`, `maxLength`, `minimum`, `maximum`, `oneOf`, recursion. Check limits in the validator.
- `anyOf` in the same schema object as `type` or `properties`.
- `http.Server.WriteTimeout` on the SSE route.
- A `campaign_id` label on Prometheus metrics.

## Off-limits

- `.env` — do not read, print or edit. Use `.env.example`.
- `ai-sessions/` — do not edit. Raw exports.
- `docs/case.md` — read only.

## Testing rules

- A test fails: find the cause first. Do not change the test to make it pass. State the cause. Then fix the code or the test, and say which one and why.
- Tests run without an API key. Unit tests use a fake of the consumer's interface. The app uses the mock in `llm`. Real Claude API tests run only with `make test-api`, behind a build tag.
- Mock provider failure injection is seeded. Tests set the seed. No unseeded randomness.
- Segment compiler, fact check (`%30`, `30%`, `yüzde 30`), SMS and subject length use table-driven tests.
- The audience function (preview count + fan-out `INSERT ... SELECT`) has its own PostgreSQL tests in `tests/integration/`.

Known traps:
- Rate test measures at the mock provider, by arrival time before the injected delay. Assertion: ≤ 100 requests in any 1 s window.
- Count runes, not bytes (`len(s)` is bytes). Turkish `ş ğ ı İ` force UCS-2. GSM-7 extension characters (`€ [ ] { }`) count as 2 in the segment estimate.
- Stream may contain `thinking` blocks before the text block. The partial parser reads only the text block.
- A human edit with a different percentage is a warning. LLM output with a different percentage is a block.
- A lost-lease test must prove no counter and no status change.
- SSE through the Vite dev proxy can buffer. Test the live dashboard through the proxy.

## Dependencies

- Ask the owner before you add a dependency (Go or npm).
- Before you suggest one: check that it exists, check the latest release date and the maintenance status. Give the source.
- `anthropic-sdk-go` is pinned at v2.9.0 (D-01). Do not upgrade without the owner.
- Verify SDK types and API behavior in the SDK source or live docs. Do not trust memory. Add new findings to the `## Verification log` table at the end of `DECISIONS.md`.

## Before a commit

- A commit that changes code: run `make test`. Then run the `security-reviewer` agent on the diff. Show the report to the owner.
- No commit with a BLOCK finding.
- A docs-only commit skips the review.

## Doc standard

- Docs, code comments and commit messages: ASD-STE100 Simplified Technical English.
- Short sentences. One idea per sentence. Same term for the same concept.
- Reference decisions by ID (`D-05`), not by copying the reason.

## Maintenance

- If you make the same mistake twice, propose a new rule for this file. Do not add it without the owner.
- When a command or folder becomes real, remove its TODO.
- Keep this file lean, about 120 lines.
