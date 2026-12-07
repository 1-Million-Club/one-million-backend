-- Investments, their revision log, and audit events.
-- Review rounds, evidence, duplicates and progress come in areas 7, 8 and 10.
-- See docs/database-design/02-investments.md and 03-imports-and-shared.md.

-- +goose Up

-- [F] One row per investment. Status moves are checked by investment_guard().
create table investment (
  id                     uuid primary key default uuidv7(),
  member_id              uuid not null references member (id) on delete restrict,
  amount_minor           bigint not null constraint investment_amount_check check (amount_minor > 0),
  currency_code          char(3) not null default 'GHS'
                         constraint investment_currency_check check (currency_code = 'GHS'),
  investment_date        date not null
                         constraint investment_date_check check (investment_date >= '2020-01-01'),
  institution            text,
  reference              text,
  note                   text,
  status                 text not null
                         constraint investment_status_check
                         check (status in ('pending', 'approved', 'rejected', 'withdrawn', 'voided')),
  source                 text not null constraint investment_source_check check (source in ('app', 'backfill')),
  import_run_id          bigint references import_run (id) on delete restrict,
  backfill_month         date,
  created_at             timestamptz not null default now(),
  status_changed_at      timestamptz not null default now(),
  voided_actor_kind      text constraint investment_voided_actor_kind_check
                         check (voided_actor_kind in ('admin', 'system')),
  voided_by_admin_id     uuid references admin_user (id) on delete restrict,
  void_reason_code       text,
  void_reason_label      text,
  void_reason_note       text,
  delete_after           date,
  constraint investment_id_member_key unique (id, member_id),
  constraint investment_backfill_run_check check ((source = 'backfill') = (import_run_id is not null)),
  constraint investment_backfill_month_check check (
    (source = 'backfill') = (backfill_month is not null)
    and (backfill_month is null or extract(day from backfill_month) = 1)
  ),
  constraint investment_void_check check (
    (status <> 'voided' and voided_actor_kind is null and voided_by_admin_id is null and void_reason_code is null) or
    (status = 'voided' and void_reason_code is not null and (
      (voided_actor_kind = 'admin' and voided_by_admin_id is not null) or
      (voided_actor_kind = 'system' and voided_by_admin_id is null and source = 'backfill')
    ))
  )
);

-- History paging and the dashboard's monthly sums.
create index investment_member_date_idx on investment (member_id, investment_date desc, id desc);
-- Is there anything counted for this member (streak, nudge).
create index investment_member_counted_idx on investment (member_id) where status in ('pending', 'approved');
-- Duplicate match by amount and date.
create index investment_member_amount_date_idx on investment (member_id, amount_minor, investment_date);
-- Duplicate match by reference.
create index investment_member_reference_idx on investment (member_id, lower(replace(reference, ' ', '')))
  where reference is not null;
-- Backfill re-run match: one entry per member per month.
create unique index investment_member_backfill_month_key on investment (member_id, backfill_month)
  where backfill_month is not null;
-- Retention job.
create index investment_delete_after_idx on investment (delete_after) where delete_after is not null;

-- Allowed status moves (DB-15). withdrawn and voided are final. Identity columns never change.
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
create trigger investment_guard before update on investment
  for each row execute function investment_guard();
create trigger investment_no_delete before delete on investment
  for each row execute function onemc_no_delete();

-- [I] Every change to an investment (DB-4, DB-19). review_id is added with the review table.
create table investment_revision (
  id               bigint generated always as identity primary key,
  investment_id    uuid not null references investment (id) on delete restrict,
  kind             text not null constraint investment_revision_kind_check check (kind in (
                     'submitted', 'resubmitted', 'approved', 'rejected', 'withdrawn',
                     'voided', 'typo_fixed', 'backfilled')),
  status_after     text not null constraint investment_revision_status_check
                   check (status_after in ('pending', 'approved', 'rejected', 'withdrawn', 'voided')),
  import_run_id    bigint references import_run (id) on delete restrict,
  changes          jsonb not null default '{}'::jsonb,
  actor_kind       text not null constraint investment_revision_actor_kind_check
                   check (actor_kind in ('member', 'admin', 'system')),
  by_member_id     uuid references member (id) on delete restrict,
  by_admin_id      uuid references admin_user (id) on delete restrict,
  reason_code      text,
  reason_label     text,
  reason_note      text,
  created_at       timestamptz not null default now(),
  constraint investment_revision_actor_check check (
    (actor_kind = 'member' and by_member_id is not null and by_admin_id is null) or
    (actor_kind = 'admin'  and by_admin_id  is not null and by_member_id is null) or
    (actor_kind = 'system' and by_member_id is null and by_admin_id is null)
  )
);
-- One entry's history.
create index investment_revision_investment_idx on investment_revision (investment_id, created_at);
-- Activity over time.
create index investment_revision_created_brin on investment_revision using brin (created_at);
create trigger investment_revision_insert_only before update or delete on investment_revision
  for each row execute function onemc_insert_only();

-- [I] What has no history table of its own (DB-21).
create table audit_event (
  id              bigint generated always as identity primary key,
  action          text not null constraint audit_event_action_check check (action in (
                    'member.phone_changed', 'member.name_changed', 'member.username_changed',
                    'member.real_name_choice_changed', 'member.erased',
                    'membership.ended', 'admin.added', 'admin.deactivated', 'session.revoked',
                    'evidence.viewed_by_admin', 'target_year.corrected',
                    'import.started', 'import.finished')),
  actor_kind      text not null constraint audit_event_actor_kind_check
                  check (actor_kind in ('member', 'admin', 'system')),
  by_member_id    uuid references member (id) on delete restrict,
  by_admin_id     uuid references admin_user (id) on delete restrict,
  subject_kind    text not null,
  subject_id      text not null,
  member_id       uuid references member (id) on delete restrict,
  details         jsonb,
  request_id      text,
  created_at      timestamptz not null default now(),
  constraint audit_event_actor_check check (
    (actor_kind = 'member' and by_member_id is not null and by_admin_id is null) or
    (actor_kind = 'admin'  and by_admin_id  is not null and by_member_id is null) or
    (actor_kind = 'system' and by_member_id is null and by_admin_id is null)
  )
);
-- Everything that happened to one member, including file views.
create index audit_event_member_idx on audit_event (member_id, created_at desc) where member_id is not null;
-- Metabase: events of one kind over time.
create index audit_event_action_idx on audit_event (action, created_at desc);
create trigger audit_event_insert_only before update or delete on audit_event
  for each row execute function onemc_insert_only();

grant select, insert, update on investment to onemc_app;
grant select, insert on investment_revision, audit_event to onemc_app;

-- +goose Down
drop table audit_event;
drop table investment_revision;
drop table investment;
drop function investment_guard();
