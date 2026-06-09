# 2. Payment-gated provisioning; OAuth is sign-in only

Date: 2026-06-09
Status: Accepted

## Context

Member accounts are created exclusively by the Cohort Entry Payment webhook (see
ADR 0001). Separately, the PRD §3.2 says "login via email or Member ID" with an
emailed "login link", the Developer Guide §3.1/§8 specifies BCrypt passwords and
a `password_hash` column, and todo.md Phase 3 calls for "Continue with
Google"/Apple OAuth. These three auth surfaces were never reconciled:

- A Member who paid via Paystack never chose a password, yet `password_hash`
  exists and §3.1 says they "authenticate with email and password" — a dead end
  between account creation and first login.
- "Sign up with Google" would let someone create an account without paying,
  punching a hole through the payment provisioning gate.

## Decision

**Provisioning invariant:** a Member account is created *only* by a Cohort Entry
Payment (or the explicit Admin no-payment path). No authentication method
creates accounts.

- **OAuth (Google; Apple deferred) is sign-in/linking only.** A Google-verified
  email that matches an existing paid Member logs them in and links the Google
  subject ID. A Google email with no matching Member is **bounced to payment**,
  never enrolled.
- **`password_hash` is nullable.** The welcome email carries a single-use,
  expiring **activation (set-password) link** — not a magic login link. Setting a
  password is optional; Google users may skip it.
- **Identity** is the verified email or Member ID; the credential is one of
  BCrypt password / Google / Apple, all resolving to the same Member.
- **Email mismatch** (Paystack email ≠ Google email) falls back to the
  set-password link sent to the Paystack email. No multi-email linking at MLP.

Token infrastructure: `auth_tokens(member_id, token_hash, purpose ∈
{ACTIVATION, PASSWORD_RESET}, expires_at, consumed_at)` — store the token hash,
single-use via `consumed_at`, short expiry.

## Consequences

- The payment gate (ADR 0001) stays intact; OAuth cannot bypass it.
- `password_hash`, BCrypt, "email and password" login, and OAuth all become
  coherent simultaneously.
- The sequence diagram's "login link" is an **activation** link, not a magic
  login link.
- Multi-email linking is deferred; the mismatch path leans on the set-password
  link as the safety net.
