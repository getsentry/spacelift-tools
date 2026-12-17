"""Prometheus text metrics for the queue snapshot.

The point is alerting on real work, not raw queue depth: drift detection runs
make up most of a busy queue, so a plain pending count stays high and noisy.
These gauges split the queue by tier and report how long the oldest run in
each tier has waited, which is what an alert should watch.
"""

from __future__ import annotations

from collections.abc import Iterable

# Same tiers, in the same order, as the page (static/app.js).
TIERS = ("running", "tracked", "preview", "other", "drift")

CONTENT_TYPE = "text/plain; version=0.0.4; charset=utf-8"


def tier_of(node: dict) -> str:
    run = node.get("run") or {}
    state = run.get("state")
    if state and state not in ("READY", "QUEUED"):
        return "running"
    if run.get("driftDetection"):
        return "drift"
    if run.get("type") == "TRACKED":
        return "tracked"
    if run.get("type") == "PROPOSED":
        return "preview"
    return "other"


def _escape(value: str) -> str:
    return value.replace("\\", "\\\\").replace("\n", "\\n").replace('"', '\\"')


def _labels(labels: dict[str, str]) -> str:
    if not labels:
        return ""
    return "{" + ",".join(f'{k}="{_escape(str(v))}"' for k, v in labels.items()) + "}"


def _num(value: float) -> str:
    return str(int(value)) if float(value).is_integer() else repr(float(value))


class _Writer:
    def __init__(self) -> None:
        self.lines: list[str] = []

    def gauge(self, name: str, help_text: str, samples: Iterable[tuple[dict[str, str], float]]) -> None:
        self.lines.append(f"# HELP {name} {help_text}")
        self.lines.append(f"# TYPE {name} gauge")
        for labels, value in samples:
            self.lines.append(f"{name}{_labels(labels)} {_num(value)}")

    def text(self) -> str:
        return "\n".join(self.lines) + "\n"


def _age(now: float, created: object) -> float:
    if isinstance(created, (int, float)) and created > 0:
        return max(0.0, now - float(created))
    return 0.0


def render(data: dict | None, now: float, fetched_at: float | None, last_refresh_ok: bool) -> str:
    """Render the latest snapshot (as built by server.build_snapshot) as metrics."""
    w = _Writer()
    w.gauge(
        "spacelift_queue_last_refresh_success",
        "1 if the last poll of Spacelift succeeded, 0 if it failed.",
        [({}, 1 if last_refresh_ok else 0)],
    )
    w.gauge(
        "spacelift_queue_snapshot_age_seconds",
        "Seconds since the last successful poll of Spacelift.",
        [({}, now - fetched_at)] if fetched_at is not None else [],
    )
    if data is None:
        return w.text()

    pools = [p for p in data.get("pools") or [] if p.get("id")]
    queues = data.get("queues") or {}

    def pool_labels(pool: dict) -> dict[str, str]:
        return {"worker_pool_id": str(pool.get("id")), "worker_pool_name": str(pool.get("name") or "")}

    w.gauge(
        "spacelift_queue_pool_pending_runs",
        "Runs waiting for a worker in the pool, as Spacelift reports it (drift included).",
        [(pool_labels(p), p.get("pendingRuns") or 0) for p in pools],
    )
    w.gauge(
        "spacelift_queue_pool_workers_busy",
        "Busy workers in the pool.",
        [(pool_labels(p), p.get("busyWorkers") or 0) for p in pools],
    )
    w.gauge(
        "spacelift_queue_pool_workers",
        "Workers in the pool.",
        [(pool_labels(p), p.get("workersCount") or 0) for p in pools],
    )

    counts: list[tuple[dict[str, str], float]] = []
    oldest: list[tuple[dict[str, str], float]] = []
    unlisted: list[tuple[dict[str, str], float]] = []
    for pool in pools:
        nodes = queues.get(str(pool.get("id"))) or []
        by_tier: dict[str, list[dict]] = {t: [] for t in TIERS}
        for node in nodes:
            by_tier[tier_of(node)].append(node)
        # The API lists only the first 500 queue positions. Like the page, count the
        # rest of the pool's waiting runs as drift, so tier="drift" is the real total.
        waiting_listed = sum(len(by_tier[t]) for t in TIERS if t != "running")
        past_listed = max(0, (pool.get("pendingRuns") or 0) - waiting_listed)
        unlisted.append((pool_labels(pool), past_listed))
        for tier in TIERS:
            labels = {**pool_labels(pool), "tier": tier}
            runs = by_tier[tier]
            counts.append((labels, len(runs) + (past_listed if tier == "drift" else 0)))
            ages = [_age(now, (n.get("run") or {}).get("createdAt")) for n in runs]
            oldest.append((labels, max(ages, default=0.0)))

    w.gauge(
        "spacelift_queue_runs",
        "Runs in the pool's queue by tier: running, tracked, preview, other or drift. "
        "Drift includes the pending runs past the 500 positions the API lists.",
        counts,
    )
    w.gauge(
        "spacelift_queue_oldest_run_age_seconds",
        "Age of the oldest run in the pool's queue for each tier; 0 when the tier is empty.",
        oldest,
    )
    w.gauge(
        "spacelift_queue_unlisted_runs",
        'Pending runs past the 500 queue positions the API returns. Already counted in tier="drift".',
        unlisted,
    )

    locks = data.get("locks") or {}
    lock_items = locks.get("items") or []
    w.gauge(
        "spacelift_queue_lock_waiting_runs",
        "Queued non-drift runs waiting for their stack's lock rather than for a worker.",
        [({}, locks.get("total") or 0)],
    )
    w.gauge(
        "spacelift_queue_lock_oldest_run_age_seconds",
        "Age of the oldest run waiting on a stack lock (first 100 checked); 0 when none.",
        [({}, max((_age(now, (i.get("run") or {}).get("createdAt")) for i in lock_items), default=0.0))],
    )
    return w.text()
