# 6. REST over GraphQL for the member/admin/steward API

Date: 2026-06-14
Status: Accepted

## Context

The question came up whether GraphQL should serve "some parts" of the API, or
whether it is overengineering for the MLP.

GraphQL's core value is letting the *client* select fields and traverse a shared
object graph. That property is in direct tension with this platform's strongest
security decision:

- **Query-level visibility enforcement (PRD A6).** Progress Steward reads are
  constructor-projection queries that never select `amount`; reporting endpoints
  are class-level `@PreAuthorize("hasRole('ADMIN')")`; and **an architecture test
  fails CI if a steward-reachable controller method returns a type with an
  `amount` field.** The guarantee is "there is no in-memory object holding the
  amount to leak."

A single GraphQL `Member` type reached by many resolvers reintroduces exactly the
"shared DTO leaks amounts" failure mode A6 was written to eliminate — now at the
resolver layer, where field-level authorization is the most commonly-botched part
of GraphQL. It would also blind the CI architecture test, which inspects
controller return *types*, not "which field a steward asked for."

Beyond security, the workload does not call for GraphQL: a small number of
first-party clients, ~3 roles, and read shapes that are naturally role-specific.
The hard problems (webhook idempotency, JobRunr scheduling, subgroup healing,
audit lineage, CSV/Excel export, the Paystack webhook, OAuth callbacks, AI chat)
are RPC/document-shaped and gain nothing from GraphQL.

## Decision

- **The API stays REST.** Role-shaped endpoints (steward status view, member
  self view, admin full view) *are* the authorization boundary — a feature, not
  boilerplate to be abstracted away.
- The visibility spine is unchanged: constructor-projection queries that never
  select `amount` on steward paths, class-level admin gating on
  reporting/aggregate endpoints, and the CI architecture test as the structural
  guard.
- Where the mobile client wants a screen's data in one shaped call, satisfy it
  with **purpose-built read endpoints (BFF-style aggregates) shaped server-side**
  — never by letting the client pick fields off a shared entity. If a single
  entity needs a couple of field-shapes, use explicit DTOs (or `@JsonView`) with
  the shape chosen on the server.

## Consequences

- The query-layer privacy guarantee and its CI enforcement remain meaningful;
  authorization stays where it can be tested, not pushed into per-field resolver
  logic.
- No schema/resolver layer, no GraphQL N+1 concerns, no second authorization
  model layered on a Spring app that already has REST + method security.
- "One call per screen" is solved by server-shaped read endpoints, keeping field
  exposure a server decision.
- Revisit only if the platform later grows many heterogeneous third-party
  consumers over deeply nested, naturally-public read graphs — none of which hold
  for the MLP.
