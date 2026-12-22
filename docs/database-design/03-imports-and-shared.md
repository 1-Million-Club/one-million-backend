---
type: Design workshop
title: 3. Imports and shared tables
status: in progress
updated: 2026-12-22
---

# 3. Imports and shared tables

The sheet imports, plus the tables every area uses: audit and idempotency.

## DB-20. Imports are re-runnable

**`import_run` [F]**

| Column | Type | Notes |
|---|---|---|
| `id` | `bigint` identity | |
| `kind` | `text` | `CHECK (kind in ('members', 'backfill'))` |
| `file_sha256` | `bytea` | The CSV that was read |
| `is_dry_run` | `boolean` | Dry runs record the run and its errors, then roll back the data |
| `rows_read`, `rows_created`, `rows_updated`, `rows_voided`, `rows_refused` | `integer` | |
| `started_at`, `finished_at` | `timestamptz` | |
| actor (DB-2) | | An admin, run through the command line |

**`import_row_error` [I]**: `import_run_id`, sheet row number, column, `error_code`, message. Personal (it can quote a phone). Kept 90 days.

**Natural keys that make a re-run harmless**

| Import | Matches on | A re-run with a changed value |
|---|---|---|
| Members | Normalized phone (`member.phone` unique) | Updates name, tier and group labels. Writes `audit_event` |
| Backfill | `contribution.backfill_month` (a `date`, the 1st of the month) + member | Updates the amount and writes a revision of kind `backfilled` with reason `sheet_changed` |

- `contribution.backfill_month date`, with `CHECK ((source = 'backfill') = (backfill_month is not null))` and `create unique index on contribution (member_id, backfill_month) where backfill_month is not null;` (serves the re-run match).
- A cell that is blank on a re-run but had an amount before **voids** that entry, with actor `system`, the `import_run_id` and reason `removed_from_sheet`. Never a delete. This adds `system` (imports only) to who may void in DB-15.
- The same file run twice changes nothing: every row matches and nothing differs.

## DB-21. Audit events

`audit_event` holds what has no history table of its own. Contribution changes stay in `contribution_revision` and `review`, and are not copied here.

**Logged**
- Member changes: phone, name, username, real-name choice, erasure.
- Membership ended. Reviewer added, deactivated. Sessions revoked by an admin.
- **Every admin view of a member's file** (each presigned link issued to an admin).
- Import runs started and finished.
- Target-month admin corrections (the change itself is in `target_change`; the audit row records the reason and request).

**`audit_event` [I]**

| Column | Type | Notes |
|---|---|---|
| `id` | `bigint` identity | |
| `action` | `text` | `CHECK` list, for example `member.phone_changed`, `member.username_changed`, `member.erased`, `membership.ended`, `admin.added`, `admin.deactivated`, `session.revoked`, `evidence.viewed_by_admin`, `import.started`, `import.finished` |
| actor (DB-2) | | |
| `subject_kind` | `text` | `member`, `evidence`, `admin_user`, `import_run`, … |
| `subject_id` | `text` | The subject's id as text (UUIDs and bigints both fit) |
| `member_id` | `uuid` → `member` | Set whenever the event concerns a member, for "everything about this member" |
| `details` | `jsonb` | Small, action-specific. Personal keys listed per action (for example the old phone) |
| `request_id` | `text` | Links to the API logs |
| `created_at` | `timestamptz` | |

- Insert-only. The erasure function may remove personal keys from `details`.

**Indexes**

| Index | Serves |
|---|---|
| `audit_event (member_id, created_at desc) where member_id is not null` | Everything that happened to one member, including who viewed their files |
| `audit_event (action, created_at desc)` | Metabase: file views, erasures, revocations over time |

## DB-22. Idempotency

**Keyed (the client sends `Idempotency-Key`, a UUID):** requests that create something.
- `POST /contributions`, `POST /evidence/upload-urls`, `POST /auth/otp-requests`.

**State-guarded (no key):** requests that move an existing record.
- Approve, reject, void, withdraw, resubmit. They check the current status (DB-15). A repeat returns 409, which the client treats as done.

**`idempotency_record` [F, expires]**

| Column | Type | Notes |
|---|---|---|
| `id` | `bigint` identity | |
| `key` | `uuid` | From the header |
| `actor_kind`, `by_member_id`, `by_admin_id` | | DB-2. Keys are scoped to who sent them |
| `route` | `text` | For example `POST /contributions` |
| `request_hash` | `bytea` | SHA-256 of the body |
| `response_status` | `smallint` | Null while in flight |
| `response_body` | `jsonb` | Null while in flight |
| `created_at`, `completed_at` | `timestamptz` | |

**Rules**
- Inserted first, in the same transaction as the write. The record and the new row exist together or not at all.
- Same key, same body, completed: return the stored response.
- Same key, different body: 422 `IDEMPOTENCY_KEY_REUSED`.
- Same key still in flight: 409 `IN_PROGRESS`. The client retries shortly after.
- Kept 24 hours. A daily job deletes older rows.
- No Redis. Postgres is the only store (pivot §4). A Redis fast path would add a second system that can disagree with the database after a crash.

**Indexes**

| Index | Serves |
|---|---|
| `unique (actor_kind, coalesce(by_member_id, by_admin_id), route, key)` | Lookup, and refusing a racing duplicate |
| `idempotency_record using brin (created_at)` | Daily cleanup |

## DB-24. Push notifications

> Changed by DB-37: a `leaderboard_final` type, sent when the month locks on the 5th. The in-app list below is what the bell opens.

Designed now because the review transaction writes them (area 8). Sending is built after the beta (area 14).

**`notification` [F]**: one row per message. Also the in-app list.

| Column | Type | Notes |
|---|---|---|
| `id` | `uuid` | The app marks it read |
| `member_id` | `uuid` → `member` | |
| `type` | `text` | `CHECK (type in ('contribution_approved', 'contribution_rejected', 'monthly_nudge'))` |
| `contribution_id` | `uuid` → `contribution` | For review outcomes |
| `title`, `body` | `text` | As sent. Body can hold a rejection note: personal |
| `created_at`, `sent_at`, `read_at`, `failed_at` | `timestamptz` | Each set once |
| `failure_reason` | `text` | From FCM |

**`device_token` [M]**

| Column | Type | Notes |
|---|---|---|
| `id` | `bigint` identity | |
| `member_id` | `uuid` → `member` | |
| `session_id` | `bigint` → `member_session` | The session that registered it |
| `token` | `text` | Unique. Never logged, never in reporting views |
| `platform` | `text` | `ios` / `android` |
| `created_at`, `last_seen_at` | `timestamptz` | The app re-sends its token on each open |

- Deleted when FCM reports it dead, or when its session is revoked or expires.

**`notification_preference` [M]**: `member_id`, `type`, `enabled`, `updated_at`. Primary key `(member_id, type)`. A missing row means on. In V1 only `monthly_nudge` can be switched off; review outcomes always go out.

**How a decision becomes a push:** the review transaction inserts the `notification` row and enqueues a River job. Both live in Postgres, so a rolled-back decision leaves no push. The job sends to every token the member has, then sets `sent_at` or `failed_at`.

**Indexes**

| Index | Serves |
|---|---|
| `notification (member_id, created_at desc)` | The in-app list |
| `notification (member_id) where read_at is null` | The unread badge |
| `device_token (token)` unique | Upsert when the app re-sends its token |
| `device_token (member_id)` | Tokens to send to |
| `device_token (session_id)` | Delete on session revoke |
