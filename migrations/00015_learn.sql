-- The Learn catalogue (DB-38). Watch progress stays on the phone.

-- +goose Up

-- [M] One video.
create table learn_item (
  id                uuid primary key default uuidv7(),
  category          text not null constraint learn_item_category_check check (btrim(category) <> ''),
  title             text not null constraint learn_item_title_check check (btrim(title) <> ''),
  presenter         text,
  description       text,
  youtube_id        text not null constraint learn_item_youtube_check check (youtube_id ~ '^[A-Za-z0-9_-]{11}$'),
  duration_seconds  integer not null constraint learn_item_duration_check check (duration_seconds > 0),
  cohort_id         uuid references cohort (id) on delete restrict, -- null: every active member
  position          integer not null,
  published_at      timestamptz, -- null: hidden
  created_at        timestamptz not null default now(),
  updated_at        timestamptz not null default now()
);
-- The Learn screen.
create index learn_item_published_idx on learn_item (category, position) where published_at is not null;
create trigger learn_item_touch before update on learn_item
  for each row execute function onemc_touch_updated_at();

-- [M] What goes with a video: a link, or a file in R2.
create table learn_material (
  id             uuid primary key default uuidv7(),
  learn_item_id  uuid not null references learn_item (id) on delete restrict,
  title          text not null constraint learn_material_title_check check (btrim(title) <> ''),
  kind           text not null constraint learn_material_kind_check check (kind in ('link', 'file')),
  url            text,
  object_key     text constraint learn_material_object_key_key unique,
  position       integer not null,
  created_at     timestamptz not null default now(),
  constraint learn_material_target_check check
    ((kind = 'link') = (url is not null) and (kind = 'file') = (object_key is not null))
);
create index learn_material_item_idx on learn_material (learn_item_id, position);

grant select, insert, update on learn_item to onemc_app;
grant select, insert, update, delete on learn_material to onemc_app;

-- +goose Down
drop table learn_material;
drop table learn_item;
