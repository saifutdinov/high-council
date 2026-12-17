# HC-R — Adaptive resource management

## Objective

Maximize useful validated objects per second (or other domain-defined useful work) while respecting the user's workload and system limits. Default upper utilization target is 90% where a percentage is meaningful; it is NOT a minimum, a guarantee of responsiveness, or permission to consume all remaining capacity. CPU, GPU, memory, I/O and thermal constraints are evaluated independently.

| ID | Rule |
|---|---|
| HC-R-001 | MUST discover effective hardware and runtime limits before admission: CPU topology/quota, RAM or unified memory, accelerator/VRAM, storage, provider concurrency and context limits. |
| HC-R-002 | MUST measure model baseline and incremental cost of concurrent sequences with representative input/output lengths; do not assume memory is linear or weights are duplicated. |
| HC-R-003 | MUST derive worker concurrency from resource availability, provider capability, queued work, control-plane capacity and measured throughput. No fixed mandatory worker count. |
| HC-R-004 | MUST protect user/other application workload; reduce admission promptly when pressure, interactive latency or thermal conditions worsen. |
| HC-R-005 | MUST enforce configurable ceilings and minimum absolute reserves; a percentage alone is insufficient on small machines. |
| HC-R-006 | MUST avoid OOM, sustained swap thrashing, thermal throttling and disk exhaustion. Do not treat swap as normal inference capacity. |
| HC-R-007 | MUST scale up gradually using measured gains, scale down on pressure and use hysteresis/cooldowns to avoid oscillation. |
| HC-R-008 | MUST be able to pause all new worker requests, drain/cancel safely and resume from committed state. |
| HC-R-009 | MUST report when a metric is unavailable or capacity cannot be changed dynamically; use conservative fallback. |
| HC-R-010 | MUST account for Council and validators within the same inference/resource budget if they use the same hardware/provider. |
| HC-R-011 | MUST profile by hardware, model revision, quantization, runtime version, context length, workload and concurrency. Invalidate outdated profiles. |
| HC-R-012 | MUST use deterministic resource controls, not LLM decisions. Never modify OS priority, restart shared inference services or change system settings without applicable permission. |

## Resource discovery

Support via adapters: Linux (including cgroups/cpuset/quota, memory pressure and optional NUMA), macOS (including Apple Silicon unified memory and memory pressure), and other systems when justified. Distinguish total physical memory, effective limit, available/reclaimable memory, pressure and swap activity. On unified memory do not double count RAM and GPU memory. Accelerator telemetry may be missing; expose capability flags. Disk capacity reserve is different from I/O pressure; do not target 90% disk utilization.

## Admission and scaling

A planning estimate for memory on a discrete-memory system:

`usable_budget = min(effective_memory_limit * target_fraction, effective_memory_limit - absolute_reserve) - non_engine_memory - engine_baseline`

The actual implementation must avoid double-counting reclaimable caches, apply a measured safety margin, account for model weights, context/KV or other sequence state, scratch buffers and peak prefill/batching allocations. Model costs may be nonlinear; validate against observations and provider limits. Memory admission must reject or defer tasks with excessive context before inference.

1. Discover resources and current workload; establish a safe baseline.
2. Load or connect to a model if permitted. Determine actual simultaneous sequence capacity and memory behavior. A remote provider uses quota/rate limits rather than local inference hardware estimates.
3. Start with one worker and logical Council capacity, or pause if no safe slot is available.
4. Measure validated throughput, latency, failures, pressure, and model metrics. Increase concurrency one step only after a stable observation window and useful gain.
5. Hold or decrease if marginal throughput gain is insignificant, queue is empty, quality falls, or user/resource pressure rises. Critical pressure immediately stops new admission; graceful drain is preferred unless cancellation is required for safety.
6. Persist profiles; periodically re-evaluate after conditions improve. Use cooldowns and multiple stable samples for scale-up, not for emergency scale-down.

The scheduler can vary active requests even if the provider has a fixed maximum slot count. If increasing actual slot capacity requires restart, drain and use explicit runtime lifecycle policy; otherwise keep within the configured maximum. A persistent Council session may reuse an idle slot; ensure its progress is not starved by long-running workers.

## Runtime profiles

Example presets: background (30%), comfort (60%), balanced (75%), performance (90%), adaptive (up to 90%, default). All are configurable project policy; not measured universal thresholds. User workload protection overrides every preset. On shared/remote servers respect administrator quotas and unrelated services. Missing telemetry means conservative sizing and transparent reporting.
