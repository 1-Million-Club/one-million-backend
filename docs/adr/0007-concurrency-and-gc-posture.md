# 7. Concurrency and GC posture: framework defaults, not hand-tuning

Date: 2026-06-14
Status: Accepted

## Context

The question came up whether the MLP should hand-manage threads or tune the
garbage collector to meet the 5,000+ member scale target — or whether that is
overengineering.

The workload decides this. The 5,000 figure is *total* members, not concurrent;
member actions are human-paced (a check-in, a login, a chat turn) and the work is
overwhelmingly **I/O-bound** — Postgres, Paystack, SMTP, Gemini Flash. There is
no CPU-bound hot path and no evidence of a GC or thread-contention problem. The
stack already provides the right primitives: Spring MVC thread-per-request on
Tomcat, JobRunr's own worker pool, and Spring Modulith's async-after-commit event
listeners (`@ApplicationModuleListener`).

The real risk at this size is not "too few threads" — it is **a slow external
call holding a request thread**, and an unbounded async pool turning one hung
Gemini/Paystack/SMTP call into thread exhaustion.

## Decision

**Threads — use the framework, do not hand-roll:**
- No bespoke `Thread`/`ExecutorService` per task, no custom concurrency plumbing,
  no reactive/WebFlux rewrite. Tomcat's default request pool is not the
  bottleneck at this scale.
- **Keep the `charge.success` webhook (and check-in) response fast.** Do the
  transactional work, then emit the domain event; email/notification/AI side
  effects run on Modulith's **async-after-commit** listeners or as JobRunr jobs —
  never inline on the request thread. (Consistent with ADR 0003's split: JobRunr
  for scheduling, Modulith events for cross-module side effects.)
- **Every outbound call is bounded and timed out.** Paystack verify, Gemini
  Flash, and SMTP get explicit connect+read timeouts and run on **bounded** pools.
  This is the one threading discipline that actually matters here.
- JobRunr owns its worker pool via configuration; do not manage those threads.

**GC — default G1, sized to the container, no tuning:**
- Keep JDK 17's default **G1**. Do not select a collector or set pause-time/`-XX`
  flags without a profiler showing a problem — blind tuning creates the problem it
  claims to solve.
- Because the app is containerized, set the heap relative to the container limit
  so the JVM does not misjudge available memory:
  `-XX:MaxRAMPercentage=75.0`. That is the entire GC configuration until
  measurement says otherwise.

## Consequences

- Concurrency and GC are framework/runtime concerns, not application code —
  fewer places for bugs, nothing to maintain.
- The webhook stays within Paystack's retry window because slow side effects are
  off the response path; the bounded-pool + timeout rule caps the blast radius of
  a hung dependency.
- Performance decisions are deferred to *measurement*: if a real bottleneck
  appears, profile first, then tune the specific thing.
- Forward note (not adopted now): if the platform later moves to JDK 21 /
  Spring Boot 3.2+, `spring.threads.virtual.enabled=true` gives cheap concurrency
  for blocking I/O with no code change. Not worth a JDK upgrade for that reason
  alone at MLP scale.
