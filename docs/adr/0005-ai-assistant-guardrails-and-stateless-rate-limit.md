# 5. AI assistant: architectural guardrails, soft moderation, stateless rate limit

Date: 2026-06-09
Status: Accepted

## Context

The MLP ships a Gemini-Flash educational assistant (Dev Guide §7). Three design
points needed deciding, and one contradicted decisions made elsewhere:

1. **Guardrails on a non-advisor.** Tech Reqs RULES: "App does not present itself
   as an investment product." Dev Guide §7.2 leans entirely on the system prompt
   to prohibit personalised advice — but a prompt is a soft, jailbreakable
   guardrail. For a product that legally is not an advisor, "the prompt asked it
   not to" is thin protection.
2. **Undesigned edges.** Open Questions #2 (Vertex outage), #3 (content
   moderation), #4 (escalation) were unresolved.
3. **In-memory rate limiter.** Dev Guide §7.4 used a `ConcurrentHashMap`
   counter reset by a scheduled job — per-instance state that is wrong under
   horizontal scaling, wiped on restart, and contradicts the project's
   Postgres-for-everything / no-Redis stance (and the JobRunr reset job would
   only reset the node it ran on).
4. **Scope drift.** Three docs listed three slightly different topic scopes.

## Decision

**Guardrails — two deterministic layers behind the soft prompt:**
- **Architectural data isolation** — the `ai` module depends only on `common`,
  so the assistant has no code path to Member data. PRD §3.8 ("not connected to
  personal investment data") holds by construction. Asserted in `ModularityTest`.
- **Code-appended disclaimer** — every response is wrapped with "educational
  only — not financial advice" in code, so a jailbreak cannot strip it.

**Edge behaviour (MLP):**
- Out-of-scope/unanswerable → **decline gracefully**, point to the learning hub.
  No admin escalation (Open Q #4).
- **Prompt + log, no input pre-filter** (Open Q #3) — the data-isolation
  guarantee caps blast radius; declined turns are logged for later review.
- Vertex AI outage → **503 + friendly body**; frontend disables chat input
  (Open Q #2). No retry storm.

**Rate limit — stateless, in Postgres:** no in-memory counter, no reset job. The
daily cap is a `COUNT` over `ai_chat_logs` (`role = 'USER'`) scoped to the
member's local day via `zone_id`. Threshold stays externalized
(`ai.assistant.rate-limit`, exact value still pending Desmond).

**Canonical topic scope = Business Rules §7:** future value, present value,
amortization, ordinary annuity (FV), annuity due (PV of annuity) + general
financial education. The system prompt and all docs cite this list.

## Consequences

- "Not advice / not connected to member data" is enforced by architecture +
  code, not just a prompt — appropriate for the product's legal posture.
- Rate limiting is correct across instances and restarts with no second source
  of truth; it reuses data already stored and respects per-member timezone.
- No moderation pipeline is built at MLP — a deliberate trade-off justified by
  the data-isolation guarantee; revisit if abuse appears.
- `ai_chat_logs` gains `conversation_id`; history is bounded on load and swept at
  90 days (privacy + growth control), consistent with the "privacy is a priority"
  rule.
