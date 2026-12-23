-- OTP sign-in, claim sessions and member sessions (DB-9, DB-10, DB-36).
-- See docs/database-design/01-members-identity.md and 06-design-alignment.md.

-- +goose Up

-- [I, expires after 30 days] One row per code request, known number or not.
-- Rate limits are counted from here.
create table otp_request (
  id            bigint generated always as identity primary key,
  phone         text not null,
  found         boolean not null,
  ip_hash       bytea not null,
  channel       text constraint otp_request_channel_check check (channel in ('sms', 'whatsapp')),
  requested_at  timestamptz not null default now(),
  constraint otp_request_found_channel_check check (found = (channel is not null))
);
-- Codes for this phone in the last 15 minutes / day.
create index otp_request_phone_idx on otp_request (phone, requested_at desc);
-- Requests from this IP in the last hour.
create index otp_request_ip_idx on otp_request (ip_hash, requested_at desc);
-- Daily cleanup of rows older than 30 days.
create index otp_request_requested_brin on otp_request using brin (requested_at);
create trigger otp_request_no_update before update on otp_request
  for each row execute function onemc_no_update();

-- [F, expires after 30 days] One row per code sent.
create table otp_challenge (
  id                   bigint generated always as identity primary key,
  member_id            uuid not null references member (id) on delete restrict,
  phone                text not null,
  channel              text not null constraint otp_challenge_channel_check check (channel in ('sms', 'whatsapp')),
  code_hash            bytea not null,
  provider_message_id  text,
  attempts             smallint not null default 0
                       constraint otp_challenge_attempts_check check (attempts between 0 and 5),
  created_at           timestamptz not null default now(),
  expires_at           timestamptz not null,
  consumed_at          timestamptz,
  constraint otp_challenge_expiry_check check (expires_at > created_at)
);
-- The open code at verify time (the query adds the 5-minute window).
create index otp_challenge_open_idx on otp_challenge (phone, created_at desc) where consumed_at is null;
-- Daily cleanup.
create index otp_challenge_created_brin on otp_challenge using brin (created_at);

-- +goose StatementBegin
create function otp_challenge_guard() returns trigger
language plpgsql as $$
begin
  if new.member_id <> old.member_id or new.phone <> old.phone or new.channel <> old.channel
     or new.code_hash <> old.code_hash or new.created_at <> old.created_at
     or new.expires_at <> old.expires_at then
    raise exception 'otp_challenge: only attempts, consumed_at and provider_message_id change';
  end if;
  if new.attempts < old.attempts then
    raise exception 'otp_challenge: attempts never go down';
  end if;
  if old.consumed_at is not null and new.consumed_at is distinct from old.consumed_at then
    raise exception 'otp_challenge: consumed_at is set once';
  end if;
  return new;
end
$$;
-- +goose StatementEnd
create trigger otp_challenge_guard before update on otp_challenge
  for each row execute function otp_challenge_guard();

-- [F] One row per sign-in. A claim session lasts 15 minutes and only reaches
-- the claim routes; a member session lasts a fixed 5 days.
create table member_session (
  id             bigint generated always as identity primary key,
  member_id      uuid not null references member (id) on delete restrict,
  kind           text not null default 'member'
                 constraint member_session_kind_check check (kind in ('claim', 'member')),
  device_label   text,
  created_at     timestamptz not null default now(),
  expires_at     timestamptz not null,
  last_used_at   timestamptz,
  revoked_at     timestamptz,
  revoke_reason  text constraint member_session_revoke_reason_check check (revoke_reason in (
                   'logout', 'token_reuse', 'phone_changed', 'admin', 'erased',
                   'claim_confirmed', 'claim_disputed')),
  constraint member_session_expiry_check check (expires_at > created_at),
  constraint member_session_revoked_check check ((revoked_at is null) = (revoke_reason is null))
);
-- Revoke all of a member's sessions on phone change or erasure.
create index member_session_member_open_idx on member_session (member_id) where revoked_at is null;

-- +goose StatementBegin
create function member_session_guard() returns trigger
language plpgsql as $$
begin
  if new.member_id <> old.member_id or new.kind <> old.kind
     or new.created_at <> old.created_at or new.expires_at <> old.expires_at then
    raise exception 'member_session: member, kind, created_at and expires_at are fixed';
  end if;
  if old.revoked_at is not null and (new.revoked_at is distinct from old.revoked_at
     or new.revoke_reason is distinct from old.revoke_reason) then
    raise exception 'member_session: a revoked session stays revoked';
  end if;
  return new;
end
$$;
-- +goose StatementEnd
create trigger member_session_guard before update on member_session
  for each row execute function member_session_guard();
create trigger member_session_no_delete before delete on member_session
  for each row execute function onemc_no_delete();

-- [F, expires 30 days after its session ends] One row per rotation.
create table refresh_token (
  id           bigint generated always as identity primary key,
  session_id   bigint not null references member_session (id) on delete restrict,
  token_hash   bytea not null constraint refresh_token_hash_key unique,
  created_at   timestamptz not null default now(),
  used_at      timestamptz,
  replaced_by  bigint references refresh_token (id) on delete restrict
);
-- Cleanup and revoking a session's tokens. (Lookup on refresh uses the unique key.)
create index refresh_token_session_idx on refresh_token (session_id);

-- +goose StatementBegin
create function refresh_token_guard() returns trigger
language plpgsql as $$
begin
  if new.session_id <> old.session_id or new.token_hash <> old.token_hash
     or new.created_at <> old.created_at then
    raise exception 'refresh_token: session, hash and created_at are fixed';
  end if;
  if old.used_at is not null and (new.used_at is distinct from old.used_at
     or new.replaced_by is distinct from old.replaced_by) then
    raise exception 'refresh_token: a used token stays used';
  end if;
  return new;
end
$$;
-- +goose StatementEnd
create trigger refresh_token_guard before update on refresh_token
  for each row execute function refresh_token_guard();

grant select, insert, delete on otp_request to onemc_app;
grant select, insert, update, delete on otp_challenge, refresh_token to onemc_app;
grant select, insert, update on member_session to onemc_app;

-- +goose Down
drop table refresh_token;
drop function refresh_token_guard();
drop table member_session;
drop function member_session_guard();
drop table otp_challenge;
drop function otp_challenge_guard();
drop table otp_request;
