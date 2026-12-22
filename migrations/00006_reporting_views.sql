-- Metabase reads only these views (DB-25). Two schemas, two logins:
--   reporting        member code and username — onemc_metabase (everyone)
--   reporting_named  adds the real name       — onemc_metabase_named (Desmond)
-- Never exposed: phone, email, reference, note, file keys, OCR text, hashes.
-- The logins can't read schema public. Views run with their owner's rights,
-- so SELECT on a view is all a login needs.

-- +goose Up
create schema reporting;
create schema reporting_named;

-- ── reporting ────────────────────────────────────────────────────────────────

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

-- Per member per month: what counts for the member (pending + approved) and
-- what counts for the leaderboard (approved), as in DB-15.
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

-- ── reporting_named: the same, plus the member's name ────────────────────────

create view reporting_named.members as
select r.*, m.name as member_name
from reporting.members r join member m on m.code = r.member_code;

create view reporting_named.investments as
select r.*, m.name as member_name
from reporting.investments r join member m on m.code = r.member_code;

create view reporting_named.monthly_totals as
select r.*, m.name as member_name
from reporting.monthly_totals r join member m on m.code = r.member_code;

-- ── Access ───────────────────────────────────────────────────────────────────

grant usage on schema reporting to onemc_metabase;
grant select on all tables in schema reporting to onemc_metabase;

grant usage on schema reporting_named to onemc_metabase_named;
grant select on all tables in schema reporting_named to onemc_metabase_named;

-- Heavy dashboards must not slow the app. Set for this database only, so
-- other databases on the same server are untouched. Login, password and
-- connection limit are server-wide and set by ops (see docs/ops/metabase.md).
-- +goose StatementBegin
do $$
begin
  execute format('alter role onemc_metabase in database %I set statement_timeout = %L', current_database(), '30s');
  execute format('alter role onemc_metabase in database %I set default_transaction_read_only = on', current_database());
  execute format('alter role onemc_metabase_named in database %I set statement_timeout = %L', current_database(), '30s');
  execute format('alter role onemc_metabase_named in database %I set default_transaction_read_only = on', current_database());
end
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
do $$
begin
  execute format('alter role onemc_metabase in database %I reset all', current_database());
  execute format('alter role onemc_metabase_named in database %I reset all', current_database());
end
$$;
-- +goose StatementEnd
drop schema reporting_named cascade;
drop schema reporting cascade;
