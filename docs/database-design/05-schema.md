---
type: Schema reference
title: 5. Table-level schema
status: draft
updated: 2026-12-03
---

# 5. Table-level schema

Every V1 table in one place, built from DB-1 to DB-25. Area 1's migrations are written from this file. If this file and a decision file disagree, the decision file wins and this one gets fixed.

The diagram is in [05-schema-erd.md](05-schema-erd.md) (paste the block into mermaid.live, or open the raw [schema.mmd](schema.mmd)).

## How to read this

- **Write rule:** **[I]** insert-only, **[F]** forward-only, **[M]** maintained with an audit row (DB-1). **exp** means a daily job deletes old rows.
- **P** in the last column marks a personal column (DB-5). The erasure function clears or replaces these; the reporting views never expose them.
- Every foreign key is `ON DELETE RESTRICT`. Every `uuid` id defaults to `uuidv7()`. Every `bigint` id is `generated always as identity`.
- Money is `bigint` pesewas (`*_minor`) with `currency_code char(3)`. Events are `timestamptz` (UTC). The investment date is `date`.
- **Actor** means the three DB-2 columns: `actor_kind`, `by_member_id`, `by_admin_id`, with the `CHECK`. A prefix (for example `ended_`) is added where a table has more than one actor.
- **Reason** means `reason_code`, `reason_label`, `reason_note` (note is personal).

## Logins

| Login | Can |
|---|---|
| `onemc_owner` | Owns every table. Runs goose migrations. Owns the erasure function |
| `onemc_app` | `SELECT, INSERT` on every table; `UPDATE` on [F] and [M] tables, column-limited where triggers allow; `DELETE` only on **exp** tables and `device_token`. Never `DELETE` on investments, revisions, reviews or audit |
| `onemc_metabase` | `SELECT` on `reporting.*` only |
| `onemc_metabase_named` | `SELECT` on `reporting_named.*` only |

## 1. Members and identity

### `cohort` [M]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `uuid` | PK | |
| `year` | `smallint` | not null, unique | |
| `name` | `text` | not null | |
| `starts_on` | `date` | not null | |
| `created_at` | `timestamptz` | not null | |

### `member` [M]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `uuid` | PK | |
| `code` | `text` | not null, unique. `1MC-00042` | P |
| `name` | `text` | not null | P |
| `phone` | `text` | not null, unique, `CHECK (phone ~ '^\+[1-9][0-9]{7,14}$')` | P |
| `username` | `text` | not null, `CHECK (username ~ '^[A-Za-z0-9][A-Za-z0-9 -]{1,22}[A-Za-z0-9]$')` | P |
| `email` | `text` | lowercase, format `CHECK`, **not** unique (DB-26) | P |
| `show_real_name` | `boolean` | not null, default false | |
| `intake_year` | `smallint` | not null | |
| `intake_label` | `text` | "Cohort 1" / "Cohort 2", reporting only (DB-27) | |
| `target_year` | `smallint` | null until first set | |
| `tier_label` | `text` | from the sheet, Metabase only | |
| `group_label` | `text` | from the sheet, Metabase only | |
| `created_by_import_run_id` | `bigint` | FK `import_run` | |
| `claimed_at` | `timestamptz` | first OTP success | |
| `erased_at` | `timestamptz` | set by erasure | |
| `created_at`, `updated_at` | `timestamptz` | not null | |

Indexes: `(email) where email is not null` — support lookups and the shared-email warning. Indexes: `unique (lower(username))` — clash and edit checks. `unique (phone)` — OTP lookup and import match. `unique (code)`.

### `membership_period` [F]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `member_id` | `uuid` | FK `member`, not null | |
| `cohort_id` | `uuid` | FK `cohort`, not null | |
| `status` | `text` | `CHECK (status in ('active', 'ended'))` | |
| `import_run_id` | `bigint` | FK `import_run` | |
| `created_at` | `timestamptz` | not null | |
| `ended_at` | `timestamptz` | | |
| `ended_` actor | | DB-2 | |
| `ended_` reason | | | P (note) |

Unique `(member_id, cohort_id)`. `active` → `ended` only. Index: `(cohort_id) where status = 'active'` — active members this year (leaderboard, nudge).

### `target_year_change` [I]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `member_id` | `uuid` | FK `member`, not null | |
| `kind` | `text` | `CHECK (kind in ('first_set', 'change', 'admin_correction'))` | |
| `old_year` | `smallint` | null on first set | |
| `new_year` | `smallint` | not null | |
| `change_year` | `smallint` | not null, the calendar year of the change | |
| actor | | DB-2 | |
| `changed_at` | `timestamptz` | not null | |

`CHECK (new_year between change_year and change_year + 30)`. Index: `unique (member_id, change_year) where kind = 'change' and actor_kind = 'member'` — once a year.

### `otp_request` [I, exp 30 days]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `phone` | `text` | not null | P |
| `found` | `boolean` | not null | |
| `ip_hash` | `bytea` | not null, HMAC-SHA-256 | |
| `channel` | `text` | `CHECK (channel in ('sms', 'whatsapp'))`, null when not found | |
| `requested_at` | `timestamptz` | not null | |

Indexes: `(phone, requested_at desc)`, `(ip_hash, requested_at desc)` — rate limits. `brin (requested_at)` — cleanup.

### `otp_challenge` [F, exp 30 days]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `member_id` | `uuid` | FK `member`, not null | |
| `phone` | `text` | not null | P |
| `channel` | `text` | `CHECK (channel in ('sms', 'whatsapp'))` | |
| `code_hash` | `bytea` | not null, HMAC-SHA-256 | |
| `provider_message_id` | `text` | Zend's id | |
| `attempts` | `smallint` | not null, default 0, `CHECK (attempts <= 5)` | |
| `created_at`, `expires_at` | `timestamptz` | not null, expiry 5 minutes | |
| `consumed_at` | `timestamptz` | set once | |

Indexes: `(phone, created_at desc) where consumed_at is null` — open code at verify. `brin (created_at)` — cleanup.

### `member_session` [F]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `member_id` | `uuid` | FK `member`, not null | |
| `device_label` | `text` | | P |
| `created_at` | `timestamptz` | not null | |
| `expires_at` | `timestamptz` | not null, `created_at + 5 days`, never moves | |
| `last_used_at` | `timestamptz` | | |
| `revoked_at` | `timestamptz` | set once | |
| `revoke_reason` | `text` | `CHECK (revoke_reason in ('logout', 'token_reuse', 'phone_changed', 'admin', 'erased'))` | |

Index: `(member_id) where revoked_at is null` — revoke all.

### `refresh_token` [F, exp 30 days after session end]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `session_id` | `bigint` | FK `member_session`, not null | |
| `token_hash` | `bytea` | not null, unique, SHA-256 | |
| `created_at` | `timestamptz` | not null | |
| `used_at` | `timestamptz` | set once | |
| `replaced_by` | `bigint` | FK `refresh_token` | |

Indexes: `unique (token_hash)` — refresh. `(session_id)` — revoke and cleanup.

### `admin_user` [M]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `uuid` | PK | |
| `email` | `text` | not null, unique on `lower(email)` | |
| `google_sub` | `text` | unique, set on first sign-in | |
| `name` | `text` | not null | |
| `role` | `text` | `CHECK (role in ('reviewer'))` | |
| `active` | `boolean` | not null, default true | |
| `created_at` | `timestamptz` | not null | |
| `deactivated_at` | `timestamptz` | | |
| `deactivated_` actor | | DB-2 | |

### `admin_session` [F]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `admin_user_id` | `uuid` | FK `admin_user`, not null | |
| `token_hash` | `bytea` | not null, unique | |
| `ip_hash` | `bytea` | not null | |
| `user_agent_hash` | `bytea` | not null | |
| `created_at` | `timestamptz` | not null | |
| `expires_at` | `timestamptz` | not null, `created_at + 8 hours` | |
| `last_seen_at` | `timestamptz` | not null; idle limit 30 minutes | |
| `revoked_at` | `timestamptz` | set once | |
| `revoke_reason` | `text` | `CHECK (revoke_reason in ('sign_out', 'idle', 'ip_changed', 'agent_changed', 'deactivated', 'admin'))` | |

Indexes: `unique (token_hash)` — every request. `(admin_user_id) where revoked_at is null` — revoke on deactivation.

## 2. Investments

### `evidence` [F]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `uuid` | PK, also the R2 key suffix | |
| `member_id` | `uuid` | FK `member`, not null | |
| `object_key` | `text` | cleared on deletion | |
| `mime_type` | `text` | `CHECK (mime_type in ('image/jpeg', 'image/png', 'image/heic', 'application/pdf'))` | |
| `size_bytes` | `integer` | `CHECK (size_bytes between 1 and 10485760)` | |
| `sha256` | `bytea` | not null | |
| `device_ocr_text` | `text` | cleared on deletion | P |
| `pdf_text` | `text` | cleared on deletion | P |
| `uploaded_at` | `timestamptz` | not null | |
| `deleted_at` | `timestamptz` | | |

Unique `(id, member_id)` — composite FK target. Indexes: `unique (member_id, sha256)` — duplicate-file refusal. `(uploaded_at) where deleted_at is null` — unlinked uploads after 7 days.

### `investment` [F]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `uuid` | PK | |
| `member_id` | `uuid` | FK `member`, not null | |
| `amount_minor` | `bigint` | not null, `CHECK (amount_minor > 0)` | |
| `currency_code` | `char(3)` | not null, `CHECK (currency_code = 'GHS')` | |
| `investment_date` | `date` | not null, `CHECK (investment_date >= '2020-01-01')` | |
| `institution` | `text` | | |
| `reference` | `text` | | P |
| `note` | `text` | | P |
| `status` | `text` | `CHECK (status in ('pending', 'approved', 'rejected', 'withdrawn', 'voided'))` | |
| `source` | `text` | `CHECK (source in ('app', 'backfill'))` | |
| `import_run_id` | `bigint` | FK `import_run` | |
| `backfill_month` | `date` | 1st of the month | |
| `created_at`, `status_changed_at` | `timestamptz` | not null | |
| `voided_` actor | | DB-2 | |
| `void_` reason | | | P (note) |
| `delete_after` | `date` | set at a final or waiting state (DB-17) | |

`CHECK ((source = 'backfill') = (import_run_id is not null))`. `CHECK ((source = 'backfill') = (backfill_month is not null))`. Status moves by trigger (DB-15). Unique `(id, member_id)` — composite FK target.

Indexes:
- `(member_id, investment_date desc, id desc)` — history paging, dashboard monthly sums.
- `(member_id) where status in ('pending', 'approved')` — streak and nudge checks.
- `(member_id, amount_minor, investment_date)` — duplicate match by amount and date.
- `(member_id, lower(replace(reference, ' ', ''))) where reference is not null` — duplicate match by reference.
- `unique (member_id, backfill_month) where backfill_month is not null` — backfill re-run match.
- `(delete_after) where delete_after is not null` — retention job.

### `investment_evidence_link` [F]

| Column | Type | Constraints | |
|---|---|---|---|
| `investment_id` | `uuid` | PK part | |
| `evidence_id` | `uuid` | PK part | |
| `member_id` | `uuid` | not null | |
| `attached_at` | `timestamptz` | not null | |
| `is_current` | `boolean` | not null, true → false only | |
| actor | | DB-2 | |

FKs `(investment_id, member_id)` → `investment (id, member_id)` and `(evidence_id, member_id)` → `evidence (id, member_id)`, so links can't cross members. Index: `(evidence_id)` — retention, duplicate view.

### `review` [F]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `investment_id` | `uuid` | FK `investment`, not null | |
| `round` | `smallint` | not null | |
| `submitted_at` | `timestamptz` | not null | |
| `submitted_amount_minor` | `bigint` | not null | |
| `submitted_currency_code` | `char(3)` | not null | |
| `submitted_investment_date` | `date` | not null | |
| `submitted_institution` | `text` | | |
| `submitted_reference` | `text` | | P |
| `decision` | `text` | `CHECK (decision in ('approved', 'rejected'))` | |
| `decided_at` | `timestamptz` | | |
| `decided_by_admin_id` | `uuid` | FK `admin_user` | |
| reason | | `reason_code in ('unreadable', 'amount_mismatch', 'date_mismatch', 'duplicate', 'not_an_investment')` | P (note) |
| `corrected_fields` | `jsonb` | typo fix on approval | |
| `closed_by_withdrawal_at` | `timestamptz` | | |

`CHECK ((decision = 'rejected') = (reason_code is not null))`. Decision columns fill once. Indexes: `unique (investment_id, round)`; `unique (investment_id) where decided_at is null and closed_by_withdrawal_at is null` — one open round; `(submitted_at) where decided_at is null and closed_by_withdrawal_at is null` — the queue; `(decided_by_admin_id, decided_at)` — reviewer reports.

### `duplicate_flag` [I]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `review_id` | `bigint` | FK `review`, not null | |
| `investment_id` | `uuid` | FK `investment`, not null | |
| `resembles_investment_id` | `uuid` | FK `investment`, not null | |
| `match_kind` | `text` | `CHECK (match_kind in ('same_amount_near_date', 'same_reference'))` | |
| `created_at` | `timestamptz` | not null | |

Index: `(review_id)` — flags for the round on screen.

### `investment_revision` [I]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `investment_id` | `uuid` | FK `investment`, not null | |
| `kind` | `text` | `CHECK (kind in ('submitted', 'resubmitted', 'approved', 'rejected', 'withdrawn', 'voided', 'typo_fixed', 'backfilled'))` | |
| `status_after` | `text` | same list as `investment.status` | |
| `review_id` | `bigint` | FK `review` | |
| `import_run_id` | `bigint` | FK `import_run` | |
| `changes` | `jsonb` | not null, `{ "field": [before, after] }` | P (`reference`, `note` keys) |
| actor | | DB-2 | |
| reason | | | P (note) |
| `created_at` | `timestamptz` | not null | |

Indexes: `(investment_id, created_at)` — one entry's history. `brin (created_at)` — activity over time.

### `member_progress` [M]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `member_id` | `uuid` | FK `member`, not null | |
| `year` | `smallint` | not null | |
| `share_minor` | `bigint` | not null, `CHECK (share_minor >= 0)`, never recomputed | |
| `share_basis_minor` | `bigint` | not null | |
| `target_year_used` | `smallint` | not null | |
| `approved_total_minor` | `bigint` | not null, default 0 | |
| `reached_at` | `timestamptz` | | |
| `updated_at` | `timestamptz` | not null | |

Unique `(member_id, year)` — updates and the dashboard. Index: `(year)` — this year's leaderboard.

## 3. Imports and shared

### `import_run` [F]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `kind` | `text` | `CHECK (kind in ('members', 'backfill'))` | |
| `file_sha256` | `bytea` | not null | |
| `is_dry_run` | `boolean` | not null | |
| `rows_read`, `rows_created`, `rows_updated`, `rows_voided`, `rows_refused` | `integer` | not null, default 0 | |
| `started_at` | `timestamptz` | not null | |
| `finished_at` | `timestamptz` | | |
| actor | | DB-2 | |

### `import_row_error` [I, exp 90 days]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `import_run_id` | `bigint` | FK `import_run`, not null | |
| `sheet_row` | `integer` | not null | |
| `sheet_column` | `text` | | |
| `error_code` | `text` | not null | |
| `message` | `text` | not null | P |

Index: `(import_run_id)`.

### `audit_event` [I]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `action` | `text` | `CHECK` list (DB-21) | |
| actor | | DB-2 | |
| `subject_kind` | `text` | not null | |
| `subject_id` | `text` | not null | |
| `member_id` | `uuid` | FK `member` | |
| `details` | `jsonb` | | P (listed keys) |
| `request_id` | `text` | | |
| `created_at` | `timestamptz` | not null | |

Indexes: `(member_id, created_at desc) where member_id is not null`; `(action, created_at desc)`.

### `idempotency_record` [F, exp 24 hours]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `key` | `uuid` | not null | |
| actor | | DB-2 | |
| `route` | `text` | not null | |
| `request_hash` | `bytea` | not null | |
| `response_status` | `smallint` | | |
| `response_body` | `jsonb` | | |
| `created_at` | `timestamptz` | not null | |
| `completed_at` | `timestamptz` | | |

Indexes: `unique (actor_kind, coalesce(by_member_id, by_admin_id), route, key)`; `brin (created_at)`.

### `notification` [F]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `uuid` | PK | |
| `member_id` | `uuid` | FK `member`, not null | |
| `type` | `text` | `CHECK (type in ('investment_approved', 'investment_rejected', 'monthly_nudge'))` | |
| `investment_id` | `uuid` | FK `investment` | |
| `title` | `text` | not null | |
| `body` | `text` | not null | P |
| `created_at` | `timestamptz` | not null | |
| `sent_at`, `read_at`, `failed_at` | `timestamptz` | each set once | |
| `failure_reason` | `text` | | |

Indexes: `(member_id, created_at desc)` — in-app list. `(member_id) where read_at is null` — unread badge.

### `device_token` [M]

| Column | Type | Constraints | |
|---|---|---|---|
| `id` | `bigint` | PK | |
| `member_id` | `uuid` | FK `member`, not null | |
| `session_id` | `bigint` | FK `member_session`, not null | |
| `token` | `text` | not null, unique | P |
| `platform` | `text` | `CHECK (platform in ('ios', 'android'))` | |
| `created_at`, `last_seen_at` | `timestamptz` | not null | |

Indexes: `unique (token)`; `(member_id)`; `(session_id)`. Rows are deleted when FCM reports the token dead or its session ends.

### `notification_preference` [M]

| Column | Type | Constraints | |
|---|---|---|---|
| `member_id` | `uuid` | PK part, FK `member` | |
| `type` | `text` | PK part, `CHECK (type in ('monthly_nudge'))` | |
| `enabled` | `boolean` | not null | |
| `updated_at` | `timestamptz` | not null | |

A missing row means on.

### River's tables

River creates and migrates its own tables (`river_job`, `river_leader`, `river_queue`, …) in the same database. They are not listed here and never appear in reporting.

## 4. Reporting

`reporting.*` and `reporting_named.*` views as listed in [04-reporting.md](04-reporting.md). Rebuilt in a migration whenever their tables change.

## Rules the database holds

| Rule | Held by |
|---|---|
| One member per phone | `member (phone)` unique |
| One username per person, any case | `member (lower(username))` unique |
| Target year changed by the member at most once a year | Partial unique index on `target_year_change` |
| One membership per member per year | `membership_period (member_id, cohort_id)` unique |
| Same file never uploaded twice by a member | `evidence (member_id, sha256)` unique |
| A file proves only its owner's investments | Composite FKs on `investment_evidence_link` |
| One open review round per investment | Partial unique index on `review` |
| A rejection always has a reason | `CHECK` on `review` |
| Only allowed status moves | Trigger on `investment` |
| One backfill entry per member per month | Partial unique index on `investment` |
| History can't be rewritten | Insert-only triggers on `investment_revision`, `duplicate_flag`, `target_year_change`, `audit_event`, `otp_request`, `import_row_error` (erasure function excepted) |
| A repeated create never runs twice | `idempotency_record` unique key |
| Metabase can't see tables or names it shouldn't | Separate logins per reporting schema |

## Transaction rules

- One request, one transaction. No outside call (R2, Zend, FCM, Google) while a transaction is open.
- Submit: idempotency record, `investment`, links, `review` round 1, `duplicate_flag` rows, `investment_revision`.
- Decision: `review` closed, `investment` status, `investment_revision`, `member_progress`, `notification`, River job.
- Withdraw / void: `investment` status, open `review` closed, `investment_revision`, `member_progress` if it was approved, `delete_after`.
- Backfill row: `investment` (or its update), `investment_revision`, `member_progress`.
