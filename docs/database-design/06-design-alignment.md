---
type: Design workshop
title: 6. Matching the 1MC Figma design
status: agreed
updated: 2026-12-22
---

# 6. Matching the 1MC Figma design

On 22 December 2026 we went through the mobile design in the Figma file "1MC", which is what the app is now being built from. Where the design and the plan disagreed, we settled each point, and this file records what that means for the schema. Most of it changes earlier decisions, which are marked in the index.

Product rules are in `../v1-backend-roadmap.md` under "Decisions".

## DB-28. "Contribution" replaces "investment" everywhere

An entry can now be savings or an investment (DB-29), so "investment" can't also be the name of every entry. The design already says "contribution".

| Was | Now |
|---|---|
| `investment` | `contribution` |
| `investment_revision` | `contribution_revision` |
| `investment_evidence_link` | `contribution_evidence_link` |
| `investment_date`, `submitted_investment_date` | `contribution_date`, `submitted_contribution_date` |
| `investment_guard()` | `contribution_guard()` |
| reason code `not_an_investment` | `not_a_contribution` |
| `reporting.investments`, `reporting_named.investments` | `reporting.contributions`, `reporting_named.contributions` |
| `/investments` routes | `/contributions` |

One migration renames them. Renaming doesn't touch the rows, so the 985 backfilled entries stay as they are. The Metabase questions on the old views need re-pointing.

## DB-29. Contribution type

`contribution.type text not null`, `CHECK (type in ('savings', 'investment', 'unspecified'))`.

- The app always sends `savings` or `investment`. `CHECK (type <> 'unspecified' or source = 'backfill')`.
- The 2026 sheet never split the two, so backfilled rows are `unspecified`. If Desmond can split them later, an import updates the type with a revision.
- Both types count toward the million, the streak and the leaderboard. Home and history split totals by type in the same monthly query (group by type too). No new index.

## DB-30. The `recorded` status: entries without proof

Proof is optional. An entry without proof is `recorded`. It counts toward the member's own total and streak, but no one reviews it and it never reaches the leaderboard.

**Statuses:** `CHECK (status in ('recorded', 'pending', 'approved', 'rejected', 'withdrawn', 'voided'))`

| From | To | By |
|---|---|---|
| (new) | `recorded` | Member submits without a file |
| (new) | `pending` | Member submits with a file (opens review round 1) |
| (new) | `approved` | Backfill import only |
| `recorded` | `pending` | Member attaches a file later (opens review round 1) |
| `recorded` | `recorded` | Member edits the fields. Writes an `edited` revision |
| `pending` | `approved` / `rejected` | Reviewer |
| `rejected` | `pending` | Member resubmits |
| `recorded`, `pending`, `approved` | `withdrawn` | Member |
| `recorded`, `pending`, `approved`, `rejected` | `voided` | Admin, or `system` for backfill (DB-20) |

`withdrawn` and `voided` stay final. The guard trigger gets the new moves.

**What counts** (replaces the table in DB-15)

| Count | Statuses |
|---|---|
| Member's own total, "% achieved", Home chart, streak | `recorded`, `pending`, `approved` |
| Leaderboard, "Verified", "Impact: you moved up" | `approved` |
| Nothing | `rejected`, `withdrawn`, `voided` |

Other changes:
- `contribution_revision.kind` adds `recorded`, `edited` and `proof_attached`.
- Duplicate flags (DB-16) are worked out when a review round opens, so a recorded entry is checked when proof is attached, not before.
- A recorded entry has no file, so `delete_after` stays null (DB-17).
- The streak and nudge index becomes `(member_id) where status in ('recorded', 'pending', 'approved')`.

## DB-31. Target month replaces target year

The million is fixed. The member picks the month and year they want to reach it by.

- `member.target_month date`, null until first set. `CHECK (extract(day from target_month) = 1)`.
- `target_year_change` becomes `target_change` with `old_month` and `new_month`. `change_year` and the once-a-year partial unique index stay the same.
- `CHECK (extract(day from new_month) = 1)`. The app refuses a month before the current one (Accra time) or more than 30 years out. That part can't be a `CHECK`, because it depends on today's date.
- As before (DB-8), the first set fixes this year's share right away, and a later change applies from the next 1 January.

## DB-32. Monthly pace

The leaderboard is monthly and ranks by pace. `member_progress` stays one row per member per year, but the share is now per month.

| Column | Change |
|---|---|
| `share_minor` | Renamed `monthly_share_minor`. Fixed when the row is created |
| `target_year_used` | Replaced by `target_month_used date` |
| `share_basis_minor`, `approved_total_minor`, `reached_at` | Unchanged |

**Monthly share:** `(100,000,000 − share_basis_minor) ÷ months left`, rounded up to the pesewa, floor zero. Months left counts from January of `year` to `target_month_used`, both included. If the target month falls inside the year, the share covers only the months up to it.

**Pace for month M:** approved contributions dated in M ÷ `monthly_share_minor`. Worked out at read time, never stored, using the existing `(member_id, contribution_date desc, id desc)` index.

**Not ranked:** `reached_at` is set, or M is after `target_month_used`.

**"% achieved" on Home** is the lifetime total of recorded, pending and approved contributions ÷ GHS 1,000,000.

## DB-33. Locked monthly results

The current month's board is live, worked out at read. On the 5th of each month at 00:00 Accra time, a River job locks the previous month into an insert-only table. That gives a final board, the medals, the "you finished #4" push, and the previous rank that the movement arrows compare against.

**`leaderboard_result` [I]**

| Column | Type | Notes |
|---|---|---|
| `id` | `bigint` identity | |
| `cohort_id` | `uuid` → `cohort` | |
| `month` | `date` | 1st of the month |
| `member_id` | `uuid` → `member` | `unique (month, member_id)` |
| `rank` | `integer` | Ties share a rank (`rank()`) |
| `pace_bp` | `integer` | Pace in basis points: 120% is 12000 |
| `medal` | `text` | `CHECK (medal in ('gold', 'silver', 'bronze'))`, null below third |
| `locked_at` | `timestamptz` | |

- Names aren't stored here. The display name is looked up at read time, so a name change or an erasure shows on old boards too.
- An approval after the lock still counts toward the member's totals, but the locked board doesn't change.
- Index: `(cohort_id, month, rank)` for reading a locked board, and `(member_id, month desc)` for "my last result".

- Until a month locks, it stays live and arrows compare with its provisional ranks. So from the 1st to the 4th, the new month still has arrows.
- Someone who reaches the million partway through a month leaves that month's board. If they reach it after the month ended, they keep their place.
- Nobody gets a medal for a month with nothing approved.
- "Impact: you moved up" isn't stored. It's the member's rank with and without the entry, worked out while the month is live.

## DB-34. Display name

DB-11 stays: usernames by default, plus `show_real_name`. What changes is what "real name" means on screen. It's now the first name and last initial ("Josiah K."), worked out at read from `member.name`, never the full name. The API returns one field, `displayName`, so the app doesn't need to know which one it's getting.

## DB-35. Avatars

The app draws avatars with Navii's Flutter package, on the phone, from a seed.

- `member.avatar_seed text not null default replace(gen_random_uuid()::text, '-', '')`.
- Random, so it reveals nothing about the member. Never the phone, name or email, and the hosted Navii URL is never used.
- "Shuffle" sets a new random seed. Not personal, not audited.

## DB-36. Claim confirmation and "This isn't my account"

After the code is checked, an unclaimed member sees their name and cohort and either confirms or says it isn't them. The claim must not finish before they confirm.

- `member_session.kind text not null default 'member'`, `CHECK (kind in ('claim', 'member'))`.
- A verified code for an unclaimed member opens a `claim` session: 15 minutes, no refresh token, and it can only reach the claim routes.
- **Confirm:** set `claimed_at`, end the claim session and open a normal member session. All in one transaction.
- **"This isn't my account":** end the claim session (`revoke_reason` adds `claim_disputed`), leave `claimed_at` null, and write an `audit_event` with action `claim_disputed`. Desmond sees these in a `reporting_named.claim_disputes` view.
- **Already claimed:** a verified code goes straight to a member session. There's no error screen.
- The confirm screen shows the name and cohort to whoever holds the phone, but not amounts or history. We accept that.

## DB-37. Notifications and the inbox

The bell opens the in-app list that `notification` already holds (DB-24). `read_at` and the unread index are already there.

- `notification.type` adds `leaderboard_final`. `notification_preference.type` adds it too, so members can turn it off.
- `notification.leaderboard_month date`, set only for `leaderboard_final`. `CHECK ((type = 'leaderboard_final') = (leaderboard_month is not null))`.
- The 5th-of-the-month job writes one `leaderboard_final` row per ranked member, in the same transaction as `leaderboard_result`.
- Approved and rejected pushes only happen for entries that went to review, so recorded entries never get one.

Settled while building area 14:

- The push token goes in the body of `PUT /me/device`, not the path, so it never lands in a request log. One token per session.
- Messages never hold an amount or the reviewer's note, because they show on lock screens and pass through Google and Apple. The app shows the note on the entry.
- Switching off "the board is final" stops the push only. The result still shows in the inbox. Switching off the nudge stops both.
- The nudge goes out at 09:00 on the 25th to claimed, active members. If the API is down then, it goes when the API is back that day, or not at all.
- With several phones, a push counts as sent once one phone has it, so a retry never repeats it.

## DB-38. Learn

`learning_video` (DB-23) is replaced by a small catalogue. Watch progress stays on the phone.

**`learn_item` [M]**

| Column | Type | Notes |
|---|---|---|
| `id` | `uuid` | |
| `category` | `text` | Free text, for example "Investing basics" |
| `title` | `text` | |
| `presenter` | `text` | |
| `description` | `text` | |
| `youtube_id` | `text` | Unlisted video |
| `duration_seconds` | `integer` | `CHECK (duration_seconds > 0)` |
| `cohort_id` | `uuid` → `cohort` | Null means every active member |
| `position` | `integer` | Order within the category |
| `published_at` | `timestamptz` | Null means hidden |

**`learn_material` [M]**

| Column | Type | Notes |
|---|---|---|
| `id` | `uuid` | |
| `learn_item_id` | `uuid` → `learn_item` | |
| `title` | `text` | |
| `kind` | `text` | `CHECK (kind in ('link', 'file'))` |
| `url` | `text` | For links |
| `object_key` | `text` | For files in R2. `CHECK ((kind = 'link') = (url is not null))` |
| `mime_type`, `size_bytes` | `text`, `integer` | Files only, so the app can show "PDF, 2 MB" |
| `position` | `integer` | |

Index: `learn_item (category, position) where published_at is not null`.

Settled while building area 16:

- Lapsed members get an empty catalogue, and "every active member" means active this year.
- `onemc learn` manages the catalogue from the command line. New items stay hidden until published.
- Files are PDF, JPEG or PNG, up to 20 MB, under `learn/` in the same private bucket as proof files. Members get 5-minute links.

## DB-39. History filters

`GET /contributions` takes `from`, `to`, `type`, `status` and `sort` (`date_desc`, `date_asc`, `amount_desc`, `amount_asc`). The app turns "this month" and "last month" into dates. The existing `(member_id, contribution_date desc, id desc)` index serves both date sorts. Amount sorts run over one member's rows, so they don't need an index.
