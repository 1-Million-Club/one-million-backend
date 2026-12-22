---
type: Design workshop
title: 4. Reporting
status: in progress
updated: 2026-12-22
---

# 4. Reporting

What Metabase may see, and how the database enforces it.

## DB-25. Two reporting schemas

| Schema | Identifies members by | Read by | Metabase group |
|---|---|---|---|
| `reporting` | Member code and username | Login `onemc_metabase` | Everyone (Joel, Desmond, helpers) |
| `reporting_named` | Member code and real name | Login `onemc_metabase_named` | Desmond only |

- The views are the same in both. `reporting_named` adds `member.name`; that is the only difference.
- Each login has `USAGE` on its own schema and `SELECT` on its views. Neither can read `public`, where the tables are. Hiding names doesn't depend on Metabase settings: the database refuses.
- Both logins: read-only, `statement_timeout = '30s'`, connection limit 5.
- Metabase's own settings live in a separate database (`metabase_app`), not in ours.

**Never in either schema** (the DB-5 personal list plus secrets): phone, email, `reference`, `note`, OCR and PDF text, rejection and void notes, `changes` JSON on revisions, `details` on audit events, object keys, IP and user-agent hashes, token and code hashes, FCM tokens, notification bodies, import row errors.

**Starter views** (each exists in both schemas)

| View | One row per | Main columns |
|---|---|---|
| `members` | Member | code, username (or name), intake year, target month, tier label, group label, active this year, claimed at, erased |
| `contributions` | Contribution | id, member code, amount (GHS), type, contribution date, month, institution, status, source, created at |
| `review_rounds` | Review round | contribution id, member code, round, submitted at, decided at, hours to decision, decision, reason code, reviewer name |
| `progress` | Member per year | member code, year, monthly share, approved total, reached, target month used |
| `monthly_totals` | Member per month | member code, month, recorded total, pending total, approved total, savings total, investment total |
| `otp_volume` | Day | codes sent by channel, not-found requests, verifications |
| `file_views` | Admin file view | reviewer name, member code, viewed at |
| `leaderboard_results` | Member per locked month | member code, month, rank, pace %, medal |
| `claim_disputes` | "This isn't my account" | member code, disputed at. In `reporting_named` only, with the name, so Desmond can follow up |

Reviewer names appear in both schemas: they're staff, and turnaround per reviewer is a normal report.

Views are rebuilt in a migration whenever their tables change. Keep them thin: joins and renames, no business rules beyond the counted-status lists from DB-30.

**Built so far (migrations `00006` and `00007`):** `members`, `contributions` and `monthly_totals` in both schemas, plus `reporting_named.claim_disputes`. `00007` renamed `investments` to `contributions` and added type and the recorded, savings and investment totals. `review_rounds`, `progress`, `otp_volume` and `file_views` are added with their tables. Role settings are scoped to the database (`ALTER ROLE … IN DATABASE`); login, password and connection limit are set by ops ([../ops/metabase.md](../ops/metabase.md)).
