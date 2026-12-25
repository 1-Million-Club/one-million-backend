-- Log of target month changes (DB-8, DB-31).
-- See docs/database-design/05-schema.md (target_change).

-- +goose Up

-- [I] One row per set, change or correction of a member's target month.
-- member.target_month holds the current value.
create table target_change (
  id            bigint generated always as identity primary key,
  member_id     uuid not null references member (id) on delete restrict,
  kind          text not null constraint target_change_kind_check
                check (kind in ('first_set', 'change', 'admin_correction')),
  old_month     date,
  new_month     date not null,
  change_year   smallint not null,
  actor_kind    text not null constraint target_change_actor_kind_check
                check (actor_kind in ('member', 'admin', 'system')),
  by_member_id  uuid references member (id) on delete restrict,
  by_admin_id   uuid references admin_user (id) on delete restrict,
  changed_at    timestamptz not null default now(),
  constraint target_change_actor_check check (
    (actor_kind = 'member' and by_member_id is not null and by_admin_id is null) or
    (actor_kind = 'admin'  and by_admin_id  is not null and by_member_id is null) or
    (actor_kind = 'system' and by_member_id is null and by_admin_id is null)
  ),
  constraint target_change_new_month_check check (extract(day from new_month) = 1),
  constraint target_change_old_month_check check (old_month is null or extract(day from old_month) = 1),
  constraint target_change_first_set_check check ((kind = 'first_set') = (old_month is null))
);
-- Once a year: a member changes their own target at most once per calendar year.
create unique index target_change_once_a_year on target_change (member_id, change_year)
  where kind = 'change' and actor_kind = 'member';
-- A member's history, newest first.
create index target_change_member_idx on target_change (member_id, changed_at desc);

create trigger target_change_insert_only before update or delete on target_change
  for each row execute function onemc_insert_only();

grant select, insert on target_change to onemc_app;

-- +goose Down
drop table target_change;
