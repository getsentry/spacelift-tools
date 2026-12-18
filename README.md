# spacelift-tools

A grab-bag of small tools that we use to work with [Spacelift](https://spacelift.io). Each tool lives in its own folder, with its Helm chart under `charts/`, and builds and deploys on its own.

| Tool | What it does |
| --- | --- |
| [queue-view](queue-view/) | Shows what a queued Spacelift run is waiting behind: busy workers, the worker queue split by tier (tracked, PR preview, drift), and runs held by a stack lock. |
| [stack-generator](stack-generator/) | Walks a repository's Terraform and Terragrunt folders and writes the Spacelift stack, drift detection and team view resources for them. |

## Layout

```
<tool>/               one project per tool: a uv project (pyproject.toml, src/, tests/, Dockerfile)
                      or a Go module (go.mod, tagged <tool>/vX.Y.Z)
charts/<tool>/        Helm chart for that tool
.github/workflows/    one workflow per tool, triggered by its own paths
```

## Adding a tool

1. Add `<tool>/` as a uv project (`uv init --package <tool>`) with ruff and ty in its dev group, tests and a Dockerfile. A Go tool is a module at `github.com/getsentry/spacelift-tools/<tool>`, released by tagging `<tool>/vX.Y.Z`.
2. Add `charts/<tool>/` if it runs as a service.
3. Copy `.github/workflows/queue-view.yml`, rename it, and change the paths and image name.
