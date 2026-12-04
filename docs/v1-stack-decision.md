---
type: Decision note
title: V1 backend stack
status: decided
updated: 2026-11-29
---

# V1 backend stack

**Decided: Go.** No spike and no checkpoint. NestJS was the alternative; Spring Boot and FastAPI were ruled out earlier (`v1-pivot-context.md` §5). This note records the stack, why, and what it costs. Turn it into the "Backend stack" ADR.

## The stack

| Concern | Choice |
|---|---|
| Language | Go 1.26 |
| HTTP | Chi router, standard `net/http` handlers |
| Contract | `openapi.yaml` in this repo, spec-first. `oapi-codegen` generates the Chi server interface; handlers that don't match fail to compile |
| Clients | Dart/Dio via `openapi-generator` for Flutter, `openapi-typescript` for the admin web, published on git tags |
| Database | Postgres 18, `pgx` v5, `sqlc` for queries, `goose` for migrations (run as a separate step, never on app start) |
| Jobs | River (Postgres-backed, enqueued in the same transaction as the write) |
| Logs | `log/slog`, JSON, request ID on every line |
| Phone numbers | `nyaruka/phonenumbers`, default region GH |
| SMS and WhatsApp | Zend (`POST /messages`), our own small client. OTP logic is ours |
| Push | Firebase Cloud Messaging HTTP v1 |
| Admin sign-in | Google ID tokens checked against an allow-list |
| Files | Cloudflare R2 through the S3 API (`aws-sdk-go-v2`), presigned PUT and GET |
| PDF text | Poppler `pdftotext` as a subprocess with a timeout |
| LLM (after beta) | Gemini through `google.golang.org/genai`, masked text only |
| Tests | Real Postgres in containers (`testcontainers-go`), race detector in CI |
| Image | Multi-stage build on Debian slim with `poppler-utils`. Not distroless, because `pdftotext` needs it |
| Host | A new Contabo server for 1MC, managed from the existing Dokploy |

## Why Go over NestJS

1. **The spec is the product.** Three codebases depend on this API. In Go the normal path is to edit `openapi.yaml`, regenerate, and let the compiler show every handler that no longer matches. NestJS normally generates the spec from decorators, so the spec follows the code instead of leading it.
2. **One small box.** Postgres and Metabase take most of the server. A Go binary uses tens of MB; a Node process uses 100–200 MB.
3. **Plain SQL for the numbers.** Pace, streaks and the leaderboard are SQL aggregates. `sqlc` keeps them as SQL we can read and test.
4. **Less to keep up to date.** Go keeps code from years ago building. NestJS moved to ESM in v12 (Oct 2026) and v11 is already past security support. The npm tree is also the larger supply-chain risk.
5. **NestJS's main advantage doesn't apply.** Shared TypeScript only helps when the client is TypeScript. The app is Flutter, and the admin web gets its types from the spec either way.

Outside sources agreed. The JetBrains 2025 survey shows plain `net/http` and Chi as the options that stay closest to the standard library. The CodeWise Go payments course builds on the same base: no framework, no ORM, `sqlc` + `pgx`, `slog`. It also recommends a monolith for a small team.

## What it costs

- **PDF text runs as a subprocess.** Poppler is GPL. We run it as a separate program on a server we don't distribute, which is fine, but say so in the ADR.
- **More code by hand.** There's no DI container and no guards. Auth, validation and errors are plain middleware, a few hundred lines in total.
- **Review speed.** Jesse reads Go slower than TypeScript. Generated handlers and `sqlc` keep the hand-written parts small.

## Patterns to carry in

From the payments course, and from what Harvest already does:

- Idempotency keys stored in Postgres and marked done in the same transaction as the write.
- Refresh tokens stored hashed, rotated on every use, with reuse detection that revokes the whole family.
- Domain errors mapped to one error body, `{ code, traceId, details? }`. Clients branch on `code`.
- Request IDs, graceful shutdown, liveness and readiness checks.

## Left out on purpose

Microservices, gRPC, message brokers, Redis, Kubernetes, and a separate tracing stack. One service, one Postgres, structured logs and an uptime check are enough for V1.

## Sources

- [Go 1.26 release notes](https://go.dev/doc/go1.26)
- [JetBrains: popular Go web frameworks](https://blog.jetbrains.com/go/2026/04/28/popular-golang-web-frameworks/)
- [Encore: Go ORMs](https://encore.dev/articles/go-orms) (thin, and it sells Encore, but it favours sqlc for SQL-first work)
- [CodeWise: Go payments backend course](https://www.youtube.com/watch?v=AVy0hy4qSnQ)
- [NestJS migration guide](https://docs.nestjs.com/migration-guide), [NestJS on endoflife.date](https://endoflife.date/nestjs)
- [River](https://github.com/riverqueue/river), [oapi-codegen](https://github.com/oapi-codegen/oapi-codegen)
- [Zend docs](https://tryzend.com/docs)
