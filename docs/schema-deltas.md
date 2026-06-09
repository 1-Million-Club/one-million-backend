# Schema Deltas — Grill Decisions (2026-06-09)

Changes the seven grill decisions (ADRs 0001–0005 + steward-visibility and
audit-trail grills) impose on the original schema plan in the Developer
Guide §5 / todo.md. Since the project is greenfield (0% built), **fold these into
the Liquibase changesets before writing them** rather than adding follow-up
changesets. Schema is managed by **Liquibase** (master changelog at
`db/changelog/db.changelog-master.yaml`, one changeset file per table, each with a
stable `id`/`author` + `rollback` block).

Legend: 🆕 new · ✏️ modify · ⛔ remove from MLP

## By changeset

| Changeset (table) | Change | Source |
|---|---|---|
| `members` | ✏️ `password_hash` **nullable**; 🆕 `paystack_reference` (unique), `google_subject` (nullable, unique), `zone_id` (IANA, default `Africa/Accra`), `last_steward_at` (nullable, for LRU), `reminder_job_id` (nullable) | ADR 0001, 0002, 0003 |
| 🆕 `auth_tokens` | 🆕 `member_id`, `token_hash`, `purpose` (`ACTIVATION`/`PASSWORD_RESET`), `expires_at`, `consumed_at` — single-use, store hash only | ADR 0002 |
| `investment_plans` | (optional) 🆕 `reminder_job_id` here instead of on `members` if reminders are plan-scoped | ADR 0003 |
| `progress_stewards` | 🆕 `rotation_job_id` (nullable) so override/early rotation can cancel the JobRunr job | ADR 0003 |
| `check_ins` | ⛔ drop `proof_url`, `proof_uploaded_at`, `proof_expires_at`, `proof_deleted_at`; 🆕 `deleted_at` (soft-delete) | ADR 0004, audit grill |
| 🆕 `check_in_revisions` | 🆕 append-only: `check_in_id`, `amount`, `investment_type`, `period_label`, `action` (`CREATE`/`EDIT`/`DELETE`), `changed_by`, `changed_at`, `reason`. Never UPDATE/DELETE a check-in destructively | audit grill |
| `payment_references` | ✏️ 🆕 `status` (`RECEIVED`/`ONBOARDED`) alongside existing `reference` (unique), `email`, `processed_at` | ADR 0001 |
| `member_consents` | ⛔ **omit from MLP** (proof feature deferred) | ADR 0004 |
| `ai_chat_logs` | 🆕 `conversation_id` | ADR 0005 |
| `pgvector` extension | unchanged (reserved for future RAG) | — |

## Not managed by Liquibase

- **JobRunr tables** are created by JobRunr itself at startup (point it at the same
  Postgres). Do not hand-write changesets for them. (ADR 0003)
- **Spring Modulith event-store tables** are auto-created via
  `spring.modulith.events.jdbc.schema-initialization.enabled=true`. Independent of
  Liquibase — no conflict, but be aware two mechanisms touch the schema at startup.

## Behavioural (no schema) reminders

- Webhook never persists/logs the **raw Paystack payload** — extract `reference`,
  `email`, `amount`, `custom_fields` only; discard `authorization.*`. (ADR 0004)
- Steward reads go through **constructor-projection queries** — the `amount`
  column is never selected on a steward-reachable path; an architecture test
  fails CI if an amount-bearing DTO becomes steward-reachable. (visibility grill)
- AI daily cap is a **`COUNT` over `ai_chat_logs`** (no usage table, no counter). (ADR 0005)

## Still pending Desmond

- Exact `ai.assistant.rate-limit` value · YouTube learning-hub seeding.
