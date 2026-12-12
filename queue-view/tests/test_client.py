import pytest

from queue_view import server

from .conftest import ENDPOINT, FakeSpacelift

RUN_ID = "01ABCDEFGHJKMNPQRSTVWXYZ00"


def test_logs_in_once_and_reuses_token(fake: FakeSpacelift, store: server.Store) -> None:
    store.refresh()
    store.refresh()
    assert fake.logins == 1
    assert all(h.get("Authorization") == "Bearer jwt-1" for q, _, h in fake.calls if "apiKeyUser" not in q)


def test_retries_once_after_401_with_new_token(fake: FakeSpacelift, store: server.Store) -> None:
    fake.reject_next = 1
    store.refresh()
    assert fake.logins == 2
    assert "fetchedAt" in store.snapshot()


def test_logs_in_again_before_token_expires(fake: FakeSpacelift) -> None:
    now = [1000.0]
    client = server.Spacelift(ENDPOINT, "id", "secret", post=fake, clock=lambda: now[0])
    client.query(server.Q_POOLS)
    now[0] += server.TOKEN_TTL_SECONDS - 1
    client.query(server.Q_POOLS)
    assert fake.logins == 1
    now[0] += 2
    client.query(server.Q_POOLS)
    assert fake.logins == 2


def test_only_mutation_is_login(fake: FakeSpacelift, store: server.Store) -> None:
    store.refresh()
    store.lookup_run(RUN_ID)
    mutations = [q for q, _, _ in fake.calls if q.lstrip().startswith("mutation")]
    assert mutations
    assert all("apiKeyUser" in q for q in mutations)


@pytest.mark.parametrize(
    "endpoint",
    ["http://example.app.spacelift.io", "file:///etc/passwd", "https://example.com/path", "ftp://x"],
)
def test_rejects_unsafe_endpoints(endpoint: str) -> None:
    with pytest.raises(ValueError):
        server.Spacelift(endpoint, "id", "secret")


@pytest.mark.parametrize("endpoint", [ENDPOINT, ENDPOINT + "/", "http://127.0.0.1:9911"])
def test_accepts_endpoints(endpoint: str) -> None:
    server.Spacelift(endpoint, "id", "secret")
