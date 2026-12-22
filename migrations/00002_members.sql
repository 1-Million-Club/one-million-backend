-- Admins, cohorts, members, membership by year, and import runs.
-- See docs/database-design/01-members-identity.md and 03-imports-and-shared.md.

-- +goose Up

-- [M] Reviewers. Sign-in and sessions come in area 3.
create table admin_user (
  id                          uuid primary key default uuidv7(),
  email                       text not null,
  google_sub                  text,
  name                        text not null,
  role                        text not null default 'reviewer'
                              constraint admin_user_role_check check (role in ('reviewer')),
  active                      boolean not null default true,
  created_at                  timestamptz not null default now(),
  deactivated_at              timestamptz,
  deactivated_actor_kind      text
                              constraint admin_user_deactivated_actor_kind_check
                              check (deactivated_actor_kind in ('admin', 'system')),
  deactivated_by_admin_id     uuid references admin_user (id) on delete restrict,
  constraint admin_user_deactivated_actor_check check (
    (deactivated_at is null and deactivated_actor_kind is null and deactivated_by_admin_id is null) or
    (deactivated_at is not null and deactivated_actor_kind = 'admin' and deactivated_by_admin_id is not null) or
    (deactivated_at is not null and deactivated_actor_kind = 'system' and deactivated_by_admin_id is null)
  )
);
create unique index admin_user_email_key on admin_user (lower(email));
create unique index admin_user_google_sub_key on admin_user (google_sub);

-- [M] One row per year.
create table cohort (
  id          uuid primary key default uuidv7(),
  year        smallint not null constraint cohort_year_key unique,
  name        text not null,
  starts_on   date not null,
  created_at  timestamptz not null default now()
);

-- Human member code, 1MC-00042 (DB-1a).
create sequence member_code_seq;

-- [M] Members. Only the member import creates them.
create table member (
  id                         uuid primary key default uuidv7(),
  code                       text not null
                             default '1MC-' || lpad(nextval('member_code_seq')::text, 5, '0')
                             constraint member_code_key unique,
  name                       text not null,
  phone                      text not null constraint member_phone_key unique
                             constraint member_phone_check check (phone ~ '^\+[1-9][0-9]{7,14}$'),
  username                   text not null
                             constraint member_username_check
                             check (username ~ '^[A-Za-z0-9][A-Za-z0-9 -]{1,22}[A-Za-z0-9]$'),
  show_real_name             boolean not null default false,
  intake_year                smallint not null,
  target_year                smallint,
  tier_label                 text,
  group_label                text,
  created_by_import_run_id   bigint,
  claimed_at                 timestamptz,
  erased_at                  timestamptz,
  created_at                 timestamptz not null default now(),
  updated_at                 timestamptz not null default now()
);
create unique index member_username_key on member (lower(username));
create trigger member_touch before update on member
  for each row execute function onemc_touch_updated_at();
create trigger member_no_delete before delete on member
  for each row execute function onemc_no_delete();

-- [F] One row per import run (DB-20).
create table import_run (
  id                 bigint generated always as identity primary key,
  kind               text not null constraint import_run_kind_check check (kind in ('members', 'backfill')),
  file_sha256        bytea not null,
  is_dry_run         boolean not null,
  rows_read          integer not null default 0,
  rows_created       integer not null default 0,
  rows_updated       integer not null default 0,
  rows_voided        integer not null default 0,
  rows_refused       integer not null default 0,
  started_at         timestamptz not null default now(),
  finished_at        timestamptz,
  actor_kind         text not null constraint import_run_actor_kind_check check (actor_kind in ('admin', 'system')),
  by_admin_id        uuid references admin_user (id) on delete restrict,
  constraint import_run_actor_check check (
    (actor_kind = 'admin' and by_admin_id is not null) or
    (actor_kind = 'system' and by_admin_id is null)
  )
);
create trigger import_run_no_delete before delete on import_run
  for each row execute function onemc_no_delete();

alter table member
  add constraint member_created_by_import_run_fk
  foreign key (created_by_import_run_id) references import_run (id) on delete restrict;

-- [I, expires 90 days] Rows an import refused, with the reason.
create table import_row_error (
  id              bigint generated always as identity primary key,
  import_run_id   bigint not null references import_run (id) on delete restrict,
  sheet_row       integer not null,
  sheet_column    text,
  error_code      text not null,
  message         text not null,
  created_at      timestamptz not null default now()
);
create index import_row_error_run_idx on import_row_error (import_run_id);
create trigger import_row_error_no_update before update on import_row_error
  for each row execute function onemc_no_update();

-- [F] One membership per member per cohort year (DB-6, DB-7).
create table membership_period (
  id                    bigint generated always as identity primary key,
  member_id             uuid not null references member (id) on delete restrict,
  cohort_id             uuid not null references cohort (id) on delete restrict,
  status                text not null default 'active'
                        constraint membership_period_status_check check (status in ('active', 'ended')),
  import_run_id         bigint references import_run (id) on delete restrict,
  created_at            timestamptz not null default now(),
  ended_at              timestamptz,
  ended_actor_kind      text constraint membership_period_ended_actor_kind_check
                        check (ended_actor_kind in ('admin', 'system')),
  ended_by_admin_id     uuid references admin_user (id) on delete restrict,
  ended_reason_code     text,
  ended_reason_label    text,
  ended_reason_note     text,
  constraint membership_period_member_cohort_key unique (member_id, cohort_id),
  constraint membership_period_ended_check check (
    (status = 'active' and ended_at is null and ended_actor_kind is null and ended_reason_code is null) or
    (status = 'ended' and ended_at is not null and ended_reason_code is not null and (
      (ended_actor_kind = 'admin' and ended_by_admin_id is not null) or
      (ended_actor_kind = 'system' and ended_by_admin_id is null)
    ))
  )
);
create index membership_period_active_idx on membership_period (cohort_id) where status = 'active';

-- active -> ended only; the member, cohort and creation never change.
-- +goose StatementBegin
create function membership_period_guard() returns trigger
language plpgsql as $$
begin
  if new.member_id <> old.member_id or new.cohort_id <> old.cohort_id
     or new.created_at <> old.created_at then
    raise exception 'membership_period: member, cohort and created_at are fixed';
  end if;
  if old.status = 'ended' and new is distinct from old then
    raise exception 'membership_period: an ended membership cannot change';
  end if;
  return new;
end
$$;
-- +goose StatementEnd
create trigger membership_period_guard before update on membership_period
  for each row execute function membership_period_guard();
create trigger membership_period_no_delete before delete on membership_period
  for each row execute function onemc_no_delete();

grant select, insert, update on admin_user, cohort, member, import_run, membership_period to onemc_app;
grant select, insert, delete on import_row_error to onemc_app;
grant usage on sequence member_code_seq to onemc_app;

-- +goose Down
drop table membership_period;
drop function membership_period_guard();
drop table import_row_error;
alter table member drop constraint member_created_by_import_run_fk;
drop table import_run;
drop table member;
drop sequence member_code_seq;
drop table cohort;
drop table admin_user;
