-- Reviewer sessions for the review web (DB-12).
-- See docs/database-design/01-members-identity.md.

-- +goose Up

-- [F] One row per Google sign-in. Ends after 30 minutes idle or 8 hours,
-- and on a change of IP or browser.
create table admin_session (
  id               bigint generated always as identity primary key,
  admin_user_id    uuid not null references admin_user (id) on delete restrict,
  token_hash       bytea not null constraint admin_session_token_hash_key unique,
  ip_hash          bytea not null,
  user_agent_hash  bytea not null,
  created_at       timestamptz not null default now(),
  expires_at       timestamptz not null,
  last_seen_at     timestamptz not null default now(),
  revoked_at       timestamptz,
  revoke_reason    text constraint admin_session_revoke_reason_check check (revoke_reason in (
                     'sign_out', 'idle', 'ip_changed', 'agent_changed', 'deactivated', 'admin')),
  constraint admin_session_expiry_check check (expires_at > created_at),
  constraint admin_session_revoked_check check ((revoked_at is null) = (revoke_reason is null))
);
-- Revoke all of a reviewer's sessions on deactivation. (Lookup per request
-- uses the unique key on token_hash.)
create index admin_session_admin_open_idx on admin_session (admin_user_id) where revoked_at is null;

-- +goose StatementBegin
create function admin_session_guard() returns trigger
language plpgsql as $$
begin
  if new.admin_user_id <> old.admin_user_id or new.token_hash <> old.token_hash
     or new.ip_hash <> old.ip_hash or new.user_agent_hash <> old.user_agent_hash
     or new.created_at <> old.created_at or new.expires_at <> old.expires_at then
    raise exception 'admin_session: only last_seen_at and revocation change';
  end if;
  if old.revoked_at is not null and (new.revoked_at is distinct from old.revoked_at
     or new.revoke_reason is distinct from old.revoke_reason) then
    raise exception 'admin_session: a revoked session stays revoked';
  end if;
  return new;
end
$$;
-- +goose StatementEnd
create trigger admin_session_guard before update on admin_session
  for each row execute function admin_session_guard();
create trigger admin_session_no_delete before delete on admin_session
  for each row execute function onemc_no_delete();

grant select, insert, update on admin_session to onemc_app;

-- +goose Down
drop table admin_session;
drop function admin_session_guard();
