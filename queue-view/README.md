# queue-view

A read-only page that shows what a Spacelift run is waiting behind.

Spacelift's UI shows one queue size per worker pool. When hundreds of drift detection runs are queued, it's hard to tell whether a merge or a PR preview is stuck behind them, or behind something else. This page answers that:

- **Workers:** how many are busy in each private pool.
- **Worker queue by tier:** runs waiting for a worker, split into running, tracked, PR preview, other and drift, with counts and the oldest age.
- **What is my run waiting behind:** paste a run ID or link and see the runs ahead of it, grouped by tier.
- **Waiting on a stack lock:** tracked runs that are QUEUED because another run holds their stack (often an UNCONFIRMED run nobody confirmed or discarded), grouped by the run holding it.

## How it works

One process polls Spacelift's GraphQL API once a minute with three read queries and keeps the result in memory. Every viewer reads that copy from `/api/snapshot`, so the load on Spacelift doesn't grow with the number of viewers. A run lookup that isn't in the snapshot makes one `run(id)` query, cached for 30 seconds.

The service uses only the Python standard library at runtime. It logs in with a Spacelift API key (`apiKeyUser`), uses the returned token until shortly before it expires, and logs in again on a 401. It sends no other mutations.

Endpoints:

| Path | What |
| --- | --- |
| `/` | the page |
| `/api/snapshot` | the latest snapshot as JSON |
| `/api/runs/<id>` | one run, for lookups outside the snapshot |
| `/healthz` | liveness |
| `/readyz` | ready once a snapshot younger than five poll intervals exists |

## Limits

- Spacelift returns at most the first 500 queue positions per pool. Waiting runs past that are counted from the pool's `pendingRuns` and assumed to be drift.
- Queue positions only exist for private worker pools.
- The stack lock view shows the newest 100 QUEUED non-drift runs.

## Configuration

| Variable | Default | |
| --- | --- | --- |
| `SPACELIFT_API_ENDPOINT` | required | account URL, e.g. `https://example.app.spacelift.io` |
| `SPACELIFT_API_KEY_ID` | required | |
| `SPACELIFT_API_KEY_SECRET` | required | |
| `POLL_INTERVAL_SECONDS` | `60` | |
| `HOST` | `0.0.0.0` | |
| `PORT` | `8080` | |
| `LOG_LEVEL` | `INFO` | |

The API key needs read access to the spaces whose stacks and worker pools you want to see. It doesn't need admin.

## Development

The project uses [uv](https://docs.astral.sh/uv/), [ruff](https://docs.astral.sh/ruff/) and [ty](https://docs.astral.sh/ty/). From this folder:

```
uv sync                      # create .venv with the dev tools
uv run pytest                # tests
uv run ruff format .         # format
uv run ruff check .          # lint
uv run ty check              # type check
```

Run it against Spacelift:

```
SPACELIFT_API_ENDPOINT=https://example.app.spacelift.io \
SPACELIFT_API_KEY_ID=... SPACELIFT_API_KEY_SECRET=... \
uv run queue-view
```

Then open http://localhost:8080.

## Deploying

Install `charts/queue-view` with your endpoint and the name of an existing Kubernetes Secret holding the key:

```
helm install queue-view charts/queue-view \
  --set spacelift.endpoint=https://example.app.spacelift.io \
  --set spacelift.existingSecret=spacelift-api-key
```

The Secret needs `api-key-id` and `api-key-secret` keys (names configurable in `values.yaml`). The chart doesn't create it, so it can come from whatever secret manager you use. Put authentication (for example an identity-aware proxy) in front of the Service: the page has no login of its own.
