-- Member email from the cohort sheet (DB-26). Optional, personal, not unique:
-- families can share one address, and a shared email must not block an import.

-- +goose Up
alter table member
  add column email text
  constraint member_email_check check (email = lower(email) and email ~ '^[^@\s]+@[^@\s]+\.[^@\s]+$');

-- Finding members by email (support lookups, the dry run's shared-email warning).
create index member_email_idx on member (email) where email is not null;

-- +goose Down
drop index member_email_idx;
alter table member drop column email;
