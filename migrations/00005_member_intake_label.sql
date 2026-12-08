-- Which 2026 group a member joined with: "Cohort 1" (January) or "Cohort 2"
-- (February). A label for reporting only; no rule depends on it (DB-27).

-- +goose Up
alter table member add column intake_label text;

-- +goose Down
alter table member drop column intake_label;
