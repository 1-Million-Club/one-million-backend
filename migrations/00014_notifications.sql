-- Push notifications and the inbox (DB-24, DB-37).

-- +goose Up

-- [F] One row per message, which is also the inbox. Never holds an amount:
-- pushes show on lock screens and pass through Google and Apple.
create table notification (
  id                 uuid primary key default uuidv7(),
  member_id          uuid not null references member (id) on delete restrict,
  type               text not null constraint notification_type_check check (type in (
                       'contribution_approved', 'contribution_rejected', 'monthly_nudge', 'leaderboard_final')),
  contribution_id    uuid references contribution (id) on delete restrict,
  leaderboard_month  date,
  title              text not null,
  body               text not null,
  created_at         timestamptz not null default now(),
  sent_at            timestamptz,
  failed_at          timestamptz,
  failure_reason     text,
  read_at            timestamptz,
  constraint notification_month_check check ((type = 'leaderboard_final') = (leaderboard_month is not null)),
  constraint notification_contribution_check check
    ((type in ('contribution_approved', 'contribution_rejected')) = (contribution_id is not null)),
  constraint notification_outcome_check check (sent_at is null or failed_at is null),
  constraint notification_failure_check check ((failed_at is null) = (failure_reason is null))
);
-- The inbox.
create index notification_member_idx on notification (member_id, created_at desc, id desc);
-- The unread badge.
create index notification_unread_idx on notification (member_id) where read_at is null;
-- One nudge a month and one result per board, however often a job runs.
-- Accra is on UTC all year.
create unique index notification_nudge_key on notification (member_id, date_trunc('month', created_at at time zone 'UTC'))
  where type = 'monthly_nudge';
create unique index notification_board_key on notification (member_id, leaderboard_month)
  where type = 'leaderboard_final';

-- +goose StatementBegin
create function notification_guard() returns trigger
language plpgsql as $$
begin
  if onemc_in_erasure() then
    return new;
  end if;
  if (new.member_id, new.type, new.title, new.body, new.created_at)
       is distinct from (old.member_id, old.type, old.title, old.body, old.created_at)
     or new.contribution_id is distinct from old.contribution_id
     or new.leaderboard_month is distinct from old.leaderboard_month then
    raise exception 'notification: what was said is fixed';
  end if;
  if (old.sent_at is not null and new.sent_at is distinct from old.sent_at)
     or (old.failed_at is not null and new.failed_at is distinct from old.failed_at)
     or (old.read_at is not null and new.read_at is distinct from old.read_at) then
    raise exception 'notification: each time is set once';
  end if;
  return new;
end
$$;
-- +goose StatementEnd
create trigger notification_guard before update on notification
  for each row execute function notification_guard();
create trigger notification_no_delete before delete on notification
  for each row execute function onemc_no_delete();

-- [M] Where to push. One per signed-in phone; rows are deleted when the
-- token dies or the session ends. Never logged, never in reporting views.
create table device_token (
  id            bigint generated always as identity primary key,
  member_id     uuid not null references member (id) on delete restrict,
  session_id    bigint not null constraint device_token_session_key unique references member_session (id) on delete restrict,
  token         text not null constraint device_token_token_key unique,
  platform      text not null constraint device_token_platform_check check (platform in ('ios', 'android')),
  created_at    timestamptz not null default now(),
  last_seen_at  timestamptz not null default now()
);
create index device_token_member_idx on device_token (member_id);

-- [M] A missing row means on.
create table notification_preference (
  member_id   uuid not null references member (id) on delete restrict,
  type        text not null constraint notification_preference_type_check check (type in ('monthly_nudge', 'leaderboard_final')),
  enabled     boolean not null,
  updated_at  timestamptz not null default now(),
  primary key (member_id, type)
);
create trigger notification_preference_touch before update on notification_preference
  for each row execute function onemc_touch_updated_at();

grant select, insert, update on notification, notification_preference to onemc_app;
grant select, insert, update, delete on device_token to onemc_app;

-- +goose Down
drop table notification_preference;
drop table device_token;
drop table notification;
drop function notification_guard();
