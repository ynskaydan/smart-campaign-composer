# Smart Campaign Composer

A marketer writes a campaign brief. Claude suggests the audience and the SMS and email text. A human approves. The system sends the messages to a mock provider and shows delivery live.

Status: skeleton. The services start, but they do not have features yet.

## Requirements

- Docker with Docker Compose v2.24 or later.
- Make.

## Quick start

```sh
docker compose up --build
```

- API: http://localhost:8080/healthz and `/readyz`. `/health` is an alias of `/healthz`. The port is bound to localhost only. Routes under `/api/` need `Authorization: Bearer dev-token` (set `APP_TOKEN` to change it, D-12).
- Frontend: http://localhost:5173

No `.env` is necessary. Without an API key, the app will use a mock LLM. When the LLM features exist, copy `.env.example` to `.env` and set `ANTHROPIC_API_KEY` to use the real Claude API.

## Mock LLM triggers

Without an API key the app uses the mock LLM. The UI shows a MOCK LLM banner. To see the error states, put a fixed marker anywhere in the brief. The markers work only with the mock (D-09). The real Claude API ignores them.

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

## Mock provider

The compose service `mockprovider` plays the SMS and email provider (D-07). It has its own database and no host port.

- `POST /v1/sms`, `POST /v1/email`, header `Idempotency-Key`. A known key gets `200` + `Idempotent-Replayed: true`.
- Seeded faults (D-09): `503`, `429` with `Retry-After`, delays, and lost responses (the message is stored, the answer is dropped). The same seed gives the same faults.
- Env (compose defaults in brackets): `MOCK_SEED` (1), `MOCK_RATE_5XX` (0.05), `MOCK_RATE_429` (0.002), `MOCK_RATE_LOST` (0.01), `MOCK_DELAY_MIN` (50ms), `MOCK_DELAY_MAX` (300ms), `MOCK_RETRY_AFTER` (1s). Set them in your shell before `docker compose up`.
- Proof of no double send: `docker compose exec mockprovider wget -qO- localhost:8081/v1/stats`. `unique_keys` must equal the number of `sent` rows. `replays` counts retries that the key stopped.
- Live dashboard data: `GET /api/campaigns/{id}/stream` (server-sent events, bearer token). The dashboard screen shows it. The frontend reads it with `fetch` and reconnects by hand.

## Throughput

Measured with `make measure` on 2026-11-29. Mock provider with a fixed 1 s delay and no faults. One channel (SMS). Docker on the owner's machine. The numbers depend on the machine.

| Worker pool | Rows | Steady state at the provider | Overall | Most in any 1 s window |
|---|---|---|---|---|
| 32 (default) | 600 | 29.7 requests/s | 30.5 sends/s | 32 |
| 128 | 1200 | 91.4 requests/s | 86.1 sends/s | 96 |

- Rule: sends/s ≈ min(95, pool ÷ latency). The limiter caps at 95/s (D-08).
- With a 1 s provider latency, pool 32 gives about 32 sends/s per channel. Set `WORKER_POOL_SIZE` to about 100 or more to reach the limit.
- The measurement logs numbers. It has no speed assertion.

## Commands

| Command | What it does |
|---|---|
| `make test` | Go and frontend tests, in Docker |
| `make lint` | golangci-lint (Go), vue-tsc and vite build (frontend), in Docker |
| `make measure` | Throughput of one channel against the mock provider (pool 32 and 128). It only logs |
| `make test-api` | Real Claude API tests. Needs `ANTHROPIC_API_KEY` in your shell. Spends tokens |
| `make vuln` | Go vulnerability check (govulncheck) |
| `make secrets` | Secret scan of the git history (gitleaks) |
| `make audit` | npm audit, fails on high or critical |
| `make migrate` | App database migrations (goose) |
| `make down` | Stop the stack |

## Docs

- `docs/case.md`: case brief (Turkish).
- `DECISIONS.md`: design decisions D-01 … D-12.
- `CLAUDE.md`: rules for AI-assisted work in this repo.

## Known limitations

- `npm audit` reports 5 moderate findings in dev/test dependencies only (`@vue/test-utils` → js-beautify → editorconfig → glob GHSA-3g3m-2fjr-6pw4, minimatch GHSA-g3hv-75wg-m249).
  They are accepted: they are not in the app build, and the npm fix is a downgrade. `make audit` fails only on high or critical.
- Seed phone numbers use real Turkish mobile prefixes (530–559). Turkey has no reserved fictional range, so a seed number can belong to a real person. This is accepted: no message leaves the system. Only the mock provider receives messages. Seed emails use `@example.com`.
- The frontend runs on the Vite dev server, not on a static build (D-09). It is not for production. A static build needs an nginx config for SSE.
- Percentage and URL detection in content is heuristic. A human edit gets warnings, not blocks, for these checks (D-05).
- Content checks only percentages as facts. Amounts in TL, deadlines, product names and urgency claims are not checked (D-05).
  Example: in `make test-api` (2026-11-28) the brief asked for a %30 cart reminder. Sonnet 5.5 wrote "Fırsat sınırlı, kaçırma." Opus 5.5 wrote "Fırsat sınırlı, kaçırma!" and "Fırsat sınırlı süreli". The brief has no time limit. Both outputs passed the validator. The marketer must check such claims before approval.
- A segment with a window other than 30 days (for example 60) can give a rare false `409` at approval (D-06).
- Email dedupe lowercases ASCII only (`COLLATE "C"`, D-07). Emails that differ only in non-ASCII case, for example `Ç@x.com` and `ç@x.com`, are not duplicates. The seed uses ASCII emails, so it does not hit this case.
