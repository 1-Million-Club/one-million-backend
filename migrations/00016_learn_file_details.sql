-- What a Learn file is, so the app can show its type and size.

-- +goose Up
-- Empty for links, and for files attached before this.
alter table learn_material
  add column mime_type text,
  add column size_bytes integer constraint learn_material_size_check check (size_bytes > 0),
  add constraint learn_material_file_check check (kind = 'file' or (mime_type is null and size_bytes is null));

-- +goose Down
alter table learn_material
  drop constraint learn_material_file_check,
  drop column size_bytes,
  drop column mime_type;
