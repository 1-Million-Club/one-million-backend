# 4. Proof-of-contribution upload is out of scope for MLP

Date: 2026-06-09
Status: Superseded by 0008

## Context

The platform's defining promise is trust-based self-reporting with no exposure
of financial data. The docs contradict each other on whether proof uploads fit:

- **Problem brief** (whole thesis) and **PRD §3.1 / §3.6:** "No storage of
  transaction proofs or screenshots", "No financial account information stored",
  "No screenshots or bank details collected".
- **Tech Reqs §2:** "HMW get Proof of the transaction without making it painful
  (image/PDF)?" — explicitly asks for proof.
- **Developer Guide Phase 6:** builds a full proof-upload module (S3,
  pre-signed URLs, GDPR consent, 90-day expiry).

A stored deposit screenshot is itself financial-account-identifying data — the
exact thing the trust constraint forbids. Shipping the feature, even gated,
weakens the promise the product is sold on.

Separately, the Paystack `charge.success` payload carries
financial-account data (`authorization.last4`, `card_type`, `bank`,
`exp_month`, reusable auth code). Logging or persisting the raw payload — easy to
do accidentally, since the raw body is already read for HMAC verification — would
silently violate the constraint.

## Decision

- **Proof upload is cut from the MLP.** Members self-report; no screenshots or
  documents are collected or stored. The Developer Guide's Phase-6 proof module,
  `member_consents` (for proof), and the `check_ins` proof_* columns are not
  built for MLP (may be revisited post-MLP if Desmond wants it, as a deliberate
  opt-in feature with the consent/expiry design already sketched).
- **The raw Paystack payload is never persisted or logged.** The webhook handler
  verifies HMAC on the raw body, then extracts only `reference`, `email`,
  `amount`, and `custom_fields`; the `authorization` object is discarded.
- The PRD's blanket "no screenshots" wording stands as-is (no amendment needed,
  since proof is out).

## Consequences

- The trust thesis is honored cleanly with no asterisk.
- No financial-account-identifying data enters the system from either uploads or
  payment payloads.
- If proof is reintroduced later, the PRD's "no screenshots" promise must be
  re-litigated first — it is a marketing commitment, not just a feature toggle.
