package stackgen

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// testConfigYAML is a made-up repository layout used across the package's
// tests:
//
//	tf/<group>/<stack>                      terraform walker
//	live/envs/<tier>/<component>/<region>   terragrunt walker
const testConfigYAML = `
repository:
  namespace: example-org
  name: infra
  branch: main
  description: "Stack for https://git.example.com/example-org/infra/tree/main/{{ .Stack }}"
generated_by: "stackgen {{ .Walker }}"
default_space: space-a
ignore_dirs: [_skip]
sentinels:
  - file: .legacy-disabled
    label: "legacy:disabled"
walkers:
  tf:
    vendor: terraform
    root: tf
    default_terraform_version: 1.5.3
    slug_replacements:
      - {from: "--", to: "-"}
    labels: ["walker:tf"]
  tg:
    vendor: terragrunt
    root: live
    default_terraform_version: 1.5.3
    default_terragrunt_version: 0.48.6
    name: "{{ .Parent }}/{{ .Leaf }}"
    slug_replacements:
      - {from: live-envs, to: le}
      - {from: shared, to: sh}
      - {from: dedicated, to: dd}
    labels: ["region:{{ .Leaf }}", "walker:tg"]
    project_globs:
      ancestors:
        file_glob: "*.hcl"
        below: live/envs/*
      parent_match:
        values: [shared, dedicated]
        default: common
      files:
        - "live/envs/{{ .Match }}/{{ .Leaf }}.hcl"
        - "live/envs/{{ .Match }}/tier.hcl"
        - live/envs/envs.hcl
`

// collapseSpaces normalizes runs of whitespace to single spaces for easier
// matching against hclwrite output, which pads attribute names for alignment.
var collapseSpaces = regexp.MustCompile(`[ \t]+`)

func normalize(s string) string {
	return collapseSpaces.ReplaceAllString(s, " ")
}

// containsNormalized checks if the normalized output contains the normalized
// substring.
func containsNormalized(output, substr string) bool {
	return strings.Contains(normalize(output), normalize(substr))
}

func boolPtr(b bool) *bool {
	return &b
}

func testConfig(t *testing.T) *Config {
	t.Helper()
	cfg, err := ParseConfig([]byte(testConfigYAML))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// testWalker returns the named walker from the test config, walking root.
func testWalker(t *testing.T, root, name string) *walker {
	t.Helper()
	cfg := testConfig(t)
	w, err := newWalker(cfg, root, name, cfg.Walkers[name])
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// generate renders one stack with the named walker. Sentinel lookups run
// against an empty temp dir, so none match.
func generate(t *testing.T, name, stack string, overrides *StackOverrides) string {
	t.Helper()
	w := testWalker(t, t.TempDir(), name)
	var b bytes.Buffer
	if err := w.generateStackHcl(&b, stack, overrides); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// runWalker walks root with the named walker and returns its output.
func runWalker(t *testing.T, root, name string) string {
	t.Helper()
	w := testWalker(t, root, name)
	var b bytes.Buffer
	if err := w.run(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// writeFiles creates each file (path relative to root, with parents).
func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// stackSection returns the part of output from stack's "# <stack>" comment
// up to the next stack comment.
func stackSection(t *testing.T, output, stack string) string {
	t.Helper()
	marker := "\n# " + stack + "\n"
	start := strings.Index(output, marker)
	if start == -1 {
		t.Fatalf("expected %s in output, got:\n%s", stack, output)
	}
	rest := output[start+len(marker):]
	if end := strings.Index(rest, "\n# "); end != -1 {
		rest = rest[:end]
	}
	return rest
}
