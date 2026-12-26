-- Locked monthly boards (DB-33), and the import that switches members on
-- for a year (DB-7). See docs/database-design/06-design-alignment.md.

-- +goose Up

-- [I] One row per ranked member per month, written by the job on the 5th.
-- Names aren't stored, so a name change or an erasure shows on old boards.
create table leaderboard_result (
  id         bigint generated always as identity primary key,
  cohort_id  uuid not null references cohort (id) on delete restrict,
  month      date not null constraint leaderboard_result_month_check check (extract(day from month) = 1),
  member_id  uuid not null references member (id) on delete restrict,
  rank       integer not null constraint leaderboard_result_rank_check check (rank >= 1),
  pace_bp    integer not null constraint leaderboard_result_pace_check check (pace_bp >= 0),
  medal      text constraint leaderboard_result_medal_check check (medal in ('gold', 'silver', 'bronze')),
  locked_at  timestamptz not null,
  constraint leaderboard_result_month_member_key unique (month, member_id)
);
-- Reading a locked board.
create index leaderboard_result_board_idx on leaderboard_result (cohort_id, month, rank);
-- A member's last result.
create index leaderboard_result_member_idx on leaderboard_result (member_id, month desc);
create trigger leaderboard_result_insert_only before update or delete on leaderboard_result
  for each row execute function onemc_insert_only();
grant select, insert on leaderboard_result to onemc_app;

-- The live board sums one month's approved entries for everyone.
create index contribution_approved_month_idx on contribution (contribution_date)
  include (member_id, amount_minor) where status = 'approved';

-- `onemc import memberships` switches members on for a year.
alter table import_run drop constraint import_run_kind_check;
alter table import_run add constraint import_run_kind_check check (kind in ('members', 'backfill', 'memberships'));

-- +goose Down
alter table import_run drop constraint import_run_kind_check;
-- Not valid: runs already recorded stay.
alter table import_run add constraint import_run_kind_check check (kind in ('members', 'backfill')) not valid;
drop index contribution_approved_month_idx;
drop table leaderboard_result;
