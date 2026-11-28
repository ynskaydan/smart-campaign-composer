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

- API: http://localhost:8080/healthz and `/readyz`. The port is bound to localhost only. Routes under `/api/` need `Authorization: Bearer dev-token` (set `APP_TOKEN` to change it, D-12).
- Frontend: http://localhost:5173

No `.env` is necessary. Without an API key, the app will use a mock LLM. When the LLM features exist, copy `.env.example` to `.env` and set `ANTHROPIC_API_KEY` to use the real Claude API.

## Seed data

- The seed runs on every `docker compose up`. If the `users` table has rows, it does nothing.
- Data stays on the `db-data` volume. `make down` keeps it.
- Seed events are relative to the seed time. On an old volume the data ages. The 25–35 day gap moves with it (D-06).
- To seed again: `docker compose down -v`, then `docker compose up`.

## Commands

| Command | What it does |
|---|---|
| `make test` | Go and frontend tests, in Docker |
| `make lint` | golangci-lint (Go) and vue-tsc (frontend), in Docker |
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
- Percentage and URL detection in content is heuristic. A human edit gets warnings, not blocks, for these checks (D-05).
- Content checks only percentages as facts. Amounts in TL, deadlines, product names and urgency claims are not checked (D-05).
  Example: in `make test-api` (2026-11-28) the brief asked for a %30 cart reminder. Sonnet 5.5 wrote "Fırsat sınırlı, kaçırma." Opus 5.5 wrote "Fırsat sınırlı, kaçırma!" and "Fırsat sınırlı süreli". The brief has no time limit. Both outputs passed the validator. The marketer must check such claims before approval.
- A segment with a window other than 30 days (for example 60) can give a rare false `409` at approval (D-06).
- Email dedupe lowercases ASCII only (`COLLATE "C"`, D-07). Emails that differ only in non-ASCII case, for example `Ç@x.com` and `ç@x.com`, are not duplicates. The seed uses ASCII emails, so it does not hit this case.
