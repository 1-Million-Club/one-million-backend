---
type: Design workshop
title: 2. Contributions
status: in progress
updated: 2026-12-22
---

# 2. Contributions

Contributions, their files, review, duplicates, progress and retention.

## DB-13. Files and contributions are many-to-many

- **`evidence`**: one row per uploaded file (UUID id, also used in the R2 key). Belongs to one member. The same member can't upload the same file twice: `unique (member_id, sha256)`.
- **`contribution_evidence_link`**: which files prove which contributions. One file can prove several contributions (a monthly statement with three purchases). One contribution can have several files over time (a resubmit adds proof).

| Column | Type | Notes |
|---|---|---|
| `contribution_id` | `uuid` → `contribution` | |
| `evidence_id` | `uuid` → `evidence` | Must belong to the same member as the contribution |
| `attached_at` | `timestamptz` | |
| `is_current` | `boolean` | False once a resubmit replaces it. Kept for history |
| actor (DB-2) | | |

- Primary key `(contribution_id, evidence_id)`.
- Same-member rule: both tables carry `member_id`, and the link uses composite foreign keys `(contribution_id, member_id)` and `(evidence_id, member_id)`. That way the database refuses a link across members without a trigger.
- **Retention:** a file is deleted only when every contribution linked to it has passed its `delete_after`.
- This replaces the single `contribution_evidence` table named in the roadmap.

**Indexes**

| Index | Serves |
|---|---|
| `evidence (member_id, sha256)` unique | Duplicate-file refusal at upload |
| `contribution_evidence_link (evidence_id)` | "Which contributions use this file" for retention and the reviewer's duplicate view |
| Primary key `(contribution_id, evidence_id)` | Files for an contribution |

## DB-14. Review rounds

Each submission or resubmission opens one **`review`** round. The reviewer's decision closes it.

**`review` [F]**

| Column | Type | Notes |
|---|---|---|
| `id` | `bigint` identity | |
| `contribution_id` | `uuid` → `contribution` | |
| `round` | `smallint` | 1 for the first submission, 2 for the first resubmit… `unique (contribution_id, round)` |
| `submitted_at` | `timestamptz` | |
| `submitted_amount_minor`, `submitted_currency_code`, `submitted_contribution_date`, `submitted_institution`, `submitted_reference` | | The values as the member sent them. Reference is personal |
| `decision` | `text` | `CHECK (decision in ('approved', 'rejected'))`, null while open |
| `decided_at` | `timestamptz` | |
| `decided_by_admin_id` | `uuid` → `admin_user` | |
| `reason_code`, `reason_label`, `reason_note` | `text` | Rejections only. Codes: `unreadable`, `amount_mismatch`, `date_mismatch`, `duplicate`, `not_a_contribution`. Note is personal |
| `corrected_fields` | `jsonb` | A reviewer's typo fix on approval: `{ "contributionDate": { "from": …, "to": … } }`. Null if none |
| `closed_by_withdrawal_at` | `timestamptz` | Set if the member withdraws while the round is open |
| `closed_by_void_at` | `timestamptz` | Set if a reviewer voids the entry while the round is open (added in area 8) |

**Rules**
- At most one open round per contribution: `create unique index on review (contribution_id) where decided_at is null and closed_by_withdrawal_at is null;` (also serves "the open round for this contribution").
- Decision columns go from empty to filled once and never change (forward-only trigger).
- `CHECK`: a rejection has a `reason_code`; an approval doesn't.
- The reviewer's decision, the `contribution` status change, its `contribution_revision` row and the `member_progress` update happen in one transaction.
- `contribution` holds the current status only. The decision detail lives here.

**Indexes**

| Index | Serves |
|---|---|
| `review (submitted_at) where decided_at is null and closed_by_withdrawal_at is null` | The review queue, oldest first |
| `review (contribution_id, round)` unique | The rounds for one contribution |
| `review (decided_by_admin_id, decided_at)` | Metabase: decisions and turnaround per reviewer |

## DB-15. The contribution row and its statuses

> Changed by DB-29 and DB-30: a `type` column (savings, investment, unspecified) and a sixth status, `recorded`, for entries without proof. The "What counts" table in DB-30 replaces the one below.

No draft status, ever. Extraction suggestions belong to the file (`evidence`, or an `extraction` row after the beta), and an contribution exists only once the member submits it.

**Statuses:** `CHECK (status in ('pending', 'approved', 'rejected', 'withdrawn', 'voided'))`

| From | To | By |
|---|---|---|
| (new) | `pending` | Member submits |
| (new) | `approved` | Backfill import only |
| `pending` | `approved` / `rejected` | Reviewer (closes the review round) |
| `rejected` | `pending` | Member resubmits (opens a new round) |
| `pending`, `approved` | `withdrawn` | Member |
| `pending`, `approved`, `rejected` | `voided` | Admin, with a reason. Also `system` for a backfill entry removed from the sheet (DB-20) |

`withdrawn` and `voided` are final. A trigger refuses any other move.

**`contribution` [F]**

| Column | Type | Notes |
|---|---|---|
| `id` | `uuid` | |
| `member_id` | `uuid` → `member` | Also part of the composite key for evidence links (DB-13) |
| `amount_minor` | `bigint` | `CHECK (amount_minor > 0)` |
| `currency_code` | `char(3)` | `CHECK (currency_code = 'GHS')` in V1 |
| `contribution_date` | `date` | `CHECK (contribution_date >= '2020-01-01')`. The app refuses future dates |
| `institution` | `text` | Free text, nullable (backfill has none) |
| `reference` | `text` | Transaction reference from the receipt. Personal |
| `note` | `text` | Member's note. Personal |
| `status` | `text` | See above |
| `source` | `text` | `CHECK (source in ('app', 'backfill'))` |
| `import_run_id` | `bigint` → `import_run` | Backfill only. `CHECK ((source = 'backfill') = (import_run_id is not null))` |
| `created_at`, `status_changed_at` | `timestamptz` | |
| `void_reason_code`, `void_reason_label`, `void_reason_note`, voided actor | | Voids only |
| `delete_after` | `date` | Set at the final decision (DB-17). Null while open |

The amount, date, institution and reference can only change through a resubmit, or a reviewer's typo fix on approval. Each change writes `contribution_revision`.

**What counts**

| Count | Statuses |
|---|---|
| Member's own dashboard and streak | `pending`, `approved` |
| Leaderboard and `member_progress` | `approved` |
| Nothing | `rejected`, `withdrawn`, `voided` |

**Indexes**

| Index | Serves |
|---|---|
| `contribution (member_id, contribution_date desc, id desc)` | History paging and the dashboard's monthly sums |
| `contribution (member_id) where status in ('pending', 'approved')` | Is there anything this month (nudge, streak) |
| `unique (id, member_id)` | Target of the composite foreign key from evidence links |

## DB-16. Duplicate flags, stored at submit

On every submit and resubmit, the app looks for the member's own `pending` or `approved` contributions that match, and stores one flag per match.

**`duplicate_flag` [I]**

| Column | Type | Notes |
|---|---|---|
| `id` | `bigint` identity | |
| `review_id` | `bigint` → `review` | The round that was being submitted |
| `contribution_id` | `uuid` → `contribution` | The new entry |
| `resembles_contribution_id` | `uuid` → `contribution` | The existing one |
| `match_kind` | `text` | `CHECK (match_kind in ('same_amount_near_date', 'same_reference'))` |
| `created_at` | `timestamptz` | |

- Same amount within 3 days either side, or the same non-empty reference (case-insensitive, spaces removed).
- Flags are never removed. The queue shows the other entry's current status next to the flag.
- Exact same file is refused at upload instead (DB-13), so it never gets here.

**Indexes**

| Index | Serves |
|---|---|
| `contribution (member_id, amount_minor, contribution_date)` | The amount-and-date match at submit |
| `contribution (member_id, lower(replace(reference, ' ', ''))) where reference is not null` | The reference match at submit |
| `duplicate_flag (review_id)` | Flags for the round the reviewer is looking at |

## DB-17. File retention

`contribution.delete_after` is set when an entry reaches a final or waiting state:

| State | `delete_after` |
|---|---|
| Approved | Approval date + 90 days |
| Rejected | Rejection date + 120 days (30 to resubmit, then 90). A resubmit sets it back to null |
| Withdrawn | Withdrawal date + 30 days |
| Voided | Void date + 90 days |
| Pending | Null. Never deleted while open |
| Backfill | Null. No file |

- A rejected entry can be resubmitted at any time. If its old file is gone, the member attaches new proof.
- **Daily job:** find `evidence` rows not yet deleted where every linked contribution has `delete_after < today` (and none is null). Delete the object from R2 first, then clear `object_key` and the OCR text, and set `deleted_at`. The row stays as history.
- Once a file is deleted, the member may upload the same one again, unless it proved an approved entry. The unique key only covers files we still hold (changed in area 8).
- An `evidence` row with no links at all (uploaded, never submitted) is deleted after 7 days.

**`evidence` [F]**

| Column | Type | Notes |
|---|---|---|
| `id` | `uuid` | Also the R2 key suffix |
| `member_id` | `uuid` → `member` | `unique (id, member_id)` for the composite link key |
| `object_key` | `text` | Cleared on deletion |
| `mime_type` | `text` | `CHECK (mime_type in ('image/jpeg', 'image/png', 'image/heic', 'application/pdf'))` |
| `size_bytes` | `integer` | `CHECK (size_bytes between 1 and 10485760)` |
| `sha256` | `bytea` | `unique (member_id, sha256) where deleted_at is null` |
| `device_ocr_text` | `text` | From the phone. Personal. Cleared on deletion |
| `pdf_text` | `text` | From `pdftotext`. Personal. Cleared on deletion |
| `uploaded_at`, `deleted_at` | `timestamptz` | |

**Indexes**

| Index | Serves |
|---|---|
| `contribution (delete_after) where delete_after is not null` | The daily retention job |
| `evidence (uploaded_at) where deleted_at is null` | Unlinked uploads older than 7 days |

## DB-18. Member progress, one row per member per year

> Changed by DB-32: the share is now monthly (`monthly_share_minor`), worked out from the target month, and pace is per month. Locked monthly results are in DB-33.

**`member_progress` [M]**

| Column | Type | Notes |
|---|---|---|
| `id` | `bigint` identity | |
| `member_id` | `uuid` → `member` | |
| `year` | `smallint` | `unique (member_id, year)` |
| `share_minor` | `bigint` | This year's share of the million. Fixed when the row is created; never recomputed |
| `share_basis_minor` | `bigint` | Approved total up to 31 Dec of last year, used to compute the share (kept so the share can be explained) |
| `target_year_used` | `smallint` | The target year the share was computed from |
| `approved_total_minor` | `bigint` | This year's approved total. Updated in the same transaction as every approval, typo fix, void and withdrawal |
| `reached_at` | `timestamptz` | Set when the lifetime approved total reaches GHS 1,000,000 |
| `updated_at` | `timestamptz` | |

**Share:** `(100,000,000 pesewas − share_basis_minor) ÷ (target_year_used − year + 1)`, rounded up to the pesewa. Floor at zero.

**When rows are created**
- On 1 January (Accra), a job creates the new year's row for every member with an active membership and a target year.
- On a member's first target-year set, for the current year.
- On membership activation mid-year, if they already have a target year.
- On any approval for a member with no row for that year (lapsed members still track), created then with the same rule.

A member with no target month has no share, so no row is written until they set one. The total is summed again on every change instead of adding and subtracting, so it can't drift.

**Pace at read time:** `approved_total_minor ÷ (share_minor × months started this year ÷ 12)`. Not stored.

The dashboard shows the member's own pace with pending included: `(approved_total_minor + pending this year) ÷ expected`. Same share.

**Not ranked:** `reached_at` is set, or `target_year_used < year`.

**Safety net:** a nightly job compares `approved_total_minor` with a fresh sum of approved contributions for the year, and alerts on any difference.

**Indexes**

| Index | Serves |
|---|---|
| `member_progress (member_id, year)` unique | Updates on each decision; the dashboard |
| `member_progress (year)` | The leaderboard for this year (joined to active memberships; pace computed and sorted in the query) |

## DB-19. Contribution revisions

**`contribution_revision` [I]**

| Column | Type | Notes |
|---|---|---|
| `id` | `bigint` identity | |
| `contribution_id` | `uuid` → `contribution` | |
| `kind` | `text` | `CHECK (kind in ('submitted', 'resubmitted', 'approved', 'rejected', 'withdrawn', 'voided', 'typo_fixed', 'backfilled'))` |
| `status_after` | `text` | Same list as `contribution.status` |
| `review_id` | `bigint` → `review` | When the change belongs to a review round |
| `changes` | `jsonb` | Only what changed: `{ "field": [before, after] }`. Field names in camelCase. Personal keys: `reference`, `note` |
| actor (DB-2) | | |
| `reason_code`, `reason_label`, `reason_note` | `text` | Rejections, voids |
| `created_at` | `timestamptz` | |

- Written in the same transaction as the change to `contribution`.
- Insert-only. The erasure function (DB-5) is the only thing that may touch it: it removes the personal keys from `changes` and nulls `reason_note`.

**Indexes**

| Index | Serves |
|---|---|
| `contribution_revision (contribution_id, created_at)` | One entry's history |
| `contribution_revision using brin (created_at)` | Metabase activity over time |
