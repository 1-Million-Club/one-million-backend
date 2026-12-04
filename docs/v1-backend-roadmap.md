---
type: Roadmap
title: V1 backend roadmap, one area per thread
status: agreed
updated: 2026-11-29
---

# V1 backend roadmap

What the backend has to build for V1, split so each area can be one thread. Each area builds its own tables; shared tables come first in area 1.

The scope comes from `v1-pivot-context.md`, changed by the design session of 27–29 November 2026 (the decisions are listed below). The stack is in `v1-stack-decision.md`.

## How to use this file

For each area, in a new thread:

1. Say "start area N from `docs/v1-backend-roadmap.md`". Give the thread the files in **Read first**.
2. Write the spec, then break it into tickets on GitHub Issues.
3. Build one ticket at a time: branch from `dev`, pull request into `dev`.

## Dates

| When | What |
|---|---|
| December 2026 | Build areas 0–11 and 13 |
| Early January 2027 | Internal beta |
| End of January 2027 | Real members get the app |
| February 2027 | Push, server-side extraction, learning videos |

That's tight: about five weeks of build, over Christmas, with one backend developer. If something has to slip, the order in "Suggested order" says what goes first.

## Start these outside the code now

| Who | What |
|---|---|
| Jesse | Ask Zend for a 1MC sender ID. In the same email, ask whether international SMS works (the SMS docs say Ghana only; the pricing page lists the UK, US and Nigeria), and whether WhatsApp OTP needs an approved message template |
| Jesse | New Contabo server added to Dokploy. Two R2 buckets, one for files and one for backups, each with its own key |
| Jesse | A Firebase project (for push) and a Google OAuth client (for admin sign-in) |
| Desmond | Share the cohort sheet. Name the reviewers. Confirm the rejection reasons and the pace rule below |
| Joel | Design the review queue screen: list, file viewer, fields, approve, reject with reason |
| Elikem | App changes listed under "What the app has to change" |
| Desmond / Jesse | Data Protection Commission registration. We hold statement files for up to 90 days after a decision |

## Decisions from the design session

These replace the matching parts of `v1-pivot-context.md`. Each one that changes an old ADR needs a new ADR.

**Stack**
- Go, Chi, sqlc + pgx, River. Spec-first, and the spec lives in this repo with Jesse as its only editor.

**Investments and review**
- The word is **investment** everywhere: code, API, database, UI. Not "contribution", not "check-in".
- Every investment needs proof: a screenshot or PDF. The one exception is backfill from the 2026 sheet, which comes in already approved.
- A reviewer approves or rejects every investment. Reviewers are Desmond plus one or two named people. The target is 3 days.
- A rejection uses a fixed reason (unreadable, amount doesn't match, date doesn't match, duplicate, not an investment) plus an optional note. The member fixes it and resubmits on the same entry. A reviewer may fix an obvious typo and approve; the change is logged and shown to the member.
- Pending and approved investments count toward the member's own dashboard and streak. Only approved ones count on the leaderboard.
- The same file (same SHA-256) can't be uploaded twice by one member. Likely duplicates are flagged for the reviewer: same amount within 3 days, or the same reference.
- Approved investments can't be edited. A member can withdraw one (no review needed) and submit a new one. Admins can void any investment with a reason.
- Files are deleted 90 days after the final decision: approval, or rejection with no resubmit within 30 days. Never while the entry is open.

**Reading the proof**
- The app sends the text its OCR read on the phone. The app's own parser fills the form at once.
- After the beta, the server masks digit runs of 8 or more and asks Gemini for structured fields with confidence scores.
- PDFs with a text layer go through `pdftotext`. Images and scanned PDFs never go to Gemini in V1; the member types the fields.

**Targets, pace, streaks, leaderboard**
- Every member's total target is GHS 1,000,000. The member picks a target year on first login and can change it once per calendar year. Every change is kept.
- Pace (see "Pace rule") ranks the leaderboard. Ranks reset each January.
- A month counts toward the streak if it has at least one pending or approved investment dated in it, in Accra time.
- The leaderboard shows an auto-assigned username by default. Members can edit it or switch to their real name. It never shows amounts.
- Lapsed members and alumni keep logging and getting reviewed, but they drop off the leaderboard and lose the cohort videos.

**Notifications**
- Push in V1, after the beta: approved, rejected with the reason, and one monthly nudge around the 25th to members with nothing logged that month. Members can switch the nudge off.

**Admin**
- Metabase does all reporting, read-only.
- A tiny admin web does one job: reviews. It has Google sign-in, limited to an allow-list, and the review queue. Everything else in the Figma admin designs waits for V2.
- Member import and backfill are command-line jobs Jesse runs.

**Identity**
- One phone per member, unique. A number change goes through support and revokes all sessions.
- OTP is built in-house. Codes go by SMS through Zend to Ghana numbers, and by WhatsApp through Zend to other numbers.

**Data**
- The cohort Google Sheet is both the member list and the 2026 history. 2026 comes from the sheet; from 1 January 2027 the app is the only record.

**Hosting**
- Contabo, on a new server for 1MC, through the existing Dokploy. Files and backups go to Cloudflare R2.

**Learning**
- Unlisted YouTube for general webinars. Member Q&A or anything showing members is trimmed before upload. Unlisted isn't private, and the team accepts that.

## Pace rule

To confirm with Desmond before area 9.

- **Remaining:** GHS 1,000,000 minus everything counted up to 31 December of last year.
- **Years left:** target year minus this year, plus 1.
- **This year's share:** remaining ÷ years left. It's fixed on 1 January and doesn't rise if the member falls behind.
- **Expected by now:** this year's share × (months started this year ÷ 12).
- **Pace %:** this year's total ÷ expected by now.

The dashboard uses pending + approved; the leaderboard uses approved only. A member who has reached a million, or whose target year has passed, shows "reached" or "past target year" and isn't ranked.

## The cohort sheet

From `harvest-final/notes.md`. One row per member:

| Column | Holds | We use it for |
|---|---|---|
| A NAME | Full name | Member name |
| B PHONE NUMBER | Local (024…) or international (+233…, +44…) | Login. Normalized to E.164, default region GH |
| C TARGET MONTHLY RANGE | Tier, "Below GHS 500" to "GHS 10,000 and above" | Label for Metabase only |
| D GROUP | Subgroup (AUREUS, BASILEUS, …, ADMIN) | Label for Metabase only. V1 has no subgroups |
| E NAME | Same name again | Ignored |
| F–Q JANUARY–DECEMBER | Monthly amount in GHS; blank if none | 2026 backfill |
| R–X | Unused | Ignored |

Backfill rules:
- One approved investment per member per month with an amount above zero. Blank and 0.00 both mean nothing was logged.
- Dated the 15th of the month, with no institution, and source `backfill`.
- Amounts are converted to pesewas exactly. A value that doesn't parse stops that row and is reported.
- It runs from a CSV export of the sheet. There's a dry run in December and the real run after Desmond closes December's column.
- Re-running the same file changes nothing.

## What the app has to change

The Flutter app runs on mocks today. For Elikem:

| App today | V1 |
|---|---|
| Phone login with no code | Phone, then a 6-digit code (SMS or WhatsApp), then the "Oops! We don't have your record…" screen for unknown numbers |
| `InvestmentSubmission` with `double amount` | Money as `{ amountMinor, currency }` in whole pesewas. Use the generated client |
| Statuses pending / approved / rejected | Add draft, withdrawn and voided. Rejected shows the reason and a resubmit button |
| `platformName` from a fixed list | `institution`, free text, with suggestions from the API |
| "OCR runs locally. The image is not uploaded for scanning." | The file is uploaded for review. The text is read on the phone. Copy to change |
| Streaks, totals, average and the 6-month chart computed on the phone | All read from `GET /me/dashboard` |
| No target, leaderboard, push, learning | Target year picker on first login, leaderboard, push setup, learning list (after beta) |
| Biometric unlock placeholder | Biometrics unlock the stored refresh token |

## Data model

Not a schema. Each owning area turns it into migrations.

Conventions: UUIDv7 ids (`uuidv7()`), `timestamptz`, Africa/Accra for anything decided by date or month, money as `bigint` pesewas plus `char(3)` currency, no hard deletes of investments.

| Table | Holds | Area |
|---|---|---|
| `admin_user` | Google email, name, role (reviewer), active | 3 |
| `cohort`, `membership_period` | Cohort; one row per member per year with status | 4 |
| `member` | Name, phone (E.164, unique), username, name display choice, tier label, group label, claimed at | 4 |
| `otp_challenge` | Phone, channel (sms / whatsapp), code hash, expiry, attempts, consumed | 5 |
| `refresh_token` | Member, token hash, family, expiry, revoked | 5 |
| `rate_limit_bucket` | Key, window, count | 5 |
| `target_year_change` | Member, target year, changed at, by whom | 6 |
| `investment` | Member, amount, currency, investment date, institution, reference, note, status, source (app / backfill), rejection reason and note | 7, 8 |
| `investment_revision` | Every change: prior values, actor (member / reviewer / system), reason, time | 7, 8 |
| `investment_evidence` | Investment, object key, mime type, size, SHA-256 (unique per member), device OCR text, `delete_after` | 7 |
| `duplicate_flag` | Investment, possible duplicate of, why | 7 |
| `member_progress` | Member, cohort, this year's approved total, share, pace %. Updated in the same transaction as every approval, void, withdrawal or target change | 10 |
| `import_run` | Kind (members / backfill), file hash, dry run or real, counts, errors | 4, 11 |
| `device_token`, `notification`, `notification_preference` | Push | 14 |
| `extraction` | Evidence, status, fields with confidence, model, cost | 15 |
| `learning_video` | Title, YouTube id, cohort, order, published | 16 |
| `audit_event`, `idempotency_record` | Shared | 1 |
| `reporting.*` views | What Metabase sees: no phone, file keys or OCR text | 12 |

Investment states:

```
draft ──submit──▶ pending ──approve──▶ approved ──withdraw──▶ withdrawn
                    │  ▲                   │
                 reject │ resubmit        void (admin)
                    ▼  │                   ▼
                  rejected               voided
pending ──withdraw──▶ withdrawn      pending ──void──▶ voided
```

Pending and approved count toward the member's own numbers. Approved counts on the leaderboard. Nothing else counts anywhere.

## API

The contract is `openapi.yaml` (area 2). This is the starting list.

**App (`/api/v1`, member token)**

| Method and path | Does |
|---|---|
| `POST /auth/otp-requests` | Sends a code by SMS or WhatsApp if the phone is on the list; otherwise the not-found response, with no message sent |
| `POST /auth/otp-verifications` | Checks the code, claims the member on first success, returns access + refresh tokens |
| `POST /auth/token-refreshes`, `POST /auth/logouts` | Rotate or revoke |
| `GET /me`, `PATCH /me` | Profile, username, name display choice |
| `PUT /me/target-year` | Set or change the target year (once per calendar year) |
| `GET /me/dashboard` | Totals, pace, this year's share, "Target by [Year]", this month, streaks, last 6 months, items needing attention |
| `POST /evidence/upload-urls` | Presigned PUT for one file; refuses a hash this member already uploaded |
| `POST /investments` | Creates a pending investment from uploaded evidence, the fields and the device OCR text |
| `GET /investments`, `GET /investments/{id}` | Own history; one entry with status, reason and duplicate flag |
| `POST /investments/{id}/resubmit` | After rejection: new fields and/or new evidence |
| `POST /investments/{id}/withdraw` | Takes it out of every count |
| `GET /evidence/{id}/view-url` | 5-minute link to own file |
| `GET /leaderboard` | Own cohort by pace; usernames or names; no amounts |
| `GET /institutions` | Suggestions |
| `PUT /me/devices/{token}`, `PATCH /me/notification-preferences` | Push (after beta) |
| `GET /learning/videos` | Cohort videos (after beta) |

**Admin (`/admin/v1`, admin token)**

| Method and path | Does |
|---|---|
| `POST /auth/google-sessions` | Exchanges a Google ID token for an admin token if the email is on the allow-list |
| `GET /review-queue` | Pending investments, oldest first, with fields, duplicate flags and member name |
| `GET /evidence/{id}/view-url` | 5-minute link, audited |
| `POST /investments/{id}/approve` | Optional typo fix with a reason, then approve |
| `POST /investments/{id}/reject` | Reason from the list, optional note |
| `POST /investments/{id}/void` | Reason required |
| `GET /members/{id}`, `PATCH /members/{id}` | Support fixes, such as a phone change |

Rules carried over from the Harvest API style guide: `/v1` prefix, camelCase JSON, one error body `{ code, traceId, details? }`, cursor paging, `Idempotency-Key` on creates, money never as a float, `Cache-Control: no-store` on authenticated responses.

## Data retrieval

Hundreds of members and a few thousand investments a year fit in Postgres's memory. Write plain queries, measure, and add summary tables only when a read is shown to be slow.

**Who can read what.** Member reads take the member id from the token, never from the path. Someone else's investment or file returns 404. Every admin read of a file writes an audit event.

| Read | How |
|---|---|
| Dashboard | One query sums the member's pending + approved investments by month. Pace, streaks and the chart are computed from those monthly sums. No stored totals |
| Streak | Count back month by month from the current one. The current month doesn't break the streak until it has ended |
| History | Keyset paging on `(investment_date desc, id desc)`; `limit` 20, max 100; filters `year`, `status` |
| Review queue | `status = 'pending'` ordered by submitted time, with duplicate flags joined in |
| Leaderboard | `member_progress` for the cohort, active members only, ranked with `rank() over (order by pace desc)` at read time |
| Files | Presigned GET links, 5 minutes |
| Reporting | Metabase only, through `reporting.*` views, a read-only role and a `statement_timeout` |
| Member data export | Ghana's Data Protection Act gives a right of access. In V1, a command produces a JSON file |

**Indexes to start with:** `member(phone)` unique; `investment(member_id, investment_date desc, id desc)`; `investment(submitted_at) where status = 'pending'`; `investment_evidence(member_id, sha256)` unique; `investment_evidence(delete_after)`; `member_progress(cohort_id, pace desc)`.

**Caching.** None on the server, and no Redis. Authenticated responses are `no-store`. The app may keep the last dashboard on the phone and refresh it. Add a monthly totals table only if dashboard p95 passes 100 ms or the cache hit ratio drops below 99%.

## Area 0. Foundation

**Build**
- Modules: `identity`, `member`, `target`, `investment`, `review`, `progress`, `notify`, `importer`, `admin`, plus `platform` for shared code.
- Typed config; startup fails on a missing variable.
- `slog` JSON logs, request ID, one error body, graceful shutdown, liveness and readiness checks.
- Dockerfile on Debian slim with `poppler-utils`. `docker compose` with API, Postgres 18 and Metabase.
- CI: build, vet, lint, tests with the race detector, secret scan.
- Rewrite `CONTEXT.md` with the V1 words: member, claim, investment, evidence, review, pace, target year, membership period, cohort.

**Done when:** the stack runs locally and CI is green on an empty handler.

## Area 1. Database baseline

**Build**
- `goose` migrations, `sqlc`, a `pgx` pool with a 5 s acquire timeout.
- Conventions above. `statement_timeout` and `lock_timeout` on the app role.
- `audit_event` and `idempotency_record`.
- The app role can't `DELETE` from `investment` or `investment_revision`.

**Starts after:** area 0.
**Done when:** migrations run from empty in CI, and a test proves the app role can't delete an investment.

## Area 2. OpenAPI contract and clients

**Build**
- `openapi.yaml` from the API list above. Shared schemas: money, error, cursor page, month.
- The Chi server interface from `oapi-codegen`.
- On each tag, CI builds the Dart client package and the TypeScript types.
- A CI check for breaking spec changes.

**Starts after:** area 0. Can run beside area 1.
**Done when:** Elikem swaps one mock repository for the generated client and gets a typed error back from a stub.

## Area 3. Admin sign-in

**Build**
- Verify the Google ID token, then match `admin_user` by Google `sub` (email on first sign-in). Stored admin session in an `HttpOnly` cookie: 30 minutes idle, 8 hours absolute, revoked on IP or browser change (DB-12).
- Admin routes deny by default. A member token on any `/admin/v1` route gets 403.
- A command to add or remove a reviewer.

**Starts after:** areas 1 and 2.
**Done when:** an email not on the list is refused, and removing a reviewer locks them out on the next request.

## Area 4. Members from the sheet

**Build**
- `1mc import members <csv> [--dry-run]`. Normalize phones to E.164 (default GH). Store the tier and group labels.
- The preview lists every bad row: unparseable phone, duplicate phone, missing name.
- Re-running updates names and labels, never duplicates. Only this command creates members.
- Cohort and membership periods; mark members active for the 2027 cohort.

**Starts after:** area 1. Needs the sheet.
**Done when:** the real sheet imports, and every refused row has a reason Desmond can act on.

## Area 5. OTP claim and member tokens

**Build**
- Request: normalize the phone and look it up. Unknown numbers get the not-found response and no message, which blocks SMS pumping.
- Channel by country: +233 gets SMS, everything else gets WhatsApp, both through Zend. Sending sits behind one interface, with a fake for tests.
- A 6-digit code, hashed, 5-minute expiry, 5 attempts. Rate limits per phone and per IP, stored in Postgres.
- First success sets `claimed_at`.
- Access token 15 minutes. Rotating refresh tokens inside a session that lasts a fixed 5 days (DB-10), and reuse revokes the session.

**Starts after:** area 4 and the Zend sender ID.
**Done when:** tests cover unknown number, expired code, too many attempts and refresh reuse; a real code reaches a Ghana number by SMS and a UK number by WhatsApp from staging.

## Area 6. Target year

**Build**
- Set the target year on first login; change it once per calendar year; keep every change.
- Refuse a year in the past, or one more than 30 years out.

**Starts after:** area 5.

## Area 7. Investments and evidence

**Build**
- Presigned PUT to R2: 5-minute expiry, images and PDF only, 10 MB. Keys aren't guessable and the bucket is private.
- A file hash this member already uploaded is refused at upload.
- Create a pending investment from the evidence, the fields and the device OCR text. Run `pdftotext` on PDFs and store the text for later extraction.
- Flag likely duplicates (same amount within 3 days, or the same reference).
- History, withdraw, resubmit. Every change writes an `investment_revision`.
- Institution suggestions.

**Starts after:** area 6.
**Done when:** the same file twice is refused; a near-duplicate is flagged; a withdrawn investment leaves every count.

## Area 8. Review, and the admin review screen

**Build**
- The review queue, approve with an optional logged typo fix, reject with reason and note, void.
- Each decision updates `member_progress` in the same transaction.
- The retention job: set `delete_after` at the final decision, delete files daily, keep the fields.
- The admin web: Google sign-in and the review queue from Joel's design. A file viewer for images and PDFs, the fields beside it, duplicate warnings, approve, reject.
- Write the privacy ADR (replaces old ADR 0004).

**Starts after:** area 7 and area 3.
**Done when:** a reviewer can clear 20 seeded entries; a file past its date is gone from R2; a reviewer's typo fix shows up in the member's history.

## Area 9. Dashboard and streaks

**Build**
- `GET /me/dashboard` with the pace rule, the streak rule, this month, the last 6 months, and items needing attention (rejected entries to fix).

**Starts after:** area 7. Confirm the pace rule with Desmond first.
**Done when:** the numbers for five seeded members match a spreadsheet Desmond signs off, including a streak broken by a withdrawn entry and a late upload filling an old month.

## Area 10. Leaderboard

**Build**
- Pace from `member_progress`, approved only, active members of the cohort.
- Auto-assigned usernames at import, editable. Real name only when the member chooses it.

**Starts after:** areas 8 and 9.
**Done when:** the response has no amount field; a lapsed member doesn't appear; 1,000 members return in under 50 ms.

## Area 11. 2026 backfill

**Build**
- `1mc import backfill <csv> [--dry-run]` with the rules under "The cohort sheet".
- Updates `member_progress`. No review, since source `backfill` is approved on import.

**Starts after:** areas 4 and 7. Dry run in December; real run after December's column closes.
**Done when:** each member's 2026 total in the app matches the sheet to the pesewa.

## Area 12. Metabase reporting

**Build**
- `reporting` schema views with no phone, file keys or OCR text.
- A read-only role on that schema only, with its own `statement_timeout`. Metabase's settings live in their own database.
- First dashboards with Joel: review backlog and turnaround, rejection reasons, investments by month, pace spread by cohort.

**Starts after:** area 8. Before member launch.
**Done when:** the Metabase role can't select from `public`.

## Area 13. Deploy and operate

**Build**
- The 1MC Contabo server in Dokploy: API, Postgres 18, Metabase. TLS. Staging and production.
- Nightly backups to the R2 backup bucket, and a restore actually tested.
- Error alerts, an uptime check, and the cache hit ratio from `pg_stat_database`.
- A release checklist for the beta.

**Starts after:** area 0 for staging; the rest before the beta.
**Done when:** last night's backup restores on a fresh box.

## After the beta

### Area 14. Push notifications

- FCM HTTP v1, device token registration, `notification` rows written in the same transaction as each review decision, and a River job to send them.
- The monthly nudge on the 25th, in Accra time, for active members with nothing logged that month. Members can switch it off.
- Store per-type preferences from the start.

### Area 15. Server-side extraction

- From device OCR text or `pdftotext` output: mask digit runs of 8+, then Gemini structured output with confidence per field.
- Never images. Timeouts, retries, and cost and model recorded per call.
- Suggestions show to the member before submit and to the reviewer beside the file.
- Measure hit rates per field on real statements before trusting it.

### Area 16. Learning videos

- An admin command (or admin web screen) to add YouTube ids per cohort. Active members see their cohort's list.

## Suggested order

```
Week of 30 Nov   0, 1, 2
Week of 7 Dec    3, 4 (sheet dry run), 5
Week of 14 Dec   6, 7
Week of 21 Dec   8 (with the admin review screen), 9
Week of 28 Dec   10, 11 (real run once December closes), 13
Early January    internal beta, then 12
End of January   members
February         14, 15, 16
```

If December slips, cut in this order: Metabase dashboards (12) move past member launch, then the leaderboard (10) moves to February. Never cut review (8) or backfill (11). Without review nothing counts, and without backfill members open the app to zero.

## ADRs to write

- Backend stack (from `v1-stack-decision.md`)
- Phone OTP claim over SMS and WhatsApp, and member tokens (supersedes 0001, 0002)
- Investments need proof and admin review (new)
- Evidence upload, phone OCR, masked-text extraction, 90-day retention after decision (supersedes 0004)
- Pace leaderboard with usernames by default (new)
- Postgres only, no Redis (new)
- Metabase read-only plus a review-only admin web for V1 (new)
- 2026 history from the cohort sheet; the app is the record from 2027 (new)
- Unlisted YouTube for general webinars (new)
- Mark 0003 and 0005 superseded. 0006 (REST) still holds; 0007 is replaced by the stack ADR
