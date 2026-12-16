from queue_view import server

from .conftest import FakeSpacelift

RUN_ID = "01ABCDEFGHJKMNPQRSTVWXYZ00"


def test_snapshot_shape(store: server.Store) -> None:
    assert not store.ready()
    store.refresh()
    snap = store.snapshot()
    assert snap["spaceliftUrl"] == "https://example.app.spacelift.io"
    assert [n["run"]["id"] for n in snap["queues"]["POOL1"]] == ["R1", "R2", "R3"]
    assert snap["locks"]["total"] == 1
    assert store.ready()


def test_keeps_last_good_snapshot_on_error(fake: FakeSpacelift, store: server.Store) -> None:
    store.refresh()
    good = store.snapshot()["fetchedAt"]
    fake.fail = True
    store.refresh()
    snap = store.snapshot()
    assert snap["fetchedAt"] == good
    assert "error" in snap


def test_error_before_first_snapshot(fake: FakeSpacelift, store: server.Store) -> None:
    fake.fail = True
    store.refresh()
    snap = store.snapshot()
    assert "fetchedAt" not in snap
    assert "error" in snap


def test_lookup_is_cached(fake: FakeSpacelift, store: server.Store) -> None:
    store.lookup_run(RUN_ID)
    store.lookup_run(RUN_ID)
    assert sum(1 for q, _, _ in fake.calls if "run(id" in q) == 1
