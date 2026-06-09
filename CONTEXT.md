# 1 Million Club — Context Glossary

The canonical language of the 1MC platform. This is a glossary, not a spec —
no implementation details. When a term here conflicts with how someone speaks,
the glossary wins until deliberately changed.

## Terms

### Member
A participant in the Club working toward the GHS 1,000,000 goal. Identified by a
`1MC-XXXXX` **Member Code**. A Member self-reports investment activity; the
platform never holds or processes their funds.

### Admin
Desmond and support staff. Full visibility over all Member data including
amounts. Manages cohorts, subgroups, and steward assignments. An Admin is *not*
the payer for membership — see [[Cohort Entry Payment]].

### Progress Steward
A rotational role held by a Member within a Subgroup. Sees subgroup check-in
**status** (checked-in / not-checked-in) only — never amounts, never financial
data, never member detail beyond their own subgroup.

### Cohort Entry Payment
The one-time membership fee a **Member pays individually** for themselves via
Paystack (self-serve — one Paystack transaction equals exactly one Member).
This is the *only* money the platform touches. It is never a Member's investment
funds. An Admin never pays it on a Member's behalf; admin-added members are a
separate no-payment path.

**Provisioning invariant:** a Member account comes into existence *only* through
a Cohort Entry Payment (or the explicit Admin no-payment path). No other flow
creates a Member. In particular, signing in with Google/Apple never creates an
account — OAuth is an authentication method against an already-paid Member, never
a registration path. An unknown OAuth email is bounced to payment, not enrolled.

### Check-In
A Member's self-reported investment record for one period. Trust-based: no
screenshot, transaction reference, or proof is required. Carries an `amount`.

### Check-In Status
A *projection* of a Check-In to a single fact — checked-in vs. not-checked-in
for a period — with **no amount**. This is a distinct concept from the Check-In
itself, not a filtered view of it: the amount column is never selected on any
path a Progress Steward can reach. Stewards see Status; Members and Admins see
the full Check-In (own / all respectively).

### Check-In Revision
An append-only record of every mutation to a Check-In (create / edit / delete),
capturing the prior values, who changed it, when, and why. A Check-In is never
destructively updated or hard-deleted — the current `check_ins` row is a
snapshot; the revision log is the lineage. A "delete" is a soft-delete revision.

### Proof of Contribution
A screenshot or document evidencing a deposit. **Out of scope for MLP.** The
platform is trust-based: Members self-report and never submit proof. Storing a
deposit screenshot would itself be financial-account-identifying data, which the
trust constraint forbids. (Tech Reqs §2 floats optional proof; the MLP
deliberately declines it — see [[Check-In]].)

### Cohort
A group of ~60–100 Members sharing a start date and check-in cadence.

### AI Assistant
An educational financial-literacy chatbot (Gemini Flash). Scoped to a fixed list
of financial-math topics + general education; it gives **education, never advice**
— the platform is not an investment product. Two enforcement layers: it is
*architecturally* unable to read Member data (the `ai` module depends only on
`common`), and an "educational only — not financial advice" disclaimer is
appended **in code** to every response so a prompt jailbreak cannot strip it.
Out-of-scope questions are declined gracefully (no admin escalation at MLP). Chat
history is per-Conversation, retained 90 days.


### Subgroup
A ~6-Member accountability unit within a Cohort, grouped by investment frequency
and amount band. Hosts one active Progress Steward.
