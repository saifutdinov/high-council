# Bootstrap prompt for Codex

Read `AGENTS.md`, all files under `rules/`, `IMPLEMENTATION.md`, and the examples. Treat them as High Council v0.1 architecture requirements, not as descriptions of code that already exists.

Inspect the current repository and, if accessible, the `loud-crowd` repository. Identify the existing stack, inference runtime, models, generation workflow, data structures and test setup. Do not modify loud-crowd unless it is in the authorized working scope. Document the fit and gaps, then prepare an incremental implementation plan with architecture decisions. If starting from an empty repository, prefer a minimal Go core and fake provider first.

Begin implementing the smallest testable engine foundation consistent with the rules: task graph, concurrent worker scheduling, clear provider/domain contracts, context envelopes and commit/idempotency semantics. Reuse existing code where suitable. Keep changes incremental and run relevant tests. Do not introduce optional distributed infrastructure without a demonstrated requirement.

The central target is one persistent logical Council plus an automatically sized pool of independent Worker contexts, preferably using shared Qwen3.5-9B weights. The system must enforce deterministic shared-state invariants and domain-specific context visibility, and scale up to a configurable 90% ceiling only when safe and beneficial. Verify actual concurrency and measured resources rather than hardcoding an agent count. Never claim real-model throughput without measurement.

If a capability or source repository is missing, make safe progress on the independent core and report the gap. Finish with the files changed, tests run, evidence, architectural decisions, deviations and next implementation steps. No deployment, destructive migration or push without applicable authorization.
