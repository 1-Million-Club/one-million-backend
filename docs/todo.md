# 🏦 1 Million Club (1MC) — Development TODO

> **Target**: Minimum Lovable Product (MLP) | **Stack**: Spring Boot · Spring Modulith · PostgreSQL · Paystack · Spring AI (Gemini Flash) · AWS S3
> **Architecture**: Modular Monolith (Spring Modulith) | **Platform**: Web-first
> **Last Updated**: 2026-06-09

---

> **⚠️ DECISION UPDATES (2026-06-09) — override items below. See `docs/adr/` + `CONTEXT.md`.**
> - **ADR 0001** Self-serve payment (1 txn = 1 Member); `payment_references.status` (RECEIVED→ONBOARDED) + unique `members.paystack_reference`.
> - **ADR 0002** Payment-gated provisioning; OAuth sign-in only (never registers); `password_hash` nullable; add `auth_tokens` (activation/reset); welcome email = set-password link.
> - **ADR 0003** **JobRunr replaces `@Scheduled`** everywhere; add `members.zone_id`; store reminder `jobId` for cancel-and-reschedule; LRU (`last_steward_at`) steward selection; recurring subgroup-health sweep.
> - **ADR 0004** **Proof upload OUT of MLP** — skip Phase 6 proof module, `member_consents`, and `check_ins` proof_* columns; never persist raw Paystack payload.
> - Steward visibility = constructor-projection queries (amount never selected) + architecture test.

---

## 📊 Progress Overview

```
Phase 1 (Foundation & Auth):          ░░░░░░░░░░  0% Not Started
Phase 2 (Paystack & Onboarding):      ░░░░░░░░░░  0% Not Started
Phase 3 (Member Flow):                ░░░░░░░░░░  0% Not Started
Phase 4 (Subgroups & Stewards):       ░░░░░░░░░░  0% Not Started
Phase 5 (Notifications & Schedulers): ░░░░░░░░░░  0% Not Started
Phase 6 (Reporting, Resources & S3):  ░░░░░░░░░░  0% Not Started
Phase 7 (AI Assistant):               ░░░░░░░░░░  0% Not Started
```

---

## 🎯 PHASE 1 — FOUNDATION & AUTH

### Project Setup
- [ ] Bootstrap project via Spring Initializr (Spring Web, Spring Data JPA, Spring Security, Spring Validation, Liquibase, PostgreSQL)
- [ ] Add Spring Modulith BOM + `starter-core`, `starter-jdbc`, `starter-test` to `pom.xml`
- [ ] Configure `application.properties`, `application-dev.properties`, `application-prod.properties`
- [ ] Set up Docker Compose for local PostgreSQL instance
- [ ] Configure all secrets as environment variables (never hardcoded)
- [ ] Set up `.env.example` documenting every required environment variable

### Spring Modulith Setup
- [ ] Write `ModularityTest` (runs `ApplicationModules.verify()`) — write this **before** any module code
- [ ] Configure `spring.modulith.events.jdbc.schema-initialization.enabled=true`
- [ ] Configure `spring.modulith.events.completion-mode=update`
- [ ] Configure `spring.modulith.events.republish-outstanding-events-on-restart=true`

### Common Module (OPEN)
- [ ] Create `common/` package and mark as `@ApplicationModule(type = OPEN)` in `package-info.java`
- [ ] Build `enums/` — `Role`, `InvestmentType`, `InvestmentFrequency`, `AmountBand`, `MemberStatus`, `CohortStatus`, `CheckInStatus`, `NotificationType`, `NotificationChannel`, `StewardStatus`, `ConsentType`
- [ ] Build `exception/` — `GlobalExceptionHandler` (`@RestControllerAdvice`), `ResourceNotFoundException`, `DuplicateResourceException`, `RateLimitExceededException`, `PaymentVerificationException`, `UnauthorizedAccessException`
- [ ] Build `response/` — `ApiResponse` (unified envelope), `PagedResponse` (pagination wrapper)
- [ ] Build `util/MemberIdGenerator` — sequential `1MC-XXXXX` with zero-padded counter
- [ ] Build `util/DateUtil` — `nextCheckInDue` computation, overdue detection, months-of-inactivity calculation
- [ ] Build `util/HmacUtil` — HMAC-SHA512 signature verification (shared by webhook controller)

### Database Changelogs (Liquibase)
- [ ] `db.changelog-master.yaml` — includes the changesets below in FK-dependency order
- [ ] `members` — `password_hash` **nullable**; add `paystack_reference` (unique), `google_subject` (unique), `zone_id` (default `Africa/Accra`), `last_steward_at`, `reminder_job_id`
- [ ] `cohorts`
- [ ] `cohort_memberships` — partial unique constraint `(member_id) WHERE status = 'ACTIVE'`
- [ ] `investment_plans`
- [ ] `subgroups`
- [ ] `subgroup_memberships`
- [ ] `progress_stewards` — add `rotation_job_id`
- [ ] `check_ins` — **no** proof_* columns (proof out, ADR 0004); add `deleted_at` (soft-delete)
- [ ] `check_in_revisions` — **append-only** audit (`action`, `changed_by`, `changed_at`, `reason`, prior values)
- [ ] `auth_tokens` — `token_hash`, `purpose` (ACTIVATION/PASSWORD_RESET), `expires_at`, `consumed_at`
- [ ] `notifications`
- [ ] `admin_alerts`
- [ ] `resources` — `file_url`, `resource_url`, `transcript`, `ingested_at`
- [ ] `payment_references` — unique `reference`; add `status` (RECEIVED/ONBOARDED)
- [ ] ~~`member_consents`~~ — **omitted** (proof out of MLP, ADR 0004)
- [ ] `ai_chat_logs` — add `conversation_id`
- [ ] `pgvector` extension — `CREATE EXTENSION IF NOT EXISTS vector` (reserved for future RAG)
- [ ] Each changeset has a stable `id`/`author` + a `rollback` block. See `schema-deltas.md`.

### Config Classes
- [ ] `SecurityConfig` — JWT filter chain, CORS, CSRF disabled, role hierarchy (ADMIN → STEWARD → MEMBER), public endpoints (login, webhook, payment init)
- [ ] `JwtConfig` — `@ConfigurationProperties` for secret, expiry, refresh expiry
- [ ] `PaystackConfig` — `@ConfigurationProperties` for secret key, public key, initialize URL, webhook secret
- [ ] `AwsS3Config` — S3 client bean with credentials and region
- [ ] `MailConfig` — `JavaMailSender` with SMTP host, port, TLS
- [ ] `AiConfig` — Spring AI `ChatClient` bean with Gemini model and default system prompt
- [ ] `SchedulerConfig` — `@EnableScheduling`
- [ ] `WebConfig` — global interceptors, message converters

### Auth Module
- [ ] `JwtService` — token generation, validation, claim extraction (JJWT library)
- [ ] `JwtAuthFilter` — `OncePerRequestFilter`, populates `SecurityContext`
- [ ] `MemberDetailsService` — implements `UserDetailsService`, loads member by email
- [ ] `AuthService` — validates credentials, delegates to `JwtService`, returns token pair
- [ ] `AuthController` — `POST /auth/login`, `POST /auth/refresh`
- [ ] DTOs — `LoginRequest`, `LoginResponse`, `RefreshTokenRequest`

### Cohort Module
- [ ] `Cohort` entity — `name`, `startDate`, `checkInFrequency`, `stewardRotationDays` (default 60), `status`
- [ ] `CohortRepository` — `findActiveOrThrow()`
- [ ] `CohortService` — CRUD, `stewardRotationDays` configuration
- [ ] `CohortController` — admin-only CRUD endpoints
- [ ] `CohortApi` — public API class (exposed to other modules)
- [ ] DTOs — `CohortRequest`, `CohortResponse`
- [ ] `package-info.java` — `allowedDependencies = {"common"}`

---

## 🚀 PHASE 2 — PAYSTACK PAYMENT & WEBHOOK

### Payment Module
- [ ] `PaymentInitRequest` DTO — `email`, `firstName`, `lastName`, `frequency`, `amountBand` with `@Valid` annotations
- [ ] `PaymentInitResponse` DTO — `authorizationUrl`, `reference`
- [ ] `PaymentService` — calls Paystack Initialize Transaction API, embeds `investment_frequency` and `investment_band` as `custom_fields` in `metadata`, returns `authorizationUrl`
- [ ] `PaymentController` — `POST /payments/initialize` (public endpoint)
- [ ] `package-info.java` — `allowedDependencies = {"common"}`

### Webhook Module
- [ ] `PaystackWebhookPayload` DTO — models `charge.success` JSON structure
- [ ] `PaystackWebhookController` — `POST /webhook/paystack` (public, no JWT), reads raw body via `@RequestBody String`, delegates signature check to `HmacUtil`
- [ ] `PaystackWebhookService` — verifies event type (`charge.success` only), extracts `custom_fields`, builds `OnboardingRequest`, delegates to `OnboardingService`
- [ ] `package-info.java` — `allowedDependencies = {"common"}`

### Idempotency Guard
- [ ] `PaymentReference` entity — `reference` (unique), `email`, `processedAt`
- [ ] `PaymentReferenceRepository` — `existsByReference(String reference)`
- [ ] Guard logic in `PaystackWebhookService` — check reference before any processing, insert reference immediately before onboarding begins

### Onboarding Module
- [ ] `OnboardingRequest` DTO — `email`, `firstName`, `lastName`, `paystackReference`, `frequency`, `amountBand`
- [ ] `OnboardingService` — `@Transactional`, sequences: member creation → `MemberIdGenerator.generate()` → cohort assignment → fire `MemberOnboardedEvent`
- [ ] `MemberOnboardedEvent` — carries `memberId`, `frequency`, `amountBand`
- [ ] Mark `MemberOnboardedEvent` package with `@NamedInterface` so `subgroup` and `notification` modules can consume it
- [ ] `package-info.java` — `allowedDependencies = {"common", "cohort"}`

### Member Module (Entity & Base)
- [ ] `Member` entity — `memberCode`, `name`, `email`, `passwordHash`, `role`, `status`, `deactivatedAt`, `deactivationReason`, `reactivatedAt`, `reactivatedBy`, `voluntaryExitAt`
- [ ] `MemberRepository` — `existsByEmail()`, `findByMemberCode()`
- [ ] `MemberApi` — public API class (exposed to other modules)
- [ ] `package-info.java` — `allowedDependencies = {"common", "cohort"}`

---

## 👤 PHASE 3 — MEMBER FLOW

### Member Module (Full)
- [ ] `MemberService` — profile retrieval, update, voluntary exit (`PUT /admin/members/{id}/exit`), deactivation, reactivation (`PUT /admin/members/{id}/reactivate`)
- [ ] `MemberDroppedOutEvent` — fired by `MemberService` on dropout
- [ ] `MemberController` — member profile endpoints, admin management endpoints
- [ ] DTOs — `MemberRequest`, `MemberResponse`, `MemberSummaryResponse`
- [ ] Admin fallback — `POST /admin/members` for manual member creation (payment failure cases)

### Investment Plan
- [ ] `InvestmentPlan` entity — `memberId`, `investmentType`, `frequency`, `amountBand`, `nextCheckInDue`, `confirmedAt`
- [ ] `InvestmentPlanRepository`
- [ ] Investment plan setup endpoint — `POST /members/me/investment-plan`
- [ ] `nextCheckInDue` computed immediately on plan confirmation (7 / 30 / 90 days based on frequency)
- [ ] Plan update endpoint — changes apply to future periods only, history untouched

### Auth — Social Login
- [ ] Google OAuth2 sign-in integration via Spring Security OAuth2 Client
- [ ] Apple sign-in integration (optional at MLP — confirm priority with team)

### Check-In Module
- [ ] `CheckIn` entity — `memberId`, `cohortId`, `periodLabel` (e.g. `"2025-03"`), `investmentType`, `amount`, `submittedAt`, `isLate`, `proofUrl` (nullable), `proofUploadedAt`, `proofExpiresAt`, `proofDeletedAt`
- [ ] `CheckInRepository` — `existsByMemberIdAndPeriodLabel()`, period history queries, consistency streak query
- [ ] `CheckInService` — validates no duplicate for period, persists check-in, advances `nextCheckInDue`, fires `CheckInSubmittedEvent`
- [ ] `CheckInSubmittedEvent`
- [ ] `CheckInController` — `POST /check-ins` (member), `GET /check-ins/history` (member), `GET /check-ins/status` (member dashboard)
- [ ] DTOs — `CheckInRequest`, `CheckInResponse`
- [ ] `package-info.java` — `allowedDependencies = {"common", "member", "cohort"}`

### Member Dashboard API
- [ ] Check-in history over time endpoint
- [ ] Consistency indicator (streak of consecutive completed periods)
- [ ] Total self-reported amount invested (personal only, no comparisons)
- [ ] Current period check-in status

---

## 👥 PHASE 4 — SUBGROUPS & STEWARDS

### Subgroup Module
- [ ] `Subgroup` entity — `cohortId`, `frequency`, `amountBand`, `name`, `createdAt`
- [ ] `SubgroupMembership` entity — `subgroupId`, `memberId`, `joinedAt`
- [ ] `SubgroupRepository` — `findOpenSubgroup(cohortId, frequency, band, maxSize)` with `@Lock(PESSIMISTIC_READ)` to prevent concurrent duplicate creation
- [ ] `SubgroupAssignmentStrategy` — find existing open subgroup matching `frequency + amountBand` with < 6 members; fallback to frequency-only match; fallback to new subgroup creation
- [ ] `SubgroupService` — `assignMember()`, `handleMemberDropout()` (merge if < 3 members remain), manual override support
- [ ] `SubgroupAssignedEvent` — fires after member assigned to subgroup
- [ ] `SubgroupReassignedEvent` — fires after merge following dropout
- [ ] `SubgroupController` — admin subgroup management, steward subgroup status view (check-in status only, no amounts)
- [ ] DTOs — `SubgroupResponse`, `SubgroupStatusResponse`
- [ ] `@ApplicationModuleListener` on `MemberOnboardedEvent` — triggers `assignMember()`
- [ ] `@ApplicationModuleListener` on `MemberDroppedOutEvent` — triggers `handleMemberDropout()`
- [ ] `package-info.java` — `allowedDependencies = {"common", "member"}`

### Steward Module
- [ ] `ProgressSteward` entity — `subgroupId`, `memberId`, `assignedAt`, `expiresAt` (`assignedAt + cohort.stewardRotationDays`), `status` (ACTIVE / ROTATED)
- [ ] `ProgressStewardRepository` — `existsActiveSteward(subgroupId)`, `findActiveSteward(subgroupId)`
- [ ] `StewardService` — `assignSteward()`, `rotateToNextMember()` (**LRU: `MIN(last_steward_at)` among ACTIVE members, NULL first, excl. outgoing** — not positional round-robin), early rotation on dropout, manual override
- [ ] `StewardRotatedEvent` — carries outgoing and incoming steward member IDs
- [ ] Steward rotation via **JobRunr per-steward job scheduled at `expiresAt`** (store `jobId` to cancel on override/early rotation) — replaces `@Scheduled` cron (ADR 0003)
- [ ] Add `last_steward_at` to track LRU selection across churn/merges
- [ ] `StewardController` — admin override endpoints
- [ ] DTOs — `StewardResponse`
- [ ] `@ApplicationModuleListener` on `SubgroupAssignedEvent` — triggers `assignSteward()` if no active steward
- [ ] `@ApplicationModuleListener` on `MemberDroppedOutEvent` — triggers early rotation if dropout was active steward
- [ ] `package-info.java` — `allowedDependencies = {"common", "subgroup"}`

---

## 🔔 PHASE 5 — NOTIFICATIONS & SCHEDULERS

### Notification Module
- [ ] `Notification` entity — `memberId`, `type`, `channel`, `sentAt`, `triggeredBy`
- [ ] `AdminAlert` entity — `memberId`, `type`, `createdAt`, `resolvedAt`, `resolvedBy`
- [ ] `NotificationRepository`, `AdminAlertRepository`
- [ ] `EmailService` — wraps `JavaMailSender`, renders Thymeleaf templates, single responsibility: send email + persist notification record
- [ ] `NotificationService` — central outbound hub, routes to `EmailService`, creates `Notification` records for audit trail
- [ ] `AnnouncementRequest` DTO — admin broadcast

### Email Templates (Thymeleaf HTML under `resources/templates/emails/`)
- [ ] `welcome.html` — login link + WhatsApp group invite link
- [ ] `reminder.html` — check-in due reminder
- [ ] `missed-checkin.html` — follow-up after missed period
- [ ] `congratulations.html` — consistency milestone (3 / 6 / 12 periods)
- [ ] `deactivation-warning.html` — inactivity deactivation notice
- [ ] `announcement.html` — admin broadcast template

### Event Listeners (all in `NotificationService`)
- [ ] `@ApplicationModuleListener` on `MemberOnboardedEvent` → welcome email
- [ ] `@ApplicationModuleListener` on `CheckInSubmittedEvent` → confirmation email
- [ ] `@ApplicationModuleListener` on `MemberInactiveEvent` → missed check-in reminder
- [ ] `@ApplicationModuleListener` on `MemberDeactivatedEvent` → deactivation notice + `AdminAlert`
- [ ] `@ApplicationModuleListener` on `StewardRotatedEvent` → notify outgoing + incoming steward
- [ ] `@ApplicationModuleListener` on `ConsistencyMilestoneEvent` → congratulations email
- [ ] `@ApplicationModuleListener` on `CheckInDueEvent` → reminder email
- [ ] `@ApplicationModuleListener` on `SubgroupReassignedEvent` → notify affected members
- [ ] `@ApplicationModuleListener` on `ProofUploadedEvent` → upload confirmation email
- [ ] `@ApplicationModuleListener` on `ProofExpiredEvent` → proof deletion notice

### Schedulers (JobRunr — ADR 0003; all due-date math in member `zone_id`)
- [ ] Reminders — **JobRunr per-member job** scheduled at local due-moment on check-in/plan-set; fires `CheckInDueEvent`; store `jobId`, cancel-and-reschedule on plan change (NOT a daily scan)
- [ ] `InactivitySweep` — recurring JobRunr job: fires `MemberInactiveEvent` for overdue members; fires `MemberDeactivatedEvent` + sets `member.status = DEACTIVATED` for members inactive ≥ 4 months
- [ ] `CongratulationsSweep` — recurring JobRunr job: fires `ConsistencyMilestoneEvent` for members completing 3, 6, or 12 consecutive periods
- [ ] `SubgroupHealthSweep` — recurring JobRunr job: flags subgroups with < 3 ACTIVE members, attempts merge (same-cohort ladder, cap 8) else raises admin alert

### Admin Endpoints
- [ ] `POST /admin/members/{id}/reminders` — manual reminder trigger
- [ ] `POST /admin/announcements` — broadcast announcement
- [ ] `GET /admin/alerts` — view unresolved admin alerts
- [ ] `PUT /admin/alerts/{id}/resolve` — mark alert resolved
- [ ] `PUT /admin/members/{id}/reactivate` — reactivate deactivated member (requires admin approval)

### `package-info.java`
- [ ] `allowedDependencies = {"common", "member"}`

---

## 📊 PHASE 6 — REPORTING, RESOURCES & PROOF UPLOADS

### Reporting Module
- [ ] `ReportService` — aggregate metrics via JPQL: total self-reported investments by month, cohort, YTD; participation rates; active vs. inactive counts
- [ ] CSV export via **OpenCSV**
- [ ] Excel export via **Apache POI** (OOXML `.xlsx` format)
- [ ] `ReportController` — `GET /admin/reports/aggregate`, `GET /admin/reports/participation`, `GET /admin/reports/export?format=csv|xlsx`
- [ ] DTOs — `AggregateReportResponse`, `ParticipationReportResponse`
- [ ] `package-info.java` — `allowedDependencies = {"common", "member", "cohort", "checkin"}`

### Resource Module (Learning Hub)
- [ ] `Resource` entity — `title`, `type` (WEBINAR / TEMPLATE / GUIDE / MONEY_FRIDAY / YOUTUBE), `fileUrl` (nullable), `resourceUrl` (nullable — YouTube embed), `transcript` (nullable — reserved for RAG), `ingestedAt` (nullable), `uploadedBy`, `uploadedAt`
- [ ] Service-layer validation: at least one of `fileUrl` or `resourceUrl` must be non-null
- [ ] `ResourceController` — admin upload (`POST /admin/resources`), member listing (`GET /resources`), filtering by type
- [ ] YouTube embed resources — store YouTube embed URL in `resourceUrl`, rendered as iframe by frontend; no downloading or storage of YouTube content
- [ ] DTOs — `ResourceRequest`, `ResourceResponse`
- [ ] `package-info.java` — `allowedDependencies = {"common"}`

### Proof Upload Module — ⛔ DEFERRED, OUT OF MLP (ADR 0004)
> Do not build for MLP. Skip the entire section, the `member_consents` table (V13), and the
> `check_ins` proof_* columns (V8). Trust-based check-ins only; raw Paystack payload never persisted.
- [ ] ~~`MemberConsent` entity~~ — `memberId`, `consentType`, `consentedAt`, `consentVersion`, `ipAddress`, `withdrawnAt`
- [ ] `ConsentService` — record consent, check consent exists before upload, process withdrawal (deletes all member proof files + records `withdrawnAt`)
- [ ] `ProofStorageService` — generate pre-signed **upload** URL (15 min expiry, direct browser → S3), generate pre-signed **download** URL (15 min expiry, scoped to owning member + admin only), delete from S3
- [ ] `ProofExpiredEvent`
- [ ] `ProofUploadedEvent`
- [ ] `ProofExpiryScheduler` — daily job: find check-ins where `proofExpiresAt <= today` and `proofDeletedAt IS NULL`, delete from S3, set `proofDeletedAt`
- [ ] S3 bucket configuration — SSE encryption (SSE-S3 or SSE-KMS), block all public access, 90-day lifecycle policy
- [ ] S3 file naming — `uploads/proofs/{checkInId}/{UUID}.{ext}` (no member identifiers in path)
- [ ] `ProofController` — `GET /check-ins/{id}/proof/upload-url` (member, consent-gated), `GET /check-ins/{id}/proof/download-url` (member + admin), `DELETE /members/me/proofs/{checkInId}`, `POST /members/me/consent`, `DELETE /members/me/consent`
- [ ] GDPR consent notice — shown before first upload, must be acknowledged
- [ ] `package-info.java` — `allowedDependencies = {"common", "member", "checkin"}`

---

## 🤖 PHASE 7 — AI ASSISTANT

### Setup
- [ ] Add `spring-ai-vertex-ai-gemini-spring-boot-starter` dependency
- [ ] Add `spring-ai-pgvector-store-spring-boot-starter` dependency (dormant until RAG phase)
- [ ] Configure GCP project + Vertex AI credentials + service account
- [ ] Set `spring.ai.vertex.ai.gemini.chat.options.model=gemini-2.0-flash`

### System Prompt & Guardrails (ADR 0005)
- [ ] `AiAssistantSystemPrompt` — canonical scope (**Business Rules §7**): future value, present value, amortization, ordinary annuity (FV), annuity due (PV of annuity) + general education; prohibit personalized advice + off-topic; tone warm/motivational
- [ ] **Code-appended "educational only — not financial advice" disclaimer** on every response (jailbreak-proof)
- [ ] Graceful decline for out-of-scope/unanswerable → point to learning hub (no escalation); log declined turns
- [ ] Vertex AI outage handling → **503 + friendly body**; frontend disables chat input (no retry storm)
- [ ] Data isolation is architectural — `ai` module depends only on `common` (assert in `ModularityTest`)

### Chat Memory (DB-Backed)
- [ ] Add **`conversation_id`** to `ai_chat_logs` (V14) — multiple conversations per member; "new chat" = new id
- [ ] Custom `ChatMemory` backed by `AiChatLogRepository` — supplied to `MessageChatMemoryAdvisor`
- [ ] `AiChatLogRepository` — **bounded** `findTop20ByMemberIdAndConversationIdOrderByCreatedAtDesc()` (reverse to chronological); never load-all-then-trim
- [ ] `AiChatRetentionSweep` — recurring JobRunr job: delete `ai_chat_logs` older than 90 days; members can delete own history

### Rate Limiting (no in-memory state — ADR 0005)
- [ ] Enforce daily cap via **`COUNT` over `ai_chat_logs`** scoped to member's local day (`zone_id`): `WHERE member_id=? AND role='USER' AND created_at >= start_of_day` — NO `ConcurrentHashMap`, NO reset job
- [ ] Throw `RateLimitExceededException` (→ 429) when count ≥ limit
- [ ] Externalize limit: `ai.assistant.rate-limit=20` (placeholder — confirm exact value with Desmond)

### Service & Controller
- [ ] `AiAssistantService` — retrieves DB-backed conversation memory, checks rate limit (COUNT), invokes `ChatClient` with `MessageChatMemoryAdvisor`, appends disclaimer
- [ ] `AiAssistantController` — `POST /ai/chat` (member-only, `@PreAuthorize("hasRole('MEMBER')")`), `DELETE /ai/chat/{conversationId}` (clear one conversation)
- [ ] DTOs — `AiChatRequest` (`@NotBlank`, `@Size(max = 1000)`), `AiChatResponse`
- [ ] `package-info.java` — `allowedDependencies = {"common"}`

### RAG Readiness (No Build Required Now)
- [ ] ✅ `transcript` column already in the `resources` changeset
- [ ] ✅ `pgvector` extension already in the changelog
- [ ] ✅ `spring-ai-pgvector-store-spring-boot-starter` already added (dormant)
- [ ] When RAG is added later: write resource ingestion job → store embeddings in pgvector → add `QuestionAnswerAdvisor` alongside existing `MessageChatMemoryAdvisor`

---

## 🔐 SECURITY CHECKLIST

- [ ] All secrets injected via environment variables — never committed to version control
- [ ] Paystack webhook raw body read as `String` before deserialization — HMAC-SHA512 verified first
- [ ] `@PreAuthorize` annotations on all controller methods — double-guarded at service layer for sensitive operations
- [ ] Member data filtering at service layer — queries scoped to authenticated principal's ID, not just API-level
- [ ] BCrypt (`BCryptPasswordEncoder`) for all password hashing
- [ ] S3 bucket — all public access blocked, pre-signed URLs only
- [ ] Pre-signed download URLs — 15-minute expiry, scoped to owning member + admin
- [ ] GDPR consent gating — `ConsentService.checkOrThrow()` before any proof upload operation
- [ ] `payment_references` unique constraint prevents duplicate webhook processing
- [ ] `ModularityTest` passing on every build — no module boundary violations

---

## 🧪 TESTING CHECKLIST

- [ ] `ModularityTest` — `ApplicationModules.verify()` passes
- [ ] `AuthServiceTest` — login, token refresh, invalid credentials
- [ ] `PaymentServiceTest` — Paystack Initialize API call, custom fields embedding
- [ ] `PaystackWebhookServiceTest` — signature verification, `charge.success` handling, duplicate reference guard
- [ ] `OnboardingServiceTest` — full orchestration, idempotency
- [ ] `SubgroupAssignmentStrategyTest` — fill existing group, create new group, frequency fallback, odd member counts, dropout + merge edge cases
- [ ] `CheckInServiceTest` — duplicate period guard, `nextCheckInDue` advancement
- [ ] `ReminderSchedulerTest` — correct members targeted by due date
- [ ] `InactivitySchedulerTest` — 4-month threshold, deactivation trigger
- [ ] `StewardRotationSchedulerTest` — round-robin correctness, early rotation on dropout
- [ ] `ProofExpirySchedulerTest` — S3 deletion + `proofDeletedAt` marker
- [ ] `AiRateLimiterTest` — daily cap enforcement, midnight reset
- [ ] `ReportServiceTest` — aggregate totals, YTD calculations
- [ ] Integration tests with **Testcontainers** (real PostgreSQL) for all repository queries

---

## ❓ OPEN QUESTIONS (Pending Desmond — Raise on Sunday 2–4 PM)

| # | Question | Blocks |
|---|---|---|
| 1 | What is the exact daily AI question limit per member? | `AiRateLimiter` — `ai.assistant.rate-limit` value |
| 2 | What should happen when Vertex AI is unavailable — maintenance message, disable chat button, or redirect to learning hub? | Fallback UI behavior + error handling strategy |
| 3 | Should member inputs be filtered for harmful/off-topic content before reaching Gemini? Should flagged inputs be logged for admin review? | Content moderation — `AiAssistantService` pre-processing |
| 4 | When the AI cannot answer, should it offer escalation to admin, or decline gracefully? | Escalation pathway — additional scope if yes |
| 5 | Should Desmond's YouTube channel (first 5 videos) be seeded into the learning hub at launch? | `resource` module seeding + data migration |

---

## 📋 IMMEDIATE NEXT STEPS

### This Week
1. Set up project structure + Docker Compose + three `application.properties` profiles
2. Write `ModularityTest` (passes trivially at first — grows meaningful as modules are added)
3. Build `common` module completely (enums, exceptions, response wrappers, utilities)
4. Write the Liquibase master changelog + changesets (see `schema-deltas.md`)
5. Implement `auth` module with JWT

### Following Week
1. Build `payment` + `webhook` modules
2. Implement `OnboardingService` event chain (payment → onboard → subgroup → steward → notification)
3. Verify `ModularityTest` still passes after each module is added

---

*Reference: `1MC_Developer_Guide.md` for full implementation details, business rules, and search strings per phase.*
*Last updated to reflect all decisions from discovery, planning, and product owner calls.*