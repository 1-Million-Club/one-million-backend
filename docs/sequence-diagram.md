# 1MC — Core Platform Sequence (MLP)

Version-controllable replacement for `1 Million Club – Core Platform Sequence
Diagram (MLP).pdf`. **Corrected per the grill decisions (ADRs 0001–0005)** — most
importantly, the *Member* pays (not the Admin), account creation is gated on the
**webhook** (not the redirect callback), and the welcome email carries an
**activation/set-password link** (not a magic login link).

## Onboarding — payment → account → subgroup → steward → welcome

```mermaid
sequenceDiagram
    autonumber
    actor M as Member
    participant FE as Frontend
    participant PAY as payment
    participant PS as Paystack
    participant WH as webhook
    participant DB as payment_references
    participant ON as onboarding
    participant SG as subgroup
    participant ST as steward
    participant NO as notification

    M->>FE: Fill pre-payment form (email, freq, band, zone)
    FE->>PAY: POST /payments/initialize
    PAY->>PS: Initialize txn (email, amount, custom_fields)
    PS-->>FE: authorizationUrl
    FE->>PS: Redirect to pay
    PS-->>FE: callback_url → "Awaiting confirmation…"
    Note over FE,PS: Redirect is NOT confirmation —<br/>account is created on the webhook only

    PS->>WH: POST /webhook/paystack (charge.success)
    WH->>WH: Verify x-paystack-signature (HMAC-SHA512, raw body)
    Note over WH: Reject 401 if invalid.<br/>Never persist/log the raw payload.
    WH->>DB: Find/insert reference
    alt reference status = ONBOARDED
        DB-->>WH: duplicate
        WH-->>PS: 200 (idempotent ack)
    else new or RECEIVED (prior crash)
        WH->>DB: upsert status = RECEIVED
        WH->>ON: onboard(reference, email, custom_fields)
        ON->>ON: Create Member (keyed on paystack_reference),<br/>generate 1MC-XXXXX, assign cohort
        ON->>DB: status = ONBOARDED
        ON-->>SG: MemberOnboardedEvent
        ON-->>NO: MemberOnboardedEvent
        SG->>SG: Assign subgroup (freq+band, cap 8)
        SG-->>ST: SubgroupAssignedEvent
        ST->>ST: Assign steward if none (LRU)
        NO->>M: Welcome email + activation (set-password) link
        WH-->>PS: 200
    end
```

## First access — activation, password, or Google

```mermaid
sequenceDiagram
    autonumber
    actor M as Member
    participant FE as Frontend
    participant AU as auth
    participant DB as DB

    alt Activation link (from welcome email)
        M->>FE: Click single-use activation link
        FE->>AU: Validate token (auth_tokens, not consumed, not expired)
        AU->>DB: Set password_hash, consume token
        AU-->>M: Logged in (JWT)
    else Continue with Google
        M->>FE: Continue with Google
        FE->>AU: OAuth (Google-verified email)
        AU->>DB: Find Member by email
        alt match found
            AU->>DB: Link google_subject
            AU-->>M: Logged in (JWT)
        else no match (hasn't paid)
            AU-->>M: Bounce to payment — OAuth never creates accounts
        end
    end
    Note over M,DB: Email mismatch (Paystack ≠ Google) →<br/>fall back to set-password link. No multi-email linking at MLP.
```

## Notes

- **Idempotency** (ADR 0001): `payment_references.status` self-heals a
  crash mid-onboarding on Paystack's retry; member creation keyed on
  `paystack_reference` prevents double-create.
- **Provisioning invariant** (ADR 0002): only payment (or the Admin no-payment
  path) creates a Member; OAuth is sign-in only.
- **Reminders & rotation** run as JobRunr jobs scheduled per member/steward in
  the member's `zone_id` (ADR 0003) — not shown here; see the event chain in the
  Developer Guide §4.
- The original PDF can be archived; this file is the source of truth.
