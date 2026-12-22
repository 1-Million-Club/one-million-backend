---
type: Design workshop
title: 1. Members and identity
status: in progress
updated: 2026-12-22
---

# 1. Members and identity

Members, cohorts, membership by year, OTP, tokens and admins.

## DB-6. A cohort is a year; the intake is kept too

- **`cohort`**: one row per year (`year` unique, plus a display name and start date). It's the year's active group.
- **`membership_period`**: one row per member per cohort year, with a status. Being in the 2027 cohort means having a 2027 membership row.
- **`member.intake_year`**: the year the member first joined. Fixed for life. Used for "Member since 2026" and for Metabase questions about each intake.
- The leaderboard ranks everyone with an active membership in the current year. Pace resets each January, so joiners and renewers start level.
- Learning videos are scoped by cohort year.

## DB-7. Membership status

- `membership_period.status` is `CHECK (status in ('active', 'ended'))`.
- The member import creates an `active` row for the year.
- **Lapsed isn't stored.** A member with no active row for the current year is lapsed.
- `ended` is for a member stopped during the year, by an admin command with a reason (`ended_at`, `ended_by` per DB-2, reason per DB-1). Rows are never deleted.
- **Alumni isn't stored.** It's worked out from the data (reached a million, or past their target year).
- `pending` for the fee flow can be added in V2 with a one-line migration.
- One row per member per year: `unique (member_id, cohort_id)`. Write rule **[F]**: `active` can move to `ended`, never back.

## DB-8. Target year

> Changed by DB-31: the member now picks a target month (`member.target_month`), and the log is `target_change`. The once-a-year rule and the "applies next January" rule stay.

- `member.target_year` (`smallint`, nullable until first set) holds the current value.
- `target_year_change` **[I]**: `id bigint`, member, `kind` (`first_set` / `change` / `admin_correction`), old year, new year, `change_year` (the calendar year it happened, Accra), actor (DB-2), `changed_at`.
- **Once a year, enforced by the database:**
  `create unique index on target_year_change (member_id, change_year) where kind = 'change' and actor_kind = 'member';`
- The first set and admin corrections are never limited.
- Target year must be between the current year and current year + 30 (`CHECK` on the log; the app checks against the current year).
- **Effect on pace.** The first set fixes this year's share right away. A later change applies from the next 1 January, so a mid-year change can't move anyone on this year's leaderboard. The share for each year is stored in `member_progress` (section 2).

## DB-9. OTP requests, codes and rate limits

Limits are counted from a request log, not from counters. No `rate_limit_bucket` table.

**`otp_request` [I]**: one row per request, known number or not.

| Column | Type | Notes |
|---|---|---|
| `id` | `bigint` identity | |
| `phone` | `text` | E.164 after normalizing. Personal |
| `found` | `boolean` | Whether the phone belongs to a member |
| `ip_hash` | `bytea` | HMAC-SHA-256 of the IP with a secret key. Can count, can't identify |
| `channel` | `text` | `sms` / `whatsapp`, null when not found |
| `requested_at` | `timestamptz` | |

**`otp_challenge` [F]**: one row per code sent, known numbers only.

| Column | Type | Notes |
|---|---|---|
| `id` | `bigint` identity | |
| `member_id` | `uuid` → `member` | |
| `phone` | `text` | The number it was sent to. Personal |
| `channel` | `text` | `sms` / `whatsapp` |
| `code_hash` | `bytea` | HMAC-SHA-256 of the code with a secret key |
| `provider_message_id` | `text` | Zend's message id, for delivery checks |
| `attempts` | `smallint` | Max 5 |
| `created_at`, `expires_at` | `timestamptz` | 5-minute expiry |
| `consumed_at` | `timestamptz` | Set once, on success. Forward-only |

**Starting limits:** 3 codes per phone per 15 minutes, 10 per phone per day, 20 requests per IP per hour.

**Indexes**, each with the query it serves:

| Index | Serves |
|---|---|
| `otp_request (phone, requested_at desc)` | Codes for this phone in the last 15 min / day |
| `otp_request (ip_hash, requested_at desc)` | Requests from this IP in the last hour |
| `otp_request using brin (requested_at)` | Daily cleanup of rows older than 30 days |
| `otp_challenge (phone, created_at desc) where consumed_at is null` | The open code at verify time (the query adds the 5-minute window; `now()` can't go in an index) |
| `otp_challenge using brin (created_at)` | Daily cleanup |

**Cleanup:** a daily job deletes `otp_request` and `otp_challenge` rows older than 30 days. These are the only rows V1 deletes on a schedule, besides files (DB-5 and retention). They are labelled **[I]/[F] with scheduled expiry**.

**Rule from here on:** no index without the query it serves written next to it.

## DB-10. Sessions and refresh tokens

- **Access token:** a signed JWT, 15 minutes, never stored. Checked by signature alone.
- **Session lifetime: a fixed 5 days from the OTP.** Refreshing rotates the token but never extends the session. After 5 days every member does a new OTP, however often they've used the app.

**`member_session` [F]**: one row per OTP login.

| Column | Type | Notes |
|---|---|---|
| `id` | `bigint` identity | |
| `member_id` | `uuid` → `member` | |
| `device_label` | `text` | From the app, such as "iPhone 15". Personal |
| `created_at` | `timestamptz` | |
| `expires_at` | `timestamptz` | `created_at + 5 days`. Never moves |
| `last_used_at` | `timestamptz` | Updated on refresh |
| `revoked_at`, `revoke_reason` | `timestamptz`, `text` | `logout` / `token_reuse` / `phone_changed` / `admin` / `erased`. Set once |

**`refresh_token` [F]**: one row per rotation.

| Column | Type | Notes |
|---|---|---|
| `id` | `bigint` identity | |
| `session_id` | `bigint` → `member_session` | |
| `token_hash` | `bytea` | SHA-256 of the token |
| `created_at` | `timestamptz` | |
| `used_at` | `timestamptz` | Set once, when swapped for a new token |
| `replaced_by` | `bigint` → `refresh_token` | |

**Rules**
- A refresh token that's already used, on a session that isn't revoked, means someone replayed it. The session is revoked with `token_reuse`.
- Logout revokes the session. A phone change or erasure revokes all of the member's sessions.
- No limit on sessions per member in V1.
- A daily job deletes `refresh_token` rows 30 days after their session expires or is revoked. Sessions are kept for history.

**Indexes**

| Index | Serves |
|---|---|
| `refresh_token (token_hash)` unique | Lookup on refresh |
| `member_session (member_id) where revoked_at is null` | Revoke all sessions on phone change or erasure |
| `refresh_token (session_id)` | Cleanup and revoking a session's tokens |

**Trade-off, accepted:** members who open the app less than every 5 days do an OTP on most visits, so biometric unlock helps only frequent users. Watch the OTP volume in Metabase after launch.

## DB-11. Usernames

> Changed by DB-34: with `show_real_name` on, the leaderboard shows the first name and last initial ("Josiah K."), never the full name.

- `member.username text not null`, unique case-insensitively: `create unique index on member (lower(username));` (serves the clash check and the edit check).
- 3–24 characters: letters, numbers, spaces, hyphens. `CHECK (username ~ '^[A-Za-z0-9][A-Za-z0-9 -]{1,22}[A-Za-z0-9]$')`.
- Generated at import from a Ghanaian-flavoured word list plus two digits ("Steady Kente 42"). The generator retries on a clash.
- Unique across all years, so a username survives renewal.
- Edits are checked against a blocked-words list in app code (no migration to change it), and each change writes an `audit_event`.
- `member.show_real_name boolean not null default false`. The leaderboard shows the name when true, the username otherwise.
- `username` is a personal column (DB-5): erasure replaces it with a placeholder.

## DB-12. Admin accounts and sessions

Based on NIST SP 800-63B-4 (AAL2: inactivity at most 1 hour, overall at most 24 hours) and the 2025–26 rise in infostealer token replay.

**`admin_user` [M]**

| Column | Type | Notes |
|---|---|---|
| `id` | `uuid` | |
| `email` | `text` | Unique on `lower(email)`. How a reviewer is added |
| `google_sub` | `text` | Google's stable user id, unique. Recorded on first sign-in, matched after that |
| `name` | `text` | |
| `role` | `text` | `CHECK (role in ('reviewer'))` for now |
| `active` | `boolean` | |
| `created_at`, `deactivated_at` + actor (DB-2) | | |

**`admin_session` [F]**

| Column | Type | Notes |
|---|---|---|
| `id` | `bigint` identity | |
| `admin_user_id` | `uuid` → `admin_user` | |
| `token_hash` | `bytea` | SHA-256 of the cookie value |
| `ip_hash` | `bytea` | HMAC of the sign-in IP |
| `user_agent_hash` | `bytea` | Hash of the sign-in browser string |
| `created_at` | `timestamptz` | |
| `expires_at` | `timestamptz` | `created_at + 8 hours`. Never moves |
| `last_seen_at` | `timestamptz` | Updated on requests (at most once a minute, to avoid a write per click) |
| `revoked_at`, `revoke_reason` | | `sign_out` / `idle` / `ip_changed` / `agent_changed` / `deactivated` / `admin` |

**Rules**
- Session ends after **30 minutes idle** or **8 hours** total, whichever comes first. Checked on the server on every request.
- The token lives in an `HttpOnly`, `Secure`, `SameSite=Strict` cookie. Never in browser storage.
- A request from a different IP or browser than the sign-in revokes the session.
- Deactivating a reviewer revokes all their sessions at once.
- Outside the database: reviewer Google accounts use a passkey or security key, not SMS codes.

**Indexes**

| Index | Serves |
|---|---|
| `admin_session (token_hash)` unique | Lookup on every request |
| `admin_session (admin_user_id) where revoked_at is null` | Revoke all on deactivation |
| `admin_user (lower(email))` unique, `admin_user (google_sub)` unique | Sign-in matching |

Member sessions (DB-10) stay at a fixed 5 days. App tokens sit in the phone's Keychain or Keystore, not a desktop browser.

## DB-26. Member email

- The cohort sheet has an EMAIL column (column C, where the template had the monthly tier). We store it.
- `member.email text`: optional, lowercase, a basic format `CHECK`.
- **Not unique.** Families can share an address, and a shared email must not block an import. The dry run warns about shared emails instead.
- Personal (DB-5): erasure clears it, and no reporting view includes it.
- Nothing in V1 sends email. It's kept for later uses such as receipts or account recovery.
- The sheet has no monthly tier column, so `tier_label` stays empty for now.

## DB-27. Intake label

- Both 2026 groups joined in 2026: **Cohort 1** in January, **Cohort 2** in February (Desmond, 8 Dec 2026).
- `member.intake_label text`, optional: "Cohort 1" or "Cohort 2". Set by `onemc import members --intake-label`.
- A label for reporting only. No rule depends on it; the leaderboard still ranks everyone active in the year together (DB-6).
- A blank label on a later import never wipes a stored one.
