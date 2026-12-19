package stackgen

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
)

const (
	tfStack = "tf/group/app"
	tgStack = "live/envs/shared/app/region-a"
)

// --- Helpers ---

func TestSlugifyPath(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"tf/group/app", "tf__group__app"},
		{"simple", "simple"},
		{"with-dashes", "with_dashes"},
		{"with.dots", "with_dots"},
		{"tf/group-a/sub.dir", "tf__group_a__sub_dir"},
		{"", ""},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			if got := slugifyPath(tt.input); got != tt.want {
				t.Errorf("slugifyPath(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestBuildHCLList(t *testing.T) {
	tests := []struct {
		name  string
		items []string
		want  string
	}{
		{"empty list", []string{}, `[]`},
		{"single item", []string{"foo"}, `["foo"]`},
		{"multiple items", []string{"a", "b", "c"}, `["a","b","c"]`},
		{"items with special characters", []string{"feature:x_y", "region:a"}, `["feature:x_y","region:a"]`},
		{"quotes are escaped", []string{`a"b`}, `["a\"b"]`},
		{"backslashes are escaped", []string{`a\b`}, `["a\\b"]`},
		{"newlines are escaped", []string{"a\nb"}, `["a\nb"]`},
		{"templates are escaped", []string{"${x}", "%{y}"}, `["$${x}","%%{y}"]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(buildHCLList(tt.items).Bytes()); got != tt.want {
				t.Errorf("buildHCLList(%v) = %q, want %q", tt.items, got, tt.want)
			}
		})
	}
}

func TestVersionAtLeast(t *testing.T) {
	tests := []struct {
		version    string
		minVersion string
		want       bool
	}{
		{"1.5.3", "1.0.1", true},
		{"1.0.1", "1.0.1", true},
		{"1.0.0", "1.0.1", false},
		{"0.14.11", "1.0.1", false},
		{"0.12.0", "1.0.1", false},
		{"2.0.0", "1.0.1", true},
		{"1.1.0", "1.0.1", true},
		{"1.0.2", "1.0.1", true},
		{"1.14.0", "1.0.1", true},
		{"invalid", "1.0.1", false},
		{"1.0.1", "invalid", false},
	}
	for _, tt := range tests {
		if got := versionAtLeast(tt.version, tt.minVersion); got != tt.want {
			t.Errorf("versionAtLeast(%q, %q) = %v, want %v", tt.version, tt.minVersion, got, tt.want)
		}
	}
}

// --- Names and slugs ---

func TestStackName(t *testing.T) {
	tests := []struct {
		walker string
		stack  string
		want   string
	}{
		{"tf", "tf/group/app", "app"},
		{"tg", "live/envs/shared/app/region-a", "app/region-a"},
		{"tg", "live/envs/dedicated/db/region-b", "db/region-b"},
		{"tg", "a/b", "a/b"},
	}
	for _, tt := range tests {
		t.Run(tt.stack, func(t *testing.T) {
			got, err := testWalker(t, t.TempDir(), tt.walker).stackName(tt.stack)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("stackName(%q) = %q, want %q", tt.stack, got, tt.want)
			}
		})
	}
}

func TestSlug(t *testing.T) {
	tests := []struct {
		walker string
		input  string
		want   string
	}{
		{"tf", "tf/group/app", "tf-group-app"},
		{"tf", "tf/group/app.name", "tf-group-app-name"},
		// "/." makes "--", which the tf walker's replacement collapses.
		{"tf", "tf/group/.hidden", "tf-group-hidden"},
		// Spacelift rejects uppercase in slugs.
		{"tf", "tf/Group/TICKET-12-Bucket", "tf-group-ticket-12-bucket"},
		{"tf", "tf/Foo/Bar.Baz", "tf-foo-bar-baz"},
		// Replacements run in order after "/" → "-".
		{"tg", "live/envs/shared/app/region-a", "le-sh-app-region-a"},
		{"tg", "live/envs/dedicated/app/region-b", "le-dd-app-region-b"},
		{"tg", "live/envs/common/app/region-c", "le-common-app-region-c"},
		{"tg", "live-envs/region-a/app", "le-region-a-app"},
		{"tg", "live/envs/shared/app/my.stack", "le-sh-app-my-stack"},
		// Lowercasing happens before the replacements, so they still match.
		{"tg", "live/envs/Shared/app/region-a", "le-sh-app-region-a"},
		{"tg", "simple", "simple"},
	}
	for _, tt := range tests {
		t.Run(tt.walker+":"+tt.input, func(t *testing.T) {
			if got := testWalker(t, t.TempDir(), tt.walker).slug(tt.input); got != tt.want {
				t.Errorf("slug(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// --- Stack folders ---

func TestIsStackDir(t *testing.T) {
	tests := []struct {
		name   string
		files  []string
		dirs   []string
		suffix string
		want   bool
	}{
		{"stack with .tf files", []string{"main.tf"}, nil, ".tf", true},
		{"stack with terragrunt.hcl", []string{"terragrunt.hcl"}, nil, "terragrunt.hcl", true},
		{"folder with subdirectories", nil, []string{"subdir"}, ".tf", false},
		{"only regular files", []string{"README.md"}, nil, ".tf", false},
		{"empty directory", nil, nil, ".tf", false},
		{"stack file alongside subdirs", []string{"main.tf"}, []string{"subdir"}, ".tf", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, f := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			for _, d := range tt.dirs {
				if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			got, err := isStackDir(dir, tt.suffix)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("isStackDir() = %v, want %v", got, tt.want)
			}
		})
	}
}

// --- generateStackHcl ---

func TestGenerateStackHcl_Terraform(t *testing.T) {
	output := generate(t, "tf", tfStack, &StackOverrides{
		Labels: []string{"label-a", "label-b"},
	})

	for _, want := range []string{
		`resource "spacelift_stack" "tf__group__app"`,
		`name = "app"`,
		`slug = "tf-group-app"`,
		`description = "Stack for https://git.example.com/example-org/infra/tree/main/tf/group/app"`,
		`space_id = spacelift_space.space-a.id`,
		`terraform_workflow_tool = "TERRAFORM_FOSS"`,
		`terraform_version = "1.5.3"`,
		"autodeploy = false",
		"manage_state = false",
		"protect_from_deletion = false",
		"enable_local_preview = true",
		"allow_run_promotion = true",
		`repository = "infra"`,
		`branch = "main"`,
		`project_root = "tf/group/app"`,
		`namespace = "example-org"`,
		`labels = ["label-a", "label-b", "walker:tf"]`,
	} {
		if !containsNormalized(output, want) {
			t.Errorf("expected %q in output:\n%s", want, output)
		}
	}
	if !strings.Contains(output, "github_enterprise {") {
		t.Error("expected github_enterprise block")
	}
	if !strings.HasPrefix(output, "\n# tf/group/app\n") {
		t.Errorf("expected stack comment first, got:\n%s", output)
	}

	// terraform_smart_sanitization comes after enable_local_preview.
	enableIdx := strings.Index(output, "enable_local_preview")
	smartIdx := strings.Index(output, "terraform_smart_sanitization")
	if enableIdx == -1 || smartIdx == -1 || smartIdx < enableIdx {
		t.Error("expected terraform_smart_sanitization after enable_local_preview")
	}
	if strings.Contains(output, "additional_project_globs") {
		t.Error("did not expect additional_project_globs without project_globs or overrides")
	}
}

func TestGenerateStackHcl_Terragrunt(t *testing.T) {
	output := generate(t, "tg", tgStack, &StackOverrides{
		Labels: []string{"label-a", "feature:x_y"},
	})

	for _, want := range []string{
		`resource "spacelift_stack" "live__envs__shared__app__region_a"`,
		"terragrunt {",
		`terragrunt_version = "0.48.6"`,
		`tool = "TERRAFORM_FOSS"`,
		`terraform_version = "1.5.3"`,
		`use_smart_sanitization = true`,
		`slug = "le-sh-app-region-a"`,
		`name = "app/region-a"`,
		`labels = ["label-a", "feature:x_y", "region:region-a", "walker:tg"]`,
		`additional_project_globs = ["live/envs/shared/app/*.hcl", "live/envs/shared/region-a.hcl", "live/envs/shared/tier.hcl", "live/envs/envs.hcl"]`,
	} {
		if !containsNormalized(output, want) {
			t.Errorf("expected %q in output:\n%s", want, output)
		}
	}
	for _, unwanted := range []string{"terraform_workflow_tool", "terraform_smart_sanitization"} {
		if strings.Contains(output, unwanted) {
			t.Errorf("did not expect %q for a terragrunt stack", unwanted)
		}
	}
}

func TestGenerateStackHcl_ParentMatch(t *testing.T) {
	tests := []struct {
		stack string
		match string
		slug  string
	}{
		{"live/envs/dedicated/app/region-b", "dedicated", "le-dd-app-region-b"},
		{"live/envs/common/app/region-b", "common", "le-common-app-region-b"},
	}
	for _, tt := range tests {
		t.Run(tt.match, func(t *testing.T) {
			output := generate(t, "tg", tt.stack, &StackOverrides{})
			for _, want := range []string{
				"live/envs/" + tt.match + "/region-b.hcl",
				"live/envs/" + tt.match + "/tier.hcl",
				`slug = "` + tt.slug + `"`,
			} {
				if !containsNormalized(output, want) {
					t.Errorf("expected %q in output:\n%s", want, output)
				}
			}
		})
	}
}

func TestGenerateStackHcl_SmartSanitizationByVersion(t *testing.T) {
	tests := []struct {
		version string
		want    bool
	}{
		{"0.14.11", false},
		{"1.0.1", true},
		{"1.5.3", true},
		{"", true}, // default version
	}
	for _, tt := range tests {
		t.Run(tt.version, func(t *testing.T) {
			output := generate(t, "tf", tfStack, &StackOverrides{TerraformVersion: tt.version})
			if got := strings.Contains(output, "terraform_smart_sanitization"); got != tt.want {
				t.Errorf("terraform_smart_sanitization present = %v, want %v", got, tt.want)
			}
			if tt.version != "" && !containsNormalized(output, `terraform_version = "`+tt.version+`"`) {
				t.Errorf("expected terraform_version = %s", tt.version)
			}
		})
	}
}

func TestGenerateStackHcl_TerraformVersionOverride(t *testing.T) {
	output := generate(t, "tf", tfStack, &StackOverrides{TerraformVersion: "1.6.6"})
	if !containsNormalized(output, `terraform_version = "1.6.6"`) {
		t.Error("expected overridden terraform_version = 1.6.6")
	}
	if containsNormalized(output, `terraform_version = "1.5.3"`) {
		t.Error("did not expect default terraform_version")
	}
}

func TestGenerateStackHcl_TofuVersionOverride(t *testing.T) {
	output := generate(t, "tf", tfStack, &StackOverrides{TerraformVersion: "1.6.6", UseTofu: true})
	if !containsNormalized(output, `terraform_version = "1.6.6"`) {
		t.Error("expected overridden terraform_version = 1.6.6")
	}
	if !containsNormalized(output, `terraform_workflow_tool = "OPEN_TOFU"`) {
		t.Error("expected tofu to be enabled")
	}
}

func TestGenerateStackHcl_TerragruntVersionOverride(t *testing.T) {
	for _, useTofu := range []bool{false, true} {
		output := generate(t, "tg", tgStack, &StackOverrides{
			TerragruntVersion: "0.55.0",
			TerraformVersion:  "1.7.0",
			UseTofu:           useTofu,
		})
		if !containsNormalized(output, `terragrunt_version = "0.55.0"`) {
			t.Error("expected overridden terragrunt_version = 0.55.0")
		}
		if !containsNormalized(output, `terraform_version = "1.7.0"`) {
			t.Error("expected overridden terraform_version = 1.7.0")
		}
		wantTool := `tool = "TERRAFORM_FOSS"`
		if useTofu {
			wantTool = `tool = "OPEN_TOFU"`
		}
		if !containsNormalized(output, wantTool) {
			t.Errorf("expected %s", wantTool)
		}
	}
}

func TestGenerateStackHcl_BoolOverrides(t *testing.T) {
	tests := []struct {
		name      string
		overrides *StackOverrides
		want      string
	}{
		{"autodeploy", &StackOverrides{Autodeploy: boolPtr(true)}, "autodeploy = true"},
		{"manage_state", &StackOverrides{ManageState: boolPtr(true)}, "manage_state = true"},
		{"protect_from_deletion", &StackOverrides{ProtectFromDeletion: boolPtr(true)}, "protect_from_deletion = true"},
		{"allow_run_promotion default", &StackOverrides{}, "allow_run_promotion = true"},
		{"allow_run_promotion override", &StackOverrides{AllowRunPromotion: boolPtr(false)}, "allow_run_promotion = false"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if output := generate(t, "tf", tfStack, tt.overrides); !containsNormalized(output, tt.want) {
				t.Errorf("expected %q in output:\n%s", tt.want, output)
			}
		})
	}
}

func TestGenerateStackHcl_SpaceOverride(t *testing.T) {
	output := generate(t, "tf", tfStack, &StackOverrides{Space: "space-b"})
	if !containsNormalized(output, "space_id = spacelift_space.space-b.id") {
		t.Error("expected space_id with space-b override")
	}
	if strings.Contains(output, "space-a") {
		t.Error("did not expect the default space")
	}
}

func TestGenerateStackHcl_WorkerPoolID(t *testing.T) {
	output := generate(t, "tf", tfStack, &StackOverrides{WorkerPoolID: "pool-123"})
	if !containsNormalized(output, `worker_pool_id = "pool-123"`) {
		t.Error("expected worker_pool_id")
	}
	if output := generate(t, "tf", tfStack, &StackOverrides{}); strings.Contains(output, "worker_pool_id") {
		t.Error("did not expect worker_pool_id when not set")
	}
}

func TestGenerateStackHcl_LabelsReplace(t *testing.T) {
	output := generate(t, "tf", tfStack, &StackOverrides{
		Labels:        []string{"should-be-ignored"},
		LabelsReplace: []string{"only-this-label"},
	})
	if strings.Contains(output, `"should-be-ignored"`) {
		t.Error("did not expect regular labels when labels_replace is set")
	}
	// The walker's own labels are still added after labels_replace.
	if !containsNormalized(output, `labels = ["only-this-label", "walker:tf"]`) {
		t.Errorf("expected replacement label then walker label, got:\n%s", output)
	}
}

func TestGenerateStackHcl_AdditionalProjectGlobs(t *testing.T) {
	// A walker without project_globs uses only the stack's own globs.
	output := generate(t, "tf", tfStack, &StackOverrides{AdditionalProjectGlobs: []string{"shared/modules/**"}})
	if !containsNormalized(output, `additional_project_globs = ["shared/modules/**"]`) {
		t.Errorf("expected override glob, got:\n%s", output)
	}

	// A walker with project_globs appends the stack's own globs last.
	output = generate(t, "tg", tgStack, &StackOverrides{AdditionalProjectGlobs: []string{"shared/modules/**"}})
	if !containsNormalized(output, `"live/envs/envs.hcl", "shared/modules/**"]`) {
		t.Errorf("expected walker globs then override glob, got:\n%s", output)
	}
}

// --- Drift detection ---

func TestGenerateStackHcl_DriftDetection(t *testing.T) {
	output := generate(t, "tf", tfStack, &StackOverrides{
		DriftSchedule:  []string{"0 */4 * * *"},
		DriftReconcile: boolPtr(true),
	})
	for _, want := range []string{
		`resource "spacelift_drift_detection" "tf__group__app"`,
		"stack_id = spacelift_stack.tf__group__app.id",
		`schedule = ["0 */4 * * *"]`,
		"reconcile = true",
	} {
		if !containsNormalized(output, want) {
			t.Errorf("expected %q in output:\n%s", want, output)
		}
	}
	if strings.Contains(output, "ignore_state") {
		t.Error("did not expect ignore_state when DriftIgnoreState is nil")
	}
}

func TestGenerateStackHcl_DriftDetectionOptions(t *testing.T) {
	tests := []struct {
		name      string
		overrides *StackOverrides
		want      []string
		unwanted  []string
	}{
		{
			name:      "no reconcile",
			overrides: &StackOverrides{DriftSchedule: []string{"0 0 * * *"}},
			want:      []string{`"0 0 * * *"`},
			unwanted:  []string{"reconcile"},
		},
		{
			name:      "no schedule",
			overrides: &StackOverrides{},
			unwanted:  []string{"spacelift_drift_detection"},
		},
		{
			name:      "explicitly empty schedule",
			overrides: &StackOverrides{DriftSchedule: []string{}},
			unwanted:  []string{"spacelift_drift_detection"},
		},
		{
			name:      "multiple schedules",
			overrides: &StackOverrides{DriftSchedule: []string{"0 */4 * * *", "0 0 * * 0"}},
			want:      []string{`schedule = ["0 */4 * * *", "0 0 * * 0"]`},
		},
		{
			name:      "ignore state",
			overrides: &StackOverrides{DriftSchedule: []string{"0 */4 * * *"}, DriftIgnoreState: boolPtr(true)},
			want:      []string{"ignore_state = true"},
			unwanted:  []string{"reconcile"},
		},
		{
			name: "all options",
			overrides: &StackOverrides{
				DriftSchedule:    []string{"0 */4 * * *"},
				DriftReconcile:   boolPtr(true),
				DriftIgnoreState: boolPtr(true),
			},
			want: []string{"reconcile = true", "ignore_state = true"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output := generate(t, "tf", tfStack, tt.overrides)
			for _, want := range tt.want {
				if !containsNormalized(output, want) {
					t.Errorf("expected %q in output:\n%s", want, output)
				}
			}
			for _, unwanted := range tt.unwanted {
				if strings.Contains(output, unwanted) {
					t.Errorf("did not expect %q in output:\n%s", unwanted, output)
				}
			}
		})
	}
}

// --- Native OpenTofu vendor ---

func TestGenerateStackHcl_OpenTofuNative(t *testing.T) {
	output := generate(t, "tf", tfStack, &StackOverrides{TerraformVersion: "1.13.1", UseTofu: true, OpenTofuNative: boolPtr(true)})

	for _, want := range []string{
		`opentofu {`,
		`version = "1.13.1"`,
		`use_smart_sanitization = true`,
	} {
		if !containsNormalized(output, want) {
			t.Errorf("expected %q in output:\n%s", want, output)
		}
	}
	for _, unwanted := range []string{
		"terraform_workflow_tool",
		"terraform_version",
		"terraform_smart_sanitization",
	} {
		if strings.Contains(output, unwanted) {
			t.Errorf("did not expect %q with opentofu_native, got:\n%s", unwanted, output)
		}
	}
}

func TestGenerateStackHcl_OpenTofuNativeFalse(t *testing.T) {
	output := generate(t, "tf", tfStack, &StackOverrides{TerraformVersion: "1.13.1", UseTofu: true, OpenTofuNative: boolPtr(false)})

	if strings.Contains(output, "opentofu {") {
		t.Errorf("did not expect opentofu block, got:\n%s", output)
	}
	if !containsNormalized(output, `terraform_workflow_tool = "OPEN_TOFU"`) {
		t.Error("expected terraform_workflow_tool = OPEN_TOFU")
	}
	if !containsNormalized(output, `terraform_smart_sanitization = true`) {
		t.Error("expected terraform_smart_sanitization")
	}
}

func TestValidateOpenTofuNative(t *testing.T) {
	tests := []struct {
		name      string
		walker    string
		overrides *StackOverrides
		wantErr   bool
	}{
		{"not opted in", "tg", &StackOverrides{}, false},
		{"opted out", "tg", &StackOverrides{OpenTofuNative: boolPtr(false)}, false},
		{"terraform with tofu", "tf", &StackOverrides{UseTofu: true, OpenTofuNative: boolPtr(true)}, false},
		{"terraform without tofu", "tf", &StackOverrides{OpenTofuNative: boolPtr(true)}, true},
		{"terragrunt", "tg", &StackOverrides{UseTofu: true, OpenTofuNative: boolPtr(true)}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := testWalker(t, t.TempDir(), tt.walker).validateOpenTofuNative("some/stack", tt.overrides)
			if (err != nil) != tt.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// --- Project globs ---

func TestAncestorGlobs(t *testing.T) {
	tests := []struct {
		name   string
		parent string
		want   []string
	}{
		{
			name:   "component directly above the region",
			parent: "live/envs/shared/app",
			want:   []string{"live/envs/shared/app/*.hcl"},
		},
		{
			name:   "shared file two levels above the leaf",
			parent: "live/envs/shared/svc/zone",
			want: []string{
				"live/envs/shared/svc/zone/*.hcl",
				"live/envs/shared/svc/*.hcl",
			},
		},
		{
			name:   "shared files at every level of a deep group",
			parent: "live/envs/shared/net/dns/inner",
			want: []string{
				"live/envs/shared/net/dns/inner/*.hcl",
				"live/envs/shared/net/dns/*.hcl",
				"live/envs/shared/net/*.hcl",
			},
		},
		{
			name:   "parent is the tier directory",
			parent: "live/envs/common",
			want:   []string{"live/envs/common/*.hcl"},
		},
		{
			name:   "parent outside the below pattern",
			parent: "live/modules",
			want:   []string{"live/modules/*.hcl"},
		},
		{
			name:   "deep parent outside the below pattern",
			parent: "other/envs/shared/a/b",
			want:   []string{"other/envs/shared/a/b/*.hcl"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ancestorGlobs(tt.parent, "*.hcl", "live/envs/*")
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ancestorGlobs(%q) = %v, want %v", tt.parent, got, tt.want)
			}
		})
	}
}

func TestProjectGlobs_WatchesSharedHCLAboveParent(t *testing.T) {
	w := testWalker(t, t.TempDir(), "tg")
	got, err := w.projectGlobs("live/envs/shared/svc/zone/region-a", &StackOverrides{AdditionalProjectGlobs: []string{"extra/*.hcl"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"live/envs/shared/svc/zone/*.hcl",
		"live/envs/shared/svc/*.hcl",
		"live/envs/shared/region-a.hcl",
		"live/envs/shared/tier.hcl",
		"live/envs/envs.hcl",
		"extra/*.hcl",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("projectGlobs = %v, want %v", got, want)
	}
	// The tier directory must not be watched as a whole.
	for _, g := range got {
		if g == "live/envs/shared/*.hcl" {
			t.Errorf("did not expect %s", g)
		}
	}
}

// --- Sentinels ---

func TestHasSentinel(t *testing.T) {
	tests := []struct {
		name  string
		place string // relative to root; "" for none, "../" for above root
		want  bool
	}{
		{"in stack dir", "module/region", true},
		{"in parent dir", "module", true},
		{"in root", ".", true},
		{"not present", "", false},
		{"above root", "..", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Nest root one level down so ".." stays inside the temp dir.
			root := filepath.Join(t.TempDir(), "root")
			stack := filepath.Join(root, "module", "region")
			if err := os.MkdirAll(stack, 0o755); err != nil {
				t.Fatal(err)
			}
			if tt.place != "" {
				if err := os.WriteFile(filepath.Join(root, tt.place, ".marker"), []byte("x\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := hasSentinel(".marker", stack, root); got != tt.want {
				t.Errorf("hasSentinel = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDynamicLabels_Sentinel(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"tf/group/.legacy-disabled": "x\n",
		"tf/group/off/main.tf":      "",
		"tf/other/on/main.tf":       "",
		// Above the walker's root, so it must not apply.
		".legacy-disabled": "x\n",
	})
	w := testWalker(t, root, "tf")

	labels, err := w.dynamicLabels("tf/group/off")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"walker:tf", "legacy:disabled"}; !reflect.DeepEqual(labels, want) {
		t.Errorf("labels = %v, want %v", labels, want)
	}

	labels, err = w.dynamicLabels("tf/other/on")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"walker:tf"}; !reflect.DeepEqual(labels, want) {
		t.Errorf("labels = %v, want %v", labels, want)
	}
}

// --- Walking ---

func TestRun_Integration(t *testing.T) {
	// root/tf/
	//   stack-a/main.tf
	//   stack-b/main.tf
	//   .terraform/main.tf   (always ignored)
	//   _skip/x/main.tf      (ignore_dirs)
	//   empty-dir/
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"tf/stack-a/main.tf":    "",
		"tf/stack-b/main.tf":    "",
		"tf/.terraform/main.tf": "",
		"tf/_skip/x/main.tf":    "",
	})
	if err := os.Mkdir(filepath.Join(root, "tf", "empty-dir"), 0o755); err != nil {
		t.Fatal(err)
	}

	output := runWalker(t, root, "tf")

	if !strings.HasPrefix(output, "###\n### GENERATED BY stackgen tf\n### DO NOT MODIFY MANUALLY\n###\n") {
		t.Errorf("expected header, got:\n%s", output)
	}
	// Stack comments and project roots are relative to the walk root.
	for _, stack := range []string{"tf/stack-a", "tf/stack-b"} {
		section := stackSection(t, output, stack)
		if !containsNormalized(section, `project_root = "`+stack+`"`) {
			t.Errorf("expected project_root %s", stack)
		}
	}
	for _, unwanted := range []string{".terraform", "_skip", "empty-dir", root} {
		if strings.Contains(output, unwanted) {
			t.Errorf("did not expect %q in output", unwanted)
		}
	}
	if count := strings.Count(output, `resource "spacelift_stack"`); count != 2 {
		t.Errorf("expected 2 spacelift_stack resources, got %d", count)
	}
}

func TestRun_IgnoreViaSpaceliftYAML(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"tf/normal-stack/main.tf":          "",
		"tf/ignored-stack/main.tf":         "",
		"tf/ignored-stack/.spacelift.yaml": "ignore: true\n",
		"tf/ignored-group/.spacelift.yaml": "ignore: true\n",
		"tf/ignored-group/child/main.tf":   "",
	})

	output := runWalker(t, root, "tf")

	if !strings.Contains(output, "normal-stack") {
		t.Error("expected normal-stack in output")
	}
	if strings.Contains(output, "ignored-stack") {
		t.Error("expected ignored-stack to be skipped via .spacelift.yaml ignore: true")
	}
	if strings.Contains(output, "ignored-group") {
		t.Error("expected ignore: true to skip the whole subtree")
	}
}

func TestRun_OverridesApplied(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"tf/my-stack/main.tf":           "",
		"tf/my-stack/.spacelift.yaml":   "autodeploy: true\n",
		"tf/my-stack/.opentofu-version": "1.8.0\n",
	})

	output := runWalker(t, root, "tf")

	if !containsNormalized(output, `terraform_version = "1.8.0"`) {
		t.Error("expected terraform_version from .opentofu-version override")
	}
	if !containsNormalized(output, `terraform_workflow_tool = "OPEN_TOFU"`) {
		t.Error("expected OPEN_TOFU from .opentofu-version override")
	}
	if !containsNormalized(output, "autodeploy = true") {
		t.Error("expected autodeploy = true from .spacelift.yaml override")
	}
}

func TestRun_HierarchicalOverrides(t *testing.T) {
	// Overrides merge from the override root (the walk root here), above
	// the walker's own root.
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		".spacelift.yaml":                    "labels: [root-label]\n",
		".opentofu-version":                  "1.5.0\n",
		"tf/group/.spacelift.yaml":           "labels: [group-label]\n",
		"tf/group/stack-a/main.tf":           "",
		"tf/group/stack-b/main.tf":           "",
		"tf/group/stack-b/.spacelift.yaml":   "labels: [stack-b-label]\n",
		"tf/group/stack-b/.opentofu-version": "1.8.0\n",
	})

	output := runWalker(t, root, "tf")

	stackA := stackSection(t, output, "tf/group/stack-a")
	stackB := stackSection(t, output, "tf/group/stack-b")

	if !containsNormalized(stackA, `terraform_version = "1.5.0"`) {
		t.Error("stack-a: expected inherited terraform_version = 1.5.0")
	}
	if !containsNormalized(stackB, `terraform_version = "1.8.0"`) {
		t.Error("stack-b: expected overridden terraform_version = 1.8.0")
	}
	if !containsNormalized(stackA, `labels = ["root-label", "group-label", "walker:tf"]`) {
		t.Errorf("stack-a: unexpected labels:\n%s", stackA)
	}
	if !containsNormalized(stackB, `labels = ["root-label", "group-label", "stack-b-label", "walker:tf"]`) {
		t.Errorf("stack-b: unexpected labels:\n%s", stackB)
	}
}

func TestRun_SentinelLabel(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"live/envs/shared/app/normal/terragrunt.hcl": "",
		"live/envs/shared/app/off/terragrunt.hcl":    "",
		"live/envs/shared/app/off/.legacy-disabled":  "x\n",
	})

	output := runWalker(t, root, "tg")

	if strings.Contains(stackSection(t, output, "live/envs/shared/app/normal"), "legacy:disabled") {
		t.Error("normal stack should not have the sentinel label")
	}
	if !strings.Contains(stackSection(t, output, "live/envs/shared/app/off"), `"legacy:disabled"`) {
		t.Error("stack with the sentinel file should have the sentinel label")
	}
}

func TestRun_OpenTofuNativeError(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"tf/app/main.tf":         "",
		"tf/app/.spacelift.yaml": "opentofu_native: true\n",
	})
	w := testWalker(t, root, "tf")
	if err := w.run(&bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "tf/app") {
		t.Errorf("expected an opentofu_native error naming the stack, got %v", err)
	}
}

// --- Generator ---

func TestGenerator_Targets(t *testing.T) {
	g, err := New(testConfig(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := g.Targets(), []string{"tf", "tg", "team-views"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Targets = %v, want %v", got, want)
	}
}

func TestGenerator_Generate(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"tf/app/main.tf": "",
		"live/envs/shared/app/region-a/terragrunt.hcl": "",
	})
	g, err := New(testConfig(t), root)
	if err != nil {
		t.Fatal(err)
	}

	var b bytes.Buffer
	if err := g.Generate(&b, "tg"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "GENERATED BY stackgen tg") || !strings.Contains(b.String(), "# "+tgStack+"\n") {
		t.Errorf("unexpected tg output:\n%s", b.String())
	}
	if strings.Contains(b.String(), "tf/app") {
		t.Error("tg output should not include the tf walker's stacks")
	}

	if err := g.Generate(&bytes.Buffer{}, "nope"); err == nil || !strings.Contains(err.Error(), "tf, tg, team-views") {
		t.Errorf("expected an unknown target error listing the targets, got %v", err)
	}
}

// A crafted value must not be able to close its string and add HCL of its own.
func TestBuildHCLList_InjectionStaysAString(t *testing.T) {
	evil := "x\"]\n}\nresource \"spacelift_policy\" \"evil\" {\n  name = \"${file(\"/etc/passwd\")}\"\n}\n#"
	f := hclwrite.NewEmptyFile()
	f.Body().SetAttributeRaw("labels", buildHCLList([]string{"ok", evil}))
	src := f.Bytes()

	parsed, diags := hclsyntax.ParseConfig(src, "test.tf", hcl.Pos{Line: 1, Column: 1})
	if diags.HasErrors() {
		t.Fatalf("generated HCL does not parse: %s\n%s", diags, src)
	}
	body := parsed.Body.(*hclsyntax.Body)
	if len(body.Blocks) != 0 || len(body.Attributes) != 1 {
		t.Fatalf("want only the labels attribute, got %d blocks and %d attributes:\n%s", len(body.Blocks), len(body.Attributes), src)
	}
	val, diags := body.Attributes["labels"].Expr.Value(nil)
	if diags.HasErrors() {
		t.Fatalf("labels does not evaluate without variables or functions: %s", diags)
	}
	got := val.AsValueSlice()
	if len(got) != 2 || got[0].AsString() != "ok" || got[1].AsString() != evil {
		t.Errorf("labels = %#v, want [\"ok\", %q]", val, evil)
	}
}

// buildHCLList output must be accepted where hclwrite expects raw tokens.
func TestBuildHCLList_SetAttributeRaw(t *testing.T) {
	f := hclwrite.NewEmptyFile()
	f.Body().SetAttributeRaw("labels", buildHCLList([]string{"a", "b"}))
	if got := string(f.Bytes()); got != "labels = [\"a\", \"b\"]\n" {
		t.Errorf("got %q", got)
	}
}
