-- Roles and shared trigger functions. See docs/database-design/00-conventions.md.

-- +goose Up

-- Logins are created without a password. Ops gives them one with:
--   alter role onemc_app login password '...';
-- +goose StatementBegin
do $$
begin
  if not exists (select from pg_roles where rolname = 'onemc_app') then
    create role onemc_app nologin;
  end if;
  if not exists (select from pg_roles where rolname = 'onemc_metabase') then
    create role onemc_metabase nologin;
  end if;
  if not exists (select from pg_roles where rolname = 'onemc_metabase_named') then
    create role onemc_metabase_named nologin;
  end if;
end
$$;
-- +goose StatementEnd

-- The app login sees only public; reporting logins never see it (DB-25).
revoke all on schema public from public;
grant usage on schema public to onemc_app;

-- Erasure (DB-5) is the only thing allowed to change an insert-only row.
-- It runs as a SECURITY DEFINER function owned by the migration login and sets
-- onemc.erasure = 'on' for its transaction. The app login can set the variable
-- too, but it is refused here by name.
-- +goose StatementBegin
create function onemc_in_erasure() returns boolean
language sql stable as $$
  select coalesce(current_setting('onemc.erasure', true), '') = 'on'
     and current_user <> 'onemc_app'
$$;
-- +goose StatementEnd

-- [I] insert-only: refuse UPDATE (except erasure) and DELETE.
-- +goose StatementBegin
create function onemc_insert_only() returns trigger
language plpgsql as $$
begin
  if tg_op = 'UPDATE' and onemc_in_erasure() then
    return new;
  end if;
  raise exception '% is insert-only: % refused', tg_table_name, tg_op
    using errcode = 'P0001';
end
$$;
-- +goose StatementEnd

-- [I, expiring] insert-only rows that a cleanup job may delete.
-- +goose StatementBegin
create function onemc_no_update() returns trigger
language plpgsql as $$
begin
  if onemc_in_erasure() then
    return new;
  end if;
  raise exception '% rows cannot be updated', tg_table_name
    using errcode = 'P0001';
end
$$;
-- +goose StatementEnd

-- Rows that must never be deleted, even if a grant slips.
-- +goose StatementBegin
create function onemc_no_delete() returns trigger
language plpgsql as $$
begin
  raise exception '% rows cannot be deleted', tg_table_name
    using errcode = 'P0001';
end
$$;
-- +goose StatementEnd

-- +goose StatementBegin
create function onemc_touch_updated_at() returns trigger
language plpgsql as $$
begin
  new.updated_at := now();
  return new;
end
$$;
-- +goose StatementEnd

-- +goose Down
drop function if exists onemc_touch_updated_at();
drop function if exists onemc_no_delete();
drop function if exists onemc_no_update();
drop function if exists onemc_insert_only();
drop function if exists onemc_in_erasure();
-- Roles are cluster-wide and may hold grants in other databases, so Down leaves them.
