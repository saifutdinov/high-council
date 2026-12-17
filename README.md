# High Council

A Go library that runs many dependent LLM generations over one shared, consistent state.

You describe the work as a graph of tasks. The engine dispatches the tasks whose dependencies are committed, shows each one only the facts it is allowed to see, validates every answer in code, and commits it atomically to SQLite. After a crash it resumes from what is already committed.

> **Status: paused since 17 December 2026.** Experimental, `0.1.0-draft`, no production users. It works and is tested against fake providers; a small Ollama model was used for live checks. See [why it is paused](TASKS.md#пауза-с-17122026).

## What it does

- **Task graph** with cycle detection, bounded attempts, backoff, cancellation and resume.
- **Canonical state** in SQLite: leases with fencing tokens, idempotent commit, world-wide unique keys.
- **Private viewpoints:** each task has an actor; facts of other actors do not reach its prompt.
- **Provenance:** which validator, model, rules and input revisions produced a result.
- **Admission control:** the number of workers follows memory, CPU, swap, disk, I/O and thermal readings, and stops on an unknown critical signal.
- **Provider- and domain-agnostic:** you implement `Generate`, `Context` and `Validate`.

The "Council" is not a model session yet. Today it is a check of a proposed plan (`PlanPolicy.Check`) and a durable decision log; the host does the planning.

## Where it fits

| Use | What the engine gives |
|---|---|
| Synthetic datasets and organisations (people, departments, relationships) | Unique names and numbers under concurrency, valid references, no self-contradicting keys |
| Game and fiction worlds (places, characters, relationships) | One canonical fact per thing, different private opinions about it |
| Simulations with several actors (surveys, role play, negotiation drills) | An actor's prompt is built only from what that actor knows |
| Long batch pipelines (labelling, extraction, translation with a glossary) | Checkpoints, retries, no duplicate commit after a crash |
| Local inference on a personal computer | The run backs off when the machine is under pressure |

It does not fit a single prompt, a chat agent with tools, a distributed multi-host scheduler (state is one SQLite file) or untrusted multi-tenant use (authorisation is the host's job).

**Expect little speed-up on a small machine.** On a Mac M1 with `qwen3.5:9b`, four Ollama slots gave +18% throughput over one: the requests share one compute unit. See the [measurement](docs/analysis/ollama-slots.md). The value here is consistency and recovery.

## Quick start

Requires Go 1.27.5. The module path is still local (`high-council`), so clone the repository rather than `go get` it.

```sh
git clone https://github.com/saifutdinov/high-council
cd high-council
go test ./...
```

[example_test.go](example_test.go) is a complete runnable example: two dependent tasks, a fake model and a domain. For durable runs use `OpenDatabase`, `Create` or `Resume`, then `Execute`. The contracts of each feature are in [usage notes](docs/usage.md).

## Layout

| Path | Contents |
|---|---|
| `*.go` | Engine: dispatch, durability, admission, resource sensors |
| `internal/registry` | SQLite state |
| `adapter/ollama` | Provider for a local Ollama server |
| `adapter/loudcrowd` | Sample domain: a synthetic company, its people and survey answers |
| `rules/` | The architecture contract (the target, not all of it is implemented) |
| `docs/adr/` | Decisions, in Russian |

## Where it can improve

In rough order of value to a new user.

1. **Installable module:** move to the `github.com/saifutdinov/high-council` module path and tag a version.
2. **Output schema per task:** `Envelope` carries only text, and the Ollama adapter's format is fixed per provider.
3. **References across runs:** a new run cannot depend on facts committed by an earlier one. This blocks "generate once, query many times".
4. **More providers:** only Ollama today; an OpenAI-compatible adapter would cover most servers.
5. **A real Council:** planning and bounded replanning by a model; plans are immutable now.
6. **Semantic validation and quarantine:** contradictions in free text are not detected.
7. **Versioned corrections** of committed facts, with revalidation of what depends on them.
8. **Scale:** the whole plan is one record and dispatch scans all tasks; tens of thousands of tasks are untested.
9. **Sensors and metrics:** no native GPU or VRAM readings, Linux sensors are mostly tested on fixtures, no token counts or latency percentiles.

## Development

```sh
go test -race ./...
go vet ./...
golangci-lint run
```

Status and history are in [TASKS.md](TASKS.md), design in [PROJECT_GRAPH.md](PROJECT_GRAPH.md), phases in [ROADMAP.md](ROADMAP.md).

## License

[MIT](LICENSE)
