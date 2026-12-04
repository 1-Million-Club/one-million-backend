# 1MC V1 Pivot — Planning Context

Notes from the architecture planning session on 2026-11-11. This covers what changed, what we decided, what's still open, and where we stopped. Nothing here has been turned into ADRs, a PRD or code yet.

## 1. What changed

The docs in this repo (PRD v2, ADRs 0001–0007, the Developer Guide, todo.md) describe an older MLP: Paystack webhook onboarding, subgroups, stewards, reminders, an AI assistant, and no proof uploads. Two new sources replace that scope:

- Gemini notes from the 22 Sep 2026 sync (Jesse, Joel, Elikem, Desmond)
- "1MC Requirements & Timelines"

The new V1 is a lightweight mobile app for **existing** members, with an internal beta before the new cohort signs up in December and starts in January 2027.

**In scope for V1**

- Account claim for pre-loaded members (no open sign-up)
- Savings target setting
- Contribution capture: manual entry, plus screenshot/PDF upload with automatic extraction
- Personal dashboard and a cohort leaderboard
- Learning studio: webinar recordings scoped by cohort (unlisted YouTube embeds)
- Backfill of historical contributions from Desmond's sheet (Jan 2026 onwards)
- Reporting through self-hosted Metabase (view-only)
- Separate user APIs and admin APIs
- A lightweight admin web app (for uploads and content)

**Out of scope (V2 and later)**

- In-app payments and Paystack webhook onboarding
- Groups, subgroups, accountability pairing
- Chat, the financial advisor bot, gamified content
- Any investment product (needs SEC licensing)
- A full admin portal (Metabase covers reporting)

**Team**

- Jesse: backend and the web frontend (admin app)
- Elikem: mobile (Flutter)
- Joel: UI/UX, and help with Metabase dashboards
- Desmond: product owner, member data

## 2. Old decisions this overturns

| Old decision | Status |
|---|---|
| ADR 0001/0002: Paystack webhook creates accounts; email, password and Google login | Replaced by phone + OTP claim. Only the admin import creates a Member; OTP only claims one. |
| ADR 0004: no proof uploads | Reversed. Uploads with extraction are in scope. Needs a new privacy ADR. |
| "No leaderboards that expose amounts" | Partly kept. There is a leaderboard, but it ranks by progress %, not amounts. |
| ADR 0003: JobRunr reminders and steward rotation | Mostly gone. No reminders or stewards in V1. A job queue is still needed for extraction. |
| ADR 0005: AI assistant | Moved to V2. |
| Subgroups, stewards, reporting module | Gone. Metabase replaces reporting. |
| ADR 0006: REST over GraphQL | Still holds. |
| ADR 0007: framework defaults, JDK 17 | Depends on the framework decision below. |

## 3. Product decisions made

| Topic | Decision |
|---|---|
| Reading uploads | If a PDF has a text layer, extract the text and send it to an LLM for structured fields (amount, currency, date, reference, institution, plus a confidence score for each). Photos and scanned PDFs go to a multimodal LLM. The member always confirms or corrects before saving. Manual entry is always available. |
| LLM | Gemini Flash is the first candidate. Model names, prices and data-use terms not yet verified. |
| Privacy on the text path | Mask long digit runs (account numbers) before sending text to the LLM. The image path can't be masked, so the provider must contractually not train on or keep our data. |
| Leaderboard | Ranked by progress toward each member's own target (%). Joel's idea also applies: members choose a real name or an auto-assigned editable username. Possible later issue: tiny targets jumping to the top. |
| Yearly target | Fixed: total target ÷ number of years. Compare with this year's contributions so far. Being behind shows as a gap, not a raised target. Cards: yearly progress, "Target by [Year]", total target. |
| Currency | GHS only for V1. Store a currency code on every amount so more can be added later. |
| Uploaded files | Kept for 90 days, visible only to the member and admins, then deleted automatically. Only the extracted fields stay. |
| Money storage | Whole pesewas in a 64-bit integer, in any language. |
| Membership | One membership row per member per calendar year, so either a one-time fee or annual renewal works later. Alumni keep tracking. |
| Not-found claim copy | "Oops! We don't have your record. Look out for the next sign-up window or contact support if you think we got it wrong." |

## 4. Architecture decisions made

- **One service.** No microservices. A handful of modules: identity (OTP, JWT, admin login), member (profile, cohorts, membership periods), target, contribution (entries, evidence, extraction), leaderboard, learning, importer (backfill).
- **Two API surfaces in one deployable:** `/api/v1/**` for the app and `/admin/v1/**` for admins, each with its own auth. Admins could use email + password + TOTP, plus scoped API keys for scripts.
- **API contract:** OpenAPI. A Dart client for Flutter (openapi-generator, Dart/Dio) and TypeScript types for the admin app (openapi-typescript) are generated from it.
- **Phone OTP claim:**
  - Normalize numbers to E.164 with libphonenumber, on import and on login.
  - Only send an OTP to numbers on the member list. The not-found screen already reveals membership, and this blocks SMS-pumping fraud.
  - Hash OTPs, short expiry, attempt caps, rate limits by number and IP.
- **Upload flow:**
  1. The app uploads directly to private object storage using a short-lived link.
  2. It creates a draft contribution.
  3. A background job extracts the fields.
  4. The member confirms.
  Extraction sits behind one interface so providers can be swapped.
- **Database:** Postgres 18 (released 25 Sep 2025; adds `uuidv7()` and async I/O).
- **No Redis, no separate cache.** Postgres's own buffer cache (`shared_buffers`, start at about 25% of RAM) holds the whole dataset. Leaderboard comes from a summary table or a materialized view. OTPs and rate limits live in Postgres tables. JWTs mean no session store. Jobs use a Postgres-backed queue (`SKIP LOCKED`). Watch cache hit ratio in `pg_stat_database`. Redis earns a place only with multiple instances needing shared high-rate counters, real-time pub/sub, or a measured slowdown Postgres can't fix.
- **Metabase:** read-only database user, limited to a `reporting` schema of views that leave out phone numbers, emails and file keys. Set `statement_timeout` so heavy dashboards can't slow the app. Metabase keeps its own settings in a separate database.
- **Hosting:** Dokploy on one VPS running the API, Postgres and Metabase. Object storage for files. Backups go off the box, and the restore gets tested.

## 5. Framework decision (still open)

Options compared: NestJS (TypeScript), FastAPI (Python), Go, and Spring Boot as the baseline.

| | Verdict | Main reasons |
|---|---|---|
| **Go** (stdlib router, sqlc + pgx + goose, River, oapi-codegen spec-first) | Best fit on merit | Smallest footprint and dependency surface; Go 1 compatibility promise; plain SQL is easy to audit; spec-first OpenAPI suits three codebases. Weak spot: no good permissive pure-Go PDF text library, so we'd call Poppler's `pdftotext` as a separate process. |
| **Spring Boot 4.1 / Java 25** | Works; fastest for this release | Jesse is fluent and reviews agent code fastest here. It's the heaviest option: two JVMs on the VPS once Metabase runs, and more hidden behaviour than V1 needs. Boot 4.0 free support ends 31 Dec 2026; 4.1 ends 31 Jul 2027. |
| **NestJS** | Good | Closest to Spring's structure. Lost its main advantage once mobile turned out to be Flutter (no shared TypeScript types). npm has the deepest dependency tree. |
| **FastAPI** | Fine | Best AI and PDF libraries (pypdf, pdfplumber; avoid PyMuPDF, which is AGPL). Still on 0.x versions; weakest compile-time checks. |

How the recommendation moved during the session:

1. NestJS, assuming a React Native app.
2. Spring Boot, once mobile was Flutter. That pick leaned mainly on deadline and Jesse's fluency, plus a `BigDecimal` argument that turned out to be overstated (integer pesewas work in any language).
3. Go, when asked to judge on merit alone, ignoring timeline and comfort.

Jesse is about 40% convinced on Go and wants 80% before committing. The agreed way to get there is evidence, not more argument.

**Planned Go spike (not started):**

- Phone OTP claim against a test member list (SMS stubbed)
- Upload a real statement PDF → `pdftotext` → Gemini extraction → confirm
- Leaderboard query
- OpenAPI spec → Go server via oapi-codegen, and a Dart client generated from the same spec
- Run beside Postgres and Metabase in Docker and measure memory

Local tools seen: Go 1.26.2, OpenJDK 17, Docker. The spike stopped at the first step, a tool check that Jesse cancelled.

## 6. Ladda as a reference

The team wants V1 to feel like [Ladda](https://getladda.com/), a Nigerian save-and-invest app (75,000+ users).

- **Ladda holds and moves money:** a wallet, locked savings at up to 20%, treasury bills and real estate through SEC-regulated partners, direct debit, BVN checks.
- **We take the feel, not the money.** Goals, progress, challenges, rewards for consistency, learning content. 1MC V1 does not hold funds. If money movement ever comes, it means a double-entry ledger, a payment partner, Ghana Card checks, and SEC Ghana / Bank of Ghana questions. V1 just avoids blocking that: integer money, append-only contribution history, separate admin APIs.
- **Ladda's [Financial Health Check](https://fhc.getladda.com/)** is a public 13-question quiz with no login:
  - asks for name, gender and email, then job type and security, dependants, living expenses, saving 20% of income, investing, a 3-month emergency fund, medical insurance, pension, long-term portfolio
  - the server returns a score % and a named category
  - results can be shared to Twitter, Facebook, LinkedIn and WhatsApp
  - it's an acquisition tool
- **For 1MC:** a strong idea for the December sign-up window. Out of V1 scope, but cheap to add later (one public endpoint, scoring rules as data, rate limit, consent).

## 7. Open questions

- **Framework:** Go or Spring Boot (pending the spike).
- **Hosting:** the requirements doc names both Hetzner and Contabo.
- **YouTube:** unlisted videos aren't private; anyone with the link can watch. The team needs to accept that knowingly.
- **Unclear comment:** "Could be backfilled / Example?" — which item it refers to.
- **Providers to research and pin:** SMS/OTP provider for Ghana, object storage, Gemini model and data terms, exact library versions.
- **Data protection:** registration under Ghana's Data Protection Act, since we'll hold statement files for 90 days.
- **Timeline:** the backend window (26 Oct – 7 Nov) and beta start (17 Nov) in the requirements doc have both passed. The plan needs re-dating.
- **Inconsistency in old ADRs:** ADR 0003 lists an "AI rate-limit reset" sweep that ADR 0005 says doesn't exist. This only matters if those ADRs are kept.

## 8. Next steps once the framework is settled

1. Write new ADRs replacing 0001, 0002, 0004, 0005 and most of 0003. Mark the old ones "Superseded by …".
2. Add ADRs for:
   - the stack
   - phone OTP claim
   - AI extraction
   - file retention (90 days)
   - the leaderboard
   - Postgres-only caching
   - Metabase access
3. Update `CONTEXT.md` with the new terms: claim, contribution, evidence, membership period, target.
4. Draft a v3 PRD.
5. Break V1 into issues on the GitHub tracker.

## Sources used

- [Postgres for Everything](https://www.amazingcto.com/postgres-for-everything/)
- [Overview of Caching in PostgreSQL (Severalnines)](https://severalnines.com/blog/overview-caching-postgresql/)
- [PostgreSQL 18 release notes](https://www.postgresql.org/docs/release/18/)
- [Spring Boot 4.1.0 announcement](https://spring.io/blog/2026/06/10/spring-boot-4/)
- [Go 1.26 release notes](https://go.dev/doc/go1.26), [Go 1 compatibility promise](https://go.dev/doc/go1compat)
- [FastAPI release notes](https://fastapi.tiangolo.com/release-notes/)
- [Node.js release schedule](https://nodejs.org/en/blog/announcements/evolving-the-nodejs-release-schedule)
- [Gemini structured output](https://ai.google.dev/gemini-api/docs/structured-output), [Gemini document understanding](https://ai.google.dev/gemini-api/docs/document-processing)
- [oapi-codegen](https://github.com/oapi-codegen/oapi-codegen), [openapi-generator Dart/Dio](https://openapi-generator.tech/docs/generators/dart-dio/)
- [River](https://brandur.org/river), [goose + sqlc](https://pressly.github.io/goose/blog)
- [Redis AGPL licensing (InfoQ)](https://www.infoq.com/news/2025/05/redis-agpl-license)
- [PyMuPDF licensing](https://pymupdf.readthedocs.io/en/latest/about.html), [unpdf](https://github.com/unjs/unpdf)
- [Go PDF options (UniDoc)](https://unidoc.io/post/build-vs-buy-go-pdf-library/)
