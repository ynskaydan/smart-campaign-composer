# ai-sessions

These are my raw Claude Code exports (`/export`). I only redacted personal
data: local paths and session IDs. Each redaction is marked `[redacted: ...]`.
I did not trim or edit anything else.

---

## 01-discovery-and-decisions.txt

In this session I wrote no code. I used Claude as a sparring partner for the
architecture. I asked for options, made the decisions myself, asked Claude to
attack them, and verified every claim I was not sure about. The output is
DECISIONS.md.

How it went:
  I asked Claude to list the ambiguities, the risks and 2–3 alternatives for the queue and the segment
  validation. 
- **I decided, then asked for criticism** I wrote my first
  decisions with a one-line reason each and asked Claude to criticize, not
  approve. It found real problems:
  - D-07 and D-08 contradicted each other. A duplicate rejected with a 4xx
    would show as a false failure.
  - My claim that a token bucket does not burst was wrong for a large burst
    size.
  - Holding the row lock during the HTTP call would exhaust the connection
    pool. This led to lease + reaper.
- **I did not accept claims without a source** 
  I asked Claude to check its claims against the live docs and the SDK source. The
  check showed that current models reject a forced tool_choice with a 400.
  Claude had missed this in its review. I switched to structured
  outputs.
- **Where I corrected Claude** 
  The revised retry policy still gave up after about 1 minute, so a 2-minute outage would fail
  messages. Lease + reaper had no fencing, so a stale worker could overwrite
  a newer status. Claude confirmed both and recorded them as its misses.
- **A gap found while applying a decision** 
  When Claude applied lease_version, it found that a reaper release did not change the
  version. I chose one rule for all cases: lease_version increments on every
  ownership change.


## 02-claude-md-and-structure.txt

I set up the context and guardrails for the agent before any code.

- **CLAUDE.md first draft.** Claude wrote it from DECISIONS.md. It guessed the
  folder layout because the structure was not decided yet. It marked the
  guesses clearly. It also opened a worktree for a simple doc task. I moved
  the work to main and set a rule: simple tasks run on main.
- **Guardrails.** settings.json (deny .env, rm -rf, git push), a gofmt + go vet
  hook, and a read-only security-reviewer subagent. Claude tested the hook
  and listed the limits of the deny rules.
- **The skipped step.** I noticed that the folder structure was never a
  decision. I gave my planned layout. Claude compared it with its guess and
  found 7 gaps: where sqlc output goes, what "pure" means when a package
  calls the LLM, a conflict between one shared LLMClient and consumer-defined
  interfaces, and more.
- **Approval transaction.** Claude gave 3 options. I chose B: campaign opens
  the transaction, delivery writes its own rows. One audience function serves
  both the preview count and the fan-out.
- Result: D-11 in DECISIONS.md, CLAUDE.md aligned with it.

## 03-skeleton.txt

I asked for a plan first. It had a conflict: "no commits" and a fresh clone
check. A clone only gets committed files, so the check would test the old
docs-only commit. I fixed the order: commit on a branch, then clone it. I also
asked to wire the Go tests to a separate test database now.

- Claude used the official generators (create-vue, go mod init, sqlc init,
  goose create) in pinned containers. It proposed a 14-day cooldown for npm
  packages. I accepted it and removed vite-plugin-vue-devtools.
- The rm -rf deny rule from session 02 blocked a command. Claude changed the
  command instead of working around the rule.
- I renamed web/ to frontend/ after I checked how other Go + Vue repos name
  it: backend/ pairs with frontend/.
- Claude committed without a security review. I added a rule: every code
  commit gets make test and the security-reviewer first.
- I tested the reviewer with 5 planted violations on a throwaway branch.
  It caught all 5. gitleaks missed a fake key with the wrong format and
  caught one with the real format. They cover different cases.
- The reviewer then found 4 warnings in the real diff. I marked 3 as true
  and fixed them. I marked 1 as a false positive (local-only default
  password) and changed the checklist so it does not flag it again.
- CI runs make test, govulncheck, gitleaks and npm audit. It is green.

## 04-schema-and-seed.txt

I asked for the schema first, before any migration or seed code. The plan
was strong, but it did not match two decisions.

- **The plan against DECISIONS.md.** The approvals table had one
  expected_count. D-06 says the count is per channel. The dedupe rule did not
  say which group the "lowest user_id" comes from. I made dedupe per channel:
  SMS groups by phone, email groups by email. One opt-out in a group blocks
  the send. The kept user is the lowest user_id that matches the segment and
  opted in. This went into D-07.
- **Migrations on main never change.** Claude planned to rewrite the
  placeholder migration. It was already on main and applied, so goose would
  not run it again on old volumes. I kept it and put the schema in a new file.
  This is now a CLAUDE.md rule.
- **Content after approval.** D-06 says approved content cannot change, but
  nothing enforced it. Every content update now needs the right status and
  version in its WHERE clause.
- **Seed stability.** Event times are relative to now. I kept a gap around
  the 30-day line (1-25 days and 35+ days), so counts do not move from one
  day to the next. A test checks the gap.
- **A false green.** The integration test skipped when the database URL was
  missing. A skip shows green in CI. I changed it to a failure and made each
  test roll back its rows.
- **Review round.** The reviewer gave 1 warning and 4 notes. The warning was
  a false positive: Claude proved with a verbose run that the test runs.
  From the notes, I tightened the phone rule to Turkish mobiles only, made
  email normalization independent of the database collation, and added an
  invariant that a NULL contact means no recipient. Two accepted trade-offs
  went into the README known limitations.
- Result: 6 tables, 5000 deterministic users, and tests for the generated
  columns. CI is green.

## 05-audience-segment.txt

The first Claude integration: brief in, validated rule and counts per
channel out.

- **Dependency policy.** D-01 pinned SDK v2.15.0, but it was 3 days old.
  I applied the same 14-day rule as npm and chose v2.9.0 after Claude
  checked that it has the same types.
- **Scope choices.** 4 predicates, AND only (the API rejects recursive
  schemas, and AND/OR adds grouping errors), and two endpoints now so the
  flow can be tested end to end. I asked for a contradiction check, a repair
  loop like D-05, and token auth now, because the generate endpoint calls
  the paid API.
- **A changed test.** A header test failed and Claude changed the test to
  match the SDK. I stopped it: find the cause first. The SDK behavior was
  right, but the check found something else: the SDK reads environment
  variables like `ANTHROPIC_BASE_URL` by default. A stray value would send
  the key to another host. The client now ignores them, with tests. The
  "find the cause first" rule is now in CLAUDE.md.
- **Live API check.** The real API accepted the key and the auth header.
  The schema check is still open because of billing.
- **Verification.** Mutation tests on the opt-out rule and on the SQL
  value check. Preview counts match a hand-written SQL count (482 / 453).
- **Lint and review.** golangci-lint found 6 issues: 3 real, 3 false
  positives. The quality review listed 16 items. I fixed 10, kept 5 with a
  reason, and moved warning texts to the frontend. The security reviewer
  found that the default token and an open port could spend a real key. I
  bound the API to localhost and added a startup warning.
- **Before closing.** I asked whether the step was complete. Claude listed
  what was still open: the live schema check and the frontend screen. Then
  I asked to shorten CLAUDE.md. Claude found a false line ("schema
  accepted") and proposed cuts for rules that tests already guard. I kept
  two rules that no test guards: rule text comes from the tree, and the
  frontend owns the warning texts.

## 06-content.txt

The second Claude integration: SMS and email content that streams per
field, with validation, repair and needs_review.

- **Scope choices.** Campaign row now, so needs_review is a real state and
  the D-06 version rule is tested from this step. At generation,
  {{first_name}} counts as the longest name in the audience: same data as
  approval, so the marketer is not surprised later. Own partial JSON
  parser, no new dependency. Backend only.
- **A design gap in the plan.** Issues were recomputed on read, but the
  validator has two modes. The same text blocks from the LLM and only warns
  from a human. A needs_review campaign could show no blocking issue. I
  added content_source to record who wrote the content last.
- **Brief cross-check.** Claude proposed: the discount must be one of the
  brief's percentages. I extended it: no percentage in the brief means no
  discount. Otherwise the LLM can invent a discount, and text and field
  agree, so the text check alone passes.
- **The rule from session 05 worked.** A test failed at the 2000-rune
  limit. Claude stated the cause first (the value was at the limit, not
  over it), then fixed the test.
- **Review round 1.** The reviewer found that an invented discount survives
  a human edit. I found the root: the marketer could not edit the discount
  field. The edit now includes it, out-of-range values block in both modes,
  and the database has a CHECK. URLs block from the LLM and warn from a
  human, because a marketer may add a real link.
- **Stopping the regex race.** Rounds 2-4 found more percentage and URL
  forms. I fixed a real bug, used one NFKC normalization step instead of
  more regex, fixed a regression and the "%30-50" range pattern. Then I
  closed the detection work. New findings go under one README line:
  detection is heuristic, and a human edit gets warnings, not blocks.
- **Mock and validator agree.** The mock read fewer brief formats than the
  validator. A reviewer with the mock would get needs_review every time.
  Both now use the same brief reader.

## 06b-corrections-on-decisions.txt

A docs-only session. I asked a separate Claude chat to review DECISIONS.md
and CLAUDE.md, and I studied the decisions there. That chat is listed under
`chat-session-with-claude.pdf` at the end of this file.

- **What the review found.** A doc line claimed a test confirmed the schema,
  but the test never ran against the live API. The "seed is static" reason
  for a rare false 409 was out of date. The docs named a Generator
  interface, but the code has Streamer and Completer. The fallback name
  "Müşterimiz" forces UCS-2. fetch-based SSE loses the automatic reconnect
  of EventSource, so the frontend must reconnect by hand.
- **One decision I kept.** content_source is per campaign, not per field. A
  save sends all fields, so the marketer owns all of them. I wrote the
  trade-off into D-05.
- **Claude Code checked the brief against the code.** My prompt said the
  UTF-16 count was planned. Claude found it was already built and tested,
  and asked before it wrote anything. It also asked which session builds
  the SSE reader. I removed session numbers from the docs and used step
  names instead, because numbers go stale.

## 06c-live-api-verification.txt

I ran make test-api with my own key. Both models passed: the
structured output schema and text_delta streaming are now verified. I
ran this session in parallel with 07, on a separate worktree.

## 07-approval-fan-out-and-delivery-worker.txt

I built the approval, fan-out, cancel and the delivery worker in two
phases.

My decisions:
- Lock loss: Claude found that a dropped lock connection can give two
  leaders and double the rate. I chose theclaim runs on the
  lock connection, with a pg_locks guard.
- I added three changes to the plan: a 500 ms wait when the queue is
  empty, a no_content block for a new draft, and the checkpoint.
- W2 (name check gap in approval): I did not accept REPEATABLE READ. I
  asked Claude to check the code first. No app code writes users or
  consents, so I kept it as a documented limitation with an upgrade path.
- Metrics: I restored the provider request counter. Requests and
  outcomes are different facts, and only outcomes need the fenced rule.
- I asked for a race detector run before the worker commit. It was clean.
- The 429 pause did not stop rows that were already claimed. I asked
  for a fix, because D-08 says the whole channel pauses.
- I skipped low-value review notes and kept the wall-clock bounds that
  had a large margin.

## 08-mockprovider-dashboard-sse.txt
  I built the mock provider and the backend SSE route for the dashboard.

My decisions:
- Throughput: I asked for two measurements, pool 32 and pool 128 at a
  1 s provider delay. The results confirm the rule
  sends/s ≈ min(95, pool / latency): 29.7/s and 91.4/s. The default
  stays 32, because real providers answer in 100–300 ms.
- Tests start the mock in process. This is a test-only exception to
  the D-11 import rule. App code never imports the mock.
- CI failure: make secrets found 5 matches in git history. I checked
each one myself: a placeholder in a comment, the local dev token and
go.sum hashes. No real secret. The fix is in the next commit.

## 09-build-frontend.txt

I built all screens of the campaign flow: brief, audience, content,
approve and the live dashboard. I asked for one checkpoint after the
approve screen, and for Playwright screenshots through the Vite proxy
against docker compose up. Claude looked at about 25 screenshots and
fixed what was broken.

My decisions:
- Security review, first part: 1 BLOCK, 6 WARN. I accepted the BLOCK:
  the frontend port was open to the LAN and could carry a real token in
  the bundle. Now it binds to 127.0.0.1 and uses the literal dev-token.
  I accepted WARN 3: a late page load could start a paid LLM call that
  nothing could stop. I skipped the warnings where the worst result is
  a 409 that the system already handles.
- I added vite build to make lint. vue-tsc had passed on a broken
  template.
- Dashboard review: 0 BLOCK, 6 WARN. I accepted three: a stream leak
  that could fill the 64-stream limit, an error hidden behind a
  "waiting for data" spinner, and a green "done" badge when rows had
  failed. I skipped the rest: our own API sends the data.
- I kept the Vite dev server, not a static build. Both streams pass
  through its proxy. A static build needs an nginx SSE config, which is
  a new risk.
- Docker broke on a full disk. I purged everything and asked Claude to
  report the next run as a fresh-start check. The stack came up from
  zero: migrate, seed, both databases, make test and make lint pass.
- The first build took 9.5 minutes. I asked Claude to find the cause.
  It found one clear win: goose compiled every database driver, and
  postgres only cuts that step from 139 s to 14 s. The other
  measurements were noisy, so I stopped the work and kept only the
  goose change.

What Claude caught: a template error that the type check missed, a
send rate of "807/s" after a cancel (the bulk cancel counted as sends),
and an old stream snapshot that hid a confirmed cancel.

What went wrong: I ran a requirements audit in a second session in the
same folder at the same time. One session found a stash that it did not
create. Lesson: one session per working tree, or a separate worktree and try to run long command byself, i may enter cycle that won't work. 

## 10a-requirements-audit.txt

I asked for a requirements audit. Report only, no fixes. The rule for
evidence: a command or test run in this session, or a file:line. Docs are not
evidence. The checklist was case.md plus the mail items that are not in the
repo. The output is docs/requirements-audit-1.md.

How it went:
- **A separate stack.** My own stack held ports 8080, 5173 and 8082. Claude
  ran the audit as a separate compose project (scc-audit) from a fresh clone
  of main, with only the host ports changed and no `-v`. The stack came up
  with no .env.
- **Invariants mapped to tests.** A subagent mapped each CLAUDE.md invariant
  to a test and an implementation line. Result: 40 tested, 4 partial, 2 with
  no test (the "migrations never change" rule and SSE through the Vite
  proxy). Claude spot-checked the lost-lease claim itself.
- **Live checks on the clean stack.** 5 parallel approves gave 1 x 200 and
  4 x 409, with one approval row. Two tabs editing gave 200 and 409. Delivery
  sent 935 of 935 rows with 935 unique keys, so nothing was sent twice. The
  mock provider injected 49 5xx, 2 429 and 4 lost responses, and all of them
  recovered. The highest arrival rate in any 1 s window was 98 for SMS and 97
  for email (limit 100).
- **Commands and scan.** make test, test-race, lint, vuln, audit, measure,
  generate, migrate and secrets all passed. gitleaks found nothing in the
  history or the working tree. A pattern check found my local home path in
  194 lines of ai-sessions/. Not run: make test-api (it needs a key and
  spends tokens).
- **Result.** 3 items PASS, 6 PARTIAL, and the browser flow NOT VERIFIED
  (the same flow through the API passes). The main gaps: README says
  "skeleton" and has no architecture summary or list of skipped scope; there
  is no /health route (only /healthz); the mock LLM cannot show refused,
  needs_review or 504; no test approves or edits one campaign at the same
  time; BriefScreen, AudienceScreen and the mock banner have no spec. The
  report also lists 13 manual browser checks for me.

## 10b-audit-gaps.txt

I used the audit from 10a to close three gaps and nothing else: a /health
alias, mock LLM triggers for refused, needs_review and the 504 timeout, and
tests that approve and edit the same campaign at the same time. I asked for
plan mode first. The README stayed for the next step.

My decisions:
- I approved six fixed markers in the brief, one per state and per call, for
  example `[[mock:segment-refused]]`. The markers are per call because the
  stored brief goes to the content call. A timeout returns at once. A
  needs-review marker runs the real repair loop. Only the mock reads them.
- The concurrency tests start 8 approves, then 10 rounds of 4 approvers and
  4 editors. They assert one winner, a conflict for the rest and a database
  state that matches the winner. They have no wall-clock bound.
- The reviewer gave 1 WARN: the new tests run `TRUNCATE ... CASCADE` on
  whatever TEST_DATABASE_URL points to. I accepted it. testURL now fails
  unless the database name ends in `_test`.
- I kept the D-09 bullet for the markers. 

What Claude said: it wrote the mock code before the tests, against the plan.
When I asked whether it had processed all of the audit, it answered no and
listed what stays open: the README, make test-api, two missing test groups,
a CI guard for migrations, `-race` in CI, three frontend specs, the home
paths in ai-sessions/ and the manual browser checks. It did not run the
stack, so the new states are not checked in the browser.

## 10c-code-quality-review.txt

I asked for a read-only code quality review of the whole repo. It found
no must-fix item, 11 should-fix items and some nits.

My decisions:
- I asked for four fixes first: the seed used its own transaction (a
  CLAUDE.md rule), the write after a send shared the send's timeout, an
  SQL helper took a plain string, and a button depended on a Turkish
  error text.
- I added the dead code and the mechanical duplication. Test and code
  quality is 15% of the score, and the tests make these changes safe.
- I did not accept every dead-code finding. Anthropic.baseURL stays:
  the D-01 security test reads it. For Decision.Deadline I asked Claude
  to check first. It stays: it is the only direct test of the D-08
  deadline rule.
- I did not split the large functions (handle, Approve, Validate). A
  late refactor of core paths adds risk.
- After the fixes, I asked for a second review of the diff only. It
  found one new issue that the cleanup made: an exported, mutable
  channel list. I asked to fix it and two small frontend nits.

## 11-readme-and-docs.txt

I asked for a README rewrite and a sweep of the "planned" lines in
DECISIONS.md. Plan mode, docs only.

My decisions:
- I ran make test-api with my own key and gave Claude the output. Claude
  did not get the key.
- Claude must not edit docs/requirements-audit-1.md. It is a dated record.
- make test-race stays manual. The README says so. No CI change.
- I added the cold start text and asked to name GO-2026-6975 in the
  known limitations.
- Opus needed one repair attempt in the latency run. I asked to record
  that the repair loop recovered, with no investigation.

What Claude caught in its own text: a wrong description of Q2 and Q3
(it checked D-02 and fixed it), a reason for the reap limitation that I
never gave, and a wrong latency comparison.

Every README command ran and exited 0. My .env turned off the mock LLM,
so Claude checked the mock claims in a copy of the repo without .env.
It did not read my .env.


## 12-ui-audit-and-fix.txt

I asked Claude to run the full flow in a browser with the mock LLM, take a
screenshot of each step and list clarity problems only. No redesign, no new
dependencies, no fixes yet. Then I chose what to fix.

My decisions:
- The audit found 9 problems, ordered by impact. I fixed 1-6 and 8 first and
  skipped 7 and 9. Later I changed my mind, because both were small, and
  Claude fixed them too.
- After approval the app now goes straight to the live dashboard. I did not
  want the approval warnings to be lost, so they go through the draft store
  and the live screen shows them once.
- The connection pill only says "Bağlantı: ..." and I asked for no channel
  split on the dashboard.
- Repair codes are mapped to Turkish text. I kept the mock marker visible.

What Claude caught or got wrong:
- A new test found a bug in its own change: Vue removed a space, so the step
  bar read "1.Brief". It fixed the template.
- A new live-screen test failed because its stream closed. The cause was the
  test, not the code. An old test pinned the old label, and Claude updated it
  and said why.
- The reviewer gave 0 BLOCK and 2 low WARN. Both were fixed: an unknown field
  name could print "undefined", and approval warnings could show again on a
  later visit.


## 13a-bonus-ci-and-scheduled.txt

I asked for a plan for the bonus items in `docs/case.md`: scheduled send,
A/B variants and content in the user's language. I also asked Claude to check
my CI. Plan mode first. This session builds only the CI fixes and scheduled
send.

My decisions:
- Claude read the case, the CI file, the schema and the delivery code, then
  asked four design questions. I chose: freeze the audience at approval
  (D-06 stays intact), languages `tr` and `en`, and a full matrix of content
  sets per variant and language.
- I said phases 2 and 3 are too big for one session. Claude saved them as a
  separate plan file. I keep that file local and untracked. README and
  DECISIONS do not link it. README still lists A/B and language as not built.
  At the end I changed the A/B split from "marketer sets the percent" to a
  fixed 50/50.
- CI review: Claude found that `make test-race` was not in CI, that nothing
  checked sqlc drift and that nothing guarded the "migrations never change"
  rule. I corrected its plan: the migration check must also run on push,
  because I push to main and a pull-request-only check never runs.
- I asked for two commits, CI first and scheduled send second.

What the build did:
- Approval sets `next_attempt_at` of every row to the scheduled time. The
  existing claim filter holds the rows, so there is no scheduler loop. The
  time is parsed in `Europe/Istanbul` (up to 30 days ahead). The approve
  screen has send now or schedule. The live screen shows the time.
- The security reviewer gave 0 BLOCK and 0 WARN, and 4 notes. I accepted the
  one that was cheap: the sqlc check now also catches new untracked files.
- I asked to run the flow with the mock LLM before the commits. An empty
  `ANTHROPIC_API_KEY` in the shell did not work, because compose reads `.env`
  through `env_file`. `/readyz` showed `mock_llm: false`. Claude stopped the
  stack, sent no LLM request, and restarted it with an override file. It did
  not read `.env`. Campaign 1 (+2 min): all 935 rows stayed pending until the
  time, then all were sent in about 9 s. Campaign 2 (+1 h, cancel): all 935
  rows were cancelled and none was sent.
- Claude added the new invariant to `CLAUDE.md` only after I asked.


## 13b-bonus-ab-multi-language-content.txt

I built the two bonus items that session 13a left open: A/B variants (D-14)
and content in the language of the user (D-15). Phase 2 first, a stop for my
review, then phase 3, then a full check and an end-to-end run.

My decisions:
- Claude stopped after phase 2 and said what it had not done. I run
  `make test-api` myself. The 12-field schema streams on both models in one
  call (Sonnet 5.5 8.7 s, Opus 5.5 13.6 s). One call per language is not
  needed: the worst case with 2 repairs is about 41 s, and the timeout is 90 s.
- Before the e2e run I asked for doc fixes: latency numbers, open questions
  turned into consequences, D-14 and D-15 marked Accepted. Claude pointed out
  that my "3 fields" call has 6 texts.
- D-14 and D-15 share the same files, so Claude made one commit.

What the build did:
- D-14: content moved to the table `campaign_contents`. A fixed SQL
  expression (md5 of campaign id and user id) gives the variant, a fixed
  50/50. A missing set blocks the approval with `missing_set`.
- D-15: `users.language` and `deliveries.lang`. Both languages are always
  required. English accepts `30%` and `30 percent`. The fallback name depends
  on the language. The seed gives about 15 percent of users `en`.
- Security reviews: 0 BLOCK. Phase 2 had 2 WARN, phase 3 had 1 WARN. Claude
  fixed all three.
- E2E with the mock LLM through the Vite proxy, with Playwright outside the
  repo and without reading `.env`: A/B send (372 rows, 0 failed), scheduled
  send, cancel. The messages at the mock provider matched the language, the
  variant and the fallback names. Two failures were mistakes in Claude's own
  script, not in the app.


## 13c-campaign-list.txt

I asked for two things in plan mode: a reload check of every route, and a
campaign list (the latest 50, newest first, no filter, no search, no paging).

My decisions:
- Claude found that `#/c/:id/content` is not a route. I kept it as it is.
- `scheduled_at` in the list is the value of the approval row. A campaign
  that was never approved shows no time.
- I did the reload check myself in the browser. The `#/c/:id` screens kept
  their state. The brief and audience steps lost everything, because the
  draft lived only in Pinia. I asked for a fix in the same commit: keep the
  draft in sessionStorage, restore it on load, clear it when the campaign row
  is created.
- The runtime check used the mock LLM, because my `.env` holds a real key.
  Claude used an override file with an empty `ANTHROPIC_API_KEY`, did not read
  `.env`, and checked `/readyz` (`mock_llm: true`) before any call.

What the build did:
- `GET /api/campaigns` behind the bearer token, one fixed SQL query with a
  120 character brief preview. The list screen is linked from the header. A
  draft or needs_review row opens content. An approved or cancelled row opens
  live.
- The draft store checks the shape and the version on restore. Bad data gives
  an empty draft. The approval warnings are not stored. The brief screen saves
  typed text only while no rule exists, so the brief and the rule stay a pair.
- Tests: handler, auth, PostgreSQL (50 rows, rune cut, `scheduled_at`), the
  list screen and the draft restore.
- The reviewer gave 0 BLOCK, 0 WARN and 3 INFO. One commit.

What Claude got wrong: two test failures were mistakes in its own tests (no
recipient in the approval test, and the route read before `hashchange`). It
stated the cause and fixed the tests, not the code. I did not click through
the list in a browser. Unit tests cover the row clicks.

## 13d-ui-ux-improvement.txt

I asked for a UX review first, then a UI refresh. Frontend only, no API change,
no new dependency, no component library. Plan mode first.

My decisions:
- The review took "before" screenshots of 25 states at 1280 and 390 px, with
  the mock markers for the error states. It listed 16 UX problems by impact. I
  chose all 16, for example a dead end back to an empty brief, a table that
  scrolled sideways on a phone, and an approve button 1500 px away from its
  reason.
- Then the refresh: one set of design tokens, an app bar with tabs and the
  MOCK LLM badge, a stepper, one button set, status pills and focus rings.
- I asked to see the test names for two fixes. The U7 test existed. For U9 I
  asked for "an old preview response never overwrites a newer one" and Claude
  said it had written no such test. I told it to add the test and to fix the
  code if the test failed.


## 14-final-audit-and-readme-changes.txt

Two tasks, then a second round of fixes. final requirement audit

What the session did:
- Two Mermaid diagrams in the README architecture section (components with the
  protocol on each arrow, and the approval-to-dashboard sequence). Claude
  checked routes, ports and header names in the code. I committed docs only.
- Requirements audit 2, report only. It ran on a fresh clone of main in a
  separate compose project, no `.env`, mock LLM. It ran `make test`,
  `make test-race`, `make lint` and the other make targets. It ran a live API
  flow: the mock error markers, parallel approve, two tabs, scheduled send,
  A/B and both languages. It also read SSE through the Vite proxy. Each gap
  of audit 1 got a status with evidence. The output is
  `docs/requirements-audit-2.md`.
- My fixes after the report: doc references, two missing tests (email subject
  with `{{first_name}}` against the longest-name budget at generation and at
  approval, and a bad `ANTHROPIC_MODEL` stops startup), the `make test-api`
  run as my own record, and the CI race fix. Code and audit went in two
  commits.

What I decided:
- I did not give the CI result at first. The audit marked CI as not verified.
  After the fix I gave the result, but Claude found no fix commit in the
  history and left the hash open.
- The `make test-api` run is mine. Claude recorded it as an owner run and did
  not claim to have seen the output.


## 15-fix-to-reaper.txt

I closed the last D-02 "Known limitation": a row whose result write always
fails looped through the reaper forever, and the campaign never completed. I
gave Claude a short spec. It did the work. I checked the output.

What I decided:
- **The spec.** `deliveries.reap_count`. At `reap_count + 1 >= REAP_LIMIT`
  (default 5) the reaper sets `failed` with `last_error = 'reap_limit'`. A
  cancelled campaign still ends as `cancelled`. `lease_version` always
  increments. `attempts` and `deadline_at` do not change.
- **The counter.** `deliveries_total{result="failed"}` counts only rows the
  reaper sets to `failed` (`RETURNING`).

What Claude did:
- Migration, query, config, worker wiring, `make generate`. Four PostgreSQL
  tests that I asked for. Two more that I did not ask for: a config test and a
  worker test that counts `failed` once.
- **A test failed on the first run.** Cause: Claude's expectation was wrong.
  The reaper does not change `attempts`. Claude fixed the test, not the code,
  and said why.
- It showed me the new D-02 text before the commit. It added one paragraph that
  I did not ask for: a healthy row that loses its lease 5 times also fails. I
  kept it.
- `make test` and `make test-race` passed. The `security-reviewer` gave 0 BLOCK
  and 2 WARN:
  - The `failed` counter can miss a row if the worker crashes after the commit.
    The dashboard still counts from `GROUP BY status`. I accepted this.
  - The provider may have accepted the message before the row failed. I wrote
    this limitation in the README myself.
- No `make test-api`. Two commits: my earlier changes first, then the reap
  limit.


## chat-session-with-claude.pdf

This is not a Claude Code export. It is a PDF of a separate Claude chat. Note: I couldn't export with claude.ai share link. I
made no decision there. I made the decisions in Claude Code. I used the chat
for four things:

- **Learning.** I asked for the ideas behind the decisions: dual write and the
  transactional outbox, lease and fencing token, Go interfaces and project
  layout, supply chain cooldown, the limits of the race detector, and the A/B
  split design.
- **External review of DECISIONS.md.** Two rounds. The findings are B1–B8 and
  N1–N5. For example: EventSource cannot send Authorization (B1), the fact
  check did not compare with the brief (B2), the advisory lock has the same
  zombie problem as a lease (B3), and the live API was not verified (N1). I
  accepted most findings. I did not accept all of them:
  - N2: I kept `content_source` per campaign and wrote the reason.
  - N4: I moved the D-05 cleanup to the final docs step.
- **Prompt drafts for Claude Code.** The docs-only fix commit, the requirements
  audit, the compose timing, the UX screenshot review and the A/B change. I cut
  the audit prompt to a short checklist.
- **Questions about the case.** Quick answers about what `docs/case.md` asks.
