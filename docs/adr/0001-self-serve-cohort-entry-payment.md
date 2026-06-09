# 1. Self-serve Cohort Entry Payment (one transaction = one Member)

Date: 2026-06-09
Status: Accepted

## Context

The Core Platform Sequence Diagram shows the **Admin** completing the
cohort-entry payment, after which the webhook creates member accounts. The
Developer Guide §2.1, by contrast, has the **Member** filling a pre-payment form
and paying with their own email. These contradict, and the difference is
load-bearing: it determines whether one Paystack transaction maps to one Member
or to many, which in turn dictates the webhook payload shape and the idempotency
key.

The idempotency guard in the Developer Guide (`payment_references.reference`
unique → reject duplicates) only works correctly if one reference corresponds to
exactly one Member. An admin paying once for six people would silently onboard
only the first.

The problem brief frames the entire project as escaping admin bottleneck and
burnout at scale. Routing every enrolment through an admin payment step
reintroduces that bottleneck.

## Decision

Each Member pays the Cohort Entry Payment **individually** — one Paystack
transaction equals exactly one Member. The payer email in the `charge.success`
payload *is* the new Member. The sequence diagram's "Admin" payment lifeline is
treated as mislabeled.

Admin-driven enrolment survives as a **separate, no-payment path**
(`POST /admin/members`) for members who paid out-of-band or were grandfathered —
it does not go through Paystack.

To make onboarding crash-safe, the idempotency row carries a status:
`payment_references(reference UNIQUE, email, status, processed_at)` with
`status ∈ {RECEIVED, ONBOARDED}`. The webhook, in one transaction:
inserts-or-finds the reference; if `ONBOARDED`, acks and stops; if `RECEIVED`
(prior crash), re-attempts onboarding; if new, inserts `RECEIVED`, onboards, and
flips to `ONBOARDED`. Member creation is keyed on `paystack_reference` (unique)
so a re-attempt cannot double-create.

## Consequences

- One-reference-one-member keeps the idempotency guard correct.
- Enrolment scales without an admin in the loop — the project's core goal.
- A crash mid-onboarding self-heals on Paystack's webhook retry rather than
  silently losing a paying member.
- The `DataIntegrityViolationException` from a concurrent duplicate insert must
  be caught and treated as "duplicate → ack 200".
- `members` (or `cohort_memberships`) gains a unique `paystack_reference`.
- The sequence diagram should be corrected to show the Member on the payment
  lifeline.
