---
type: Design workshop
title: 1MC V1 database design
status: in progress
started: 2026-11-30
---

# 1MC V1 database design

The working record of schema decisions for the V1 backend (Go, Postgres 18, goose, sqlc). Nothing here is a migration yet. Decisions land here first; code follows.

Scope and product rules come from `../v1-backend-roadmap.md`. Where the two disagree, the roadmap wins until this design changes it on purpose.

## Order

0. Conventions: ids, money, time, fixed lists, history, actors, write rules
1. Members and identity: member, cohort, membership period, OTP, tokens, admins
2. Investments: investment, revision, evidence, review, duplicates, progress, retention
3. Imports and shared tables: import runs, audit, idempotency
4. Reporting: what Metabase may see
5. Table-level schema ([05-schema.md](05-schema.md)), diagram ([05-schema-erd.md](05-schema-erd.md), [schema.mmd](schema.mmd), [schema-erd.png](schema-erd.png))

## Decisions

| ID | Decision | File |
|---|---|---|
| DB-1 | Harvest conventions, with `bigint` pesewas and three actor kinds | [00](00-conventions.md) |
| DB-1a | UUID if the id leaves the database, `bigint` if it doesn't; plus a human member code | [00](00-conventions.md) |
| DB-2 | Actor = `actor_kind` + `by_member_id` + `by_admin_id`, with a `CHECK` | [00](00-conventions.md) |
| DB-3 | Events `timestamptz` (UTC); investment date is a plain `date`; months derived | [00](00-conventions.md) |
| DB-4 | Current row updated in place, plus an insert-only revision log in the same transaction | [00](00-conventions.md) |
| DB-5 | Erasure anonymizes; personal columns are marked; the only insert-only exception is nulling them in the erasure function | [00](00-conventions.md) |
| DB-6 | Cohort = a year; membership row per member per year; intake year kept on the member | [01](01-members-identity.md) |
| DB-7 | Membership status `active` / `ended`; lapsed and alumni are derived | [01](01-members-identity.md) |
| DB-8 | `member.target_year` + insert-only change log; once-a-year rule is a partial unique index; changes apply next January | [01](01-members-identity.md) |
| DB-9 | OTP limits counted from an indexed request log; hashed IPs and codes; 30-day cleanup; every index names its query | [01](01-members-identity.md) |
| DB-10 | Session row per OTP login, fixed 5 days, rotating hashed refresh tokens, reuse revokes | [01](01-members-identity.md) |
| DB-11 | Usernames unique case-insensitively across all years; `show_real_name` flag | [01](01-members-identity.md) |
| DB-12 | Admin session rows: 30 min idle, 8 h absolute, HttpOnly cookie, revoke on IP/browser change; matched on Google `sub` | [01](01-members-identity.md) |
| DB-13 | `evidence` and `investment` are many-to-many through a link table; same-member enforced by composite keys | [02](02-investments.md) |
| DB-14 | One `review` row per submission round holding what was sent and the decision; queue is a partial index | [02](02-investments.md) |
| DB-15 | Five investment statuses, no draft ever; extraction belongs to the file; status moves enforced by trigger | [02](02-investments.md) |
| DB-16 | Duplicate flags stored at submit per review round, never removed | [02](02-investments.md) |
| DB-17 | `delete_after` per investment by final state; a file goes when all its investments have passed it; unlinked uploads after 7 days | [02](02-investments.md) |
| DB-18 | `member_progress` per member per year: fixed share + running approved total; pace computed at read; nightly check | [02](02-investments.md) |
| DB-19 | Revisions: typed kind, status, actor, reason, plus a JSON diff of only what changed | [02](02-investments.md) |
| DB-20 | Imports re-runnable: run log, row errors, natural keys (phone; member + backfill month); blank cell voids | [03](03-imports-and-shared.md) |
| DB-21 | `audit_event` for what has no history of its own, including every admin file view; investment changes not copied | [03](03-imports-and-shared.md) |
| DB-22 | Idempotency keys on creates only, stored in Postgres in the same transaction, 24 h; state moves are state-guarded; no Redis | [03](03-imports-and-shared.md) |
| DB-23 | Push tables designed now; extraction and learning videos designed at their own areas after the beta | [03](03-imports-and-shared.md) |
| DB-24 | Push: `notification` (also the in-app list), `device_token` per phone, `notification_preference`; written in the review transaction with a River job | [03](03-imports-and-shared.md) |
| DB-25 | Two reporting schemas: `reporting` (codes, usernames) for everyone, `reporting_named` (adds names) for Desmond; separate logins; personal list never exposed | [04](04-reporting.md) |
| DB-26 | Store member email from the sheet: optional, lowercase, not unique, personal | [01](01-members-identity.md) |
| DB-27 | `member.intake_label` ("Cohort 1" / "Cohort 2") for reporting only | [01](01-members-identity.md) |
