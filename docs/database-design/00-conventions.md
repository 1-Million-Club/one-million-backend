---
type: Design workshop
title: 0. Conventions
status: in progress
updated: 2026-12-03
---

# 0. Conventions

Rules every table follows. Adapted from Harvest's schema (`ctk-harvest/docs/database-design/07-schema.md`), with the changes noted.

## DB-1. Harvest conventions, adapted

Kept from Harvest:

| Topic | Rule |
|---|---|
| Fixed lists | `text` with `CHECK (col IN (...))`, not Postgres enums. Adding a value is a one-line migration |
| Phone numbers | `text` in E.164, `CHECK (phone ~ '^\+[1-9][0-9]{7,14}$')` |
| Emails | `text`; uniqueness on `lower(email)` |
| Secrets | Only hashes (`bytea`, SHA-256). No raw code or token is ever stored |
| Reasons | `reason_code`, `reason_label` (wording at the time), `reason_note` |
| Names | Singular snake_case tables. Foreign keys are `<table>_id`. Moments end `_at`; actors end `_by` |
| Relations | Every link is a real foreign key, `ON DELETE RESTRICT` |
| Write rules | Each table is labelled **[I]** insert-only, **[F]** forward-only, or **[M]** maintained (ordinary updates, each written to `audit_event`) |
| Logins | `onemc_owner` runs migrations and owns the tables. `onemc_app` is what the API connects as, with fewer rights |

Changed for 1MC:

| Topic | Rule | Why |
|---|---|---|
| Money | `bigint` in pesewas (`amount_minor`) plus `currency_code char(3)` | Pivot decision; maps to Go `int64` with no rounding |
| Actors | Who did something can be a member, an admin or the system | Members act on their own records, which Harvest never had. Column shape in DB-2 |

## DB-2. Actor columns

Every table that records who did something carries three columns:

```sql
actor_kind      text not null check (actor_kind in ('member', 'admin', 'system')),
by_member_id    uuid references member (id) on delete restrict,
by_admin_id     uuid references admin_user (id) on delete restrict,
check (
  (actor_kind = 'member' and by_member_id is not null and by_admin_id is null) or
  (actor_kind = 'admin'  and by_admin_id  is not null and by_member_id is null) or
  (actor_kind = 'system' and by_member_id is null and by_admin_id is null)
)
```

Every link stays a real foreign key. System actions (imports, retention, jobs) also record which job ran, in the row's own context (for example `import_run_id`) or in `audit_event`.

## DB-3. Dates and times

- **Events** (submitted, approved, code sent, file deleted) are `timestamptz`. The database session runs in UTC.
- **The contribution date** is a plain `date`: the day on the receipt, in Accra. No time part.
- Months are derived with `date_trunc('month', contribution_date)`. No stored month column.
- Ghana is UTC all year with no daylight saving, so "which day" and "which month" match in UTC and Accra. Code still names `Africa/Accra` explicitly wherever it picks a day or month from a moment, such as the 25th nudge or the start of a year.

## DB-4. History: current row plus a revision log

- The main row (for example `contribution`) holds the current state and is updated in place. It is labelled **[F]**: only allowed status moves and listed columns may change.
- Every change also inserts one row into the matching revision table (for example `contribution_revision`): the prior values, the new status, the actor (DB-2), the reason, and the time.
- The revision table is **[I]**. A trigger refuses `UPDATE` and `DELETE` for every login.
- The app writes the main row and its revision in the same transaction. A change with no revision is a bug.
- No event-sourcing and no versioned copies of rows.

## DB-5. Erasure means anonymizing

When a member asks to be erased:

- `member`: name, phone, username and code are replaced with placeholders ("Removed member 42"), `erased_at` is set, and login is impossible.
- Their files are deleted from R2, and `contribution_evidence` rows lose their object key and OCR text.
- Personal free-text fields on their contributions and revisions are set to null: notes, references, device OCR text, extracted text, and the reviewer's note.
- Amounts, dates, statuses and the actor columns stay. Cohort totals in Metabase don't change.
- They drop off the leaderboard.

**Personal columns are marked.** Each table in the schema lists its personal columns. The erasure job and the Metabase views both work from that list.

**The one exception to insert-only.** Revision rows copy prior values, so they hold personal fields too. The insert-only trigger allows exactly one kind of update: setting marked personal columns to null, and only inside the erasure function (`SECURITY DEFINER`, owned by `onemc_owner`). Nothing else can change a revision row.

Erasure runs as an admin command, needs a reason, and writes an `audit_event`.

## DB-1a. Id types

**Rule: UUID if the id ever leaves the database; `bigint` identity if it never does.**

| UUIDv7 | `bigint generated always as identity` |
|---|---|
| `member`, `contribution`, `contribution_evidence`, `admin_user`, `cohort`, `notification`, `learn_item`, `learn_material` | `contribution_revision`, `audit_event`, `otp_challenge`, `refresh_token`, `rate_limit_bucket`, `idempotency_record`, `duplicate_flag`, `target_change`, `leaderboard_result`, `membership_period`, `import_run`, `device_token`, `extraction` |

- The app generates UUIDv7s. The column default is Postgres 18's `uuidv7()`, so scripts get one too.
- If a `bigint` table ever has to appear in the API, it gets a UUID column then.
- **Member code:** `member.code`, a human-readable id like `1MC-00042`, unique. Used by support and on screen only. Never a key, and the API never looks anything up by it.
