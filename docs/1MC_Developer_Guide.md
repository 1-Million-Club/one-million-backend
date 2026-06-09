# 1 Million Club (1MC) — Developer Build Guide

**Prepared for:** Jesse (Developer)
**Stack:** Spring Boot · Spring Modulith · PostgreSQL · Paystack · JobRunr · Spring AI (Gemini Flash) · AWS S3
**Architecture:** Modular Monolith via Spring Modulith
**Platform target:** Web-first

---

> **⚠️ DECISION UPDATES (2026-06-09) — these override the text below where they conflict.**
> See `docs/adr/` and `CONTEXT.md`.
> - **ADR 0001** — Cohort Entry Payment is **self-serve** (one Paystack txn = one Member); the
>   sequence diagram's "Admin pays" lifeline is wrong. Idempotency uses a `RECEIVED → ONBOARDED`
>   status with member creation keyed on `paystack_reference`.
> - **ADR 0002** — Accounts are created **only** by payment. OAuth is **sign-in only** (never
>   registers); `password_hash` is nullable; the welcome email carries a single-use
>   **activation/set-password** link, not a magic login link.
> - **ADR 0003** — **JobRunr replaces `@Scheduled`** for reminders & steward rotation (per-member
>   jobs) and runs the recurring sweeps. New `members.zone_id` drives all due-date math.
> - **ADR 0004** — **Proof upload is OUT of MLP** (Phase 6.3 below is deferred). The raw Paystack
>   payload is never persisted or logged.
> - Steward visibility is enforced by **constructor-projection queries** (amount column never
>   selected on the steward path) + an architecture test, not by service-layer field omission.

---

## Table of Contents

1. [Project Overview](#1-project-overview)
2. [Architecture Philosophy — Spring Modulith](#2-architecture-philosophy--spring-modulith)
3. [Project Structure](#3-project-structure)
4. [Module Boundaries & Event Chain](#4-module-boundaries--event-chain)
5. [Domain Model & Database Schema](#5-domain-model--database-schema)
6. [Phase-by-Phase Build Guide](#6-phase-by-phase-build-guide)
   - [Phase 1 — Foundation](#phase-1--foundation)
   - [Phase 2 — Paystack Payment & Webhook](#phase-2--paystack-payment--webhook)
   - [Phase 3 — Member Flow](#phase-3--member-flow)
   - [Phase 4 — Subgroups & Stewards](#phase-4--subgroups--stewards)
   - [Phase 5 — Notifications & Schedulers](#phase-5--notifications--schedulers)
   - [Phase 6 — Reporting, Resources & Proof Uploads](#phase-6--reporting-resources--proof-uploads)
   - [Phase 7 — AI Assistant](#phase-7--ai-assistant)
7. [Business Rules Reference](#7-business-rules-reference)
8. [Security & Privacy Reference](#8-security--privacy-reference)
9. [Configuration Reference](#9-configuration-reference)
10. [Open Questions (Pending Desmond)](#10-open-questions-pending-desmond)
11. [Search String Index](#11-search-string-index)

---

## 1. Project Overview

The 1 Million Club (1MC) is a **financial accountability platform** that replaces the current WhatsApp-and-spreadsheet workflow with a structured digital system. The core philosophy is **trust-based accountability** — members self-report their investments without submitting proof, and the platform enforces consistency through reminders, subgroup accountability, and progress visibility.

The platform serves three user roles. **Admins** (Desmond and support staff) have full visibility and management control. **Members** are investment club participants who can only see their own data. **Progress Stewards** are a rotational role within each subgroup who can view check-in status (checked-in vs. not checked-in) but never amounts or personal financial details.

Membership flows entirely through **Paystack** — a member pays, the webhook fires, and the system handles everything automatically from account creation to subgroup assignment. The admin's role shifts from manual coordination to strategic oversight.

---

## 2. Architecture Philosophy — Spring Modulith

### Why Spring Modulith

The standard **package-by-layer** approach (grouping all controllers together, all services together, all repositories together) produces tightly coupled code where any service can call any other service unchecked. Spring Modulith enforces **package-by-feature**, where each domain concept (payment, member, subgroup, etc.) is a self-contained module with explicit public APIs and enforced boundaries.

The critical rule: **modules communicate exclusively through Spring Application Events**, not direct service calls. `OnboardingService` never calls `SubgroupService` directly — it fires a `MemberOnboardedEvent`, and `SubgroupService` reacts to it. This keeps modules genuinely independent.

A `ModularityTest` class — a single test that calls `ApplicationModules.verify()` — runs on every build and **fails CI** the moment any module accesses another module's internals. This makes the architecture self-enforcing.

### Key Concepts to Understand Before Building

- **Module** — a direct sub-package of the base package (e.g. `com.millionclub.member`)
- **Public API** — a class in the module's root package, accessible to other modules (e.g. `MemberApi.java`)
- **Internal** — everything in sub-packages (e.g. `member/service/`, `member/dto/`) — inaccessible to other modules
- **OPEN module** — a module marked with `@ApplicationModule(type = OPEN)` whose all types are accessible (used for `common/`)
- **Named Interface** — a package-level annotation exposing specific types (used for shared events)
- **`@ApplicationModuleListener`** — the annotation for event listeners within modules, replacing direct cross-module calls

### Search Strings
- YouTube: `"Spring Modulith tutorial Spring Boot modular monolith"`
- YouTube: `"Spring Modulith application events inter-module communication"`
- Article: `"Spring Modulith reference documentation spring.io"`
- Article: `"package by feature vs package by layer Spring Boot"`
- Article: `"JetBrains Spring Modulith IntelliJ IDEA 2026"` *(the exact article you shared)*

---

## 3. Project Structure

The full package layout under `com.millionclub` follows the modular monolith convention. Each top-level package is a module. The `common` module is marked OPEN and shared freely. All other modules expose only what they need to via public API classes or named interfaces.

```
com.millionclub/
├── MillionClubApplication.java
├── common/              ← OPEN module
├── config/              ← Infrastructure config (not a module)
├── auth/
├── payment/
├── webhook/
├── onboarding/
├── cohort/
├── member/
├── subgroup/
├── checkin/
├── notification/
├── steward/
├── reporting/
├── proof/
├── resource/
└── ai/
```

The `config/` package sits outside the module system — it contains Spring configuration beans (`SecurityConfig`, `PaystackConfig`, `AwsS3Config`, `MailConfig`, `AiConfig`, `SchedulerConfig`, `WebConfig`) that the framework needs at bootstrap time and are not business modules.

Each module follows an internal structure of `controller/`, `service/`, `repository/`, `domain/`, `dto/`, and `events/` sub-packages — all internal except for the public API class at the module root and any named interface packages.

---

## 4. Module Boundaries & Event Chain

### Module Dependency Map

Each module declares its `allowedDependencies` in a `package-info.java` file. No module may use another module's internals — only its public API class.

| Module | Allowed Dependencies |
|---|---|
| `webhook` | `common` |
| `onboarding` | `common`, `cohort` |
| `payment` | `common` |
| `cohort` | `common` |
| `member` | `common`, `cohort` |
| `subgroup` | `common`, `member` |
| `steward` | `common`, `subgroup` |
| `checkin` | `common`, `member`, `cohort` |
| `notification` | `common`, `member` |
| `reporting` | `common`, `member`, `cohort`, `checkin` |
| `proof` | `common`, `member`, `checkin` |
| `resource` | `common` |
| `ai` | `common` |

### Full Event Chain

Every cross-module side effect flows through an event. The `notification` module is the **single outbound communication hub** — it listens to events from all other modules and is the only module that sends emails or in-app notifications.

```
PaystackWebhookService
  └── fires PaymentSuccessEvent
        └── OnboardingService (listener)
              ├── creates Member, generates MemberCode, assigns Cohort
              └── fires MemberOnboardedEvent
                    ├── SubgroupService (listener)
                    │     ├── assigns Subgroup
                    │     └── fires SubgroupAssignedEvent
                    │           └── StewardService (listener) → assigns Steward
                    └── NotificationService (listener) → Welcome Email

CheckInService
  └── fires CheckInSubmittedEvent
        └── NotificationService (listener) → Confirmation Email

InactivityScheduler
  ├── fires MemberInactiveEvent
  │     └── NotificationService → Missed Check-In Reminder
  └── fires MemberDeactivatedEvent (4 months)
        ├── NotificationService → Deactivation Notice
        └── AdminAlertService → Dashboard Alert

StewardRotationScheduler
  └── fires StewardRotatedEvent
        └── NotificationService → Notifies outgoing + incoming Steward

MemberService
  └── fires MemberDroppedOutEvent
        ├── SubgroupService → merge/reassign subgroup
        └── StewardService → early rotation if dropout was active steward

CongratulationsScheduler
  └── fires ConsistencyMilestoneEvent
        └── NotificationService → Congratulations Email

ReminderScheduler
  └── fires CheckInDueEvent
        └── NotificationService → Check-In Reminder Email

ProofStorageService
  └── fires ProofUploadedEvent
        └── NotificationService → Upload Confirmation Email

ProofExpiryScheduler
  └── fires ProofExpiredEvent
        └── NotificationService → Proof Deletion Notice
```

### Full Event Inventory

| Event | Fired By | Listeners |
|---|---|---|
| `PaymentSuccessEvent` | `webhook` | `onboarding` |
| `MemberOnboardedEvent` | `onboarding` | `subgroup`, `notification` |
| `SubgroupAssignedEvent` | `subgroup` | `steward` |
| `SubgroupReassignedEvent` | `subgroup` | `notification` |
| `CheckInSubmittedEvent` | `checkin` | `notification` |
| `CheckInDueEvent` | `notification (scheduler)` | `notification` |
| `MemberInactiveEvent` | `notification (scheduler)` | `notification` |
| `MemberDeactivatedEvent` | `notification (scheduler)` | `notification`, `admin` |
| `MemberDroppedOutEvent` | `member` | `subgroup`, `steward` |
| `StewardRotatedEvent` | `steward (scheduler)` | `notification` |
| `ConsistencyMilestoneEvent` | `notification (scheduler)` | `notification` |
| `ProofUploadedEvent` | `proof` | `notification` |
| `ProofExpiredEvent` | `proof (scheduler)` | `notification` |

---

## 5. Domain Model & Database Schema

### Entity Overview

Every entity maps to one database table. Foreign key relationships enforce referential integrity. **Liquibase** manages all schema changes through changelogs under `src/main/resources/db/changelog/` — a master changelog (`db.changelog-master.yaml`) including one changeset file per table. Each changeset has a stable `id`/`author` and a `rollback` block.

**`members`** — core identity record. Stores `member_code` (format: `1MC-XXXXX`), `name`, `email`, `password_hash`, `role` (ADMIN / MEMBER), and `status` (ACTIVE / INACTIVE / DEACTIVATED). The `deactivated_at`, `deactivation_reason`, `reactivated_at`, `reactivated_by`, and `voluntary_exit_at` fields handle the full member lifecycle.

**`cohorts`** — represents a cohort (group of ~60–100 members). Stores `name`, `start_date`, `check_in_frequency` (WEEKLY / MONTHLY / QUARTERLY / ANNUALLY), `steward_rotation_days` (default 60), and `status` (ACTIVE / CLOSED).

**`cohort_memberships`** — the join between a member and a cohort. A member may only have one ACTIVE membership at a time, enforced via a partial unique constraint on `(member_id) WHERE status = 'ACTIVE'`. Also stores `joined_at`.

**`investment_plans`** — a member's declared investment intent. Stores `investment_type` (STOCKS / MUTUAL_FUNDS / FIXED_DEPOSIT / OTHER), `frequency` (WEEKLY / MONTHLY / QUARTERLY), `amount_band`, and `next_check_in_due`. Set after onboarding, may be updated (changes apply to future periods only).

**`subgroups`** — a group of ~6 members within a cohort. Stores `cohort_id`, `frequency`, `amount_band`, and `name`. Frequency and amount band are set at creation time from the first member's Paystack custom fields.

**`subgroup_memberships`** — join between a member and a subgroup. Stores `joined_at`.

**`progress_stewards`** — tracks steward assignments per subgroup. Stores `subgroup_id`, `member_id`, `assigned_at`, `expires_at` (assigned_at + stewardRotationDays), and `status` (ACTIVE / ROTATED).

**`check_ins`** — the core member activity record. Stores `member_id`, `cohort_id`, `period_label` (e.g. `"2025-03"`), `investment_type`, `amount`, `submitted_at`, `is_late`, `proof_url` (nullable — reserved), `proof_uploaded_at`, `proof_expires_at`, and `proof_deleted_at`.

**`notifications`** — outbound communication log. Stores `member_id`, `type` (REMINDER / INACTIVITY_ALERT / ANNOUNCEMENT / CONGRATULATIONS / DEACTIVATION_WARNING), `channel` (EMAIL / IN_APP), `sent_at`, and `triggered_by` (SYSTEM / ADMIN).

**`admin_alerts`** — dashboard alerts for admin action. Stores `member_id`, `type` (MISSED_CHECKIN / REPEATED_INACTIVITY), `created_at`, `resolved_at`, and `resolved_by`.

**`resources`** — learning hub content. Stores `title`, `type` (WEBINAR / TEMPLATE / GUIDE / MONEY_FRIDAY / YOUTUBE), `file_url` (nullable — for S3 uploads), `resource_url` (nullable — for YouTube embeds), `transcript` (nullable — reserved for future RAG ingestion), `ingested_at` (nullable), `uploaded_by`, and `uploaded_at`. At least one of `file_url` or `resource_url` must be non-null — enforced at the service layer.

**`payment_references`** — idempotency guard against duplicate Paystack webhook deliveries. Stores `reference` (unique), `email`, and `processed_at`. A webhook is rejected immediately if its reference already exists in this table.

**`member_consents`** — GDPR consent tracking for the optional proof upload feature. Stores `member_id`, `consent_type` (PROOF_UPLOAD), `consented_at`, `consent_version`, `ip_address`, and `withdrawn_at`.

**`ai_chat_logs`** — persistent chat history per member. Stores `member_id`, `role` (USER / ASSISTANT), `content`, and `created_at`. Loaded on session start to restore conversation context across restarts.

### Changelog Order

Changesets must respect foreign key dependencies; the master changelog includes them in this order: `members` → `cohorts` → `cohort_memberships` → `investment_plans` → `subgroups` → `subgroup_memberships` → `progress_stewards` → `check_ins` → `check_in_revisions` → `auth_tokens` → `notifications` → `admin_alerts` → `resources` → `payment_references` → `ai_chat_logs` → `pgvector extension`. (`member_consents` is omitted — proof is out of MLP, ADR 0004; see `schema-deltas.md` for column-level changes.)

### Search Strings
- YouTube: `"Liquibase Spring Boot tutorial changelog"`
- YouTube: `"Spring Data JPA entity relationships one to many"`
- Article: `"Liquibase changeset best practices rollback"`
- Article: `"partial unique index PostgreSQL WHERE clause"`

---

## 6. Phase-by-Phase Build Guide

---

### Phase 1 — Foundation

**Goal:** A running Spring Boot application with a connected database, working JWT authentication, and the `ModularityTest` passing from day one.

#### 1.1 Project Setup
Bootstrap the project via Spring Initializr with Spring Web, Spring Data JPA, Spring Security, Spring Validation, Liquibase, and PostgreSQL driver. Add the Spring Modulith BOM and its `starter-core`, `starter-jdbc`, and `starter-test` dependencies manually in `pom.xml`.

Create three `application.properties` files — base, `dev`, and `prod`. In `dev`, point to a local PostgreSQL instance (or use Docker Compose to spin one up). All secrets (Paystack keys, JWT secret, DB password) must be **environment variables**, never hardcoded.

#### 1.2 ModularityTest First
Write the `ModularityTest` before writing any module code. It will pass trivially at first and grow more meaningful as modules are added. Running it from the start builds the habit of catching boundary violations early.

#### 1.3 JWT Authentication
Implement the `auth` module with login and token refresh. The JWT filter (`JwtAuthFilter`) extends `OncePerRequestFilter` and intercepts every request to populate the `SecurityContext`. Role hierarchy flows ADMIN → STEWARD → MEMBER.

The `SecurityConfig` defines which endpoints are public (login, Paystack webhook, payment initialization) and which require authentication. CSRF should be disabled since the API is stateless.

#### 1.4 Common Module
Build the `common` module first — `enums`, `exception`, `response`, and `util` packages. Mark it OPEN in `package-info.java`. All other modules depend on it. `GlobalExceptionHandler` lives here, annotated with `@RestControllerAdvice`, mapping typed exceptions to HTTP responses.

The `MemberIdGenerator` utility generates sequential `1MC-XXXXX` codes using a zero-padded counter. The `HmacUtil` utility performs HMAC-SHA512 signature verification (reused by the webhook controller). `DateUtil` centralizes all date arithmetic — `nextCheckInDue` calculation, overdue period detection, and months-of-inactivity computation.

#### 1.5 Cohort Module
Build `CohortService` with CRUD operations and cohort configuration. The `stewardRotationDays` field defaults to 60 but is admin-configurable per cohort.

#### Key Search Strings
- YouTube: `"Spring Boot JWT authentication tutorial 2024"`
- YouTube: `"Spring Security role-based access control REST API"`
- YouTube: `"Spring Boot PostgreSQL Docker Compose setup"`
- Article: `"Spring Modulith ModularityTest verify application modules"`
- Article: `"Spring Boot ConfigurationProperties externalized config"`

---

### Phase 2 — Paystack Payment & Webhook

**Goal:** Members can pay via Paystack, the webhook fires, and onboarding begins automatically.

#### 2.1 Payment Initialization
The `payment` module exposes `POST /payments/initialize`. The member fills a pre-payment form (name, email, investment frequency, amount band) and submits it. The backend calls **Paystack's Initialize Transaction API** with the member's email, the cohort entry amount, a `callback_url`, and `metadata.custom_fields` carrying `investment_frequency` and `investment_band`.

Paystack returns an `authorizationUrl`. The frontend redirects the member to that URL for payment. The `callback_url` brings them back to a "Awaiting confirmation..." screen after payment — actual onboarding is triggered by the webhook, not the callback.

#### 2.2 Paystack Webhook
The `webhook` module exposes `POST /webhook/paystack` as a **public endpoint** (no JWT required — Paystack calls it directly). The first thing the controller does is verify the `x-paystack-signature` header against the raw request body using HMAC-SHA512 with the webhook secret. Any request that fails signature verification is rejected immediately with a 401.

Only `charge.success` events trigger onboarding. All other event types are acknowledged and ignored.

#### 2.3 Idempotency Guard
Before any processing, `PaystackWebhookService` checks the `payment_references` table for the incoming `reference`. If it exists, the event is a duplicate delivery and is silently ignored. If not, the reference is inserted immediately (before onboarding begins) to prevent race conditions on concurrent deliveries.

#### 2.4 Onboarding Orchestration
`OnboardingService` runs within a single `@Transactional` boundary and sequences: member creation → `1MC-XXXXX` ID generation → cohort assignment → fire `MemberOnboardedEvent`. The event carries the member ID, frequency, and amount band. `SubgroupService` listens, assigns the subgroup, and fires `SubgroupAssignedEvent`. `StewardService` listens and assigns the initial steward. `NotificationService` listens to `MemberOnboardedEvent` and sends the welcome email with the login link.

Because events are persisted via `spring-modulith-starter-jdbc`, the full chain survives a server restart mid-processing.

#### Key Search Strings
- YouTube: `"Paystack API integration tutorial initialize transaction"`
- YouTube: `"Paystack webhook Spring Boot Java implementation"`
- Article: `"Paystack Initialize Transaction API documentation"`
- Article: `"Paystack webhook signature verification HMAC SHA512"`
- Article: `"Spring @Transactional event publishing Spring Modulith"`
- Article: `"idempotent webhook processing Spring Boot"`

---

### Phase 3 — Member Flow

**Goal:** Members can log in, declare their investment plan, submit check-ins, and view their personal dashboard.

#### 3.1 Member Login
Members receive an access link via the welcome email. The link leads to the sign-up/login page where they authenticate with email and password. Google/Apple sign-in is listed as a desired option.

#### 3.2 Investment Plan Setup
After first login, the member is directed to the investment plan screen. They select investment type, frequency, and amount band via dropdowns. On confirmation, `InvestmentPlan` is persisted and `nextCheckInDue` is calculated immediately using their declared frequency (7 days for weekly, 30 for monthly, 90 for quarterly). This date feeds the `ReminderScheduler` directly.

Plan changes are permitted but **apply to future check-in periods only** — existing history is never retroactively altered.

#### 3.3 Check-In Submission
The check-in form pre-fills the member's investment plan details (editable). The member selects the check-in period, enters the self-reported amount, and submits. The system validates that a check-in for this period doesn't already exist for this member (one check-in per period). On success, `CheckInSubmittedEvent` fires and `nextCheckInDue` advances to the next period.

No screenshots, no transaction references, no proof — the system operates entirely on trust.

#### 3.4 Member Dashboard
The member dashboard exposes check-in history over time, a consistency indicator (streak of consecutive completed periods), and the total self-reported amount invested. No comparison with other members is shown anywhere.

#### Key Search Strings
- YouTube: `"Spring Boot Google OAuth2 login tutorial"`
- YouTube: `"Spring Data JPA custom query JPQL tutorial"`
- Article: `"Spring Security OAuth2 client Google Apple sign-in"`
- Article: `"one check-in per period unique constraint JPA"`

---

### Phase 4 — Subgroups & Stewards

**Goal:** Members are automatically grouped, stewards are assigned, and the rotation runs on schedule.

#### 4.1 Subgroup Assignment Algorithm
When `MemberOnboardedEvent` fires, `SubgroupService` queries for an existing open subgroup in the same cohort matching the member's `frequency` and `amountBand` with fewer than 6 members. If found, the member joins it. If not, a new subgroup is created and the member becomes its first member and initial steward.

The query is a `@Lock`-annotated pessimistic read to prevent two concurrent onboarding events from both creating a new subgroup simultaneously.

#### 4.2 Steward Assignment
When `SubgroupAssignedEvent` fires, `StewardService` checks whether the subgroup already has an active steward. If not (i.e. this is the subgroup's first member), this member is assigned as steward with `expires_at = assigned_at + cohort.stewardRotationDays`.

#### 4.3 Steward Rotation (JobRunr — see ADR 0003)
Rotation is scheduled per steward: when a `ProgressSteward` is assigned, a JobRunr job is
scheduled at `expires_at`. When it fires, `StewardService` selects the **least-recently-served
ACTIVE member** of the subgroup (`MIN(last_steward_at)`, NULL first, excluding the outgoing
steward) — *not* a positional `joined_at` round-robin, which breaks under churn. It creates a new
`ProgressSteward` record, marks the old one ROTATED, schedules the next rotation job, and fires
`StewardRotatedEvent`. Store the JobRunr `jobId` so manual override or early rotation can cancel it.

#### 4.4 Member Dropout & Subgroup Health
When a member exits mid-cohort (`MemberDroppedOutEvent`), `SubgroupService` checks the remaining
subgroup size. If it falls below 3 **active** members, it merges with the smallest compatible
subgroup that has room under a hard cap of 8, following a strict same-cohort compatibility ladder:
(freq + band) → (freq only) → admin override. Never merge across cohorts; never exceed 8. If the
dropped member was the active steward, `StewardService` triggers early rotation immediately.

Because the event-driven merge only fires on dropout, it misses subgroups that are *born* below
threshold (a sole first member is also the steward) or drift down slowly. A **recurring JobRunr
subgroup-health sweep** therefore flags any subgroup with < 3 active members — however it got
there — and attempts a merge via the same ladder, else raises an admin alert. (Volunteer/opt-out
steward selection is noted as Phase-Next.)

#### Key Search Strings
- YouTube: `"Spring Boot @Scheduled cron job tutorial"`
- YouTube: `"pessimistic locking Spring Data JPA @Lock"`
- Article: `"Spring @Scheduled fixedRate cron expression examples"`
- Article: `"round-robin assignment algorithm Java"`
- Article: `"Spring Modulith @ApplicationModuleListener event handling"`

---

### Phase 5 — Notifications & Schedulers

**Goal:** Automated reminders, inactivity detection, deactivation, and congratulations all run without manual admin intervention.

#### 5.1 Notification Architecture
`NotificationService` is the **single outbound hub** — every email and in-app notification routes through it. It persists a `Notification` record for every dispatch, giving the admin an audit trail. It delegates actual email delivery to `EmailService`, which wraps `JavaMailSender` and renders Thymeleaf HTML templates.

Thymeleaf email templates live under `resources/templates/emails/` — one template per notification type: `welcome.html`, `reminder.html`, `missed-checkin.html`, `congratulations.html`, `deactivation-warning.html`, `announcement.html`.

#### 5.2 Reminders (JobRunr per-member — see ADR 0003)
Reminders are **not** a daily scan. When a member checks in (or sets/changes their plan), a JobRunr
job is scheduled at their local due-moment minus the lead time, computed in the member's `zone_id`.
When it fires it raises `CheckInDueEvent` and `NotificationService` sends the email. The pending
reminder `jobId` is stored on the member/investment plan so a plan change can **cancel-and-reschedule**.

#### 5.3 Inactivity Sweep (JobRunr recurring)
`InactivitySweep` is a recurring JobRunr job (daily). It queries members who have not submitted a check-in beyond their `next_check_in_due` date (evaluated in each member's `zone_id`). For overdue members, it fires `MemberInactiveEvent` (sends a follow-up reminder). For members who have been inactive for **4 full months**, it fires `MemberDeactivatedEvent`, sets `member.status = DEACTIVATED`, and creates an `AdminAlert` on the dashboard.

Reactivation of a deactivated member requires explicit admin approval via `PUT /admin/members/{id}/reactivate`.

#### 5.4 Congratulations Sweep (JobRunr recurring)
`CongratulationsSweep` is a recurring JobRunr job (monthly). It queries members who have completed 3, 6, or 12 consecutive check-in periods and fires `ConsistencyMilestoneEvent` for each. `NotificationService` sends a congratulations email acknowledging the milestone.

#### Key Search Strings
- YouTube: `"Spring Boot JavaMailSender Thymeleaf email template tutorial"`
- YouTube: `"Spring Boot scheduled tasks @Scheduled annotation"`
- Article: `"Thymeleaf email templates Spring Boot HTML"`
- Article: `"Spring Boot inactivity detection scheduled job JPA query"`

---

### Phase 6 — Reporting, Resources & Proof Uploads

**Goal:** Admin can generate reports and export data. Members can access learning materials. Optional proof upload works with full GDPR compliance.

#### 6.1 Reporting
`ReportService` computes aggregate metrics from `check_ins` grouped by month, cohort, and year-to-date. All queries are JPQL aggregation queries — no raw SQL unless performance demands it. Export to CSV uses **OpenCSV** and export to Excel uses **Apache POI with the OOXML format** (`.xlsx`).

#### 6.2 Learning Hub & Resources
The `resource` module handles upload, categorization, and retrieval of learning content. Resources have two content types: uploaded files stored in S3 (`file_url`) and external links (`resource_url`) for YouTube embeds. The `transcript` column is nullable and reserved — it will hold extracted text content when RAG is eventually added. The `ingested_at` column marks whether a resource has been processed into the vector store (null = not yet ingested).

For YouTube resources, the `resource_url` stores the YouTube embed URL. The frontend renders it in an iframe. No downloading or storage of YouTube content is required.

#### 6.3 Optional Proof Upload — GDPR Compliance
> **DEFERRED — OUT OF MLP (ADR 0004).** Do not build for MLP. The platform is trust-based: no
> screenshots or documents are collected. A stored deposit screenshot is itself
> financial-account-identifying data, which the trust constraint forbids. The `check_ins` proof_*
> columns, the `member_consents` table, the `proof` module, and `ProofUploaded/ProofExpired` events
> are all deferred. The raw Paystack payload is likewise never persisted or logged. The design below
> is retained only as a sketch for a possible post-MLP, opt-in revisit.

This feature is **opt-in only**. Members must explicitly acknowledge the GDPR consent notice before their first upload. `ConsentService` records consent in `member_consents` with version tracking — if the privacy policy changes, the consent version bumps and members must re-acknowledge.

Files are uploaded **directly from the browser to S3** using pre-signed upload URLs — the file never transits the application server. `ProofStorageService` generates a pre-signed upload URL (valid for 15 minutes) and a separate pre-signed download URL (valid for 15 minutes, scoped to the owning member and admin only).

The S3 bucket must be configured with: server-side encryption (SSE-S3 or SSE-KMS), block all public access, and a 90-day lifecycle policy for automatic deletion. `ProofExpiryScheduler` runs daily as a backup expiry mechanism, deleting files from S3 and setting `proof_deleted_at` on the check-in record.

Members can delete their own proof at any time. Consent withdrawal triggers deletion of all their proof files and records `withdrawn_at` on the consent record.

#### Key Search Strings
- YouTube: `"Apache POI Spring Boot Excel export tutorial"`
- YouTube: `"AWS S3 pre-signed URL Spring Boot Java"`
- YouTube: `"OpenCSV Spring Boot CSV export"`
- Article: `"AWS S3 server-side encryption bucket configuration"`
- Article: `"AWS S3 lifecycle policy auto delete objects"`
- Article: `"GDPR consent management Spring Boot"`
- Article: `"S3 pre-signed URL direct browser upload"`
- Article: `"pgvector PostgreSQL extension Spring AI vector store"` *(for future RAG reference)*

---

### Phase 7 — AI Assistant

**Goal:** Members can have educational financial conversations with a Gemini-powered chatbot. Conversations persist across sessions. Usage is rate-limited per member per day.

#### 7.1 Model & Provider
The AI assistant uses **Google Gemini Flash** (`gemini-2.0-flash`) via **Spring AI's Vertex AI Gemini integration**. Gemini Flash is chosen for cost efficiency — approximately $0.25 per million tokens — over the Pro tier. The provider requires a GCP project with Vertex AI enabled and appropriate service account credentials.

#### 7.2 System Prompt & Guardrails (see ADR 0005)
The system prompt scopes the assistant to the **canonical topic list (Business Rules §7)**: future
value analysis, present value analysis, amortization, ordinary annuity (future value), annuity due
(present value of annuity), plus general financial education. It prohibits personalised financial
advice and off-topic discussion; tone is warm and motivational.

A prompt is a *soft* guardrail, so it is backed by two deterministic layers:
- **Architectural data isolation** — the `ai` module depends only on `common`, so the assistant has
  no code path to Member data. PRD §3.8 ("not connected to personal investment data") is true by
  construction, not by prompt.
- **Code-appended disclaimer** — every response is wrapped in an "educational only — not financial
  advice" disclaimer added in code, so a jailbreak cannot strip it.

Edge behaviour (resolves Open Questions #2–#4 for MLP): out-of-scope/unanswerable questions are
**declined gracefully** with a pointer to the learning hub — no admin escalation. Flagged/declined
turns are **logged** (no input pre-filter). On Vertex AI outage, return **503** with a friendly body;
the frontend disables the chat input ("assistant is resting") — no retry storm.

#### 7.3 Persistent Chat Memory
Chat history persists across sessions via a **DB-backed `ChatMemory`** over `ai_chat_logs`, supplied
to Spring AI's `MessageChatMemoryAdvisor`. `ai_chat_logs` carries a **`conversation_id`** — a member
can hold multiple conversations; "new chat" starts a new id, and `DELETE /ai/chat/{conversationId}`
clears one. The load query is **bounded**: `findTop20ByMemberIdAndConversationIdOrderByCreatedAtDesc`
(then reversed to chronological) — never load-all-then-trim. A recurring **JobRunr retention sweep**
deletes `ai_chat_logs` older than **90 days**; members may delete their own history.

#### 7.4 Rate Limiting (no in-memory state — see ADR 0005)
There is **no in-memory counter and no reset job** — an in-memory `ConcurrentHashMap` is per-instance
(wrong under horizontal scaling and wiped on restart) and contradicts the Postgres-for-everything /
no-Redis stance. Daily usage is a **`COUNT` over `ai_chat_logs`** scoped to the member's local day in
their `zone_id`: `COUNT(*) WHERE member_id = ? AND role = 'USER' AND created_at >= start_of_day`. The
limit stays externalized as `ai.assistant.rate-limit=20` (exact value pending Desmond). Exceeding it
throws `RateLimitExceededException` → 429.

#### 7.5 RAG Readiness
The current build uses the general model only. The `transcript` column in `resources` and the `pgvector` extension migration are the only RAG-preparatory steps needed now. When RAG is added later, the upgrade path is: add `spring-ai-pgvector-store-spring-boot-starter`, write a resource ingestion job, and add a `QuestionAnswerAdvisor` alongside the existing `MessageChatMemoryAdvisor` in `AiAssistantService`. Nothing else in the codebase changes.

#### Key Search Strings
- YouTube: `"Spring AI Google Gemini Vertex AI tutorial"`
- YouTube: `"Spring AI ChatClient chat memory conversation history"`
- YouTube: `"Spring AI RAG retrieval augmented generation pgvector"`
- Article: `"Spring AI reference documentation spring.io"`
- Article: `"Google Vertex AI Gemini API Spring Boot integration"`
- Article: `"Spring AI MessageChatMemoryAdvisor persistent chat history"`
- Article: `"pgvector Spring AI vector store PostgreSQL"`
- Article: `"rate limiting Spring Boot ConcurrentHashMap AtomicInteger"`

---

## 7. Business Rules Reference

This section is the authoritative list of business rules confirmed with Desmond. Reference it whenever a service method needs decision logic.

**Member onboarding** triggers automatically on Paystack `charge.success` webhook. Duplicate webhooks (same `reference`) are silently ignored.

**Member IDs** follow the format `1MC-XXXXX` where X is a zero-padded sequential number (e.g. `1MC-00001`).

**One active cohort per member** at any time. Enforced via a partial unique constraint on `cohort_memberships(member_id) WHERE status = 'ACTIVE'`.

**Subgroup size** targets 6 members. Members are grouped by matching investment frequency first, then amount band. New members fill existing compatible subgroups before a new one is created.

**Subgroup pairing flexibility** — Desmond allows some flexibility for outliers. If no exact frequency+band match exists, fall back to frequency-only matching. If still no match, create a new subgroup.

**Progress Steward rotation** defaults to every 60 days, admin-configurable per cohort via `stewardRotationDays`. Rotation is automatic via scheduler. Admin can manually override at any time.

**Steward visibility** is limited to check-in status only (checked-in / not checked-in). Stewards cannot see investment amounts, member names beyond their subgroup, or any financial data.

**Check-in frequency** is per member — weekly, monthly, or quarterly. Reminder timing respects each member's declared frequency (7, 30, or 90 days).

**4-month inactivity** triggers automatic deactivation. Reactivation requires explicit admin approval.

**Voluntary exits** are permitted after yearly cycles. Processed via `PUT /admin/members/{id}/exit` and recorded as `voluntary_exit_at` — distinct from deactivation.

**Member dropout mid-cohort** triggers subgroup integrity check. Subgroups that fall below 3 members are merged with the nearest compatible subgroup. If the dropped member was the active steward, early rotation fires immediately.

**Congratulations milestones** are sent at 3, 6, and 12 consecutive completed check-in periods.

**Investment check-ins are trust-based** — no screenshot, transaction reference, or proof is required. Optional proof upload is a separate, GDPR-gated feature.

**Proof upload retention** is 90 days. Auto-deleted from S3 via lifecycle policy, with a daily scheduler as backup. Members can delete their own proof at any time. Consent withdrawal deletes all member proof files.

**AI assistant topics** are scoped to: future value analysis, present value analysis, amortization, ordinary annuity (future value), and annuity due (present value of annuity). General financial education is permitted. Personalized financial advice is prohibited.

**AI chat history** persists across sessions, stored in `ai_chat_logs`.

**AI usage** is rate-limited to a daily cap per member (exact limit TBD with Desmond).

**YouTube resources** are embedded via `resource_url` as iframe embeds — not downloaded or stored.

**RAG** is deferred. `transcript` column and `pgvector` extension are reserved for future ingestion.

---

## 8. Security & Privacy Reference

**JWT authentication** uses a short-lived access token and a longer-lived refresh token. All tokens are signed with HMAC-SHA256 using an externalized secret.

**Role-based access control** is enforced at the method level via `@PreAuthorize` annotations alongside Spring Security's filter chain. Admin-only endpoints are double-guarded at both the controller and service layers.

**Paystack webhook signature** is verified on every inbound request using HMAC-SHA512 of the raw request body against the webhook secret. The raw body must be read before any JSON deserialization — use `@RequestBody String rawBody` not `@RequestBody PaystackWebhookPayload`.

**Member data visibility** — members see only their own data. Stewards see subgroup check-in status only. Admin sees everything. This is enforced at the service layer by filtering queries on the authenticated principal's ID, not just at the API level.

**S3 bucket** must have all public access blocked. Pre-signed URLs are the only access mechanism. Download URLs are scoped and short-lived (15 minutes).

**GDPR** applies to proof upload data. Members must consent before uploading. They have the right to delete their data at any time. Consent is versioned — policy changes require re-acknowledgement. Data retention is 90 days maximum.

**Passwords** are hashed using BCrypt (Spring Security's `BCryptPasswordEncoder`). Plain-text passwords are never stored or logged.

**Sensitive configuration** (Paystack secret key, webhook secret, JWT secret, DB credentials, AWS credentials, GCP credentials) must be injected via environment variables. Never commit secrets to version control.

---

## 9. Configuration Reference

### `application.properties` Structure

Three files manage configuration across environments. `application.properties` holds shared, non-sensitive values. `application-dev.properties` overrides for local development. `application-prod.properties` activates with `--spring.profiles.active=prod` in production.

### Key Configuration Properties

```
# Database
spring.datasource.url
spring.datasource.username
spring.datasource.password
spring.jpa.hibernate.ddl-auto=validate   ← Liquibase owns schema, Hibernate only validates

# Liquibase
spring.liquibase.enabled=true
spring.liquibase.change-log=classpath:db/changelog/db.changelog-master.yaml

# JWT
jwt.secret
jwt.expiration-ms
jwt.refresh-expiration-ms

# Paystack
paystack.secret-key
paystack.public-key
paystack.initialize-url=https://api.paystack.co/transaction/initialize
paystack.webhook-secret

# AWS S3
aws.s3.bucket-name
aws.s3.region
aws.access-key-id
aws.secret-access-key
aws.s3.proof-expiry-days=90
aws.s3.presigned-url-expiry-minutes=15

# Email
spring.mail.host
spring.mail.port
spring.mail.username
spring.mail.password
spring.mail.properties.mail.smtp.starttls.enable=true

# Spring AI / Gemini
spring.ai.vertex.ai.gemini.project-id
spring.ai.vertex.ai.gemini.location=us-central1
spring.ai.vertex.ai.gemini.chat.options.model=gemini-2.0-flash

# AI Assistant
ai.assistant.rate-limit=20
ai.assistant.max-history=20

# Spring Modulith Events
spring.modulith.events.jdbc.schema-initialization.enabled=true
spring.modulith.events.completion-mode=update
spring.modulith.events.republish-outstanding-events-on-restart=true
```

---

## 10. Open Questions (Pending Desmond)

These must be resolved before the relevant features are finalized. Raise them at the next Sunday call (2–4 PM).

| # | Question | Status / Blocks |
|---|---|---|
| 1 | What is the exact daily AI question limit per member? | **Still open** — value only; mechanism is now a `COUNT` over `ai_chat_logs` (ADR 0005). `ai.assistant.rate-limit=20` placeholder. |
| 2 | What should happen when the AI is unavailable (Vertex AI outage)? | **Resolved (ADR 0005)** — 503 + friendly body; frontend disables chat input. |
| 3 | Should member inputs be filtered before reaching Gemini? | **Resolved (ADR 0005)** — prompt + log, no pre-filter at MLP. |
| 4 | When the AI cannot answer, escalate or decline? | **Resolved (ADR 0005)** — decline gracefully, point to learning hub; no escalation at MLP. |
| 5 | Should Desmond's YouTube channel videos (first 5) be embedded at launch? | **Still open** — `resource` module seeding. |

---

## 11. Search String Index

A consolidated reference of all search strings from across this guide, organized by topic.

### Spring Modulith & Architecture
- YouTube: `"Spring Modulith tutorial Spring Boot modular monolith"`
- YouTube: `"Spring Modulith application events inter-module communication"`
- YouTube: `"package by feature Spring Boot project structure"`
- Article: `"Spring Modulith reference documentation spring.io"`
- Article: `"Spring Modulith ModularityTest verify application modules"`
- Article: `"JetBrains Spring Modulith IntelliJ IDEA 2026"`

### Spring Boot Foundation
- YouTube: `"Spring Boot JWT authentication tutorial 2024"`
- YouTube: `"Spring Security role-based access control REST API"`
- YouTube: `"Spring Boot PostgreSQL Docker Compose setup"`
- YouTube: `"Spring Boot ConfigurationProperties external config"`
- Article: `"Spring Boot @ConfigurationProperties type-safe configuration"`
- Article: `"Spring Security method level @PreAuthorize annotation"`

### Database & Liquibase
- YouTube: `"Liquibase Spring Boot tutorial changelog"`
- YouTube: `"Spring Data JPA entity relationships one to many"`
- YouTube: `"Spring Data JPA custom query JPQL tutorial"`
- Article: `"Liquibase changeset best practices rollback"`
- Article: `"partial unique index PostgreSQL WHERE clause"`
- Article: `"Spring Data JPA @Lock pessimistic locking"`

### Paystack Integration
- YouTube: `"Paystack API integration tutorial initialize transaction"`
- YouTube: `"Paystack webhook Spring Boot Java implementation"`
- Article: `"Paystack Initialize Transaction API documentation"`
- Article: `"Paystack webhook signature verification HMAC SHA512"`
- Article: `"idempotent webhook processing Spring Boot"`

### Spring Modulith Events
- Article: `"Spring Modulith @ApplicationModuleListener event handling"`
- Article: `"Spring @Transactional event publishing Spring Modulith"`
- Article: `"Spring Modulith event publication registry JDBC"`

### Scheduling
- YouTube: `"Spring Boot @Scheduled cron job tutorial"`
- Article: `"Spring @Scheduled fixedRate cron expression examples"`
- Article: `"Spring Boot inactivity detection scheduled job JPA query"`

### Notifications & Email
- YouTube: `"Spring Boot JavaMailSender Thymeleaf email template tutorial"`
- Article: `"Thymeleaf email templates Spring Boot HTML"`

### Reporting & Export
- YouTube: `"Apache POI Spring Boot Excel export tutorial"`
- YouTube: `"OpenCSV Spring Boot CSV export"`

### AWS S3 & File Storage
- YouTube: `"AWS S3 pre-signed URL Spring Boot Java"`
- Article: `"AWS S3 server-side encryption bucket configuration"`
- Article: `"AWS S3 lifecycle policy auto delete objects"`
- Article: `"S3 pre-signed URL direct browser upload"`

### GDPR & Privacy
- Article: `"GDPR consent management Spring Boot"`
- Article: `"GDPR right to erasure implementation Spring Boot"`

### AI Assistant
- YouTube: `"Spring AI Google Gemini Vertex AI tutorial"`
- YouTube: `"Spring AI ChatClient chat memory conversation history"`
- YouTube: `"Spring AI RAG retrieval augmented generation pgvector"`
- Article: `"Spring AI reference documentation spring.io"`
- Article: `"Google Vertex AI Gemini API Spring Boot integration"`
- Article: `"Spring AI MessageChatMemoryAdvisor persistent chat history"`
- Article: `"pgvector Spring AI vector store PostgreSQL"`
- Article: `"pgvector PostgreSQL extension Spring AI vector store"`
- Article: `"rate limiting Spring Boot ConcurrentHashMap AtomicInteger"`

### OAuth2 / Social Login
- YouTube: `"Spring Boot Google OAuth2 login tutorial"`
- Article: `"Spring Security OAuth2 client Google Apple sign-in"`

---

*This document reflects all decisions made through the planning and discovery phase. Update it as new decisions are made with Desmond or the team.*
