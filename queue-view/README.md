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
| `/metrics` | Prometheus text gauges for the queue, see [Metrics](#metrics) |
| `/healthz` | liveness |
| `/readyz` | ready once a snapshot younger than five poll intervals exists |

## Limits

- Spacelift returns at most the first 500 queue positions per pool. Waiting runs past that are counted from the pool's `pendingRuns` and assumed to be drift.
- Queue positions only exist for private worker pools.
- The stack lock view shows the newest 100 QUEUED non-drift runs.

## Metrics

`/metrics` serves gauges from the latest snapshot, so scraping it never calls Spacelift. A busy queue is mostly drift detection, so the useful alert is on the oldest tracked or preview run, not on the total.

| Metric | Labels | What |
| --- | --- | --- |
| `spacelift_queue_runs` | pool, `tier` | Runs in the queue by tier: running, tracked, preview, other, drift. Drift includes the unlisted runs, as on the page |
| `spacelift_queue_oldest_run_age_seconds` | pool, `tier` | Age of the oldest run in each tier; 0 when the tier is empty |
| `spacelift_queue_unlisted_runs` | pool | Pending runs past the 500 positions the API returns, already counted in `tier="drift"` |
| `spacelift_queue_pool_pending_runs` | pool | Spacelift's own pending count, drift included |
| `spacelift_queue_pool_workers_busy` | pool | Busy workers |
| `spacelift_queue_pool_workers` | pool | Workers |
| `spacelift_queue_lock_waiting_runs` | | Queued non-drift runs waiting for a stack lock |
| `spacelift_queue_lock_oldest_run_age_seconds` | | Age of the oldest of those (first 100 checked) |
| `spacelift_queue_snapshot_age_seconds` | | Seconds since the last successful poll |
| `spacelift_queue_last_refresh_success` | | 1 if the last poll worked, 0 if not |

Pool labels are `worker_pool_id` and `worker_pool_name`. Ages come from each run's creation time, so they count time spent anywhere before the queue too. They update once per poll interval.

An example Datadog monitor, with the chart's Datadog option on:

```
max(last_5m):max:spacelift.queue.oldest_run_age_seconds{tier:tracked} by {worker_pool_name} > 1800
```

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

To have a Datadog Agent in the cluster scrape `/metrics`, add `--set datadog.enabled=true`. That adds an autodiscovery annotation for the OpenMetrics check, and the metrics arrive as `spacelift.queue.*` (`datadog.namespace` changes the prefix, `datadog.tags` adds tags).
