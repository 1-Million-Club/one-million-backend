# 1 Million Club: glossary

The words we use for V1, in code, the API, the database and the app. When this file and someone's habit disagree, this file wins until we change it on purpose. Rules and details live in `docs/v1-backend-roadmap.md` and `docs/database-design/`.

The older MLP words (check-in, steward, subgroup, cohort entry payment) are retired. The platform never holds or moves members' money.

## People

**Member.** Someone in the club working toward GHS 1,000,000. Identified by a member code like `1MC-00042` and by one phone number. Members only come from the cohort sheet import; the app never creates one.

**Reviewer.** Desmond or a named helper who checks proof in the admin web. Signs in with Google and must be on the allow-list.

## Joining

**Cohort.** One calendar year of the club, for example the 2027 cohort.

**Intake label.** Which group within a year a member joined with ("Cohort 1", "Cohort 2"). Reporting only.

**Membership period.** A member's place in one cohort, `active` or `ended`. A member whose period ended is **lapsed**: they keep tracking but leave the leaderboard.

**Claim.** The first sign-in. After the code, the member sees their name and cohort and confirms it's them. "This isn't my account" flags it for the team instead.

## Money

**Contribution.** One amount a member put toward the million on a date. Its **type** is `savings` or `investment`; both count. 2026 entries from the sheet are `unspecified`.

**Evidence.** A screenshot or PDF proving a contribution. Optional.

**Recorded.** A contribution with no evidence. Counts for the member's own total and streak, never reviewed, never on the leaderboard.

**Review.** A reviewer approving or rejecting a contribution that has evidence. Each submission is one review round.

**Verified.** What the app shows for an approved contribution. Only verified contributions count on the leaderboard.

**Backfill.** 2026 history imported from the cohort sheet, one approved contribution per member per month.

## Progress

**Target month.** The month and year a member aims to reach GHS 1,000,000 by. The amount is fixed; only the month is theirs.

**Monthly share.** What's left of the million divided by the months to the target month, fixed each 1 January.

**Pace.** A month's verified contributions divided by the monthly share. 120% beats 90% regardless of amounts.

**Streak.** Consecutive months with at least one recorded, pending or approved contribution.

**Leaderboard.** The cohort ranked by pace for one month. Live during the month, **locked** on the 5th of the next, with gold, silver and bronze for the top three.

**Display name.** What others see: a username by default, or first name and last initial ("Josiah K.") if the member chooses.
