# HC-F — Foundation and scope

## Purpose

High Council provides reusable orchestration for generation of interconnected, consistent synthetic data. A generation job can contain many dependent tasks, with parallel model sessions, controlled shared memory, validation and recoverability. The first model target is Qwen3.5-9B, but the model is replaceable.

## Normative rules

| ID | Rule |
|---|---|
| HC-F-001 | MUST separate engine mechanics, domain semantics, scenario lore and task instructions. |
| HC-F-002 | MUST be provider-agnostic; backend-specific behavior belongs in a provider adapter with explicit capabilities. |
| HC-F-003 | MUST prefer parallel execution of independent tasks; sequential execution is required where dependencies or consistency demand it. |
| HC-F-004 | MUST preserve durable, canonical world state; conversation history and model caches are not authoritative databases. |
| HC-F-005 | MUST prioritize correctness and user responsiveness over raw tokens/s or active agent count. |
| HC-F-006 | MUST be embeddable in a project; an external API/service may wrap the same engine contract later. |
| HC-F-007 | MUST make all privileged operations subject to deterministic authorization and resource policy, not model discretion. |
| HC-F-008 | MUST distinguish requested, proposed, validated, committed, rejected and blocked work. |

## Logical components

- **Council:** persistent logical control session; interprets rules, plans tasks, resolves ambiguous semantic conflicts, and proposes changes to scenario-level decisions.
- **Scheduler/dispatcher:** deterministic dependency graph, ready queue, leases, priorities, retries, budgets and admission control.
- **Worker pool:** independent generation sessions executing scoped tasks; dynamically sized.
- **Context Manager:** constructs versioned context envelopes and enforces visibility.
- **Shared State / Registry:** canonical facts, identities, uniqueness constraints, reservations, snapshots, task states and decision records.
- **Validation / Conflict Resolver:** deterministic checks first, semantic checks when required, Council escalation when ambiguous.
- **Adaptive Resource Manager:** hardware discovery, profiling, admission, safe scaling, user workload protection.
- **Providers:** model inference interface; capabilities, cancellation, limits, usage and runtime configuration.
- **Observability:** metrics, structured events, audit trail and resumability.

## Conceptual flow

Request -> Council plan -> deterministic scheduler -> scoped contexts -> parallel Workers -> candidate validation -> atomic state commit -> dependent tasks released. Conflicts go to a retry queue or Council. Resource Manager controls admission independently of model decisions.

The Council is a logical agent with persistent state, not necessarily a permanently occupied inference slot. Workers may share model weights but must have separate sequence state and logical histories. Running several concurrent requests does not by itself prove parallel inference.

## Non-goals for v0.1

No mandatory distributed cluster, vector database, Redis, message broker, autonomous agent recursion, general-purpose tool execution, full SaaS API, or multiple model replicas. Add only when the workload or existing repository justifies them.
