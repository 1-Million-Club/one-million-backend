# 8. Proof files: what we keep, who sees it, and when it goes

Date: 2026-12-25
Status: Accepted. Supersedes 0004.

## Context

ADR 0004 kept proof uploads out because a deposit screenshot is itself
financial data. V1 has a leaderboard, and a leaderboard needs checked entries,
so members can now attach a receipt or statement.

That means holding screenshots that may show account numbers, balances and
other people's names. The promise changes from "we never hold this" to "we hold
it briefly, few people see it, and you can see what we did with it".

## Decision

- **Proof is optional.** An entry without it still counts for the member's own
  progress. Only entries with proof are reviewed or reach the leaderboard.
- **Files live in a private R2 bucket.** The app and the review web get links to
  one file at a time, valid for 5 minutes. Neither ever has bucket credentials.
- **Only reviewers on the list can open a member's file.** Each link they get is
  written to `audit_event` first, with who asked and whose file it was.
- **Files are deleted on a schedule,** counted from the last decision: 90 days
  after approval, 120 after a rejection, 30 after a withdrawal, 90 after a void,
  and 7 if the file was never attached. A job runs every day. A file that proves
  several entries waits for the last of them.
- **Deleting a file also clears the text read from it** (phone OCR and PDF). The
  amount, date, institution and reference stay, because the member entered them.
  A row stays to say there was a file, with its SHA-256.
- **Reporting never sees any of it.** No file keys, OCR text, references or notes
  in the Metabase views.
- **Logs never hold file contents, links or OCR text.**

## Consequences

- The "no screenshots" wording in the old PRD and brief no longer holds. The app
  has to tell members how long files are kept, before the first upload.
- A pending entry keeps its file until someone reviews it, so a slow queue means
  files stay longer.
- A dispute more than 90 days after approval is settled from the entry's history,
  without the file.
- R2 bucket backups, versioning or object lock would outlive these dates. Leave
  them off for the proof bucket.
- Sending any of this text to an AI model is a separate decision, made before
  area 15.
