# Requirements audit 2

- Date: 2026-11-30. Commit: `bcb3239` (main, after the diagram commit).
- Mode: report only. No code was changed. Not committed.
- Evidence: a command run or a test passed in this session, or file:line. Docs are not evidence.
- Status: PASS / PARTIAL / FAIL / NOT VERIFIED.
- Audit 1 is `docs/requirements-audit-1.md` (the owner renamed it after this audit ran; the run used the old name `docs/requirements-audit.md`).
- CI result of the last push: the owner did not fill the placeholder. CI is NOT VERIFIED.

## 1. Run log

Fresh clone of `main` in a scratch folder. Compose project `scc-audit2`. No `.env`. A port override file moved the host ports to 28080, 28082, 25173 (no other change). The owner's stack was not touched. No `-v` was used. The volume `scc-audit2_db-data` stays.

| # | Command | Result |
|---|---|---|
| R1 | `docker compose up --build -d`, then wait for `/readyz` | Exit 0. Ready after 60 s. `/readyz` = `{"mock_llm":true,"status":"ok"}`. Layers were cached, so this is not a cold-cache time. |
| R2 | `make test` | Exit 0 (72 s). 11 Go packages `ok`, incl. `tests/integration` (25.9 s). Vitest: 16 files, 166 tests passed. |
| R3 | `make test-race` | Exit 0 (90 s). `internal/delivery`, `internal/httpapi`, `tests/integration` `ok`. |
| R4 | `make lint` | Exit 0 (214 s). golangci-lint `0 issues.` vue-tsc and vite build pass. |
| R5 | `make vuln` | Exit 0. "affected by 0 vulnerabilities". 1 in an imported package, not called. |
| R6 | `make audit` | Exit 0. 5 moderate. No high or critical. |
| R7 | `make measure` | Exit 0. Pool 32: 29.7 req/s, max 32 in 1 s. Pool 128: 93.0 req/s, max 97 in 1 s. |
| R8 | `make generate` | Exit 0. `git status --porcelain` of the clone is empty after it. |
| R9 | `make migrate` | Exit 0. "no migrations to run. current version: 20261201110000". |
| R10 | `make secrets` | Exit 0. 58 commits scanned. "no leaks found". |
| R11 | `make down` | Exit 0. Stack stopped, no `-v`. |
| R12 | Live API flow (section 3) | See section 3. |
| R13 | SSE and a POST through the Vite proxy (`:25173`) | `/api/campaigns/1/stream`: `event: stats` at 41, 41, 42, 43, 44 s. One event each second, no buffering. `/readyz` via proxy OK. `POST /api/segments/generate` via proxy: 200. |
| — | `make test-api` | Not run. Needs a key. Spends tokens. Owner runs it. |
| — | `make up` | Not run as written. It is `docker compose up --build` (`Makefile:15`). R1 used the same command with `-d`. |
| — | CI | NOT VERIFIED. No result given. |

Notes:
- R2 to R4 ran while the live flow ran on the same Docker host. The R12 rate numbers can include load noise. They stay below the limit.
- The fresh clone has no `ai-sessions/13c`, `13d`. See gap N1.

## 2. Checklist

| # | Item | Status | Evidence | Gap |
|---|---|---|---|---|
| C1 | Clean `docker compose up`, no `.env`, mock LLM | PASS | R1. `/readyz` `mock_llm: true`. | Cold-cache time not measured. README says about 3 min (`README.md:117`). I measured 60 s with warm layers. |
| C2 | `make test`, `make test-race`, `make lint` pass. No key | PASS | R2, R3, R4. | — |
| C3 | Every README and CLAUDE.md command runs as written | PARTIAL | `test`, `test-race`, `lint`, `vuln`, `audit`, `measure`, `generate`, `migrate`, `secrets`, `down`: R2–R11. | `make test-api` NOT VERIFIED. `make up` not run as written. |
| C4 | README setup + short architecture. DECISIONS has alternatives and reasons. `.env.example`, `ai-sessions/` exist | PARTIAL | `README.md:10` Architecture, `:113` Setup. `DECISIONS.md` D-01…D-15, each with Options and Why (`DECISIONS.md:12-60`). `.env.example` tracked. 17 session files in `ai-sessions/` on main. | Stale doc refs (N2). `ai-sessions/` on main lacks `13c`, `13d` (N1). |
| C5 | Each case.md requirement met | PASS | Section 4. | — |
| C6 | Bonus: scheduled send, A/B, language, CI, with mock LLM | PARTIAL | Section 5. Scheduled, A/B, language: PASS live. CI file exists. | CI result NOT VERIFIED. |
| C7 | Concurrency: parallel approve, two tabs, stale lease | PASS | Live R12: 5 parallel approves → 1×200, 4×409; 2 parallel PUT → 200 + 409. Tests: `tests/integration/concurrent_test.go:101` (8 goroutines, real pool, 1 winner), `:130` (approve vs edit, 10 rounds). Stale lease: `worker_test.go:536`, `fenced_test.go:61`. All in R2 and R3. | — |
| C8 | Error states in UI and API: needs_review, 409, 504, refused, provider failures | PARTIAL | API live with mock markers (section 3). UI specs: `BriefScreen.spec.ts:32,44` (refusal, technical detail), `ContentScreen.spec.ts`, `ApproveScreen.spec.ts`, `LiveScreen.spec.ts` (R2). Provider faults: R12 stats. | No browser run. UI rendering of each state is a manual check (section 8). |
| C9 | Full UI flow through the Vite proxy | NOT VERIFIED | API flow through the proxy: R13. Unit specs for each screen pass (R2). | No browser, no e2e. Manual checks M1–M14. |
| C10 | Each CLAUDE.md invariant has a test | PARTIAL | Section 6: about 36 TESTED (subagent list), 6 PARTIAL, 5 NO TEST. | See section 6. |
| C11 | Secret and personal data scan incl. `ai-sessions/` | PARTIAL | R10 (history, 0 findings). Pattern scan below. | 4 low findings. |
| C12 | Docs match code | PARTIAL | See N2, N3. No "Proposed" status. No "owner adds" text. `grep` for planned, TODO, skeleton: only historical text in `ai-sessions/README.md` and `DECISIONS.md:713` (a past event). | Stale refs N2. |

### C11 detail (file:line only, no values)

- Key shapes (`sk-ant-` with 20+ chars, `ghp_`, `github_pat_`, `AKIA`, `xox`): 0 hits.
- Short `sk-ant-` placeholders (not keys): `ai-sessions/03-skeleton.txt:1651`, `:1815`, `:2014`, `ai-sessions/10a-requirements-audit.txt:80`, `docs/requirements-audit.md:49`.
- Home path `/Users/<name>`: `ai-sessions/10a-requirements-audit.txt:145`, `ai-sessions/10c-code-quality-review.txt:361`, `ai-sessions/11-readme-and-docs.txt:747`. Audit 1 found 194 lines. 3 remain.
- E-mail addresses outside `example.com`: `ai-sessions/02-claude-md-and-structure.txt:1720` (domain of the model vendor, not a person), `ai-sessions/06-content.txt:3432`, `:3435`, `:3989` (domain `ornek.com`, a sample domain in model output). No personal address found.
- The GitHub handle of the owner is in the Go module path: `backend/go.mod:1` and in Go import lines of many `*.go` files. It is a public handle. Owner decides.
- `.env` exists locally. It is ignored (`git check-ignore`). It is not tracked. I did not read it.

## 3. Live flow (R12, mock LLM, case brief, `scc-audit2`)

| Step | Result |
|---|---|
| `POST /api/segments/generate` | `abandoned_cart 30` + `city_in istanbul`. Rule text from the tree. |
| `POST /api/segments/preview` | sms 482, email 453, no warnings. |
| Empty rule / empty brief | 422 `invalid_rule` / 400 `bad_request`. |
| Injection city `x'; DROP TABLE users;--` | 422 `unknown city`. |
| `[[mock:segment-refused]]` | 422 `refused` with reason. |
| `[[mock:segment-needs-review]]` | 422 `needs_review` with errors and `last_output`. |
| `[[mock:segment-timeout]]` | 504 `llm_timeout`. |
| `[[mock:content-refused]]` | Stream: `attempt`, `refused`. Campaign stays `draft`. |
| `[[mock:content-needs-review]]` | Stream: 3 `attempt`, 2 `issues`, `needs_review`. Campaign status `needs_review`, 6 issues. |
| `[[mock:content-timeout]]` | Stream: `attempt`, `error`. Campaign stays `draft`. |
| Content stream (no A/B) | 1 `attempt`, 49 `field`, 1 `done`. 2 sets (tr, en). Issues empty. |
| Two tabs (parallel PUT, same version) | 200 + 409. |
| Wrong expected count | 409 `count_mismatch` (`actual_sms 482`, `actual_email 453`). |
| 5 parallel approves | 1×200, 4×409 `version_conflict`. 1 row in `approvals`. |
| Edit after approval | 409 `not_editable`. |
| Delivery, campaign 1 | 935 sent, 0 failed. Max attempts 3. |
| Mock provider stats | received 990, `unique_keys` 935, server_error 49, rate_limited 2, lost 4, replayed 4. |
| Rate (`requests.arrived_at`, all campaigns, 1 s buckets) | Max sms 97, email 98. Limit 100. |
| A/B campaign 5 | Settings `ab_enabled` → 4 sets (a/b × tr/en), 93 `field` events. Approve: variant a 257/237, b 225/216 (sms/email). Languages: en 78/77, tr 404/376. |
| Scheduled send, campaign 5 | `scheduled_local` 19:14 Istanbul → `scheduled_at` 16:14:00Z. Snapshot before: 935 `pending`, 0 sent. First `sent_at` 16:14:00.34Z. Final: 935 sent. 1003 provider requests, 935 unique keys. |
| Bad schedule | Past: 422 `invalid_schedule`. 2030: 422 `invalid_schedule`. `"tomorrow"`: 400 `bad_schedule`. |
| `/health`, `/healthz`, `/metrics` | 200, 200, 200. |
| `/api/*` without token | 401. |
| Worker metrics | `deliveries_total` and `provider_requests_total` present, no `campaign_id` label. |

## 4. case.md requirements

| Area | Requirement | Status | Evidence |
|---|---|---|---|
| Flow | Rule from brief, count shown | PASS (API) | Section 3. UI: manual M1–M3. |
| Flow | SMS and email stream | PASS (API) | Section 3. R13. UI: manual M4. |
| Flow | Human previews, edits, approves | PASS (API) | Section 3. Specs in R2. UI: manual M5–M9. |
| Flow | Async queue to mock provider | PASS | Section 3 (935 sent each). |
| Flow | Live dashboard | PASS (API, SSE through proxy) | R13. UI: manual M10–M12. |
| Audience | LLM output never SQL | PASS | `segment/compile_test.go:105`. Injection case in section 3. |
| Audience | No send without opt-in on the channel | PASS | `tests/integration/fenced_test.go:300`, `audience_test.go:242`. R2. |
| Content | SMS ≤ 160, subject ≤ 80 | PARTIAL | `content/validate_test.go:332`, `approve_test.go:200` (SMS only). Subject with `{{first_name}}` not tested. |
| Content | `{{first_name}}` | PASS | Section 3 content. `delivery/render_test.go`. |
| Delivery | ≤ 100/s per channel | PASS | Section 3 (97/98). R7 (max 97). `worker_test.go:517`, `mockprovider_test.go:444`. |
| Delivery | Idempotency | PASS | Section 3 (`unique_keys` 935 = sent). `worker_test.go:382`. |
| Delivery | Retry strategy | PASS | Section 3 (49×5xx, 2×429, 4 lost, all recovered). `delivery/schedule_test.go`, `provider/client_test.go:117`. |
| Tracking | Dashboard | PASS (API) | Section 3, R13. |
| Tracking | `/metrics`, `/health` | PASS | Section 3. `backend/internal/httpapi/router.go:53`. |
| AI | JSON + schema and limit check | PASS | `segment/schema_test.go:14`, `content/generate_test.go:273`. |
| AI | Tests without a key | PASS | R2 (no key in the shell). |
| Infra | `.env` key, `.env.example` | PASS | `.env.example` tracked. `docker-compose.yml:66-68`. |
| Infra | Seed, a few thousand users | PASS | 5000 users (preview counts match the seed). |
| Infra | Mock provider: 5xx, delay, 429 | PASS | Section 3 stats. |
| Tech | Vue, Go | PASS | `frontend/`, `backend/`. |
| Deliver | `docker compose up` | PASS | R1. |
| Deliver | `make test` | PASS | R2. |
| Deliver | README setup + architecture | PASS | `README.md:10-111` (table, 2 Mermaid diagrams, data flow), `:113` Setup. |
| Deliver | README states skipped scope | PASS | `README.md:243` Skipped scope, `:259` Known limitations. |
| Deliver | `DECISIONS.md` | PASS | D-01…D-15 and Verification log (`DECISIONS.md:908`). |
| Deliver | `ai-sessions/` clean | PARTIAL | C11. On main: `13c`, `13d` missing (N1). |

## 5. Bonus items (mock LLM, end to end through the API)

| Item | Status | Evidence |
|---|---|---|
| Scheduled send (D-13) | PASS | Section 3. Pending until 16:14:00Z, sent from 16:14:00.34Z. Tests: `campaign/schedule_test.go:47`, `tests/integration/schedule_test.go:42`. |
| A/B (D-14) | PASS | Section 3 (split 257/225). `tests/integration/variant_test.go:91`. |
| Language (D-15) | PASS | Section 3 (en 78/77, tr 404/376). `worker_variant_test.go:69`. |
| CI | NOT VERIFIED | `.github/workflows/test.yml` has `test` and `race` jobs. All make targets pass locally (R2–R10). No CI run result given. |

## 6. Invariant test coverage

Method: a subagent read the test bodies. I ran all tests green in R2 and R3. 3 claims are marked "name only" by the subagent (not opened). I did not re-open them.

TESTED (36): LLM-not-SQL; empty rule and channel warnings; consent filter and send-time recheck; `lease_version` on claim, reaper, shutdown release and 429 requeue (`fenced_test.go:54,206,267,334`); fenced updates (`fenced_test.go:61`); lost lease (`worker_test.go:536`); outcome vs request counters; idempotency key; dedupe per channel; limiter; advisory lock and claim rules (`claim_test.go`); `deadline_at`; 429 pause and `Retry-After`; permanent 4xx and replay; `stop_reason` and repair limit (`content/generate_test.go:190`); approval rollback (`approve_test.go:154`); frozen content; version guard; parallel approve (`concurrent_test.go:101`); two tabs (`:130`); NULL contact skip; Europe/Istanbul; `scheduled_local`; mock banner (`App.spec.ts:19`) and `/readyz`; bearer auth; dev-token warning; preview codes; A/B split; per-language text; no `campaign_id` label (`metrics_test.go:37`); forbidden schema keywords (`schema_test.go:14`); runes and GSM-7 (`smsenc_test.go:8`); thinking blocks; percentage warning vs block; seeded mock faults.

| # | Invariant | Status | Gap |
|---|---|---|---|
| I-1 | `ANTHROPIC_MODEL` allowlist fails at startup | PARTIAL | `llm/model_test.go:5` tests `CheckModel`. No test shows the binary exits (`cmd/api/main.go:51`). |
| I-2 | SMS 160 / subject 80 at generation | PARTIAL | `content/validate_test.go:332`. No subject case with `{{first_name}}` and a name budget. |
| I-3 | Length at approval with longest `first_name` | PARTIAL | `approve_test.go:200` is SMS only. No subject case. |
| I-4 | Rule text from the tree | PARTIAL | `segment/text_test.go:5,34`. Subagent did not open the bodies. |
| I-5 | Dashboard counts from `GROUP BY status` | PARTIAL | `rows_test.go:220` (name only). The live snapshot in section 3 matches the DB counts. |
| I-6 | Migration on main never changes | NO TEST | CI step only (`.github/workflows/test.yml:26-48`). It runs on push and PR. Not run in this session. |
| I-7 | Compose binds the API to `127.0.0.1` | NO TEST | File only: `docker-compose.yml` api `ports`. R1 `docker compose ps` showed `127.0.0.1:28080`, but that came from my override. |
| I-8 | `Fragment{` literal only in `Compile` and `All` | NO TEST | No lint rule. Test files build the literal (`delivery/audience_unit_test.go:13,64`). |
| I-9 | No `WriteTimeout` on the SSE route | NO TEST | Comment at `cmd/api/main.go:111`. R13 shows a 4 s stream works. A long-run stream was not tested. |
| I-10 | No scheduler loop | NO TEST | Absence. Not testable. |
| T-1 | SSE through the Vite proxy | PARTIAL | No automated test. R13 manual curl: 1 event per second. Browser not tested. |

## 7. Audit 1 gaps

| # | Audit 1 gap | Status now | Evidence or reason |
|---|---|---|---|
| 1 | refused, needs_review, 504 not reachable with the mock | CLOSED | Mock markers. Section 3 shows all 6 states. `README.md:154`. `backend/internal/llm/mock_triggers.go`. |
| 2 | `make test-api` not verified | STILL OPEN | Needs a key. The owner runs it. CLAUDE.md says last pass 2026-11-29. I did not verify it. |
| 3 | Subject name budget tests (I-27, I-28) | STILL OPEN | See I-2, I-3. No new test. |
| 4 | Startup failure of a bad model (I-26) | STILL OPEN | See I-1. |
| 5 | README stale, no architecture (FAIL) | CLOSED | `README.md:10-111`, `:243`. No "skeleton". Bonus items listed. |
| 6 | `/health` missing | CLOSED | `router.go:53`. `curl` 200 (section 3). README `:121` documents the alias. |
| 7 | No migration guard | CLOSED (code), NOT VERIFIED (run) | `.github/workflows/test.yml:26-48`. CI result unknown. |
| 8 | No parallel approve and two-tab test | CLOSED | `concurrent_test.go:101,130`. Pass in R2 and R3. Live in section 3. |
| 9 | `-race` not in CI, 3 of 11 packages | PARTIAL | `race` job in `test.yml` (not run here). `make test-race` still covers 3 packages. `internal/campaign` and `internal/provider` are not in it. |
| 10 | No spec for Brief, Audience, banner. No e2e | PARTIAL | `BriefScreen.spec.ts`, `AudienceScreen.spec.ts`, `App.spec.ts:19` now exist (R2: 166 tests). No e2e. A Playwright e2e needs a new dependency: owner decision. |
| 11 | Home paths in `ai-sessions/` | PARTIAL | 194 lines → 3 lines (C11). The 3 lines remain. |
| — | C8 (UI flow not verified) | STILL OPEN | No browser run. Manual checks below. |
| — | C2 (`make test` has no `-race`) | STILL OPEN, by design | `make test-race` is separate (CLAUDE.md). |

## 8. Gaps by case weight, with proposed fixes

Proposals only. None applied. A change to a D-xx needs the owner.

### LLM integration (25%)

1. **`make test-api` not verified.** Fix: the owner runs it before delivery and records the date.
2. **Subject budget untested (I-2, I-3).** Fix: add table rows with `{{first_name}}` in the subject to `content/validate_test.go`. Add a subject case next to `approve_test.go:200`.
3. **Startup exit on a bad model (I-1).** Fix: move the check into a testable `run()` in `cmd/api`, or run the built binary in a test with a bad value.
4. **Rule text test bodies (I-4).** Fix: read `segment/text_test.go` and add a case that proves the text does not use LLM output.

### Architecture and decisions (20%)

5. **N1: CLOSED after the audit clone.** The clone (`bcb3239`) had a stray root file and lacked the session exports. Commit `2003ef3` (later, `git ls-files`) tracks `ai-sessions/13c`, `13d`. Not re-cloned. Original finding: `13c-campaign-list.txt` is tracked at the repo root on main. The same file, `13d-ui-ux-improvement.txt` and a change in `ai-sessions/README.md` are not committed. A fresh clone lacks them. Fix: owner commits `ai-sessions/13c`, `13d`, the README change, and the removal of the root file.
6. **N2: stale doc references.** `README.md:280` names `docs/requirement-audit.md` (the file is `requirements-audit.md`). `README.md:281` and `CLAUDE.md:3` say "D-01 … D-12". The last decision is D-15. Fix: correct the 3 lines.
7. **N3: README first-run time.** `README.md:117` says about 3 min. I measured 60 s with warm layers. Cold time not measured. Fix: owner measures once on a clean Docker cache, or keeps the text.
8. **I-6 migration guard** runs only in CI. Fix: none needed if CI is green.
9. **I-8 `Fragment{` literal.** Fix: add a `forbidigo` or `depguard` rule in `backend/.golangci.yml` with an exception for test files. Needs owner approval (lint config).

### Backend reliability (20%)

10. **I-9 SSE `WriteTimeout`.** Fix: a test that starts the server with the real `http.Server` config and holds a stream longer than a default timeout, or a unit check of the server struct.
11. **Race coverage.** Fix: add `internal/campaign` and `internal/provider` to the `test-race` target.
12. **I-7 loopback bind.** Fix: a CI check that greps `docker-compose.yml` for `127.0.0.1:` on the three published ports.

### Frontend (20%)

13. **No browser run in this audit (C9), no e2e.** Fix: owner runs the manual checks below. An e2e test needs a new dependency: owner decision.
14. **I-T1 SSE through the proxy** has no automated test. Fix: a script test in CI that starts the stack and reads 3 events from `:5173/api/campaigns/{id}/stream`.

### Test and code quality (15%)

15. **CI result unknown.** Fix: owner reports the result of the last push.
16. **Home paths in `ai-sessions/` (3 lines)** and the owner handle in `backend/go.mod:1`. Fix: owner decides. `ai-sessions/` is raw export.

## 9. Manual checks for the owner (browser, no e2e)

Run on `http://localhost:5173` with the mock LLM.

- M1. The MOCK LLM badge shows in the app bar.
- M2. Brief screen: enter the case brief. Rule text and count show (expect 482 SMS / 453 email on a fresh seed).
- M3. A rule that empties one channel shows the warning. A rule that empties both blocks the next step.
- M4. Content: the fields fill while the stream runs. Length counters and SMS encoding show.
- M5. Edit: change the percentage. A warning shows. Add `{{foo}}`. A block shows.
- M6. Type `<b>x</b>` in the text. It shows as text.
- M7. Two tabs: save in tab 1, then tab 2. Tab 2 shows the conflict text.
- M8. Approve once. A double click makes no second approval.
- M9. Count mismatch: approve in tab 1, then approve in tab 2. Tab 2 shows the real counts.
- M10. Live dashboard: counts move each second until all rows are final.
- M11. Cancel during a send. Rows become cancelled.
- M12. Stop the api during the live view. The reconnect notice shows. Start it. The view recovers.
- M13. Campaign list (`#/campaigns`): rows and status pills. Open a draft, a needs_review, an approved and a scheduled campaign.
- M14. Reload on every route: `#/`, `#/audience`, `#/campaigns`, `#/c/{id}`, `#/c/{id}/approve`, `#/c/{id}/live`. The draft and the screen come back.
- M15. Scheduled send: pick a time 2 min ahead. The live screen shows pending. Rows send at the time. A past time and a time over 30 days show an error.
- M16. A/B: turn A/B on. The content screen shows 4 sets (a/b × tr/en). Approve shows the split. The live screen shows the variant counts.
- M17. Languages: both `tr` and `en` texts exist. The approve screen shows the language counts. Remove `{{first_name}}` or the percentage in the `en` text and check the warning.
- M18. Mock markers in the UI: add `[[mock:segment-refused]]`, `[[mock:segment-needs-review]]`, `[[mock:segment-timeout]]`, `[[mock:content-refused]]`, `[[mock:content-needs-review]]`, `[[mock:content-timeout]]` to the brief. Each shows its own message.
- M19. With a real key (`.env`): a refusing brief, a slow model, an invalid schema output.

## 10. Follow-up (2026-12-01)

Fixes after the audit, on the owner's request. Code commit: `6675920`. This audit is the second commit.

Checks after the fixes, on the working tree with the fixes, no key (owner's compose project):

| Command | Result |
|---|---|
| `make test` | Exit 0. 12 Go packages `ok` (new: `cmd/api`), `tests/integration` 26.1 s. Vitest: 16 files, 166 tests. |
| `make test-race` | Exit 0. `internal/delivery`, `internal/httpapi`, `tests/integration` `ok`. |
| `make lint` | Exit 0. golangci-lint `0 issues.` vue-tsc and vite build pass. |
| Mutation check (not committed) | The unit test fails when `validate.go:326` uses the SMS budget for the subject. The startup test fails when `CheckModel` is skipped in `run()`. Both files were restored. |
| `security-reviewer` on the diff | BLOCK 0, WARN 0, INFO 2 (README does not list audit 2; the reviewer did not run the tests). |

| # | Item | Status | Commit and evidence |
|---|---|---|---|
| F1 | Subject with `{{first_name}}` against the longest-name budget at generation (I-2, audit 1 gap 3) | CLOSED | `6675920`. `content/validate_test.go` `TestValidateSubjectNameBudget` (80/81 runes, two names, both modes, SMS budget not counted). `tests/integration/campaign_test.go` `TestCampaignGenerateSubjectNameBudget` (29-rune name: 80 runes `draft`, 81 runes `needs_review`). Pass in `make test`. |
| F2 | Same at approval (I-3) | CLOSED | `6675920`. `tests/integration/approve_test.go` `TestApproveBlocksSubjectWhenLongerNameJoined`: a 29-rune user joins after generation, approval returns `BlockedError` on `subject too_long`, no SMS issue, no state change. Pass in `make test`. |
| F3 | A model outside the allowlist stops the api at startup (I-1, audit 1 gap 4) | CLOSED | `6675920`. `cmd/api/main_test.go` `TestRunFailsOnModelOutsideAllowlist`. `run()` returns the `ANTHROPIC_MODEL ... not allowed` error before any database call. `main` exits 1 on a `run()` error (`cmd/api/main.go:36-39`). The test calls `run()`, not the binary. |
| F4 | `make test-api` (audit 1 gap 2, C3) | CLOSED, owner run | The owner ran `make test-api` on 2026-12-01. All pass, `calls=1` everywhere. The numbers are in the Verification log, row "12 text fields" (`DECISIONS.md:952`). I did not run it and I did not see the output. That row names the run date 2026-11-30. `CLAUDE.md:10` says last pass 2026-11-29. Both dates are older than the owner's date. The owner decides whether to align them. |
| F5 | README line 280 file name, "D-01 … D-12" (N2) | CLOSED | `6675920`. `README.md:280` names `docs/requirements-audit-1.md`. `README.md:281` and `CLAUDE.md:3` say "D-01 … D-15". |
| F6 | README first-run time (N3) | CLOSED | `6675920`. `README.md:119` says the 3 min is the owner's measurement. The audit measured 60 s with warm layers. |
| F7 | CI result (C6, item 15) | NOT VERIFIED, owner report | The owner reports: the `race` job failed on `migrate-test` and is fixed. Fix commit: not found in local history (`git log` at `c13f202` shows no commit for it; `docker-compose.yml`, `backend/Dockerfile.migrate`, `Makefile` and `.github/` are unchanged in the tree). The owner gives the hash. I did not see the CI run. The local `make test-race` passed in R3 and in this follow-up. The first CI failure did not appear locally. |
| N1 | Stray `13c` file and missing `13c`, `13d` in `ai-sessions/` | CLOSED | `2003ef3` (found after the audit clone). |
| — | Item 16, home paths | PARTIAL | Commit `c13f202` ("redacted local path from ai sessions") came after the audit scan. I did not re-scan. |

Not changed by the follow-up (still open): I-4 to I-10 and T-1 of section 6, no e2e (item 13), race coverage of 3 packages (item 11), the manual checks M1–M19 of section 9, the `Fragment{` rule (item 9), SSE `WriteTimeout` test (item 10).

Open points for the owner:
- `README.md` does not list `docs/requirements-audit-2.md`.
- `docs/requirements-audit-1.md` is a rename that is not committed yet (`git status`: ` D docs/requirements-audit.md`, `?? docs/requirements-audit-1.md`). `README.md:280` points to it. It must be committed with or before this audit.
