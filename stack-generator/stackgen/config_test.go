package stackgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseConfig_Defaults(t *testing.T) {
	cfg := testConfig(t)

	if cfg.OverrideRoot != "." {
		t.Errorf("OverrideRoot = %q, want %q", cfg.OverrideRoot, ".")
	}
	if cfg.TeamViews.LabelPrefix != "team:" || cfg.TeamViews.NamePrefix != "Team: " {
		t.Errorf("TeamViews = %+v, want the team: defaults", cfg.TeamViews)
	}
	if got := cfg.Walkers["tf"].Name; got != "{{ .Leaf }}" {
		t.Errorf("tf name = %q, want the {{ .Leaf }} default", got)
	}
	if got := cfg.Walkers["tg"].Name; got != "{{ .Parent }}/{{ .Leaf }}" {
		t.Errorf("tg name = %q, want it kept", got)
	}
}

func TestLoadConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stack-generator.yaml")
	if err := os.WriteFile(path, []byte(testConfigYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Repository.Name != "infra" {
		t.Errorf("Repository.Name = %q", cfg.Repository.Name)
	}

	if _, err := LoadConfig(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Error("expected an error for a missing file")
	}
}

func TestParseConfig_Errors(t *testing.T) {
	// valid is the smallest config that passes; each case breaks it.
	const valid = `
repository: {namespace: org, name: repo, branch: main}
generated_by: gen
default_space: space
walkers:
  w: {vendor: terraform, root: tf, default_terraform_version: 1.5.3}
`
	tests := []struct {
		name    string
		yaml    string
		wantErr []string
	}{
		{
			name:    "unknown field",
			yaml:    valid + "surprise: true\n",
			wantErr: []string{"surprise"},
		},
		{
			name: "missing required fields",
			yaml: "walkers:\n  w: {vendor: terraform}\n",
			wantErr: []string{
				"repository.namespace is required",
				"repository.name is required",
				"repository.branch is required",
				"default_space is required",
				"generated_by is required",
				"walkers.w.root is required",
				"walkers.w.default_terraform_version is required",
			},
		},
		{
			name:    "no walkers",
			yaml:    "repository: {namespace: org, name: repo, branch: main}\ngenerated_by: gen\ndefault_space: space\n",
			wantErr: []string{"at least one walker"},
		},
		{
			name:    "unknown vendor",
			yaml:    strings.Replace(valid, "vendor: terraform", "vendor: pulumi", 1),
			wantErr: []string{`walkers.w.vendor must be "terraform" or "terragrunt", got "pulumi"`},
		},
		{
			name:    "terragrunt without a terragrunt version",
			yaml:    strings.Replace(valid, "vendor: terraform", "vendor: terragrunt", 1),
			wantErr: []string{"walkers.w.default_terragrunt_version is required"},
		},
		{
			name:    "reserved walker name",
			yaml:    strings.Replace(valid, "  w:", "  team-views:", 1),
			wantErr: []string{`"team-views" is reserved`},
		},
		{
			name:    "unknown template field",
			yaml:    strings.Replace(valid, "generated_by: gen", "generated_by: \"{{ .Nope }}\"", 1),
			wantErr: []string{"generated_by:", "Nope"},
		},
		{
			name:    "bad label template",
			yaml:    strings.Replace(valid, "default_terraform_version: 1.5.3}", "default_terraform_version: 1.5.3, labels: [\"{{ .Leaf \"]}", 1),
			wantErr: []string{"walkers.w.labels[0]"},
		},
		{
			name:    "empty sentinel",
			yaml:    valid + "sentinels: [{file: .marker}]\n",
			wantErr: []string{"sentinels[0] needs both file and label"},
		},
		{
			name:    "empty slug replacement",
			yaml:    strings.Replace(valid, "default_terraform_version: 1.5.3}", "default_terraform_version: 1.5.3, slug_replacements: [{to: x}]}", 1),
			wantErr: []string{"walkers.w.slug_replacements[0].from is required"},
		},
		{
			name:    "incomplete ancestors",
			yaml:    strings.Replace(valid, "default_terraform_version: 1.5.3}", "default_terraform_version: 1.5.3, project_globs: {ancestors: {file_glob: \"*.hcl\"}}}", 1),
			wantErr: []string{"walkers.w.project_globs.ancestors needs both file_glob and below"},
		},
		{
			name:    "parent match without default",
			yaml:    strings.Replace(valid, "default_terraform_version: 1.5.3}", "default_terraform_version: 1.5.3, project_globs: {parent_match: {values: [a]}}}", 1),
			wantErr: []string{"walkers.w.project_globs.parent_match.default is required"},
		},
	}

	if _, err := ParseConfig([]byte(valid)); err != nil {
		t.Fatalf("the base config must be valid: %v", err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseConfig([]byte(tt.yaml))
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("expected %q in error:\n%v", want, err)
				}
			}
		})
	}
}
