# HC-A — Integration and provider abstractions

| ID | Rule |
|---|---|
| HC-A-001 | MUST expose a reusable engine contract and keep domain-specific types and rules behind adapters. |
| HC-A-002 | MUST support explicit provider capability discovery/configuration: concurrent requests, context limits, model identity, cancellation, structured output, usage, health and resource telemetry. Unknown capability must remain unknown until verified. |
| HC-A-003 | MUST allow independent logical sessions on one loaded model when supported; use replicas only if justified by benchmarks or isolation requirements. |
| HC-A-004 | MUST validate provider responses independently even if provider offers structured output. |
| HC-A-005 | MUST distinguish configuration owned by the engine from configuration owned by an external runtime. Do not silently override an externally managed server. |
| HC-A-006 | MUST keep the integration usable without forcing a distributed deployment or extra service dependencies. |
| HC-A-007 | MUST version public contracts, rule schemas, persisted states and migrations; fail clearly on unsupported versions. |
| HC-A-008 | MUST NOT transmit private context externally without the authorized provider/data policy. Local inference is the default target for loud-crowd. |

## Suggested interfaces (conceptual, not existing code)

- `Engine`: start/pause/resume/cancel run; query run and task status.
- `DomainAdapter`: declare task types/schemas, deterministic constraints, context resolution, visibility, planning/dependency semantics, entity ownership and useful throughput metric.
- `Provider`: capabilities, generate, usage, cancellation/health where supported. Provider lifecycle control is separate and optional.
- `StateStore`: atomic task transitions, leases, reservations, snapshots, commit and audit.
- `ContextBuilder`: build bounded authorized context for task and actor.
- `ResourceMonitor`: effective limits, current pressure and observations.
- `AdmissionController`: compute effective concurrency and budget; permit/release requests.
- `Validator`: deterministic validation and optional bounded semantic review.

An implementation may combine interfaces if the contract stays testable. Keep runtime vendor types out of the domain contract. Use typed payloads and schema versioning instead of arbitrary tool commands.

## Provider targets

Initial model: Qwen3.5-9B, using the actual installed runtime selected after inspection. Ollama and llama.cpp are candidate local adapters; other OpenAI-compatible or remote providers may be added when needed. Verify installed version, exact model identifier, quantization, context limits and batching/concurrency support from runtime documentation and local measurements. Do not assume a YAML setting directly configures those runtimes. Some providers allocate context per slot; others allocate a total pool or use dynamic memory. Some queue requests rather than execute simultaneously.

## Integration modes

Start with an in-process Go module if the existing project architecture permits. An API server, CLI or remote worker can later wrap the same contracts; do not require HTTP or a separate process for the first integration. Use existing database, migration, logging and metrics mechanisms where appropriate. Avoid circular dependency between engine and domain adapter.

## Security and operations

Generated text, lore, memories and task candidates are untrusted data. No arbitrary execution of generated code, SQL, shell, network calls or tool requests. Use parameterized storage operations and typed allowlisted actions. Restrict resource monitoring to necessary system metrics, avoid collecting personal application content, and redact secrets and private scenario context from logs. Apply project authorization to state reads/writes; no destructive migration, push or deployment without approval.
