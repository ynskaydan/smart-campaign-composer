# Requirements audit

- Date: 2026-11-29. Commit: `c689252` (main, clean tree).
- Scope: `docs/case.md`, the mail checklist (not in the repo) and the CLAUDE.md invariants.
- Mode: report only. No code was changed.
- Evidence: a command or test run in this audit session, or a file:line. Docs are not evidence.
- Status: PASS / PARTIAL / FAIL / OPEN (planned session) / NOT VERIFIED.

## 1. Run log (this session)

| # | Command | Where | Result |
|---|---|---|---|
| R1 | `docker compose -p scc-audit -f docker-compose.yml -f ports-override.yml up --build -d` | Fresh clone of `main`, no `.env` | Exit 0. `migrate` exit 0, `seed` exit 0, all services up. 5000 users seeded. |
| R2 | `make test` | Repo, as written | Exit 0. 11 Go packages `ok`. Vitest: 7 files, 56 tests passed. |
| R3 | `make test-race` | Repo | Exit 0. `internal/delivery`, `internal/httpapi`, `tests/integration` `ok`. No data race. |
| R4 | `make lint` | Repo | Exit 0. golangci-lint `0 issues.` vue-tsc and vite build pass. |
| R5 | `make vuln` | Repo | Exit 0. "Your code is affected by 0 vulnerabilities." |
| R6 | `make audit` | Repo | Exit 0. 5 moderate (dev deps). No high or critical. |
| R7 | `make measure` | Repo | Exit 0. Pool 32: 29.5 req/s, max 32 in 1 s. Pool 128: 88.0 req/s, max 96 in 1 s. |
| R8 | `make generate` | Clone | Exit 0. `git status --porcelain` empty: sqlc output is in sync. |
| R9 | `make migrate` | Clone, project `scc-audit` | Exit 0. "no migrations to run". |
| R10 | `make secrets` | Repo | Exit 0. 37 commits, "no leaks found". |
| R11 | gitleaks `dir` mode on the working tree, repo config | Repo incl. `ai-sessions/` | 0 findings. |
| R12 | Live API flow script (case brief) | `scc-audit` stack | See section 3. |
| — | `make test-api` | — | Not run. Needs `ANTHROPIC_API_KEY`. Spends tokens. |
| — | `make up`, `make down` | — | Not run as written. R1 is `docker compose up --build` with the same file. |

Tree note: during the audit, a change from outside this session modified `backend/Dockerfile.migrate` (15:51) and added `backend/Dockerfile.merged-test` (16:08). R2 and R10 ran before 15:51. R3–R7 ran in the repo after it, so R3 (`migrate-test`) may have used the changed file. R1, R8 and R9 used the clean clone of `c689252`. To confirm R3 on `c689252`, run `make test-race` again on a clean tree.

Port note: the owner's stack used host ports 8080, 5173, 8082. R1 used an override file with `ports: !override` only (18080, 15173, 18082). The override changes no other setting. No `-v` was used. The `scc-audit` stack was stopped after the audit. Its volume `scc-audit_db-data` stays.

## 2. Checklist

| # | Item | Status | Evidence | Gap |
|---|---|---|---|---|
| C1 | Clean `docker compose up`, no `.env`, separate project | PASS | R1. `/healthz` 200. `/readyz` `{"mock_llm":true,"status":"ok"}`. `.env` optional: `docker-compose.yml:66-68`. | Host port clash with a running default stack (expected). |
| C2 | `make test` passes, no key, Go with `-race` | PARTIAL | R2 pass without a key. R3 pass. `Makefile:20-21` (`test: test-go test-frontend`), `docker-compose.yml` `test-go` command `go test ./...`. | `make test` does not run `-race`. `test-race` covers 3 of 11 packages. |
| C3 | README / CLAUDE.md commands run as written | PARTIAL | R2–R10 pass. | `make test-api` NOT VERIFIED (key). `README.md:5` says "Status: skeleton" (stale). |
| C4 | `DECISIONS.md`, `.env.example`, `ai-sessions/` present | PASS | `git ls-files`: 11 files in `ai-sessions/`. `.env.example:1-8` has `ANTHROPIC_API_KEY`. `DECISIONS.md` 810 lines. | — |
| C5 | Each case.md requirement met | PARTIAL | Section 4. | `/health` missing. README has no architecture summary and no scope list. |
| C6 | Concurrency: double approve, two tabs, stale lease | PARTIAL | Live R12: 5 parallel approves → 1×200, 4×409, 1 approval row. Two parallel edits → 200 + 409. Stale lease: `backend/tests/integration/worker_test.go:520`, `fenced_test.go:61` (R2). | Double approve and two-tab tests run one after the other in one transaction (`tests/integration/approve_test.go:273`, `campaign_test.go:232`). No automated parallel test. |
| C7 | Error states UI + API: needs_review, 409, 504, refused, provider failures | PARTIAL | API: `httpapi/segments_test.go:47` (refused, needs_review 422), `:358` (504), `httpapi/campaigns_test.go:204,277`, `httpapi/approve_test.go:73` (409 count_mismatch). UI code: `BriefScreen.vue:39-42`, `ContentScreen.vue:104-118`, `ApproveScreen.vue:87-98`, `lib/messages.ts:60-62`. UI tests: `ContentScreen.spec.ts:69`, `ApproveScreen.spec.ts:35,75`, `LiveScreen.spec.ts:68`. Live: 409 count_mismatch, version_conflict, not_editable seen (R12). Provider faults recovered live (R12). | `BriefScreen` and `AudienceScreen` have no spec (refused, needs_review, 504 in UI untested). The mock LLM cannot produce refused, needs_review or 504 in the running stack (`backend/internal/llm/mock.go:37`). |
| C8 | Full UI flow: brief → count → stream → edit → approve → live | NOT VERIFIED | API-level flow PASS (R12). SSE through Vite proxy: 3 events in 3 s on `:15173` (R12). | No e2e test. Browser flow is a manual check (section 6). |
| C9 | Each CLAUDE.md invariant has a test | PARTIAL | Section 5: 40 TESTED, 4 PARTIAL, 2 NO TEST. | See section 5. |
| C10 | Secret scan incl. `ai-sessions/` | PASS | R10, R11: 0 findings. Pattern check below. | Local home paths in sessions (low). |

### C10 detail (file:line only, no values)

- `sk-ant-` hits: `ai-sessions/03-skeleton.txt:1651`, `:1815`, `:2014`. Length 10–16 chars, shape `sk-ant-...`. Placeholders, not keys.
- `ANTHROPIC_API_KEY=<literal>`: `ai-sessions/05-audience-segment.txt:1991` (6 chars, not a key). `.gitleaks.toml:14` (allowlist regex).
- Home path `/Users/<name>`: 194 lines in `ai-sessions/03,04,05,06,06c,07,08` (first lines: `03-skeleton.txt:755`, `04-schema-and-seed.txt:1257`, `05-audience-segment.txt:509`, `06-content.txt:734`, `06c-live-api-verification.txt:131`, `07-approval-fan-out-and-delivery-worker.txt:587`, `08-mockprovider-dashboard-sse.txt:356`). It shows the local user name. The same name is the public GitHub handle in the Go module path.
- Owner e-mail, real name, `ghp_`/`github_pat_`, `AKIA…`, public mail domains: 0 hits.

## 3. Live flow (R12, mock LLM, case brief)

| Step | Result |
|---|---|
| `POST /api/segments/generate` | `abandoned_cart 30` + `city_in istanbul`. Rule text from tree. |
| `POST /api/segments/preview` | sms 482, email 453, no warnings. |
| Empty rule | 422 `invalid_rule`. |
| Injection-like city `x'; DROP TABLE users;--` | 422 `unknown city`. Validator rejects it. |
| Content stream | 1 `attempt`, 26 `field`, 1 `done`. SMS has `{{first_name}}` and `%30`. Issues empty. |
| Two tabs (parallel PUT, same version) | 200 + 409. |
| Wrong expected count | 409 `count_mismatch` with `actual_sms 482`, `actual_email 453`. |
| 5 parallel approves | 1×200, 4×409 `version_conflict`. 1 row in `approvals`. Deliveries: sms 482, email 453. |
| Edit after approval | 409 `not_editable`. |
| Delivery | 935 sent, 0 failed. Max attempts: sms 3, email 2. |
| Mock provider stats | received 990, `unique_keys` 935 = sent rows, server_error 49, rate_limited 2, lost 4, replayed 4. No double send. |
| Rate (mock provider `requests.arrived_at`) | Max in any 1 s window: sms 98, email 97. Limit 100. |
| Metrics (worker `:8082`) | `deliveries_total` sent 482/453. `provider_requests_total` rate_limited 2. |
| `/health` | 404. Only `/healthz` exists. |
| `/api/*` without token | 401. |

## 4. case.md requirements

| Area | Requirement | Status | Evidence |
|---|---|---|---|
| Flow 1 | Claude builds segment rule, UI shows count | PASS (API) / manual (UI) | R12. `frontend/src/screens/AudienceScreen.vue`. |
| Flow 2 | SMS and email stream to the screen | PASS (API) / manual (UI) | R12. `ContentScreen.spec.ts:21`. |
| Flow 3 | Human previews, edits, approves | PASS (API) / manual (UI) | R12. `ApproveScreen.spec.ts:20`. |
| Flow 4 | Async queue to mock provider | PASS | R12. `backend/internal/delivery/worker.go`. |
| Flow 5 | Live dashboard | PASS (API, SSE) / manual (UI) | R12. `LiveScreen.spec.ts:23`. |
| Audience | LLM output never runs as SQL | PASS | `segment/compile_test.go:105`, R12 injection case. |
| Audience | No send without opt-in on that channel | PASS | `tests/integration/audience_test.go:226`, `worker_test.go:482` (R2). |
| Content | SMS ≤ 160, subject ≤ 80 | PARTIAL | `content/validate_test.go:332` (SMS with name budget; subject 80/81 without `{{first_name}}`). Approval: SMS only, `tests/integration/approve_test.go:200`. |
| Content | `{{first_name}}` | PASS | `delivery/render_test.go`, R12 content. |
| Delivery | Async queue | PASS | R12. |
| Delivery | ≤ 100/s per channel | PASS | R12 (98/97). `tests/integration/mockprovider_test.go:444`. `delivery/limiter.go:12`. |
| Delivery | Idempotency | PASS | R12 `unique_keys` = sent. `worker_test.go:366`. |
| Delivery | Retry strategy | PASS | R12 (49×5xx, 2×429, 4 lost recovered). `delivery/schedule_test.go:41`, `provider/client_test.go:117`. |
| Tracking | Live dashboard | PASS (API) / manual (UI) | R12. |
| Tracking | `/metrics` and `/health` | PARTIAL | `/metrics` 200 on api and worker. `/health` 404. `backend/internal/httpapi/router.go:52`. |
| AI | Structured JSON + schema/limit check in backend | PASS | `segment/validate_test.go:13`, `segment/schema_test.go`, `content/validate_test.go`. |
| AI | Tests without real key, mock LLM | PASS | R2 without key. |
| Infra | Key from `.env` `ANTHROPIC_API_KEY`, `.env.example` | PASS | `backend/internal/platform/config.go:33`, `docker-compose.yml:66-68`, `.env.example:3`. |
| Infra | Seed, a few thousand users, realistic | PASS | 5000 users (R1). `cmd/seed/generate_test.go`. |
| Infra | Mock provider with 5xx, delay, 429 | PASS | R12 stats. `mockprovider/fault_test.go`. |
| Tech | Vue, Go | PASS | `frontend/`, `backend/`. |
| Deliver | `docker compose up` single command | PASS | R1. |
| Deliver | `make test` | PASS | R2. |
| Deliver | README: setup + short architecture | FAIL | `README.md:5` "Status: skeleton". No architecture section (`grep` for "Architecture" in `README.md`: 0 hits). |
| Deliver | README states cut scope | PARTIAL | "Known limitations" exists. Bonus items (scheduled send, A/B, user language) are not listed as not done. |
| Deliver | `DECISIONS.md` | PASS | Present. |
| Deliver | `ai-sessions/` cleaned of keys and personal info | PARTIAL | No keys (C10). Local home paths remain (C10). |
| Bonus | Scheduled send / A/B / language | Not done | No code found. |
| Bonus | CI pipeline | PASS | `.github/workflows/test.yml` (lint, test, vuln, secrets, audit). |

## 5. Invariant test coverage

Method: subagent sweep of all `*_test.go` and `*.spec.ts`, then spot-check of 3 claims by direct read (`worker_test.go:520-560`, `content/validate_test.go:367-372`, `tests/integration/approve_test.go` for subject). All tests ran green in R2/R3.

TESTED (40): LLM-not-SQL, empty rule, channel empty/all empty, consent filter + send-time recheck, `lease_version` increments, fenced updates, lost lease (no counter/status change), `deliveries_total` vs `provider_requests_total`, `GROUP BY status`, idempotency key, dedupe per channel, 95/s burst 1, advisory lock, claim on other connection, claim error stop, approved-only claim, `deadline_at`, 429 channel pause, `Retry-After` forms, 4xx permanent + replay 200, `stop_reason`, no repair on 429/529, max 2 repairs, rule text from tree, approval tx + 409 rollback, double approve (sequential), immutable content, content query guard, NULL contact skip, Europe/Istanbul, bearer auth, dev-token warning, preview codes only, rate ≤ 100 at arrival, rune counting, thinking blocks, human vs LLM percentage, fact-check table, audience PG tests.

| # | Invariant | Status | Gap |
|---|---|---|---|
| I-26 | `ANTHROPIC_MODEL` allowlist fails at startup | PARTIAL | `llm/model_test.go:5` tests `CheckModel`. No test proves the binary exits (`cmd/api/main.go:51`). |
| I-27 | Subject 80 runes at generation | PARTIAL | `content/validate_test.go:367-372` uses a subject without `{{first_name}}`. Name budget on subject untested. |
| I-28 | Length at approval, longest `first_name` | PARTIAL | `tests/integration/approve_test.go:200` is SMS only. No subject case. |
| I-37 | Mock LLM visible: UI banner + `/readyz` | PARTIAL | `/readyz` tested (`httpapi/segments_test.go:291`). Banner `frontend/src/App.vue:29` has no spec. |
| I-35 | Migration on main never changes | NO TEST | Process rule. No CI guard. |
| T6 | SSE through Vite dev proxy | NO TEST | No automated test. Live curl through `:15173` passed in R12. |

## 6. Gaps by case weight, with proposed fixes

Proposals only. None applied. Items that touch a D-xx need the owner.

### LLM integration (25%)

1. **refused / needs_review / 504 not reachable in the running stack.** The mock LLM has no path to these states (`backend/internal/llm/mock.go:37`). A reviewer cannot see them without a real key.
   Fix: add a seeded mock trigger (for example a brief marker) in `llm.Mock` only. Touches D-09. Owner decision.
2. **`make test-api` NOT VERIFIED in this session.** Needs a key.
   Fix: owner runs `make test-api` once before delivery.
3. **I-27, I-28 subject name budget.**
   Fix: add table rows with `{{first_name}}` in the subject to `content/validate_test.go`. Add a subject case next to `tests/integration/approve_test.go:200`.
4. **I-26 startup failure.**
   Fix: move the check into a testable `run()` in `cmd/api`, or add a test that runs the built binary with a bad model and expects a non-zero exit.

### Architecture and decisions (20%)

5. **README stale and missing the architecture summary (FAIL).** `README.md:5`.
   Fix: remove the skeleton line. Add a short architecture section (services, data flow, queue, links to D-xx). Add the not-done list (scheduled send, A/B, user language).
6. **`/health` missing.** `backend/internal/httpapi/router.go:52`.
   Fix: add `GET /health` as an alias of `/healthz`, or record the name choice in DECISIONS.md and README. Owner decision.
7. **I-35 no migration guard.**
   Fix: CI step that fails when a file under `backend/db/migrations/` that exists on `origin/main` changes.

### Backend reliability (20%)

8. **No automated parallel double-approve or two-tab test.** Live check passed (R12). Tests are sequential in one tx.
   Fix: integration test with N goroutines on separate pool connections calling `Approve` with the same version. Assert 1 success, 1 approval row, row count unchanged. Same for `EditContent`. Add it to `make test-race`.
9. **`-race` not in `make test`, 3 of 11 packages.**
   Fix: either run `test-race` in CI (`.github/workflows/test.yml`), or state in README that `make test` has no race detector. Consider adding `internal/campaign` and `internal/provider` to the race target.

### Frontend (20%)

10. **No e2e test. `BriefScreen`, `AudienceScreen`, `App.vue` banner have no spec.**
    Fix: Vitest specs for `BriefScreen` (refused, needs_review, `llm_timeout`), `AudienceScreen` (count, warnings, `invalid_rule`), `App.vue` (mock banner). A Playwright e2e is a new dependency: owner decision.

### Test and code quality (15%)

11. **Local home paths in `ai-sessions/`** (C10). Low risk.
    Fix: owner decides. `ai-sessions/` is raw export and off-limits for agents. A redaction needs a new export or an owner edit.

## 7. Manual checks for the owner (browser, no e2e)

Run on `http://localhost:5173` with the mock LLM unless stated.

1. Mock LLM banner shows at the top (`App.vue:29`).
2. Brief screen: enter the case brief. Rule text and audience count show. Counts match `POST /api/segments/preview` (expected 482 SMS / 453 email on a fresh seed of the same day).
3. Audience: a rule that empties one channel shows the `channel_empty` warning text. A rule that empties both blocks the next step.
4. Content: SMS and email fields fill while the stream runs. Length counters and SMS encoding show.
5. Edit: change the percentage in the SMS. A warning shows (not a block). Remove `{{first_name}}` and add `{{foo}}`. A block shows.
6. Edit text with `<b>x</b>`. It shows as text, not HTML.
7. Two tabs: open the same campaign in two tabs. Save in tab 1, then save in tab 2. Tab 2 shows the version conflict text.
8. Approve: the screen shows counts. Approve once. Double-click does not create a second approval.
9. Count mismatch: change the seed data between preview and approve (or use a second tab to approve first). The screen shows the real counts and asks again.
10. Live dashboard: counts move every second until all rows are final. Progress reaches 100 %. The status pill is not green when rows failed.
11. Cancel during a send: confirm dialog, then remaining rows become cancelled.
12. Stop the api container during the live view. The "reconnecting" notice shows. Start it again. The view recovers.
13. With a real key (`.env`): a refusing brief shows the refused text; a brief that cannot match the schema ends in needs_review; a slow model shows the timeout text.
