import threading
from collections.abc import Iterator
from http.server import ThreadingHTTPServer

import pytest

from queue_view import server

ENDPOINT = "https://example.app.spacelift.io"


class FakeSpacelift:
    """Stands in for http_post_json and answers by query text."""

    def __init__(self):
        self.calls = []
        self.logins = 0
        self.reject_next = 0
        self.fail = False

    def __call__(self, url, body, headers, timeout=30):
        q = body["query"]
        self.calls.append((q, body.get("variables"), headers))
        if "apiKeyUser" in q:
            self.logins += 1
            return 200, {"data": {"apiKeyUser": {"jwt": f"jwt-{self.logins}"}}}
        if self.reject_next:
            self.reject_next -= 1
            return 401, {}
        if self.fail:
            return 500, {}
        if "workerPools" in q:
            return 200, {
                "data": {
                    "workerPools": [
                        {
                            "id": "POOL1",
                            "name": "default",
                            "pendingRuns": 3,
                            "busyWorkers": 1,
                            "workersCount": 1,
                            "schedulableRunsCount": 3,
                        }
                    ]
                }
            }
        if "searchSchedulableRuns" in q:

            def node(pos, rid, drift, typ, st):
                return {
                    "position": pos,
                    "stackId": "s",
                    "stackName": "S",
                    "run": {"id": rid, "type": typ, "state": st, "driftDetection": drift, "createdAt": 1},
                }

            return 200, {
                "data": {
                    "workerPool": {
                        "searchSchedulableRuns": {
                            "edges": [
                                {"node": node(1, "R1", False, "TRACKED", "APPLYING")},
                                {"node": node(2, "R2", False, "PROPOSED", "READY")},
                                {"node": node(3, "R3", True, "PROPOSED", "READY")},
                            ]
                        }
                    }
                }
            }
        if "searchRuns" in q:
            return 200, {
                "data": {
                    "searchRuns": {
                        "total": 1,
                        "edges": [
                            {
                                "node": {
                                    "run": {"id": "R9", "state": "QUEUED", "type": "TRACKED", "createdAt": 1},
                                    "stack": {
                                        "id": "s2",
                                        "name": "S2",
                                        "blocker": {
                                            "id": "R8",
                                            "state": "UNCONFIRMED",
                                            "type": "TRACKED",
                                            "createdAt": 1,
                                            "driftDetection": False,
                                        },
                                    },
                                }
                            }
                        ],
                    }
                }
            }
        if "run(id" in q:
            rid = body["variables"]["id"]
            return 200, {
                "data": {
                    "run": None
                    if rid.startswith("X")
                    else {"id": rid, "state": "FINISHED", "type": "TRACKED", "driftDetection": False, "createdAt": 1}
                }
            }
        return 200, {"errors": [{"message": "unknown query"}]}


@pytest.fixture
def fake() -> FakeSpacelift:
    return FakeSpacelift()


@pytest.fixture
def store(fake: FakeSpacelift) -> server.Store:
    client = server.Spacelift(ENDPOINT, "id", "secret", post=fake)
    return server.Store(client, server.ui_url(ENDPOINT), interval=60)


@pytest.fixture
def base_url(store: server.Store) -> Iterator[str]:
    store.refresh()
    httpd = ThreadingHTTPServer(("127.0.0.1", 0), server.make_handler(store))
    threading.Thread(target=httpd.serve_forever, daemon=True).start()
    yield f"http://127.0.0.1:{httpd.server_address[1]}"
    httpd.shutdown()
