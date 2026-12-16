"""Spacelift queue view.

A small read-only service that polls Spacelift's GraphQL API once a minute and
serves one shared snapshot to a static page, so everyone sees what a queued run
is waiting behind without each viewer hitting Spacelift.

Standard library only. Configuration comes from environment variables:

    SPACELIFT_API_ENDPOINT    account URL, e.g. https://example.app.spacelift.io
    SPACELIFT_API_KEY_ID      API key ID
    SPACELIFT_API_KEY_SECRET  API key secret
    POLL_INTERVAL_SECONDS     default 60
    PORT                      default 8080

/metrics serves Prometheus text gauges for the queue (see metrics.py).
"""

from __future__ import annotations

import json
import logging
import os
import re
import threading
import time
import urllib.error
import urllib.request
from collections.abc import Callable
from datetime import UTC, datetime
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any

from queue_view import metrics

log = logging.getLogger("queue-view")

STATIC_DIR = Path(__file__).parent / "static"
STATIC_TYPES = {
    ".html": "text/html; charset=utf-8",
    ".css": "text/css; charset=utf-8",
    ".js": "text/javascript; charset=utf-8",
}


class SpaceliftError(Exception):
    pass


class Unauthorized(SpaceliftError):
    pass


RUN_ID = re.compile(r"^[A-Z0-9]{20,32}$")
SAFE_ID = re.compile(r"^[A-Za-z0-9_.\-]+$")

# Spacelift JWTs last about 10 hours. Refresh this long before validUntil,
# or after TOKEN_TTL_SECONDS if Spacelift doesn't say.
TOKEN_REFRESH_MARGIN = 600
TOKEN_TTL_SECONDS = 9 * 3600
LOOKUP_CACHE_SECONDS = 30
LOOKUP_CACHE_MAX = 500

Q_LOGIN = "mutation($id: ID!, $secret: String!) { apiKeyUser(id: $id, secret: $secret) { jwt validUntil } }"
Q_POOLS = "query { workerPools { id name pendingRuns busyWorkers workersCount schedulableRunsCount } }"
Q_SCHEDULABLE = """query($id: ID!) {
  workerPool(id: $id) {
    searchSchedulableRuns(input: {}) {
      edges { node { position stackId stackName run { id type state driftDetection createdAt } } }
    }
  }
}"""
Q_LOCKS = """query($input: SearchInput!) {
  searchRuns(input: $input) {
    total
    edges { node {
      run { id state type createdAt }
      stack { id name blocker { id state type createdAt driftDetection } }
    } }
  }
}"""
LOCKS_INPUT = {
    "first": 100,
    "predicates": [
        {"field": "driftDetection", "constraint": {"booleanEquals": [False]}},
        {"field": "state", "constraint": {"enumEquals": ["QUEUED"]}},
    ],
}
Q_RUN = "query($id: ID!) { run(id: $id) { id state type driftDetection createdAt } }"


def http_post_json(url: str, body: dict, headers: dict, timeout: float = 30) -> tuple[int, dict]:
    data = json.dumps(body).encode()
    # The URL is checked to be https (or http to localhost) in Spacelift.__init__.
    req = urllib.request.Request(url, data=data, method="POST", headers={"Content-Type": "application/json", **headers})  # noqa: S310
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:  # noqa: S310
            return resp.status, json.loads(resp.read() or b"{}")
    except urllib.error.HTTPError as e:
        try:
            payload = json.loads(e.read() or b"{}")
        except ValueError:
            payload = {}
        return e.code, payload
    except (urllib.error.URLError, TimeoutError, OSError) as e:
        raise SpaceliftError(f"couldn't reach Spacelift: {getattr(e, 'reason', e)}") from e


class Spacelift:
    """Minimal read-only GraphQL client with API key login."""

    def __init__(
        self,
        endpoint: str,
        key_id: str,
        key_secret: str,
        post: Callable = http_post_json,
        clock: Callable[[], float] = time.time,
    ):
        if not re.match(r"^(https://[A-Za-z0-9.\-]+|http://(localhost|127\.0\.0\.1))(:\d+)?/?$", endpoint.strip()):
            raise ValueError("SPACELIFT_API_ENDPOINT must be an https:// account URL")
        self.url = endpoint.strip().rstrip("/") + "/graphql"
        self.key_id = key_id
        self.key_secret = key_secret
        self._post = post
        self._clock = clock
        self._token: str | None = None
        self._token_expires = 0.0
        self._lock = threading.Lock()

    def _login(self) -> tuple[str, float]:
        status, payload = self._post(
            self.url, {"query": Q_LOGIN, "variables": {"id": self.key_id, "secret": self.key_secret}}, {}
        )
        user = (payload.get("data") or {}).get("apiKeyUser") or {}
        jwt = user.get("jwt")
        if status != 200 or not jwt:
            raise SpaceliftError(f"API key login failed (HTTP {status})")
        now = self._clock()
        valid_until = user.get("validUntil")
        expires = (
            float(valid_until) - TOKEN_REFRESH_MARGIN
            if isinstance(valid_until, (int, float)) and valid_until > now
            else now + TOKEN_TTL_SECONDS
        )
        return jwt, expires

    def _bearer(self, force: bool = False) -> str:
        with self._lock:
            if force or not self._token or self._clock() >= self._token_expires:
                self._token, self._token_expires = self._login()
            return self._token

    def query(self, query: str, variables: dict | None = None) -> dict:
        for attempt in (0, 1):
            token = self._bearer(force=attempt == 1)
            status, payload = self._post(
                self.url, {"query": query, "variables": variables or {}}, {"Authorization": f"Bearer {token}"}
            )
            errors = payload.get("errors") or []
            unauthorized = status == 401 or any("unauthori" in str(e.get("message", "")).lower() for e in errors)
            if unauthorized and attempt == 0:
                continue
            if unauthorized:
                raise Unauthorized("Spacelift rejected the API key")
            if status != 200:
                raise SpaceliftError(f"Spacelift returned HTTP {status}")
            if errors:
                raise SpaceliftError("; ".join(str(e.get("message", "error")) for e in errors)[:500])
            return payload.get("data") or {}
        raise SpaceliftError("unreachable")


def ui_url(endpoint: str) -> str:
    m = re.match(r"^(https://[A-Za-z0-9.\-]+)", endpoint.strip())
    return m.group(1) if m else ""


def build_snapshot(client: Spacelift) -> dict:
    pools = client.query(Q_POOLS).get("workerPools") or []
    queues: dict[str, list] = {}
    for pool in pools:
        pid = str(pool.get("id") or "")
        if not SAFE_ID.match(pid):
            continue
        wp = client.query(Q_SCHEDULABLE, {"id": pid}).get("workerPool") or {}
        edges = ((wp.get("searchSchedulableRuns") or {}).get("edges")) or []
        queues[pid] = [e["node"] for e in edges if e.get("node") and e["node"].get("run")]
    search = client.query(Q_LOCKS, {"input": LOCKS_INPUT}).get("searchRuns") or {}
    items = [
        e["node"]
        for e in (search.get("edges") or [])
        if e.get("node") and e["node"].get("run") and e["node"].get("stack")
    ]
    return {
        "pools": pools,
        "queues": queues,
        "locks": {"total": search.get("total") or 0, "items": items},
    }


class Store:
    """Holds the latest snapshot and refreshes it on a timer."""

    def __init__(
        self, client: Spacelift, spacelift_url: str, interval: float = 60, clock: Callable[[], float] = time.time
    ):
        self.client = client
        self.spacelift_url = spacelift_url
        self.interval = interval
        self._clock = clock
        self._lock = threading.Lock()
        self._data: dict | None = None
        self._fetched_at: float | None = None
        self._error: str | None = None
        self._lookups: dict[str, tuple[float, Any]] = {}

    def refresh(self) -> None:
        try:
            data = build_snapshot(self.client)
        except Exception as e:  # keep serving the last good snapshot
            log.warning("refresh failed: %s", e)
            with self._lock:
                self._error = str(e) if isinstance(e, SpaceliftError) else "refresh failed"
            return
        with self._lock:
            self._data, self._fetched_at, self._error = data, self._clock(), None

    def snapshot(self) -> dict:
        with self._lock:
            out: dict = {"spaceliftUrl": self.spacelift_url, "pollSeconds": self.interval}
            if self._data is not None and self._fetched_at is not None:
                out.update(self._data)
                out["fetchedAt"] = datetime.fromtimestamp(self._fetched_at, UTC).isoformat()
            if self._error:
                out["error"] = self._error
            return out

    def metrics_text(self) -> str:
        with self._lock:
            data, fetched_at, error = self._data, self._fetched_at, self._error
        return metrics.render(data, self._clock(), fetched_at, last_refresh_ok=fetched_at is not None and error is None)

    def ready(self) -> bool:
        with self._lock:
            return self._fetched_at is not None and self._clock() - self._fetched_at < max(5 * self.interval, 300)

    def lookup_run(self, run_id: str) -> Any:
        now = self._clock()
        with self._lock:
            hit = self._lookups.get(run_id)
            if hit and now - hit[0] < LOOKUP_CACHE_SECONDS:
                return hit[1]
        run = self.client.query(Q_RUN, {"id": run_id}).get("run")
        with self._lock:
            if len(self._lookups) >= LOOKUP_CACHE_MAX:
                self._lookups.clear()
            self._lookups[run_id] = (now, run)
        return run

    def loop(self, stop: threading.Event) -> None:
        while not stop.is_set():
            started = self._clock()
            self.refresh()
            stop.wait(max(1.0, self.interval - (self._clock() - started)))


SECURITY_HEADERS = {
    "Content-Security-Policy": (
        "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"
    ),
    "X-Content-Type-Options": "nosniff",
    "Referrer-Policy": "no-referrer",
}


def make_handler(store: Store):
    class Handler(BaseHTTPRequestHandler):
        server_version = "queue-view"
        sys_version = ""

        def log_message(self, format: str, *args: Any) -> None:
            log.debug("%s %s", self.address_string(), format % args)

        def _send(self, status: int, body: bytes, ctype: str, cache: str = "no-store") -> None:
            self.send_response(status)
            self.send_header("Content-Type", ctype)
            self.send_header("Content-Length", str(len(body)))
            self.send_header("Cache-Control", cache)
            for k, v in SECURITY_HEADERS.items():
                self.send_header(k, v)
            self.end_headers()
            if self.command != "HEAD":
                self.wfile.write(body)

        def _json(self, status: int, obj: Any) -> None:
            self._send(status, json.dumps(obj).encode(), "application/json")

        def do_HEAD(self) -> None:
            self.do_GET()

        def do_GET(self) -> None:
            path = self.path.split("?", 1)[0]
            if path in ("/", "/index.html"):
                return self._static("index.html")
            if path.startswith("/static/"):
                return self._static(path[len("/static/") :])
            if path == "/api/snapshot":
                return self._json(200, store.snapshot())
            if path.startswith("/api/runs/"):
                run_id = path[len("/api/runs/") :].upper()
                if not RUN_ID.match(run_id):
                    return self._json(400, {"error": "bad run id"})
                try:
                    run = store.lookup_run(run_id)
                except SpaceliftError as e:
                    log.warning("lookup %s failed: %s", run_id, e)
                    return self._json(502, {"error": "lookup failed"})
                return self._json(200 if run else 404, {"run": run})
            if path == "/metrics":
                return self._send(200, store.metrics_text().encode(), metrics.CONTENT_TYPE)
            if path == "/healthz":
                return self._json(200, {"ok": True})
            if path == "/readyz":
                ok = store.ready()
                return self._json(200 if ok else 503, {"ready": ok})
            self._json(404, {"error": "not found"})

        def _static(self, name: str) -> None:
            target = (STATIC_DIR / name).resolve()
            if target.parent != STATIC_DIR.resolve() or not target.is_file() or target.suffix not in STATIC_TYPES:
                return self._json(404, {"error": "not found"})
            self._send(200, target.read_bytes(), STATIC_TYPES[target.suffix], cache="public, max-age=300")

    return Handler


def main() -> None:
    logging.basicConfig(level=os.environ.get("LOG_LEVEL", "INFO"), format="%(asctime)s %(levelname)s %(message)s")
    endpoint = os.environ["SPACELIFT_API_ENDPOINT"]
    client = Spacelift(endpoint, os.environ["SPACELIFT_API_KEY_ID"], os.environ["SPACELIFT_API_KEY_SECRET"])
    store = Store(client, ui_url(endpoint), interval=float(os.environ.get("POLL_INTERVAL_SECONDS", "60")))
    stop = threading.Event()
    threading.Thread(target=store.loop, args=(stop,), daemon=True, name="poller").start()
    host = os.environ.get("HOST", "0.0.0.0")  # noqa: S104 - listens on the pod's interfaces
    port = int(os.environ.get("PORT", "8080"))
    httpd = ThreadingHTTPServer((host, port), make_handler(store))
    log.info("listening on :%d", port)
    try:
        httpd.serve_forever()
    finally:
        stop.set()


if __name__ == "__main__":
    main()
