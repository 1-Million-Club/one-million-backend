-- Changes the existing tables to match the 1MC Figma design (DB-28 to DB-36).
-- See docs/database-design/06-design-alignment.md.
--
-- Tables that don't exist yet (leaderboard_result, learn_*, member_session,
-- notification) are created in their own areas with the new shape.

-- +goose Up

-- The reporting views name the old columns, so they are rebuilt at the end.
drop schema reporting_named cascade;
drop schema reporting cascade;

-- ── DB-28: investment → contribution ─────────────────────────────────────────

alter table investment rename to contribution;
alter table contribution rename column investment_date to contribution_date;
alter table investment_revision rename to contribution_revision;
alter table contribution_revision rename column investment_id to contribution_id;

-- Constraint and index names follow the tables (renaming a constraint renames its index).
-- +goose StatementBegin
do $$
declare r record;
begin
  for r in select conrelid::regclass as tbl, conname from pg_constraint
           where conrelid in ('contribution'::regclass, 'contribution_revision'::regclass)
             and conname like 'investment%' loop
    execute format('alter table %s rename constraint %I to %I', r.tbl, r.conname,
                   replace(r.conname, 'investment', 'contribution'));
  end loop;
  for r in select indexname from pg_indexes
           where schemaname = current_schema()
             and tablename in ('contribution', 'contribution_revision')
             and indexname like 'investment%' loop
    execute format('alter index %I rename to %I', r.indexname,
                   replace(r.indexname, 'investment', 'contribution'));
  end loop;
end
$$;
-- +goose StatementEnd

alter sequence investment_revision_id_seq rename to contribution_revision_id_seq;
alter trigger investment_no_delete on contribution rename to contribution_no_delete;
alter trigger investment_revision_insert_only on contribution_revision
  rename to contribution_revision_insert_only;

-- ── DB-29: savings or investment ─────────────────────────────────────────────

-- Every existing row is 2026 backfill, which never split the two.
alter table contribution add column type text not null default 'unspecified';
alter table contribution alter column type drop default;
alter table contribution
  add constraint contribution_type_check check (type in ('savings', 'investment', 'unspecified')),
  add constraint contribution_type_source_check check (type <> 'unspecified' or source = 'backfill');

-- ── DB-30: recorded, for entries without proof ───────────────────────────────

alter table contribution drop constraint contribution_status_check;
alter table contribution add constraint contribution_status_check
  check (status in ('recorded', 'pending', 'approved', 'rejected', 'withdrawn', 'voided'));

drop index contribution_member_counted_idx;
-- Is there anything counted for this member (streak, nudge).
create index contribution_member_counted_idx on contribution (member_id)
  where status in ('recorded', 'pending', 'approved');

drop trigger investment_guard on contribution;
drop function investment_guard();

-- Allowed status moves (DB-30). withdrawn and voided are final. Identity columns never change.
-- +goose StatementBegin
create function contribution_guard() returns trigger
language plpgsql as $$
begin
  if new.id <> old.id or new.member_id <> old.member_id or new.source <> old.source
     or new.import_run_id is distinct from old.import_run_id
     or new.backfill_month is distinct from old.backfill_month
     or new.created_at <> old.created_at then
    raise exception 'contribution: id, member, source, import run, backfill month and created_at are fixed';
  end if;

  if old.status in ('withdrawn', 'voided') and not onemc_in_erasure() then
    raise exception 'contribution: a % contribution cannot change', old.status;
  end if;

  if new.status <> old.status then
    if not (
      (old.status = 'recorded' and new.status in ('pending', 'withdrawn', 'voided')) or
      (old.status = 'pending'  and new.status in ('approved', 'rejected', 'withdrawn', 'voided')) or
      (old.status = 'approved' and new.status in ('withdrawn', 'voided')) or
      (old.status = 'rejected' and new.status in ('pending', 'voided'))
    ) then
      raise exception 'contribution: status cannot move from % to %', old.status, new.status;
    end if;
    new.status_changed_at := now();
  end if;

  return new;
end
$$;
-- +goose StatementEnd
create trigger contribution_guard before update on contribution
  for each row execute function contribution_guard();

alter table contribution_revision drop constraint contribution_revision_kind_check;
alter table contribution_revision add constraint contribution_revision_kind_check check (kind in (
  'recorded', 'edited', 'proof_attached', 'submitted', 'resubmitted', 'approved', 'rejected',
  'withdrawn', 'voided', 'typo_fixed', 'backfilled'));
alter table contribution_revision drop constraint contribution_revision_status_check;
alter table contribution_revision add constraint contribution_revision_status_check
  check (status_after in ('recorded', 'pending', 'approved', 'rejected', 'withdrawn', 'voided'));

-- ── DB-31: target month replaces target year ─────────────────────────────────

-- +goose StatementBegin
do $$
begin
  if exists (select 1 from member where target_year is not null) then
    raise exception 'member.target_year has values; convert them before dropping the column';
  end if;
end
$$;
-- +goose StatementEnd
alter table member drop column target_year;
alter table member add column target_month date
  constraint member_target_month_check check (extract(day from target_month) = 1);

-- ── DB-35: avatar seed ───────────────────────────────────────────────────────

-- The default runs once per row, so every existing member gets their own seed.
alter table member add column avatar_seed text not null
  default replace(gen_random_uuid()::text, '-', '')
  constraint member_avatar_seed_check check (avatar_seed ~ '^[0-9a-f]{32}$');

-- ── DB-36 and DB-31: audit actions ───────────────────────────────────────────

alter table audit_event drop constraint audit_event_action_check;
alter table audit_event add constraint audit_event_action_check check (action in (
  'member.phone_changed', 'member.name_changed', 'member.username_changed',
  'member.real_name_choice_changed', 'member.erased', 'member.claim_disputed',
  'membership.ended', 'admin.added', 'admin.deactivated', 'session.revoked',
  'evidence.viewed_by_admin', 'target.corrected',
  'import.started', 'import.finished'));

-- ── Reporting views (DB-25), rebuilt ─────────────────────────────────────────

create schema reporting;
create schema reporting_named;

create view reporting.members as
select
  m.code                                   as member_code,
  m.username,
  m.intake_year,
  m.intake_label,
  m.target_month,
  m.tier_label,
  m.group_label,
  m.claimed_at is not null                 as has_claimed_account,
  m.erased_at is not null                  as is_erased,
  exists (
    select 1 from membership_period mp join cohort c on c.id = mp.cohort_id
    where mp.member_id = m.id and mp.status = 'active'
      and c.year = extract(year from now() at time zone 'Africa/Accra')::int
  )                                        as is_active_this_year,
  m.created_at
from member m;

create view reporting.contributions as
select
  c.id                                     as contribution_id,
  m.code                                   as member_code,
  m.intake_label,
  c.amount_minor,
  round(c.amount_minor / 100.0, 2)         as amount_ghs,
  c.currency_code,
  c.type,
  c.contribution_date,
  date_trunc('month', c.contribution_date)::date as contribution_month,
  extract(year from c.contribution_date)::int    as contribution_year,
  c.institution,
  c.status,
  c.source,
  c.created_at,
  c.status_changed_at
from contribution c
join member m on m.id = c.member_id;

-- Per member per month: what counts for the member (recorded + pending +
-- approved) and what counts for the leaderboard (approved), as in DB-30.
create view reporting.monthly_totals as
select
  m.code                                                       as member_code,
  m.intake_label,
  date_trunc('month', c.contribution_date)::date               as contribution_month,
  count(*)                                                     as contributions_counted,
  coalesce(sum(c.amount_minor), 0)                             as counted_minor,
  round(coalesce(sum(c.amount_minor), 0) / 100.0, 2)           as counted_ghs,
  coalesce(sum(c.amount_minor) filter (where c.status = 'approved'), 0) as approved_minor,
  round(coalesce(sum(c.amount_minor) filter (where c.status = 'approved'), 0) / 100.0, 2) as approved_ghs,
  coalesce(sum(c.amount_minor) filter (where c.status = 'pending'), 0)  as pending_minor,
  round(coalesce(sum(c.amount_minor) filter (where c.status = 'pending'), 0) / 100.0, 2)  as pending_ghs,
  coalesce(sum(c.amount_minor) filter (where c.status = 'recorded'), 0) as recorded_minor,
  round(coalesce(sum(c.amount_minor) filter (where c.status = 'recorded'), 0) / 100.0, 2) as recorded_ghs,
  coalesce(sum(c.amount_minor) filter (where c.type = 'savings'), 0)    as savings_minor,
  coalesce(sum(c.amount_minor) filter (where c.type = 'investment'), 0) as investment_minor
from contribution c
join member m on m.id = c.member_id
where c.status in ('recorded', 'pending', 'approved')
group by m.code, m.intake_label, date_trunc('month', c.contribution_date);

create view reporting_named.members as
select r.*, m.name as member_name
from reporting.members r join member m on m.code = r.member_code;

create view reporting_named.contributions as
select r.*, m.name as member_name
from reporting.contributions r join member m on m.code = r.member_code;

create view reporting_named.monthly_totals as
select r.*, m.name as member_name
from reporting.monthly_totals r join member m on m.code = r.member_code;

-- "This isn't my account" (DB-36). Names only, so Desmond can follow up.
create view reporting_named.claim_disputes as
select m.code as member_code, m.name as member_name, a.created_at as disputed_at
from audit_event a join member m on m.id = a.member_id
where a.action = 'member.claim_disputed';

grant usage on schema reporting to onemc_metabase;
grant select on all tables in schema reporting to onemc_metabase;
grant usage on schema reporting_named to onemc_metabase_named;
grant select on all tables in schema reporting_named to onemc_metabase_named;

-- +goose Down

drop schema reporting_named cascade;
drop schema reporting cascade;

alter table audit_event drop constraint audit_event_action_check;
alter table audit_event add constraint audit_event_action_check check (action in (
  'member.phone_changed', 'member.name_changed', 'member.username_changed',
  'member.real_name_choice_changed', 'member.erased',
  'membership.ended', 'admin.added', 'admin.deactivated', 'session.revoked',
  'evidence.viewed_by_admin', 'target_year.corrected',
  'import.started', 'import.finished'));

alter table member drop column avatar_seed;
alter table member drop column target_month;
alter table member add column target_year smallint;

alter table contribution_revision drop constraint contribution_revision_status_check;
alter table contribution_revision add constraint contribution_revision_status_check
  check (status_after in ('pending', 'approved', 'rejected', 'withdrawn', 'voided'));
alter table contribution_revision drop constraint contribution_revision_kind_check;
alter table contribution_revision add constraint contribution_revision_kind_check check (kind in (
  'submitted', 'resubmitted', 'approved', 'rejected', 'withdrawn', 'voided', 'typo_fixed', 'backfilled'));

drop trigger contribution_guard on contribution;
drop function contribution_guard();

-- +goose StatementBegin
create function investment_guard() returns trigger
language plpgsql as $$
begin
  if new.id <> old.id or new.member_id <> old.member_id or new.source <> old.source
     or new.import_run_id is distinct from old.import_run_id
     or new.backfill_month is distinct from old.backfill_month
     or new.created_at <> old.created_at then
    raise exception 'investment: id, member, source, import run, backfill month and created_at are fixed';
  end if;

  if old.status in ('withdrawn', 'voided') and not onemc_in_erasure() then
    raise exception 'investment: a % investment cannot change', old.status;
  end if;

  if new.status <> old.status then
    if not (
      (old.status = 'pending'  and new.status in ('approved', 'rejected', 'withdrawn', 'voided')) or
      (old.status = 'approved' and new.status in ('withdrawn', 'voided')) or
      (old.status = 'rejected' and new.status in ('pending', 'voided'))
    ) then
      raise exception 'investment: status cannot move from % to %', old.status, new.status;
    end if;
    new.status_changed_at := now();
  end if;

  return new;
end
$$;
-- +goose StatementEnd
create trigger investment_guard before update on contribution
  for each row execute function investment_guard();

drop index contribution_member_counted_idx;
create index contribution_member_counted_idx on contribution (member_id)
  where status in ('pending', 'approved');

alter table contribution drop constraint contribution_status_check;
alter table contribution add constraint contribution_status_check
  check (status in ('pending', 'approved', 'rejected', 'withdrawn', 'voided'));

alter table contribution drop column type;

alter trigger contribution_revision_insert_only on contribution_revision
  rename to investment_revision_insert_only;
alter trigger contribution_no_delete on contribution rename to investment_no_delete;

-- +goose StatementBegin
do $$
declare r record;
begin
  for r in select conrelid::regclass as tbl, conname from pg_constraint
           where conrelid in ('contribution'::regclass, 'contribution_revision'::regclass)
             and conname like 'contribution%' loop
    execute format('alter table %s rename constraint %I to %I', r.tbl, r.conname,
                   replace(r.conname, 'contribution', 'investment'));
  end loop;
  for r in select indexname from pg_indexes
           where schemaname = current_schema()
             and tablename in ('contribution', 'contribution_revision')
             and indexname like 'contribution%' loop
    execute format('alter index %I rename to %I', r.indexname,
                   replace(r.indexname, 'contribution', 'investment'));
  end loop;
end
$$;
-- +goose StatementEnd

alter sequence contribution_revision_id_seq rename to investment_revision_id_seq;
alter table contribution_revision rename column contribution_id to investment_id;
alter table contribution_revision rename to investment_revision;
alter table contribution rename column contribution_date to investment_date;
alter table contribution rename to investment;

-- The 00006 views, as they were.
create schema reporting;
create schema reporting_named;

create view reporting.members as
select
  m.code                                   as member_code,
  m.username,
  m.intake_year,
  m.intake_label,
  m.target_year,
  m.tier_label,
  m.group_label,
  m.claimed_at is not null                 as has_claimed_account,
  m.erased_at is not null                  as is_erased,
  exists (
    select 1 from membership_period mp join cohort c on c.id = mp.cohort_id
    where mp.member_id = m.id and mp.status = 'active'
      and c.year = extract(year from now() at time zone 'Africa/Accra')::int
  )                                        as is_active_this_year,
  m.created_at
from member m;

create view reporting.investments as
select
  i.id                                     as investment_id,
  m.code                                   as member_code,
  m.intake_label,
  i.amount_minor,
  round(i.amount_minor / 100.0, 2)         as amount_ghs,
  i.currency_code,
  i.investment_date,
  date_trunc('month', i.investment_date)::date as investment_month,
  extract(year from i.investment_date)::int    as investment_year,
  i.institution,
  i.status,
  i.source,
  i.created_at,
  i.status_changed_at
from investment i
join member m on m.id = i.member_id;

create view reporting.monthly_totals as
select
  m.code                                                       as member_code,
  m.intake_label,
  date_trunc('month', i.investment_date)::date                 as investment_month,
  count(*) filter (where i.status in ('pending', 'approved'))  as investments_counted,
  coalesce(sum(i.amount_minor) filter (where i.status = 'approved'), 0) as approved_minor,
  round(coalesce(sum(i.amount_minor) filter (where i.status = 'approved'), 0) / 100.0, 2) as approved_ghs,
  coalesce(sum(i.amount_minor) filter (where i.status = 'pending'), 0)  as pending_minor,
  round(coalesce(sum(i.amount_minor) filter (where i.status = 'pending'), 0) / 100.0, 2)  as pending_ghs
from investment i
join member m on m.id = i.member_id
where i.status in ('pending', 'approved')
group by m.code, m.intake_label, date_trunc('month', i.investment_date);

create view reporting_named.members as
select r.*, m.name as member_name
from reporting.members r join member m on m.code = r.member_code;

create view reporting_named.investments as
select r.*, m.name as member_name
from reporting.investments r join member m on m.code = r.member_code;

create view reporting_named.monthly_totals as
select r.*, m.name as member_name
from reporting.monthly_totals r join member m on m.code = r.member_code;

grant usage on schema reporting to onemc_metabase;
grant select on all tables in schema reporting to onemc_metabase;
grant usage on schema reporting_named to onemc_metabase_named;
grant select on all tables in schema reporting_named to onemc_metabase_named;
