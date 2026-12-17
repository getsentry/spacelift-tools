import re

import pytest

from queue_view import metrics, server

from .conftest import FakeSpacelift
from .test_http import get

POOL = 'worker_pool_id="POOL1",worker_pool_name="default"'


def samples(text: str) -> dict[str, float]:
    out = {}
    for line in text.splitlines():
        if line and not line.startswith("#"):
            name, value = line.rsplit(" ", 1)
            out[name] = float(value)
    return out


def node(rid: str, *, state: str = "READY", typ: str = "TRACKED", drift: bool = False, created: float = 0) -> dict:
    return {"run": {"id": rid, "state": state, "type": typ, "driftDetection": drift, "createdAt": created}}


@pytest.mark.parametrize(
    ("n", "tier"),
    [
        (node("a", state="APPLYING"), "running"),
        (node("b", drift=True), "drift"),
        (node("c", state="QUEUED", drift=True, typ="PROPOSED"), "drift"),
        (node("d"), "tracked"),
        (node("e", typ="PROPOSED"), "preview"),
        (node("f", typ="TASK"), "other"),
    ],
)
def test_tier_of_matches_page(n: dict, tier: str) -> None:
    assert metrics.tier_of(n) == tier


def test_render_splits_tiers_and_ages() -> None:
    data = {
        "pools": [
            {"id": "P", "name": "main", "pendingRuns": 704, "busyWorkers": 3, "workersCount": 3},
        ],
        "queues": {
            "P": [
                node("r1", state="APPLYING", created=900),
                node("t1", created=400),
                node("t2", created=700),
                node("p1", typ="PROPOSED", created=950),
                node("d1", drift=True, created=100),
                node("d2", drift=True, created=200),
            ]
        },
        "locks": {"total": 2, "items": [{"run": {"createdAt": 600}}, {"run": {"createdAt": 800}}]},
    }
    s = samples(metrics.render(data, now=1000, fetched_at=990, last_refresh_ok=True))
    pool = 'worker_pool_id="P",worker_pool_name="main"'
    assert s[f'spacelift_queue_runs{{{pool},tier="tracked"}}'] == 2
    assert s[f'spacelift_queue_runs{{{pool},tier="preview"}}'] == 1
    # 2 listed drift runs plus the 699 pending runs past what the API lists
    assert s[f'spacelift_queue_runs{{{pool},tier="drift"}}'] == 701
    assert s[f'spacelift_queue_runs{{{pool},tier="other"}}'] == 0
    assert s[f'spacelift_queue_oldest_run_age_seconds{{{pool},tier="tracked"}}'] == 600
    assert s[f'spacelift_queue_oldest_run_age_seconds{{{pool},tier="drift"}}'] == 900
    assert s[f'spacelift_queue_oldest_run_age_seconds{{{pool},tier="other"}}'] == 0
    # 704 pending, 5 of them listed (everything but the running one)
    assert s[f"spacelift_queue_unlisted_runs{{{pool}}}"] == 699
    assert s[f"spacelift_queue_pool_pending_runs{{{pool}}}"] == 704
    assert s[f"spacelift_queue_pool_workers_busy{{{pool}}}"] == 3
    assert s["spacelift_queue_lock_waiting_runs"] == 2
    assert s["spacelift_queue_lock_oldest_run_age_seconds"] == 400
    assert s["spacelift_queue_snapshot_age_seconds"] == 10
    assert s["spacelift_queue_last_refresh_success"] == 1


def test_render_before_first_poll() -> None:
    text = metrics.render(None, now=1000, fetched_at=None, last_refresh_ok=False)
    assert samples(text) == {"spacelift_queue_last_refresh_success": 0}
    assert "# TYPE spacelift_queue_snapshot_age_seconds gauge" in text


def test_label_values_are_escaped() -> None:
    data = {"pools": [{"id": "P", "name": 'a"b\\c\nd', "pendingRuns": 0}], "queues": {}, "locks": {}}
    text = metrics.render(data, now=0, fetched_at=0, last_refresh_ok=True)
    assert 'worker_pool_name="a\\"b\\\\c\\nd"' in text


def test_every_sample_has_help_and_type() -> None:
    data = {"pools": [{"id": "P", "name": "x"}], "queues": {"P": [node("t")]}, "locks": {}}
    text = metrics.render(data, now=10, fetched_at=5, last_refresh_ok=True)
    declared = set(re.findall(r"^# TYPE (\S+) gauge$", text, re.M))
    helped = set(re.findall(r"^# HELP (\S+) ", text, re.M))
    used = {re.split(r"[{ ]", line, maxsplit=1)[0] for line in text.splitlines() if line and not line.startswith("#")}
    assert used <= declared == helped


def test_metrics_endpoint(base_url: str) -> None:
    status, headers, body = get(base_url + "/metrics")
    assert status == 200
    assert headers["Content-Type"].startswith("text/plain; version=0.0.4")
    s = samples(body.decode())
    assert s[f'spacelift_queue_runs{{{POOL},tier="running"}}'] == 1
    assert s[f'spacelift_queue_runs{{{POOL},tier="preview"}}'] == 1
    # 1 listed drift run plus 1 of the pool's 3 pending runs that the queue doesn't list
    assert s[f'spacelift_queue_runs{{{POOL},tier="drift"}}'] == 2
    assert s["spacelift_queue_lock_waiting_runs"] == 1
    assert s["spacelift_queue_last_refresh_success"] == 1


def test_failed_refresh_is_reported(fake: FakeSpacelift, store: server.Store) -> None:
    store.refresh()
    fake.fail = True
    store.refresh()
    s = samples(store.metrics_text())
    assert s["spacelift_queue_last_refresh_success"] == 0
    # the last good snapshot is still reported
    assert s[f'spacelift_queue_runs{{{POOL},tier="preview"}}'] == 1
