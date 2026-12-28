---
type: Diagram
title: 5a. Schema diagram
status: draft
updated: 2026-12-22
---

# Schema diagram

Every V1 table and how they link, from [05-schema.md](05-schema.md). Paste the block into https://mermaid.live, or view this file in GitHub or VS Code with a Mermaid preview. The same diagram is in [schema.mmd](schema.mmd).

Columns are trimmed to the important ones; actor and reason columns are left out. `char3` means `char(3)`.

```mermaid
erDiagram
    cohort {
        uuid id PK
        smallint year UK
        text name
        date starts_on
        timestamptz created_at
    }
    member {
        uuid id PK
        text code UK "1MC-00042"
        text name "personal"
        text phone UK "E.164, personal"
        text username UK "case-insensitive"
        text email "personal"
        boolean show_real_name "shows Josiah K."
        text avatar_seed "random, Navii"
        smallint intake_year
        text intake_label
        date target_month "null until first set"
        text tier_label
        text group_label
        bigint created_by_import_run_id FK
        timestamptz claimed_at
        timestamptz erased_at
        timestamptz created_at
        timestamptz updated_at
    }
    membership_period {
        bigint id PK
        uuid member_id FK
        uuid cohort_id FK
        text status "active or ended"
        bigint import_run_id FK
        timestamptz created_at
        timestamptz ended_at
    }
    target_change {
        bigint id PK
        uuid member_id FK
        text kind "first_set, change, admin_correction"
        date old_month
        date new_month
        smallint change_year
        text actor_kind
        timestamptz changed_at
    }
    otp_request {
        bigint id PK
        text phone "personal"
        boolean found
        bytea ip_hash
        text channel "sms or whatsapp"
        timestamptz requested_at
    }
    otp_challenge {
        bigint id PK
        uuid member_id FK
        text phone "personal"
        text channel
        bytea code_hash
        text provider_message_id
        smallint attempts "max 5"
        timestamptz expires_at "5 minutes"
        timestamptz consumed_at
    }
    member_session {
        bigint id PK
        uuid member_id FK
        text kind "claim or member"
        text device_label "personal"
        timestamptz created_at
        timestamptz expires_at "5 days, claim 15 min"
        timestamptz last_used_at
        timestamptz revoked_at
        text revoke_reason
    }
    refresh_token {
        bigint id PK
        bigint session_id FK
        bytea token_hash UK
        timestamptz created_at
        timestamptz used_at
        bigint replaced_by FK
    }
    admin_user {
        uuid id PK
        text email UK
        text google_sub UK
        text name
        text role "reviewer"
        boolean active
        timestamptz created_at
        timestamptz deactivated_at
    }
    admin_session {
        bigint id PK
        uuid admin_user_id FK
        bytea token_hash UK
        bytea ip_hash
        bytea user_agent_hash
        timestamptz expires_at "8 hours"
        timestamptz last_seen_at "30 min idle"
        timestamptz revoked_at
        text revoke_reason
    }
    evidence {
        uuid id PK
        uuid member_id FK
        text object_key "R2, cleared on deletion"
        text mime_type
        integer size_bytes "max 10 MB"
        bytea sha256 "unique per member"
        text device_ocr_text "personal"
        text pdf_text "personal"
        timestamptz uploaded_at
        timestamptz deleted_at
    }
    contribution {
        uuid id PK
        uuid member_id FK
        bigint amount_minor "pesewas"
        char3 currency_code "GHS"
        text type "savings, investment, unspecified"
        date contribution_date
        text institution
        text reference "personal"
        text note "personal"
        text status "recorded, pending, approved, rejected, withdrawn, voided"
        text source "app or backfill"
        bigint import_run_id FK
        date backfill_month "unique per member"
        timestamptz created_at
        timestamptz status_changed_at
        date delete_after
    }
    contribution_evidence_link {
        uuid contribution_id PK, FK
        uuid evidence_id PK, FK
        uuid member_id "same member both sides"
        timestamptz attached_at
        boolean is_current
    }
    review {
        bigint id PK
        uuid contribution_id FK
        smallint round
        timestamptz submitted_at
        bigint submitted_amount_minor
        date submitted_contribution_date
        text submitted_institution
        text submitted_reference "personal"
        text decision "approved or rejected"
        timestamptz decided_at
        uuid decided_by_admin_id FK
        text reason_code
        jsonb corrected_fields
        timestamptz closed_by_withdrawal_at
    }
    duplicate_flag {
        bigint id PK
        bigint review_id FK
        uuid contribution_id FK
        uuid resembles_contribution_id FK
        text match_kind
        timestamptz created_at
    }
    contribution_revision {
        bigint id PK
        uuid contribution_id FK
        text kind
        text status_after
        bigint review_id FK
        bigint import_run_id FK
        jsonb changes "diff only"
        text actor_kind
        text reason_code
        timestamptz created_at
    }
    member_progress {
        bigint id PK
        uuid member_id FK
        smallint year "unique per member"
        bigint monthly_share_minor "fixed"
        bigint share_basis_minor
        date target_month_used
        bigint approved_total_minor
        timestamptz reached_at
    }
    leaderboard_result {
        bigint id PK
        uuid cohort_id FK
        date month "locked on the 5th"
        uuid member_id FK
        integer rank
        integer pace_bp
        text medal "gold, silver, bronze"
        timestamptz locked_at
    }
    import_run {
        bigint id PK
        text kind "members or backfill"
        bytea file_sha256
        boolean is_dry_run
        integer rows_read
        timestamptz started_at
        timestamptz finished_at
    }
    import_row_error {
        bigint id PK
        bigint import_run_id FK
        integer sheet_row
        text error_code
        text message "personal"
    }
    audit_event {
        bigint id PK
        text action
        text actor_kind
        text subject_kind
        text subject_id
        uuid member_id FK
        jsonb details
        text request_id
        timestamptz created_at
    }
    idempotency_record {
        bigint id PK
        uuid key
        text actor_kind
        text route
        bytea request_hash
        smallint response_status
        jsonb response_body
        timestamptz created_at
    }
    notification {
        uuid id PK
        uuid member_id FK
        text type
        uuid contribution_id FK
        date leaderboard_month
        text title
        text body "personal"
        timestamptz sent_at
        timestamptz read_at
        timestamptz failed_at
    }
    device_token {
        bigint id PK
        uuid member_id FK
        bigint session_id FK
        text token UK "FCM, personal"
        text platform "ios or android"
        timestamptz last_seen_at
    }
    notification_preference {
        uuid member_id PK, FK
        text type PK "monthly_nudge, leaderboard_final"
        boolean enabled
    }
    learn_item {
        uuid id PK
        text category
        text title
        text presenter
        text youtube_id "unlisted"
        integer duration_seconds
        uuid cohort_id FK "null means everyone"
        integer position
        timestamptz published_at
    }
    learn_material {
        uuid id PK
        uuid learn_item_id FK
        text title
        text kind "link or file"
        text url
        text object_key
        text mime_type "files only"
        integer size_bytes "files only"
        integer position
    }

    cohort ||--o{ membership_period : "has members"
    member ||--o{ membership_period : "belongs by year"
    member ||--o{ target_change : "changes target"
    member ||--o{ otp_challenge : "gets codes"
    member ||--o{ member_session : "logs in"
    member_session ||--o{ refresh_token : "rotates"
    refresh_token |o--o| refresh_token : "replaced by"
    admin_user ||--o{ admin_session : "signs in"
    member ||--o{ evidence : "uploads"
    member ||--o{ contribution : "logs"
    contribution ||--o{ contribution_evidence_link : "proved by"
    evidence ||--o{ contribution_evidence_link : "proves"
    contribution ||--o{ review : "reviewed in rounds"
    admin_user |o--o{ review : "decides"
    review ||--o{ duplicate_flag : "raises"
    contribution ||--o{ duplicate_flag : "resembles"
    contribution ||--|{ contribution_revision : "history"
    review |o--o{ contribution_revision : "caused"
    member ||--o{ member_progress : "per year"
    import_run ||--o{ import_row_error : "refuses rows"
    import_run |o--o{ contribution : "backfills"
    import_run |o--o{ member : "creates"
    import_run |o--o{ membership_period : "creates"
    member |o--o{ audit_event : "concerns"
    member ||--o{ notification : "receives"
    contribution |o--o{ notification : "about"
    member ||--o{ device_token : "has phones"
    member_session ||--o{ device_token : "registered"
    member ||--o{ notification_preference : "chooses"
    member ||--o{ leaderboard_result : "finishes"
    cohort ||--o{ leaderboard_result : "ranks"
    cohort |o--o{ learn_item : "sees"
    learn_item ||--o{ learn_material : "has"
```
