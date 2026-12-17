# High Council — Agent Instructions

Version: 0.1.0-draft | Status: initial architecture contract

High Council is a reusable, adaptive, stateful multi-agent generation engine. Its first integration target is `loud-crowd`. The engine must run multiple independent generation sessions using a shared model where the runtime supports it, maintain a canonical shared state, isolate local and private context, and adapt concurrency to measured resources without degrading the user's work.

## Required reading

Before designing or modifying implementation, read these files in order:

1. `rules/00-foundation.md`
2. `rules/01-orchestration.md`
3. `rules/02-context-state.md`
4. `rules/03-consistency.md`
5. `rules/04-resources.md`
6. `rules/05-integration.md`
7. `rules/06-validation-observability.md`
8. `rules/07-loud-crowd.md` (for the first domain adapter)
9. `rules/08-contract-evolution.md` (all phases). Update `docs/integration/journal.md` after every stage.

`examples/config.yaml` and `examples/contracts.json` are illustrative, not claims about existing runtime configuration or finalized APIs. `IMPLEMENTATION.md` defines suggested delivery phases and acceptance tests. `CODEX-PROMPT.md` is an optional bootstrap prompt for the local coding session.

## Working rules

- MUST inspect the existing repository, instructions, dependencies, tests, runtime and configuration before changing files. Do not invent existing architecture or overwrite unrelated work.
- MUST treat MUST/MUST NOT clauses as normative; SHOULD clauses may be deviated from with a recorded reason. Examples are not normative unless a rule explicitly says otherwise.
- MUST keep the engine domain-agnostic and provider-agnostic; the loud-crowd semantics belong in its adapter. Prefer Go for the engine if starting from scratch, standard library first, and justify new dependencies.
- MUST preserve one authoritative canonical state per world, use explicit entity ownership and atomic validation/commit, and keep the model out of deterministic integrity checks.
- MUST provide one logical Council session and a dynamically sized pool of Worker sessions. Do not equate logical agents with OS processes or require multiple copies of model weights.
- MUST enforce the resource budget programmatically. The 90% target is a configurable ceiling, not a goal to saturate every resource. User responsiveness and safety take precedence.
- MUST implement real concurrency where supported; never claim it based on concurrent client requests alone. Measure server-side execution and validated throughput.
- MUST not let model output execute arbitrary SQL, shell commands, or change permissions, policies or resource limits. Treat generated content as untrusted data.
- MUST add tests for concurrency, conflicts, retries, recovery, visibility and resource policy before claiming a feature complete. Report unsupported capabilities and remaining blockers.
- MUST avoid unnecessary infrastructure; start with the smallest implementation that satisfies the rules. No deployment, destructive migration, push or external data transfer without the applicable authorization.
- MUST record material architectural choices and deviations in a local decision log or existing ADR mechanism. Never fabricate successful execution or benchmarks.

## Precedence

Platform/security/explicit user constraints > engine invariants > domain policies > scenario rules > task instructions > model suggestions. Domain or scenario rules may strengthen but never weaken engine invariants. A conflict at the same authority level must be made explicit; do not silently invent a resolution.

## Completion definition

A task is complete only when the expected validated output is durably committed, its provenance and task status are recorded, and required checks pass. Partial results, blocked tasks and rejected candidates must be explicitly distinguishable from success.
