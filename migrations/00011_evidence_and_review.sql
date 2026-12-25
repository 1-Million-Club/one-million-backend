-- Proof files, review rounds, duplicate flags and idempotency
-- (DB-13, DB-14, DB-16, DB-17, DB-19, DB-22).
-- See docs/database-design/02-contributions.md and 03-imports-and-shared.md.

-- +goose Up

-- [F] One row per proof file. The id is also the R2 key suffix. A row is
-- made when the app asks for an upload link; uploaded_at is set once we've
-- seen the object in R2.
create table evidence (
  id               uuid primary key default uuidv7(),
  member_id        uuid not null references member (id) on delete restrict,
  object_key       text,
  mime_type        text not null constraint evidence_mime_type_check
                   check (mime_type in ('image/jpeg', 'image/png', 'image/heic', 'application/pdf')),
  size_bytes       integer not null constraint evidence_size_check check (size_bytes between 1 and 10485760),
  sha256           bytea not null constraint evidence_sha256_check check (length(sha256) = 32),
  device_ocr_text  text,
  pdf_text         text,
  created_at       timestamptz not null default now(),
  uploaded_at      timestamptz,
  deleted_at       timestamptz,
  constraint evidence_id_member_key unique (id, member_id),
  -- The same member can't upload the same file twice.
  constraint evidence_member_sha256_key unique (member_id, sha256),
  constraint evidence_deleted_check check (deleted_at is null or (object_key is null and device_ocr_text is null and pdf_text is null))
);
-- Unlinked uploads older than 7 days, for the cleanup job.
create index evidence_created_idx on evidence (created_at) where deleted_at is null;

-- +goose StatementBegin
create function evidence_guard() returns trigger
language plpgsql as $$
begin
  if onemc_in_erasure() then
    return new;
  end if;
  if new.id <> old.id or new.member_id <> old.member_id or new.mime_type <> old.mime_type
     or new.size_bytes <> old.size_bytes or new.sha256 <> old.sha256 or new.created_at <> old.created_at then
    raise exception 'evidence: the file''s identity is fixed';
  end if;
  if old.uploaded_at is not null and new.uploaded_at is distinct from old.uploaded_at then
    raise exception 'evidence: uploaded_at is set once';
  end if;
  if old.deleted_at is not null then
    raise exception 'evidence: a deleted file cannot change';
  end if;
  return new;
end
$$;
-- +goose StatementEnd
create trigger evidence_guard before update on evidence
  for each row execute function evidence_guard();
create trigger evidence_no_delete before delete on evidence
  for each row execute function onemc_no_delete();

-- [F] Which files prove which contributions. The composite keys make the
-- database refuse a link between one member's file and another's entry.
create table contribution_evidence_link (
  contribution_id  uuid not null,
  evidence_id      uuid not null,
  member_id        uuid not null,
  attached_at      timestamptz not null default now(),
  is_current       boolean not null default true,
  actor_kind       text not null constraint contribution_evidence_link_actor_kind_check
                   check (actor_kind in ('member', 'admin', 'system')),
  by_member_id     uuid references member (id) on delete restrict,
  by_admin_id      uuid references admin_user (id) on delete restrict,
  primary key (contribution_id, evidence_id),
  constraint contribution_evidence_link_contribution_fkey foreign key (contribution_id, member_id)
    references contribution (id, member_id) on delete restrict,
  constraint contribution_evidence_link_evidence_fkey foreign key (evidence_id, member_id)
    references evidence (id, member_id) on delete restrict,
  constraint contribution_evidence_link_actor_check check (
    (actor_kind = 'member' and by_member_id is not null and by_admin_id is null) or
    (actor_kind = 'admin'  and by_admin_id  is not null and by_member_id is null) or
    (actor_kind = 'system' and by_member_id is null and by_admin_id is null)
  )
);
-- Which contributions use this file: retention, and the reviewer's view.
create index contribution_evidence_link_evidence_idx on contribution_evidence_link (evidence_id);

-- +goose StatementBegin
create function contribution_evidence_link_guard() returns trigger
language plpgsql as $$
begin
  if new.contribution_id <> old.contribution_id or new.evidence_id <> old.evidence_id
     or new.member_id <> old.member_id or new.attached_at <> old.attached_at
     or new.actor_kind <> old.actor_kind
     or new.by_member_id is distinct from old.by_member_id
     or new.by_admin_id is distinct from old.by_admin_id then
    raise exception 'contribution_evidence_link: only is_current changes';
  end if;
  if new.is_current and not old.is_current then
    raise exception 'contribution_evidence_link: a replaced file stays replaced';
  end if;
  return new;
end
$$;
-- +goose StatementEnd
create trigger contribution_evidence_link_guard before update on contribution_evidence_link
  for each row execute function contribution_evidence_link_guard();
create trigger contribution_evidence_link_no_delete before delete on contribution_evidence_link
  for each row execute function onemc_no_delete();

-- [F] One review round per submission or resubmission. The reviewer's
-- decision closes it, or the member's withdrawal does.
create table review (
  id                           bigint generated always as identity primary key,
  contribution_id              uuid not null references contribution (id) on delete restrict,
  round                        smallint not null constraint review_round_check check (round >= 1),
  submitted_at                 timestamptz not null default now(),
  submitted_type               text not null,
  submitted_amount_minor       bigint not null,
  submitted_currency_code      char(3) not null,
  submitted_contribution_date  date not null,
  submitted_institution        text,
  submitted_reference          text,
  decision                     text constraint review_decision_check check (decision in ('approved', 'rejected')),
  decided_at                   timestamptz,
  decided_by_admin_id          uuid references admin_user (id) on delete restrict,
  reason_code                  text constraint review_reason_code_check check (reason_code in (
                                 'unreadable', 'amount_mismatch', 'date_mismatch', 'duplicate', 'not_a_contribution')),
  reason_label                 text,
  reason_note                  text,
  corrected_fields             jsonb,
  closed_by_withdrawal_at      timestamptz,
  constraint review_round_key unique (contribution_id, round),
  constraint review_decided_check check (
    (decision is null) = (decided_at is null) and (decision is null) = (decided_by_admin_id is null)
  ),
  constraint review_reason_check check (
    (decision = 'rejected' and reason_code is not null) or
    (decision is distinct from 'rejected' and reason_code is null and reason_label is null and reason_note is null)
  ),
  constraint review_correction_check check (corrected_fields is null or decision = 'approved'),
  constraint review_closed_once_check check (decision is null or closed_by_withdrawal_at is null)
);
-- At most one open round per contribution; also finds that round.
create unique index review_open_key on review (contribution_id)
  where decided_at is null and closed_by_withdrawal_at is null;
-- The review queue, oldest first.
create index review_queue_idx on review (submitted_at)
  where decided_at is null and closed_by_withdrawal_at is null;
-- Metabase: decisions and turnaround per reviewer.
create index review_decided_by_idx on review (decided_by_admin_id, decided_at);

-- +goose StatementBegin
create function review_guard() returns trigger
language plpgsql as $$
begin
  if onemc_in_erasure() then
    return new;
  end if;
  if new.contribution_id <> old.contribution_id or new.round <> old.round
     or new.submitted_at <> old.submitted_at or new.submitted_type <> old.submitted_type
     or new.submitted_amount_minor <> old.submitted_amount_minor
     or new.submitted_currency_code <> old.submitted_currency_code
     or new.submitted_contribution_date <> old.submitted_contribution_date
     or new.submitted_institution is distinct from old.submitted_institution
     or new.submitted_reference is distinct from old.submitted_reference then
    raise exception 'review: what was submitted is fixed';
  end if;
  if old.decided_at is not null or old.closed_by_withdrawal_at is not null then
    raise exception 'review: a closed round cannot change';
  end if;
  return new;
end
$$;
-- +goose StatementEnd
create trigger review_guard before update on review
  for each row execute function review_guard();
create trigger review_no_delete before delete on review
  for each row execute function onemc_no_delete();

-- [I] One flag per likely duplicate, found when a review round opens.
create table duplicate_flag (
  id                         bigint generated always as identity primary key,
  review_id                  bigint not null references review (id) on delete restrict,
  contribution_id            uuid not null references contribution (id) on delete restrict,
  resembles_contribution_id  uuid not null references contribution (id) on delete restrict,
  match_kind                 text not null constraint duplicate_flag_match_kind_check
                             check (match_kind in ('same_amount_near_date', 'same_reference')),
  created_at                 timestamptz not null default now(),
  constraint duplicate_flag_key unique (review_id, resembles_contribution_id, match_kind),
  constraint duplicate_flag_not_self_check check (contribution_id <> resembles_contribution_id)
);
-- Flags for the round the reviewer is looking at.
create index duplicate_flag_review_idx on duplicate_flag (review_id);
create trigger duplicate_flag_insert_only before update or delete on duplicate_flag
  for each row execute function onemc_insert_only();

-- [F, expires after 24 hours] Replays of requests that create something.
create table idempotency_record (
  id               bigint generated always as identity primary key,
  key              uuid not null,
  actor_kind       text not null constraint idempotency_record_actor_kind_check
                   check (actor_kind in ('member', 'admin', 'system')),
  by_member_id     uuid references member (id) on delete restrict,
  by_admin_id      uuid references admin_user (id) on delete restrict,
  route            text not null,
  request_hash     bytea not null,
  response_status  smallint,
  response_body    jsonb,
  created_at       timestamptz not null default now(),
  completed_at     timestamptz,
  constraint idempotency_record_actor_check check (
    (actor_kind = 'member' and by_member_id is not null and by_admin_id is null) or
    (actor_kind = 'admin'  and by_admin_id  is not null and by_member_id is null) or
    (actor_kind = 'system' and by_member_id is null and by_admin_id is null)
  ),
  constraint idempotency_record_completed_check check ((completed_at is null) = (response_status is null))
);
-- Lookup, and refusing a racing duplicate.
create unique index idempotency_record_key on idempotency_record
  (actor_kind, coalesce(by_member_id, by_admin_id), route, key);
-- Daily cleanup.
create index idempotency_record_created_brin on idempotency_record using brin (created_at);

-- Revisions that belong to a review round point at it (DB-19).
alter table contribution_revision add column review_id bigint references review (id) on delete restrict;

grant select, insert, update on evidence, contribution_evidence_link, review to onemc_app;
grant select, insert on duplicate_flag to onemc_app;
grant select, insert, update, delete on idempotency_record to onemc_app;

-- +goose Down
alter table contribution_revision drop column review_id;
drop table idempotency_record;
drop table duplicate_flag;
drop table review;
drop function review_guard();
drop table contribution_evidence_link;
drop function contribution_evidence_link_guard();
drop table evidence;
drop function evidence_guard();
