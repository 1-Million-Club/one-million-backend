-- Member progress (DB-18, DB-32), and what review and retention need from
-- area 7's tables. See docs/database-design/02-contributions.md.

-- +goose Up

-- [M] One row per member per year. The share is fixed when the row is made;
-- the approved total follows every approval, typo fix, void and withdrawal.
create table member_progress (
  id                    bigint generated always as identity primary key,
  member_id             uuid not null references member (id) on delete restrict,
  year                  smallint not null constraint member_progress_year_check check (year >= 2020),
  -- Zero when the target month had passed or the million was already reached.
  monthly_share_minor   bigint not null constraint member_progress_share_check check (monthly_share_minor >= 0),
  share_basis_minor     bigint not null constraint member_progress_basis_check check (share_basis_minor >= 0),
  target_month_used     date not null constraint member_progress_target_check
                        check (extract(day from target_month_used) = 1),
  approved_total_minor  bigint not null default 0 constraint member_progress_total_check check (approved_total_minor >= 0),
  reached_at            timestamptz,
  created_at            timestamptz not null default now(),
  updated_at            timestamptz not null default now(),
  constraint member_progress_member_year_key unique (member_id, year)
);
-- The leaderboard for a year.
create index member_progress_year_idx on member_progress (year);

-- +goose StatementBegin
create function member_progress_guard() returns trigger
language plpgsql as $$
begin
  if new.member_id <> old.member_id or new.year <> old.year
     or new.monthly_share_minor <> old.monthly_share_minor
     or new.share_basis_minor <> old.share_basis_minor
     or new.target_month_used <> old.target_month_used
     or new.created_at <> old.created_at then
    raise exception 'member_progress: the year''s share is fixed';
  end if;
  return new;
end
$$;
-- +goose StatementEnd
create trigger member_progress_guard before update on member_progress
  for each row execute function member_progress_guard();
create trigger member_progress_touch before update on member_progress
  for each row execute function onemc_touch_updated_at();
create trigger member_progress_no_delete before delete on member_progress
  for each row execute function onemc_no_delete();
grant select, insert, update on member_progress to onemc_app;

-- Voiding a pending entry closes its open round, as a withdrawal does.
alter table review add column closed_by_void_at timestamptz;
alter table review drop constraint review_closed_once_check;
alter table review add constraint review_closed_once_check
  check (num_nonnulls(decided_at, closed_by_withdrawal_at, closed_by_void_at) <= 1);
drop index review_open_key;
create unique index review_open_key on review (contribution_id)
  where decided_at is null and closed_by_withdrawal_at is null and closed_by_void_at is null;
-- The review queue, oldest first. The id settles ties for paging.
drop index review_queue_idx;
create index review_queue_idx on review (submitted_at, id)
  where decided_at is null and closed_by_withdrawal_at is null and closed_by_void_at is null;

-- +goose StatementBegin
create or replace function review_guard() returns trigger
language plpgsql as $$
begin
  if onemc_in_erasure() then
    return new;
  end if;
  if new.contribution_id <> old.contribution_id or new.round <> old.round
     or new.submitted_at <> old.submitted_at or new.submitted_type <> old.submitted_type
     or new.submitted_amount_minor <> old.submitted_amount_minor
     or new.submitted_currency_code <> old.submitted_currency_code
     or new.submitted_contribution_date <> old.submitted_contribution_date
     or new.submitted_institution is distinct from old.submitted_institution
     or new.submitted_reference is distinct from old.submitted_reference then
    raise exception 'review: what was submitted is fixed';
  end if;
  if old.decided_at is not null or old.closed_by_withdrawal_at is not null or old.closed_by_void_at is not null then
    raise exception 'review: a closed round cannot change';
  end if;
  return new;
end
$$;
-- +goose StatementEnd

-- Once retention deletes a file, the member may need to send it again (a
-- resubmit long after a rejection), so only files we still hold are unique.
-- The app still refuses a deleted file that proved an approved entry.
alter table evidence drop constraint evidence_member_sha256_key;
create unique index evidence_member_sha256_key on evidence (member_id, sha256) where deleted_at is null;
create index evidence_deleted_sha256_idx on evidence (member_id, sha256) where deleted_at is not null;

-- +goose Down
drop index evidence_deleted_sha256_idx;
drop index evidence_member_sha256_key;
alter table evidence add constraint evidence_member_sha256_key unique (member_id, sha256);

-- +goose StatementBegin
create or replace function review_guard() returns trigger
language plpgsql as $$
begin
  if onemc_in_erasure() then
    return new;
  end if;
  if new.contribution_id <> old.contribution_id or new.round <> old.round
     or new.submitted_at <> old.submitted_at or new.submitted_type <> old.submitted_type
     or new.submitted_amount_minor <> old.submitted_amount_minor
     or new.submitted_currency_code <> old.submitted_currency_code
     or new.submitted_contribution_date <> old.submitted_contribution_date
     or new.submitted_institution is distinct from old.submitted_institution
     or new.submitted_reference is distinct from old.submitted_reference then
    raise exception 'review: what was submitted is fixed';
  end if;
  if old.decided_at is not null or old.closed_by_withdrawal_at is not null then
    raise exception 'review: a closed round cannot change';
  end if;
  return new;
end
$$;
-- +goose StatementEnd
drop index review_queue_idx;
drop index review_open_key;
alter table review drop constraint review_closed_once_check;
alter table review drop column closed_by_void_at;
alter table review add constraint review_closed_once_check check (decision is null or closed_by_withdrawal_at is null);
create unique index review_open_key on review (contribution_id)
  where decided_at is null and closed_by_withdrawal_at is null;
create index review_queue_idx on review (submitted_at)
  where decided_at is null and closed_by_withdrawal_at is null;

drop table member_progress;
drop function member_progress_guard();
