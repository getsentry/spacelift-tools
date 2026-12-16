import json
import urllib.error
import urllib.request
from email.message import Message

import pytest


def get(url: str) -> tuple[int, Message, bytes]:
    try:
        with urllib.request.urlopen(url) as r:
            return r.status, r.headers, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.headers, e.read()


def test_index_and_static(base_url: str) -> None:
    status, headers, body = get(base_url + "/")
    assert status == 200
    assert b"/static/app.js" in body
    assert "default-src 'self'" in headers["Content-Security-Policy"]
    assert get(base_url + "/static/app.js")[0] == 200


@pytest.mark.parametrize("path", ["/static/../server.py", "/static/%2e%2e/server.py", "/static/missing.js"])
def test_static_rejects_other_files(base_url: str, path: str) -> None:
    assert get(base_url + path)[0] == 404


def test_snapshot_endpoint(base_url: str) -> None:
    status, _, body = get(base_url + "/api/snapshot")
    assert status == 200
    assert "POOL1" in json.loads(body)["queues"]


@pytest.mark.parametrize(
    ("run_id", "status"),
    [("01ABCDEFGHJKMNPQRSTVWXYZ00", 200), ("XXABCDEFGHJKMNPQRSTVWXYZ00", 404), ("not-a-run", 400)],
)
def test_run_lookup(base_url: str, run_id: str, status: int) -> None:
    assert get(base_url + "/api/runs/" + run_id)[0] == status


def test_health(base_url: str) -> None:
    assert get(base_url + "/healthz")[0] == 200
    assert get(base_url + "/readyz")[0] == 200
