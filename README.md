# Smart Campaign Composer

A marketer writes a campaign brief. Claude suggests the audience and the SMS and email text. A human approves. The system sends the messages to a mock provider and shows delivery live.

## Requirements

- Docker with Docker Compose v2.24 or later.
- Make.

## Architecture

### Components

| Component | Role |
|---|---|
| `db` | PostgreSQL. Holds users, consents, campaigns and delivery rows. Delivery rows are also the queue (D-02). |
| `migrate`, `seed` | One-shot jobs. Goose migrations, then seed data. |
| `api` | HTTP API, SSE stream, LLM calls (segment rule, content stream), approval. |
| `worker` | One dispatcher per channel (SMS, email). Claims rows, sends, retries, reaps expired leases. |
| `mockprovider` | Mock SMS and email provider with seeded faults. Own database. No shared tables (D-07). |
| `frontend` | Vue 3 + Vite + TypeScript + Pinia. |

### Component diagram

```mermaid
flowchart LR
    FE["frontend<br/>Vue 3 + Vite"]
    API["api<br/>:8080"]
    W["worker<br/>:8082 metrics"]
    DB[("app db<br/>PostgreSQL")]
    MP["mockprovider<br/>:8081"]
    MPDB[("mockprovider db<br/>own database")]
    CL["Claude API"]

    FE -- "HTTP/JSON + SSE<br/>/api/* via Vite proxy<br/>Bearer token" --> API
    API -- "HTTPS<br/>Messages API<br/>rule: single call<br/>content: streaming" --> CL
    API -- "SQL (pgx)" --> DB
    W -- "SQL (pgx)<br/>claim, fenced update" --> DB
    W -- "HTTP/JSON<br/>POST /v1/sms, /v1/email<br/>Idempotency-Key" --> MP
    MP -- "SQL" --> MPDB
```

The `api` and the `worker` do not call each other. They share only the app database (D-02). The mock LLM replaces the Claude API when no key is set (D-09). The `mockprovider` shares no tables with the app (D-07).

### Sequence diagram

```mermaid
sequenceDiagram
    actor M as Marketer
    participant FE as frontend
    participant API as api
    participant CL as Claude API
    participant DB as app db
    participant W as worker
    participant MP as mockprovider

    M->>FE: brief
    FE->>API: POST /api/segments/generate
    API->>CL: Messages API (rule schema)
    CL-->>API: rule JSON
    Note over API: validator, then compiler. Placeholders only (D-03)
    API-->>FE: rule + rule text from the tree
    FE->>API: POST /api/segments/preview
    API->>DB: audience counts (consent filter added)
    API-->>FE: counts per channel + warning codes
    FE->>API: POST /api/campaigns
    FE->>API: POST /api/campaigns/{id}/content/generate
    API->>CL: Messages API (streaming)
    CL-->>API: text deltas
    API-->>FE: SSE events, then done (repair loop max 2)
    M->>FE: edit, approve
    FE->>API: POST /api/campaigns/{id}/approve (version, expected counts)
    rect rgb(235, 245, 255)
    Note over API,DB: one transaction
    API->>DB: CreateRows (idempotency key is a generated column)
    API->>DB: insert approval, status = approved (version check)
    Note over API,DB: count mismatch: 409 and rollback (D-06)
    end
    API-->>FE: approved
    FE->>API: GET /api/campaigns/{id}/stream
    loop each row due
        W->>DB: claim (lease_version + 1)
        W->>MP: POST /v1/sms or /v1/email<br/>Idempotency-Key c{id}:u{user}:{channel}
        alt 200
            MP-->>W: provider message id
            W->>DB: fenced update: sent (WHERE lease_version)
        else 5xx or timeout
            MP-->>W: error
            W->>DB: schedule retry, same key (backoff, 15 min budget)
        else 429
            MP-->>W: Retry-After
            W->>DB: requeue, channel pauses
        end
    end
    loop each 1 s
        API->>DB: GROUP BY status
        API-->>FE: SSE event: stats
    end
```

Go packages (D-11): `segment` and `content` are pure. They define their own interfaces. `llm` is the only package that imports the Anthropic SDK. `delivery` does not import `llm`. `httpapi` holds all handlers. See `CLAUDE.md` for the folder map.

### Data flow

1. The marketer writes a brief. The LLM returns a rule as JSON. The validator checks it. The compiler turns it into a SQL fragment with placeholders. LLM output never becomes SQL (D-03).
2. The preview shows audience counts per channel. The backend adds the consent filter (D-03).
3. The LLM streams SMS and email text in Turkish and English. With A/B on, it writes two variants of each, 12 texts in one call (D-14, D-15). The backend checks facts and length. A failed check gets up to 2 repair attempts, then `needs_review` (D-04, D-05).
4. The marketer edits and approves. One transaction creates all delivery rows. A count mismatch gives `409` and a rollback (D-06). With A/B, a fixed hash splits the recipients 50/50 (D-14). Each recipient gets the text of the language of the user profile (D-15). The marketer can send now or schedule a time (Europe/Istanbul, up to 30 days ahead). The audience is frozen at approval. Rows wait until the time (D-13).
5. The worker claims rows with a lease. It sends to the provider with a fixed idempotency key. The limiter allows 95 requests/s per channel (D-07, D-08).
6. The worker writes the outcome with a fenced update (`lease_version`). Consent is checked again at send time (D-02, D-06).
7. The dashboard reads counts from `GROUP BY status` and receives live updates by SSE (D-02).

## Setup

```sh
docker compose up
```

- First run: about 3 min on a clean Docker cache (image pull and build). This is the owner's measurement, on Apple Silicon (arm64) with Docker Desktop. It was not measured in the audit. A slower machine or network can take up to 10 min. Later runs start in a few seconds.
- The stack is ready when http://localhost:8080/readyz returns `"status":"ok"`. `migrate` and `seed` exit after they finish. This is normal. Then open http://localhost:5173.
- If the first run is much slower, the cause is usually the image pull. Run `docker compose pull --ignore-buildable` first. Then run `docker compose up`.
- No `.env` is necessary. Without an API key the app uses the mock LLM. The UI shows a MOCK LLM badge in the app bar. `/readyz` returns `"mock_llm": true`.
- Frontend: http://localhost:5173
- API: http://localhost:8080. `/healthz` and `/readyz` are open. `/health` is an alias of `/healthz`. The port is bound to localhost only.
- Routes under `/api/` need `Authorization: Bearer dev-token`. Set `APP_TOKEN` to change it (D-12).

### Use the real Claude API

1. Copy `.env.example` to `.env`.
2. Set `ANTHROPIC_API_KEY`.
3. Set `ANTHROPIC_MODEL` to `claude-sonnet-5-5` or `claude-opus-5-5`. Another value stops the app at startup (D-01).
4. Change `APP_TOKEN`. The api logs a warning when a real key and `dev-token` are both set (D-12).
5. Run `docker compose up` again.

## Commands

| Command | What it does |
|---|---|
| `make up` | `docker compose up --build` |
| `make down` | Stop the stack |
| `make test` | Go and frontend tests, in Docker. Mock LLM. No API key |
| `make test-race` | `go test -race` on `internal/delivery`, `internal/httpapi` and `tests/integration`. Not part of `make test`. CI runs it as a separate job. Run it before a commit that changes the worker |
| `make test-api` | Real Claude API tests. Needs `ANTHROPIC_API_KEY` in your shell. Spends tokens |
| `make measure` | Throughput of one channel against the mock provider (pool 32 and 128). It only logs |
| `make lint` | golangci-lint (Go), vue-tsc and vite build (frontend), in Docker. CI runs it |
| `make generate` | `sqlc generate` in Docker |
| `make migrate` | App database migrations (goose) |
| `make vuln` | Go vulnerability check (govulncheck) |
| `make secrets` | Secret scan of the git history (gitleaks) |
| `make audit` | npm audit, fails on high or critical |

CI (`.github/workflows/test.yml`) has two jobs. The `test` job checks that no existing migration changed (on push and on pull request), then runs `make lint`, `make test`, a check that `make generate` leaves `internal/store` unchanged, `make vuln`, `make secrets` and `make audit`. The `race` job runs `make test-race`. A new push to the same ref cancels the older run.

## Mock LLM triggers

Put a fixed marker anywhere in the brief. The markers work only with the mock LLM (D-09). The real Claude API ignores them.

| Marker | Step | Result |
|---|---|---|
| `[[mock:segment-refused]]` | Brief (segment) | The model refuses. `422 refused` with a reason. |
| `[[mock:segment-needs-review]]` | Brief (segment) | The rule is invalid on every attempt. After 2 repairs: `422 needs_review`. |
| `[[mock:segment-timeout]]` | Brief (segment) | `504 llm_timeout`. It returns at once. |
| `[[mock:content-refused]]` | Content | The stream ends with a `refused` event. |
| `[[mock:content-needs-review]]` | Content | The SMS is over 160 characters on every attempt. The campaign gets status `needs_review`. |
| `[[mock:content-timeout]]` | Content | The stream ends with an `llm_timeout` error. It returns at once. |

A segment marker stops the flow at the brief screen. A content marker passes the brief screen and acts on the content step. Example brief:

```text
Son 30 günde sepetini terk eden İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. [[mock:content-needs-review]]
```

## Seed data

- The seed runs on every `docker compose up`. If the `users` table has rows, it does nothing.
- Data stays on the `db-data` volume. `make down` keeps it.
- Seed events are relative to the seed time. On an old volume the data ages. The 25–35 day gap moves with it (D-06).
- To seed again: `docker compose down -v`, then `docker compose up`.
- About 15 % of the users have the language `en` and an English first name (D-15). The language comes from the seeded random generator, so the same seed gives the same users. **A volume from an older version has only Turkish users: run `docker compose down -v` to get English users.**

## Mock provider

The compose service `mockprovider` plays the SMS and email provider (D-07). It has its own database and no host port.

- `POST /v1/sms`, `POST /v1/email`, header `Idempotency-Key`. A known key gets `200` + `Idempotent-Replayed: true`.
- Seeded faults (D-09): `503`, `429` with `Retry-After`, delays, and lost responses (the message is stored, the answer is dropped). The same seed gives the same faults.
- Env (compose defaults in brackets): `MOCK_SEED` (1), `MOCK_RATE_5XX` (0.05), `MOCK_RATE_429` (0.002), `MOCK_RATE_LOST` (0.01), `MOCK_DELAY_MIN` (50ms), `MOCK_DELAY_MAX` (300ms), `MOCK_RETRY_AFTER` (1s). Set them in your shell before `docker compose up`.
- Proof of no double send: `docker compose exec mockprovider wget -qO- localhost:8081/v1/stats`. `unique_keys` must equal the number of `sent` rows. `replays` counts retries that the key stopped.
- Campaign list: `GET /api/campaigns` (bearer token). The latest 50, newest first: `id`, `brief_preview` (120 characters), `status`, `created_at`, `scheduled_at` (approval time, null before approval). No filter, no search, no paging.
- Live dashboard data: `GET /api/campaigns/{id}/stream` (server-sent events, bearer token). The frontend reads it with `fetch` and reconnects by hand.

## Measured performance

### Delivery throughput

Measured with `make measure` on 2026-11-29. Mock provider with a fixed 1 s delay and no faults. One channel (SMS). Docker on the owner's machine. The numbers depend on the machine.

| Worker pool | Rows | Steady state at the provider | Overall | Most in any 1 s window |
|---|---|---|---|---|
| 32 (default) | 600 | 29.7 requests/s | 30.5 sends/s | 32 |
| 128 | 1200 | 91.4 requests/s | 86.1 sends/s | 96 |

- Rule: sends/s ≈ min(95, pool ÷ latency). The limiter caps at 95/s (D-08).
- With a 1 s provider latency, pool 32 gives about 32 sends/s per channel. Set `WORKER_POOL_SIZE` to about 100 or more to reach the limit.
- The measurement logs numbers. It has no speed assertion.

### LLM latency

Measured with `make test-api` on 2026-11-29. Real Claude API. One run, one sample per cell. Thinking is on (adaptive) on both models (D-05). The numbers depend on network and API load.

| Step | Sonnet 5.5 | Opus 5.5 |
|---|---|---|
| Segment rule (brief to rule) | 2.6 s | 3.6 s (2 API calls) |
| Segment, brief outside the predicates (`unsupported`) | 1.7 s | 1.0 s |
| Content: first text delta | 1.3 s | 4.4 s |
| Content: full stream (SMS, subject, body) | 3.4 s | 7.2 s |

Content with the two languages (D-15). Owner run of `make test-api` on 2026-11-30, one sample per cell. One API call, no repair, `end_turn`, all fields streamed as `text_delta`:

| Content call | Sonnet 5.5 | Opus 5.5 |
|---|---|---|
| Without A/B: 2 sets, 6 texts. First text delta | 2.2 s | 1.5 s |
| Without A/B: full stream | 4.8 s | 4.8 s |
| With A/B: 4 sets, 12 texts. First text delta | 2.9 s | 7.2 s |
| With A/B: full stream | 8.7 s | 13.6 s |

- The A/B call with 12 texts takes 8.7 s (Sonnet 5.5) and 13.6 s (Opus 5.5) in one call. The user sees text after the first delta.
- The content request has a 90 s timeout for the call and its 2 repairs (D-12). The worst case is about 41 s. One call for each language is not needed (D-15).
- The log lines are in model order: Sonnet 5.5 first, Opus 5.5 second. The sub-test times confirm it (Sonnet 4.83 s and 8.71 s, Opus 4.82 s and 13.55 s).
- The user sees the first content text after the first delta. Sonnet 5.5 is faster for the segment rule and for the content stream. In this run Opus 5.5 was faster for the `unsupported` case.
- Both models ended with `end_turn` and returned `discount_percent=30` for the case brief.
- In this run Opus 5.5 needed one repair attempt for the segment rule (2 API calls). The repair loop recovered (D-03). The cause is not investigated.

## Scale path (D-10)

The design is correct at seed scale (a few thousand users). These parts change for millions of messages a day:

1. **Queue.** Today the delivery rows are the queue. Workers claim them with `FOR UPDATE SKIP LOCKED` (Q1, D-02). Next: Q2 (Redis Streams or asynq, PostgreSQL keeps the state). Then Q3 (a dedicated broker: RabbitMQ, NATS JetStream or Kafka).
2. **Limiter.** Today one dispatcher per channel holds the 95/s token bucket in memory (advisory lock). Next: a Redis or broker-side limiter that several workers share.
3. **Fan-out.** Today one transaction creates all rows. Next: batched fan-out in chunks.
4. **Preview and approval.** Data changes between preview and approval. An exact count match gives frequent `409` responses at scale. Next: a tolerance (D-06).

## Skipped scope

All four bonus items of `docs/case.md` are built: the CI pipeline (`.github/workflows/test.yml`), scheduled send (D-13), A/B variants (D-14) and content in the language of the user (D-15).

Out of scope (D-12 and "Out of scope" in `DECISIONS.md`). Each one is outside the case and adds complexity without a requirement:

- Multi-tenancy. Auth is one user with one token (D-12).
- Cost limit per token.
- İYS (Turkish consent registry) integration.
- Quiet hours.
- Delivery receipts (DLR).
- Circuit breaker and adaptive throttling. A 429 pauses the channel (D-08).
- Pause and resume. Only cancel (D-06).
- Cross-campaign dedupe and fairness between campaigns.
- Grapheme counting. The length check counts runes (D-04).

## Known limitations

- `npm audit` reports 5 moderate findings in dev/test dependencies only (`@vue/test-utils` → js-beautify → editorconfig → glob GHSA-3g3m-2fjr-6pw4, minimatch GHSA-g3hv-75wg-m249). They are accepted: they are not in the app build, and the npm fix is a downgrade. `make audit` fails only on high or critical.
- `make vuln` reports `GO-2026-6975` (memory allocation amplification in W3C baggage parsing) in `go.opentelemetry.io/otel@v1.33.0`. The module comes through the Anthropic SDK, which is pinned at v2.9.0 (D-01). The code does not call the vulnerable function. `make vuln` exits 0. Fixed in v1.47.0. No bump, because the SDK pin changes only with the owner (see the Verification log in `DECISIONS.md`).
- Seed phone numbers use real Turkish mobile prefixes (530–559). Turkey has no reserved fictional range, so a seed number can belong to a real person. This is accepted: no message leaves the system. Only the mock provider receives messages. Seed emails use `@example.com`.
- The frontend runs on the Vite dev server, not on a static build (D-09). It is not for production. A static build needs an nginx config for SSE.
- Percentage and URL detection in content is heuristic. A human edit gets warnings, not blocks, for these checks (D-05).
- Content checks only percentages as facts. Amounts in TL, deadlines, product names and urgency claims are not checked (D-05). Example: in `make test-api` (2026-11-28) the brief asked for a %30 cart reminder. Sonnet 5.5 wrote "Fırsat sınırlı, kaçırma." Opus 5.5 wrote "Fırsat sınırlı, kaçırma!" and "Fırsat sınırlı süreli". The brief has no time limit. Both outputs passed the validator. The system prompt now forbids claims that are not in the brief. This lowers the risk but does not remove it. The validator does not check it. The marketer must check such claims before approval.
- The `Müşterimiz` name fallback forces UCS-2 encoding, so an SMS with this fallback can use more segments (D-04).
- A segment with a window other than 30 days (for example 60) can give a rare false `409` at approval (D-06).
- A user with a longer `first_name` who joins the audience during approval is not checked. No api or worker code writes users or consents, so only the seed can cause this (D-06).
- A row that reaches the reap limit (`REAP_LIMIT`, default 5) ends as `failed` with `last_error = 'reap_limit'`. The provider may have accepted the message before the failure. The idempotency key stops a duplicate only if the provider honours it (D-02, D-07).
- A cancel does not stop messages already in flight (D-06).
- Email dedupe lowercases ASCII only (`COLLATE "C"`, D-07). Emails that differ only in non-ASCII case, for example `Ç@x.com` and `ç@x.com`, are not duplicates. The seed uses ASCII emails.
- A scheduled campaign freezes its audience at approval. "Last N days" is evaluated then, not at the send time (D-13).
- A/B variants split the audience 50/50 by a hash of the campaign id and the user id. The split is not exact. There is no engagement data, so no winner selection (D-14).
- Languages are `tr` and `en` only. Both texts are always required, also when no user has that language. The language of a dedupe group is the one of the kept user. The check for Turkish letters in an English text is a heuristic and only warns (D-15).

## Docs

- `docs/case.md`: case brief (Turkish).
- `docs/requirements-audit-1.md`: requirements audit by claude code agent.
- `docs/requirements-audit-2.md`: final requirements audit by claude code agent.
- `DECISIONS.md`: design decisions D-01 … D-15, out of scope, verification log.
- `CLAUDE.md`: rules for AI-assisted work in this repo.
