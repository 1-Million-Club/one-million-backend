# 1 Million Club — Product Requirements Document (v2)

Team Beta · Revised 2026-06-09

> **v2 supersedes [v1](./prd-one-mill.md).** It preserves v1's structure and folds
> in every decision resolved during the documentation grill. Authoritative
> companions: [`CONTEXT.md`](../CONTEXT.md) (glossary), [`docs/adr/`](./adr/)
> (decision records), [`docs/schema-deltas.md`](./schema-deltas.md), and
> [`docs/sequence-diagram.md`](./sequence-diagram.md). Where this PRD and the
> Developer Guide disagree, the ADRs win.

---

## 0. Resolved Ambiguities (Changelog v1 → v2)

Each row is a contract break or undesigned decision the grill caught, and how it
was resolved. These are now hard requirements below.

| # | Ambiguity in v1 / source docs | Resolution | Ref |
|---|---|---|---|
| A1 | **Who pays the cohort-entry fee?** Sequence diagram showed *Admin* paying; Dev Guide §2.1 showed *Member* paying. Idempotency design only works for 1 txn = 1 member. | **Member pays individually, self-serve. One Paystack transaction = exactly one Member.** Admin bulk-add is a separate no-payment path. | ADR 0001 |
| A2 | **Account creation gated on redirect or webhook?** | **Webhook only.** The Paystack `callback_url` returns the member to an "awaiting confirmation" screen; the account is created solely on the verified `charge.success` webhook. | ADR 0001 |
| A3 | **Idempotency on webhook retries / mid-onboarding crash.** v1 inserted the reference before onboarding, which either races or silently loses a paying member. | **`payment_references.status` (`RECEIVED → ONBOARDED`)** + member creation keyed on `paystack_reference`. Retries self-heal; no double-create. | ADR 0001 |
| A4 | **Magic-link vs password.** "Send login link" (magic-link) vs `password_hash`/BCrypt (password). Member never sets a password. | **Magic-link rejected.** Welcome email carries a **single-use, expiring activation/set-password link**; thereafter email/Member-ID + BCrypt password. | ADR 0002 |
| A5 | **"Sign up with Google" vs payment gate.** OAuth could create accounts, bypassing payment. | **Provisioning invariant: only payment creates a Member.** OAuth is **sign-in/linking only**; unknown OAuth email → bounced to payment. `password_hash` nullable. | ADR 0002 |
| A6 | **Role visibility enforced where?** v1 implied UI/service-layer field omission; stewards could leak amounts via shared DTOs, aggregates, or IDOR. | **Query-level enforcement.** Steward reads use constructor-projection queries that never select `amount`; reporting endpoints class-level admin-gated; an architecture test fails CI if an amount-bearing type becomes steward-reachable. | Grill #4 |
| A7 | **Scheduling across periods + timezones.** v1 used `@Scheduled` daily scans; no member timezone stored; "no limitation to Ghanaians" unhandled. | **JobRunr** per-member jobs (reminders, rotation) + recurring sweeps; new **`members.zone_id`** drives all due-date math; reminder `jobId` stored for cancel-and-reschedule on plan change. | ADR 0003 |
| A8 | **Subgroup edge cases.** Merge could overflow size; solo subgroups never healed; round-robin selected ghosts. | **LRU steward selection** among ACTIVE members; **recurring subgroup-health sweep**; merge into smallest compatible same-cohort subgroup; **hard cap 8**; compatibility ladder (freq+band → freq → admin). | Grill #6 |
| A9 | **Audit trail.** Required 4× across docs, existed nowhere; `check_ins` was mutable. | **Append-only `check_in_revisions`.** Check-ins are never destructively updated/deleted; a delete is a soft-delete revision. | Grill #7 |
| A10 | **Proof upload vs "no screenshots".** Brief/PRD forbid proof; Tech Reqs §2 asks for it; Dev Guide builds it. | **Proof upload OUT of MLP.** Trust-based only. Raw Paystack payload never persisted/logged (it carries card/bank data). | ADR 0004 |
| A11 | **AI guardrails / rate limit / memory.** Prompt-only guardrail on a non-advisor; in-memory rate limiter breaks under scale; "session" had no schema. | Architectural data isolation + **code-appended disclaimer**; graceful decline; **stateless rate limit via `COUNT` over `ai_chat_logs`**; `conversation_id` + 90-day retention. | ADR 0005 |
| A12 | **Migration tooling.** | **Liquibase** (master changelog + per-table changesets with rollback), not Flyway. | — |

---

## 1. Overview

### Problem Summary
The 1 Million Club is a financial accountability community aiming to help members
reach GHS 1,000,000 by 2030 or 2035. Members invest independently using platforms
of their choice, while the Club provides structure, motivation, and
accountability. The current WhatsApp/manual/spreadsheet/screenshot workflow does
not scale and burns out admins.

### Product Vision
A lightweight, admin-first but member-empowering, secure, **mobile-first** digital
platform that automates onboarding, member management, check-ins, reminders,
reporting, and accountability — **without handling members' money or sensitive
financial data**, and without losing the human warmth of the community.

### Hard Invariants (non-negotiable, enforced platform-wide)
1. **No member funds.** The platform never holds or processes investment funds.
   The *only* money it touches is the one-time Cohort Entry Payment via Paystack.
2. **No screenshots / no transaction proofs.** Check-ins are trust-based. (Proof
   upload is explicitly out of MLP — A10.)
3. **No financial-account-identifying data stored** — no bank details, card
   numbers, or the raw Paystack payload (which carries `last4`/`bank`).
4. **Not an investment product.** The platform and its AI assistant give
   structure and education, never investment advice.
5. **Privacy by visibility tier** — see §2 and §3.6. No public shaming, no
   leaderboards that expose amounts.

### Target Users / Personas
- **Admin** (Desmond + support staff) — full visibility & management.
- **Member** — investment club participant; sees only own data.
- **Progress Steward** — rotational Member role; sees subgroup *status* only.

### Scale targets
Mobile-first. 100+ members per cohort; the system must scale to **5,000+ members**
total. This rules out single-instance assumptions (drives A7 JobRunr/Postgres and
A11 stateless rate limiting).

---

## 2. User Roles & Permissions

Roles and permissions are unchanged from v1 **in intent**, but enforcement is now
specified at the query layer, not the UI (A6).

### 2.1 Admin
Full access to all member data (names, IDs, amounts); manages cohorts, subgroups,
steward assignment/rotation; views aggregates; exports CSV/Excel.

### 2.2 Member
Sees and edits **only their own** data; views personal history, progress,
consistency, total self-reported amount; accesses resources; receives reminders.
Cannot see others' amounts/details or admin analytics.

### 2.3 Progress Steward (rotational)
Sees subgroup **Check-In Status** (checked-in / not-checked-in) **only** — never
amounts, never member detail beyond their own subgroup, never admin dashboards.

**Enforcement requirements (A6):**
- Steward-reachable reads are **constructor-projection queries** selecting only
  `(memberId, periodLabel, checkedIn)` — the `amount` column is never loaded on a
  steward path. (There is no in-memory object holding the amount to leak.)
- All reporting/aggregate endpoints are **class-level `@PreAuthorize("hasRole('ADMIN')")`** so a new endpoint is admin-only by default.
- An **architecture test fails CI** if any STEWARD-reachable controller method
  returns a type with an `amount` field.
- Service-layer principal filtering remains as defense-in-depth; the *primary*
  guarantee is that the query cannot return the column.

---

## 3. System Requirements & Feature List

### 3.1 Onboarding & Membership Management

**Payment & provisioning (A1–A3, A5):**
- Onboarding is **self-serve**: a Member fills a pre-payment form (name, email,
  investment frequency, amount band, **timezone**) and pays the **Cohort Entry
  Payment** via Paystack. **One transaction = one Member.**
- Account creation is triggered **only by the verified `charge.success` webhook**
  (HMAC-SHA512 over the raw body; invalid → 401). The redirect callback is *not*
  confirmation.
- **Idempotency:** `payment_references(reference UNIQUE, email, status, processed_at)`
  with `status ∈ {RECEIVED, ONBOARDED}`. New/`RECEIVED` → onboard then flip to
  `ONBOARDED`; `ONBOARDED` → idempotent 200. Member creation keyed on
  `paystack_reference` (unique) — retries cannot double-create.
- **The raw Paystack payload is never persisted or logged** (A10). Only
  `reference`, `email`, `amount`, `custom_fields` are extracted.
- On `charge.success`, the system creates the Member, generates a `1MC-XXXXX`
  Member Code, assigns the cohort, then fires `MemberOnboardedEvent`.
- **Admin no-payment path** (`POST /admin/members`) exists separately for
  grandfathered/out-of-band members — it does not touch Paystack.

**Member data stored:** Name, Email, Member Code, Cohort, Investment frequency,
Investment amount band, **`zone_id`**. **No bank details. No proof. No raw
payment payload.**

### 3.2 Authentication & Member Check-In System

**Authentication (A4, A5):**
- Identity = **email or Member ID**. Credential = one of: BCrypt password,
  Google OAuth (Apple deferred) — all resolving to the same payment-provisioned
  Member.
- The welcome email carries a **single-use, expiring activation (set-password)
  link**, not a magic login link.
- **Token spec:** `auth_tokens(member_id, token_hash, purpose ∈ {ACTIVATION,
  PASSWORD_RESET}, expires_at, consumed_at)`. Stored as a **hash**, never plain.
  **Single-use** via `consumed_at`. **Expiry** 24–72h (activation), shorter for
  reset. JWT issued on success (short access token + longer refresh, HMAC-SHA256).
- **OAuth is sign-in/linking only** — never creates a Member. Matching
  Google-verified email → log in + link `google_subject`. Unknown email →
  **bounce to payment**. `password_hash` is **nullable** (Google-only members).
- **Email mismatch** (Paystack email ≠ Google email) → fall back to the
  set-password link sent to the Paystack email. No multi-email linking at MLP.

**Check-in period model (A7):**
- Investment frequency is **per member** — WEEKLY / MONTHLY / QUARTERLY
  (7 / 30 / 90 days). `nextCheckInDue` is computed on plan confirmation in the
  member's `zone_id`.
- One check-in per period (validated by `(member_id, period_label)`); admin may
  allow late submissions.
- On submit: persist check-in, advance `nextCheckInDue`, fire
  `CheckInSubmittedEvent`, **cancel-and-reschedule** the JobRunr reminder job.
- **No screenshots, no transaction reference, no proof.** Trust-based.
- Plan changes apply to **future periods only**; history is never rewritten.

### 3.3 Admin Dashboard & Reporting
Member list/profiles; check-in status by month/quarter/year; real-time inactive
detection; aggregates (per month, per cohort, YTD); CSV (OpenCSV) and Excel
(Apache POI `.xlsx`) export. All reporting endpoints are admin-gated at class
level (A6).

### 3.4 Subgroups & Accountability (A8)

- **Automated subgroups (~6 members).** Assignment ladder (same cohort only):
  exact **frequency + amount band** with < 6 members → **frequency-only** fallback
  → create new subgroup (first member becomes initial steward). Concurrent
  onboarding is guarded by a pessimistic read so two events don't both create a
  new subgroup.
- **Hard size cap of 8.** Merges prefer the *smallest* compatible subgroup with
  room under 8; if none, the remnant stays and an admin alert is raised.
- **Member dropout** (`MemberDroppedOutEvent`): if a subgroup falls below **3
  active** members, merge via the same compatibility ladder; if the dropped
  member was the active steward, early rotation fires immediately.
- **Subgroup-health sweep** (recurring JobRunr): flags any subgroup with < 3
  **active** members — whether by dropout, slow drift, or being a stale solo
  group — and attempts merge or raises an admin alert. (Closes the "solo subgroup
  never heals" gap that event-only logic missed.)
- **Steward rotation** defaults to every 60 days (`stewardRotationDays`,
  admin-configurable per cohort), scheduled as a **per-steward JobRunr job at
  `expires_at`** (store `rotation_job_id` to cancel on override/early rotation).
- **Steward selection = least-recently-served (LRU):** `MIN(last_steward_at)`
  among `status = ACTIVE` subgroup members (NULL first), excluding the outgoing
  steward — **not** positional round-robin (which breaks under churn).
- **Admin override** of any subgroup/steward assignment at any time.

### 3.5 Notifications & Reminders (A7)
- `notification` module is the single outbound hub; persists a `Notification`
  record per dispatch (audit trail). Email + in-app; WhatsApp not replaced, SMS
  future.
- **Reminders** are per-member JobRunr jobs scheduled at the member's local
  due-moment (in `zone_id`) minus lead time — not a daily scan.
- **Recurring JobRunr sweeps:** inactivity (overdue → `MemberInactiveEvent`;
  ≥ 4 months → `MemberDeactivatedEvent` + admin alert; reactivation requires
  admin approval), congratulations (3/6/12 consecutive periods), subgroup-health.
- Admin-triggered reminders + broadcast announcements.

### 3.6 Privacy & Data Visibility
- Members: own data only. Stewards: Check-In Status only. Admin: all.
- Enforced at the **query layer** (A6), not the UI.
- **No financial account information, no screenshots, minimal data collection.**

### 3.7 Member Progress Visibility
Personal check-in history; consistency streak (consecutive completed periods);
total self-reported amount invested. **No comparison to other members anywhere.**

### 3.8 Resources & Learning Hub
Webinar recordings, templates, financial-education resources, Money-Fridays
archives. YouTube resources are **embedded** (`resource_url` iframe) — never
downloaded/stored.

### 3.9 AI-Assisted Support (A11)
- Educational financial-literacy assistant (Gemini Flash). **Canonical scope
  (Business Rules §7):** future value, present value, amortization, ordinary
  annuity (FV), annuity due (PV of annuity), + general financial education.
- **Two deterministic guardrails behind the system prompt:** (1) the `ai` module
  depends only on `common`, so it has **no code path to member data**; (2) an
  "educational only — not financial advice" disclaimer is **appended in code** to
  every response (jailbreak-proof).
- Out-of-scope/unanswerable → **decline gracefully** + point to learning hub (no
  admin escalation at MLP). **Prompt + log, no input pre-filter.**
- Vertex AI outage → **503 + friendly body**; frontend disables chat input.
- **Chat memory:** `ai_chat_logs` carries `conversation_id`; bounded load
  (`LIMIT 20`); **90-day JobRunr retention sweep**; member self-delete; clear via
  `DELETE /ai/chat/{conversationId}`.
- **Rate limit:** stateless **`COUNT` over `ai_chat_logs`** scoped to the
  member's local day (no in-memory counter, no reset job). Threshold externalized
  (`ai.assistant.rate-limit`, value pending Desmond).

---

## 4. Non-Functional Requirements
- **Mobile-first**, simple, low-friction UI.
- Secure authentication (BCrypt, JWT, hashed single-use tokens).
- **Scalable to 5,000+ members, 100+ per cohort, multiple app instances** — no
  per-instance mutable state (A7, A11).
- **Timezone-correct** scheduling for a global membership (A7).
- Reliable email delivery.
- **Append-only audit trail** for check-in mutations (A9) and a `Notification`
  log for all outbound communication.
- Schema managed by **Liquibase** (changesets with rollback) (A12).
- Data recovery via backups.
- Modular monolith (Spring Modulith); `ModularityTest` enforces module
  boundaries on every build.

---

## 5. Goals & Success Metrics
**Product goals:** reduce manual admin work; improve participation/consistency
visibility; help members see personal progress; support accountability without
exposing financial data; grow beyond WhatsApp.

**Key metrics:** admin identifies inactive members in < 1 min; member completes a
check-in in < 2 min; member clearly sees history, consistency, and personal total;
reduced manual reminders/screenshots; improved month-over-month consistency.

---

## 6. Risks & Mitigation

| Risk | Mitigation |
|---|---|
| Members stop checking in | Automated per-member JobRunr reminders + inactivity sweep + admin alerts |
| Privacy concerns reduce adoption | Query-level role visibility (A6); minimal data; no proof/financial data |
| Members don't adopt | Mobile-first, fast, low-friction flows |
| Accountability weakens over time | Inactivity detection + private admin follow-up + subgroup-health sweep |
| Discomfort sharing financials | No screenshots/bank details; only admin sees amounts; stewards see status only |
| **Paying member never gets an account** (new) | Webhook-gated creation + `RECEIVED→ONBOARDED` self-heal on retry (A3) |
| **Amounts leak to stewards** (new) | Projection queries + class-level admin gating + CI architecture test (A6) |
| **Wrong-timezone reminders** (new) | `members.zone_id` drives all due-date math (A7) |
| **Edit-history tampering** (new) | Append-only `check_in_revisions` (A9) |
| **AI gives investment advice** (new) | Architectural data isolation + code-appended disclaimer + graceful decline (A11) |

---

## 7. Implementation Decisions

- **Architecture:** Spring Modulith modular monolith; cross-module side-effects via
  application events only; `notification` is the single outbound hub.
- **Schema deltas vs the original plan** are catalogued in `schema-deltas.md`. Net
  new/changed: `members` (+`paystack_reference` unique, `google_subject`,
  `zone_id`, `last_steward_at`, `reminder_job_id`; `password_hash` nullable);
  `auth_tokens`; `progress_stewards` (+`rotation_job_id`); `check_ins` (drop
  proof_*, +`deleted_at`); `check_in_revisions` (append-only); `payment_references`
  (+`status`); `ai_chat_logs` (+`conversation_id`); `member_consents` omitted.
- **Scheduling:** JobRunr (Postgres-backed) for per-entity jobs + recurring sweeps;
  no `@Scheduled`. JobRunr and Spring Modulith event tables are auto-created (not
  Liquibase-managed).
- **Onboarding event chain:** `PaymentSuccessEvent → MemberOnboardedEvent →
  {SubgroupAssignedEvent → StewardAssigned, Welcome email}`. Persisted events
  survive restart.
- **API contracts (selected):** `POST /payments/initialize` (public);
  `POST /webhook/paystack` (public, HMAC-verified); `POST /members/me/investment-plan`;
  `POST /check-ins`; steward `GET …/status` (projection only);
  `POST /admin/members` (no-payment path); `PUT /admin/members/{id}/reactivate`;
  `DELETE /ai/chat/{conversationId}`.

---

## 8. Testing Decisions

**What makes a good test here:** assert **external behavior at module seams**, not
internals. Prefer the highest seam — the module public API (`MemberApi`,
`CohortApi`, etc.) and the **event boundary** — over reaching into services.

- **`ModularityTest`** — `ApplicationModules.verify()` passes on every build.
- **Steward-visibility architecture test** — fails if any STEWARD-reachable
  controller method returns an `amount`-bearing type (A6). This is the
  highest-value new test; it guards the hardest invariant structurally.
- **Webhook/onboarding** — signature verification; `charge.success`-only; the
  `RECEIVED→ONBOARDED` idempotency path (duplicate, and crash-then-retry); no
  double-create on the same `paystack_reference`.
- **Auth** — activation token single-use + expiry; OAuth match → login, unknown
  email → bounce (never creates a Member); email-mismatch fallback.
- **Subgroup assignment** — fill existing, freq-only fallback, new-group creation,
  cap-8 merge, < 3 merge, solo-group health sweep, LRU selection excluding ghosts.
- **Schedulers (JobRunr)** — reminder fires at member-local due moment; plan
  change cancels-and-reschedules; inactivity 4-month threshold; LRU rotation;
  retention sweep.
- **Audit** — every check-in edit/delete writes a `check_in_revisions` row; no
  destructive update/delete.
- **AI** — rate-limit `COUNT` enforcement across the local-day boundary; disclaimer
  always present; outage → 503.
- **Integration:** **Testcontainers** (real PostgreSQL) for all repository/query
  tests — especially the projection queries that must never select `amount`.

---

## 9. Out of Scope (MLP)
- **Proof / screenshot upload** and `member_consents` (A10) — deferred, may return
  post-MLP as a strictly opt-in, consent-versioned, auto-expiring feature.
- **Apple sign-in** — deferred; Google only at MLP.
- **Multi-email linking** for OAuth mismatch (A5) — fallback is the set-password
  link.
- **SMS / WhatsApp** automation — email + in-app only at MLP.
- **RAG** over learning resources — `transcript`/`pgvector` reserved, not built.
- **Admin escalation pathway** for unanswerable AI questions (A11).
- **Volunteer/opt-out steward selection** — Phase-Next; LRU is the MLP default.

---

## 10. Further Notes / Open (pending Desmond)
- **Exact `ai.assistant.rate-limit` value** — mechanism is settled (A11); only the
  number is open. Placeholder `20`/day, changeable in config without a deploy.
- **YouTube learning-hub seeding** — whether to pre-seed Desmond's first 5 videos
  at launch (needs the URLs) or ship the hub empty for admin upload. No build
  blocked either way.
- The original sequence-diagram **PDF still shows the v1 (Admin-pays) flow** and
  should be archived in favor of `docs/sequence-diagram.md` (corrected, Mermaid).
