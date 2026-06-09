# 3. JobRunr per-member scheduling + member timezone

Date: 2026-06-09
Status: Accepted

## Context

The Developer Guide §4.3 and all of Phase 5 specify Spring `@Scheduled` cron
jobs — daily full-table scans that recompute who is due, overdue, or at a
milestone. Two problems:

1. **Timezone.** The PRD states "No limitation to just Ghanaians", but a
   `@Scheduled` cron fires once in server time. "Remind the day before due" and
   "missed by a day" are local-date questions; for members across timezones they
   differ by up to a calendar day. No member timezone is stored anywhere in the
   schema.
2. **Per-member periods.** Check-in frequency is per-member (7/30/90 days). A
   daily scan recomputes due-ness for everyone every day rather than scheduling
   the fact when it is known.

JobRunr persists jobs in **PostgreSQL**, consistent with the project's
no-Redis / Postgres-for-everything stance, and adds retries and a dashboard that
`@Scheduled` lacks.

## Decision

- **JobRunr replaces `@Scheduled`** for per-entity jobs: the reminder-before-due
  job is scheduled at the member's local due-moment when they check in; the
  steward-rotation job is scheduled at `expires_at`.
- **Sweeps stay as JobRunr recurring jobs** (inactivity/deactivation,
  congratulations, subgroup-health, AI rate-limit reset) — these are inherently
  scans and gain little from per-entity scheduling, but live under one scheduler.
- **Add `members.zone_id`** (IANA, e.g. `Africa/Accra`), captured at signup
  (pre-payment form or browser-detected at first login), defaulting to
  `Africa/Accra`. All due/overdue/tomorrow math goes through the member's zone.
- **Plan changes cancel-and-reschedule.** The member's pending reminder
  `jobId` is stored (on the member or investment plan) so a frequency change
  deletes the stale job and schedules a new one.

## Consequences

- Reminders fire at each member's local moment — correct for a global club.
- Reminder and rotation timing become scheduled facts, not daily recomputations.
- Two persistence-backed async systems coexist: JobRunr (scheduling) and Spring
  Modulith's JDBC event store (cross-module side effects). Keep them distinct —
  reminders/rotation via JobRunr, cross-module events via Modulith.
- Forgetting to cancel-and-reschedule on a plan change leaves a stale reminder;
  the stored `jobId` makes this an explicit, testable step.
