# stack-generator

Walks a repository's Terraform and Terragrunt folders and writes the Spacelift resources for them as HCL: one `spacelift_stack` per folder, a `spacelift_drift_detection` where drift detection is on, and, with `--walker team-views`, one shared `spacelift_saved_filter` (Stacks view) per team label. You commit the output and apply it from an admin stack with the [Spacelift Terraform provider](https://registry.terraform.io/providers/spacelift-io/spacelift).

Everything specific to your repository lives in a YAML config file. `stackgen/config.go` documents every field.

## Running it

From the folder that holds your config:

```sh
go run github.com/getsentry/spacelift-tools/stack-generator/cmd/stack-generator@latest \
  --config stack-generator.yaml --root ../.. --walker terraform --out terraform_generated.tf
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `--config` | `stack-generator.yaml` | Config file. |
| `--root` | `.` | Repository root; stack paths are relative to it. |
| `--walker` | (required) | A walker name from the config, or `team-views`. |
| `--out` | stdout | File to write. It is replaced only when generation succeeds. |

To pin a version in a Go module of your own, add it as a tool and run it with `go tool`:

```sh
go get -tool github.com/getsentry/spacelift-tools/stack-generator/cmd/stack-generator@v0.1.0
go tool stack-generator --root ../.. --walker terraform --out terraform_generated.tf
```

## Config

A small example. `walkers` maps a name you pass to `--walker` to the tree it walks:

```yaml
repository:
  namespace: example-org
  name: infra
  branch: main
  description: "Stack for https://github.com/example-org/infra/tree/main/{{ .Stack }}"
generated_by: "stack-generator {{ .Walker }}"
default_space: infra
walkers:
  terraform:
    vendor: terraform        # a folder with a *.tf file is a stack
    root: terraform
    default_terraform_version: 1.8.0
  terragrunt:
    vendor: terragrunt       # a folder with a terragrunt.hcl file is a stack
    root: live
    default_terraform_version: 1.8.0
    default_terragrunt_version: 0.67.0
    name: "{{ .Parent }}/{{ .Leaf }}"
```

Each stack folder, and any folder above it up to the walker's root, can hold a `.spacelift.yaml` that adds labels or overrides stack settings such as `autodeploy`, `space`, `worker_pool_id` or drift detection. Settings closer to the stack win. `.opentofu-version` and `.terragrunt-version` files are resolved the same way. See `stackgen/overrides.go` for every field.

## Development

```sh
go vet ./...
go test ./...
```
