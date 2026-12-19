package stackgen

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLoadStackOverrides_NoFile(t *testing.T) {
	dir := t.TempDir()
	overrides, err := loadStackOverrides(dir)
	if err != nil {
		t.Fatal(err)
	}
	if overrides.TerraformVersion != "" {
		t.Error("expected empty terraform_version")
	}
	if overrides.UseTofu {
		t.Error("expected UseTofu to be false")
	}
	if overrides.Ignore {
		t.Error("expected ignore to be false")
	}
}

func TestLoadStackOverrides_YAML(t *testing.T) {
	dir := t.TempDir()
	yamlContent := `
autodeploy: true
manage_state: true
protect_from_deletion: true
space: "space-b"
labels:
  - "custom-label"
additional_project_globs:
  - "shared/modules/**"
`
	os.WriteFile(filepath.Join(dir, ".spacelift.yaml"), []byte(yamlContent), 0644)
	terraformVersionContent := "1.6.5\n"
	os.WriteFile(filepath.Join(dir, ".terraform-version"), []byte(terraformVersionContent), 0644)
	tofuVersionContent := "1.6.6\n"
	os.WriteFile(filepath.Join(dir, ".opentofu-version"), []byte(tofuVersionContent), 0644)

	overrides, err := loadStackOverrides(dir)
	if err != nil {
		t.Fatal(err)
	}
	if overrides.TerraformVersion != "1.6.6" {
		t.Errorf("TerraformVersion = %q, want %q", overrides.TerraformVersion, "1.6.6")
	}
	if overrides.UseTofu != true {
		t.Error("expected UseTofu to be true")
	}
	if overrides.Autodeploy == nil || !*overrides.Autodeploy {
		t.Error("expected Autodeploy = true")
	}
	if overrides.ManageState == nil || !*overrides.ManageState {
		t.Error("expected ManageState = true")
	}
	if overrides.ProtectFromDeletion == nil || !*overrides.ProtectFromDeletion {
		t.Error("expected ProtectFromDeletion = true")
	}
	if overrides.Space != "space-b" {
		t.Errorf("Space = %q, want %q", overrides.Space, "space-b")
	}
	if len(overrides.Labels) != 1 || overrides.Labels[0] != "custom-label" {
		t.Errorf("Labels = %v, want [custom-label]", overrides.Labels)
	}
	if len(overrides.AdditionalProjectGlobs) != 1 || overrides.AdditionalProjectGlobs[0] != "shared/modules/**" {
		t.Errorf("AdditionalProjectGlobs = %v, want [shared/modules/**]", overrides.AdditionalProjectGlobs)
	}
}

func TestLoadStackOverrides_JSON(t *testing.T) {
	dir := t.TempDir()
	jsonContent := `{"ignore": true}`
	os.WriteFile(filepath.Join(dir, ".spacelift.json"), []byte(jsonContent), 0644)
	tofuVersionContent := "1.7.0\n"
	os.WriteFile(filepath.Join(dir, ".opentofu-version"), []byte(tofuVersionContent), 0644)

	overrides, err := loadStackOverrides(dir)
	if err != nil {
		t.Fatal(err)
	}
	if overrides.TerraformVersion != "1.7.0" {
		t.Errorf("TerraformVersion = %q, want %q", overrides.TerraformVersion, "1.7.0")
	}
	if !overrides.UseTofu {
		t.Error("expected UseTofu to be true")
	}
	if !overrides.Ignore {
		t.Error("expected Ignore = true")
	}
}

// .terraform-version files are for local version managers and must not reach
// Spacelift. Reading them set UseTofu=false, flipping the stack to
// TERRAFORM_FOSS, which Spacelift only supports up to 1.5.7.
func TestLoadStackOverrides_TerraformVersionIsIgnored(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".terraform-version"), []byte("1.14.0\n"), 0644)

	overrides, err := loadStackOverrides(dir)
	if err != nil {
		t.Fatal(err)
	}
	if overrides.TerraformVersion != "" {
		t.Errorf("TerraformVersion = %q, want empty (.terraform-version must be ignored)", overrides.TerraformVersion)
	}
	if overrides.UseTofu {
		t.Error("expected UseTofu to stay false so the parent tool choice is inherited")
	}
}

// A .terraform-version alongside a .opentofu-version must not disturb the
// inherited OpenTofu tool choice or version.
func TestLoadStackOverrides_TerraformVersionDoesNotOverrideTofu(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".terraform-version"), []byte("1.14.0\n"), 0644)
	os.WriteFile(filepath.Join(dir, ".opentofu-version"), []byte("1.12.5\n"), 0644)

	overrides, err := loadStackOverrides(dir)
	if err != nil {
		t.Fatal(err)
	}
	if overrides.TerraformVersion != "1.12.5" {
		t.Errorf("TerraformVersion = %q, want %q", overrides.TerraformVersion, "1.12.5")
	}
	if !overrides.UseTofu {
		t.Error("expected UseTofu to be true")
	}
}

func TestLoadStackOverrides_YAMLTakesPrecedence(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".spacelift.yaml"), []byte(`space: "from-yaml"`), 0644)
	os.WriteFile(filepath.Join(dir, ".spacelift.json"), []byte(`{"space": "from-json"}`), 0644)

	overrides, err := loadStackOverrides(dir)
	if err != nil {
		t.Fatal(err)
	}
	if overrides.Space != "from-yaml" {
		t.Errorf("expected YAML to take precedence, got %q", overrides.Space)
	}
}

func TestLoadStackOverrides_Ignore(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".spacelift.yaml"), []byte("ignore: true\n"), 0644)

	overrides, err := loadStackOverrides(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !overrides.Ignore {
		t.Error("expected Ignore = true")
	}
}

func TestLoadStackOverrides_UnknownFieldError(t *testing.T) {
	dir := t.TempDir()
	yamlContent := `
terraform_version: "1.5.3"
unknown_field: "value"
space: "myspace"
`
	os.WriteFile(filepath.Join(dir, ".spacelift.yaml"), []byte(yamlContent), 0644)

	_, err := loadStackOverrides(dir)
	if err == nil {
		t.Fatal("expected an UnknownFieldsError, got no error")
	}

	ferr, ok := err.(UnknownFieldsError)
	if !ok {
		t.Fatalf("expected an UnknownFieldsError, got %T", err)
	}
	if !slices.Contains(ferr.Fields, "terraform_version") {
		t.Errorf("expected `terraform_version` in unknown fields, got %v", ferr.Fields)
	}
	if !slices.Contains(ferr.Fields, "unknown_field") {
		t.Errorf("expected `unknown_field` in unknown fields, got %v", ferr.Fields)
	}
}

func TestLoadStackOverrides_InvalidYAML(t *testing.T) {
	dir := t.TempDir()
	// Unclosed bracket is definitively invalid YAML
	os.WriteFile(filepath.Join(dir, ".spacelift.yaml"), []byte("key: [\n"), 0644)

	_, err := loadStackOverrides(dir)
	if err == nil {
		t.Error("expected error for invalid YAML")
	}
}

func TestLoadStackOverrides_WorkerPoolID(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".spacelift.yaml"), []byte("worker_pool_id: \"pool-123\"\n"), 0644)

	overrides, err := loadStackOverrides(dir)
	if err != nil {
		t.Fatal(err)
	}
	if overrides.WorkerPoolID != "pool-123" {
		t.Errorf("WorkerPoolID = %q, want %q", overrides.WorkerPoolID, "pool-123")
	}
}

func TestLoadStackOverrides_BoolFalseOverride(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".spacelift.yaml"), []byte("autodeploy: false\n"), 0644)

	overrides, err := loadStackOverrides(dir)
	if err != nil {
		t.Fatal(err)
	}
	// autodeploy should be explicitly set to false (not nil)
	if overrides.Autodeploy == nil {
		t.Error("expected Autodeploy to be set (not nil)")
	}
	if *overrides.Autodeploy != false {
		t.Error("expected Autodeploy = false")
	}
}

func TestLoadStackOverrides_LabelsReplace(t *testing.T) {
	dir := t.TempDir()
	yamlContent := `
labels_replace:
  - "only-this-label"
  - "and-this-one"
`
	os.WriteFile(filepath.Join(dir, ".spacelift.yaml"), []byte(yamlContent), 0644)

	overrides, err := loadStackOverrides(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(overrides.LabelsReplace) != 2 {
		t.Fatalf("LabelsReplace len = %d, want 2", len(overrides.LabelsReplace))
	}
	if overrides.LabelsReplace[0] != "only-this-label" {
		t.Errorf("LabelsReplace[0] = %q, want %q", overrides.LabelsReplace[0], "only-this-label")
	}
}

func TestLoadStackOverrides_AllowRunPromotion(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".spacelift.yaml"), []byte("allow_run_promotion: true\n"), 0644)

	overrides, err := loadStackOverrides(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if overrides.AllowRunPromotion == nil || !*overrides.AllowRunPromotion {
		t.Errorf("expected AllowRunPromotion = true, got %v", overrides.AllowRunPromotion)
	}
}

func TestMergeOverrides_AllowRunPromotionOverlayWins(t *testing.T) {
	base := &StackOverrides{AllowRunPromotion: boolPtr(false)}
	overlay := &StackOverrides{AllowRunPromotion: boolPtr(true)}

	merged := mergeOverrides(base, overlay)

	if merged.AllowRunPromotion == nil || !*merged.AllowRunPromotion {
		t.Errorf("expected overlay AllowRunPromotion = true to win, got %v", merged.AllowRunPromotion)
	}
}

func TestMergeOverrides_AllowRunPromotionInherited(t *testing.T) {
	base := &StackOverrides{AllowRunPromotion: boolPtr(true)}

	merged := mergeOverrides(base, &StackOverrides{})

	if merged.AllowRunPromotion == nil || !*merged.AllowRunPromotion {
		t.Errorf("expected base AllowRunPromotion = true to be inherited, got %v", merged.AllowRunPromotion)
	}
}

func TestMergeOverrides_StringFields(t *testing.T) {
	base := &StackOverrides{
		TerraformVersion:  "1.5.3",
		TerragruntVersion: "0.48.6",
		Space:             "space-a",
	}
	overlay := &StackOverrides{
		TerraformVersion: "1.8.0",
	}
	result := mergeOverrides(base, overlay)

	if result.TerraformVersion != "1.8.0" {
		t.Errorf("TerraformVersion = %q, want %q", result.TerraformVersion, "1.8.0")
	}
	if result.TerragruntVersion != "0.48.6" {
		t.Errorf("TerragruntVersion = %q, want %q (should inherit from base)", result.TerragruntVersion, "0.48.6")
	}
	if result.Space != "space-a" {
		t.Errorf("Space = %q, want %q (should inherit from base)", result.Space, "space-a")
	}
}

func TestMergeOverrides_BoolFields(t *testing.T) {
	base := &StackOverrides{
		Autodeploy:  boolPtr(false),
		ManageState: boolPtr(true),
	}
	overlay := &StackOverrides{
		Autodeploy: boolPtr(true),
	}
	result := mergeOverrides(base, overlay)

	if result.Autodeploy == nil || !*result.Autodeploy {
		t.Error("expected Autodeploy = true (overlay wins)")
	}
	if result.ManageState == nil || !*result.ManageState {
		t.Error("expected ManageState = true (inherited from base)")
	}
	if result.ProtectFromDeletion != nil {
		t.Error("expected ProtectFromDeletion = nil (neither set)")
	}
}

func TestMergeOverrides_WorkerPoolID(t *testing.T) {
	base := &StackOverrides{
		WorkerPoolID: "base-pool-id",
	}
	overlay := &StackOverrides{
		WorkerPoolID: "overlay-pool-id",
	}
	result := mergeOverrides(base, overlay)

	if result.WorkerPoolID != "overlay-pool-id" {
		t.Errorf("WorkerPoolID = %q, want %q (overlay wins)", result.WorkerPoolID, "overlay-pool-id")
	}

	// Empty overlay should not override base
	result2 := mergeOverrides(base, &StackOverrides{})
	if result2.WorkerPoolID != "base-pool-id" {
		t.Errorf("WorkerPoolID = %q, want %q (should inherit from base)", result2.WorkerPoolID, "base-pool-id")
	}
}

func TestMergeOverrides_LabelsAccumulate(t *testing.T) {
	base := &StackOverrides{
		Labels: []string{"root-label-a", "root-label-b"},
	}
	overlay := &StackOverrides{
		Labels: []string{"child-label"},
	}
	result := mergeOverrides(base, overlay)

	want := []string{"root-label-a", "root-label-b", "child-label"}
	if len(result.Labels) != len(want) {
		t.Fatalf("Labels = %v, want %v", result.Labels, want)
	}
	for i, l := range result.Labels {
		if l != want[i] {
			t.Errorf("Labels[%d] = %q, want %q", i, l, want[i])
		}
	}
}

func TestMergeOverrides_LabelsReplaceResetsAccumulation(t *testing.T) {
	base := &StackOverrides{
		Labels: []string{"root-label"},
	}
	overlay := &StackOverrides{
		LabelsReplace: []string{"replacement"},
	}
	result := mergeOverrides(base, overlay)

	if len(result.Labels) != 0 {
		t.Errorf("Labels should be cleared after labels_replace, got %v", result.Labels)
	}
	if len(result.LabelsReplace) != 1 || result.LabelsReplace[0] != "replacement" {
		t.Errorf("LabelsReplace = %v, want [replacement]", result.LabelsReplace)
	}
}

func TestMergeOverrides_LabelsAfterReplace(t *testing.T) {
	// Simulates: level 1 sets labels, level 2 uses labels_replace, level 3 adds labels
	level1 := &StackOverrides{Labels: []string{"a", "b"}}
	level2 := &StackOverrides{LabelsReplace: []string{"c"}}
	level3 := &StackOverrides{Labels: []string{"d"}}

	merged := mergeOverrides(level1, level2)
	merged = mergeOverrides(merged, level3)

	// After replace at level2, labels accumulate on top of replace
	if len(merged.LabelsReplace) != 2 || merged.LabelsReplace[0] != "c" || merged.LabelsReplace[1] != "d" {
		t.Errorf("LabelsReplace = %v, want [c d]", merged.LabelsReplace)
	}
}

func TestMergeOverrides_AdditionalProjectGlobsAccumulate(t *testing.T) {
	base := &StackOverrides{
		AdditionalProjectGlobs: []string{"shared/**"},
	}
	overlay := &StackOverrides{
		AdditionalProjectGlobs: []string{"modules/**"},
	}
	result := mergeOverrides(base, overlay)

	want := []string{"shared/**", "modules/**"}
	if len(result.AdditionalProjectGlobs) != len(want) {
		t.Fatalf("AdditionalProjectGlobs = %v, want %v", result.AdditionalProjectGlobs, want)
	}
	for i, g := range result.AdditionalProjectGlobs {
		if g != want[i] {
			t.Errorf("AdditionalProjectGlobs[%d] = %q, want %q", i, g, want[i])
		}
	}
}

func TestMergeOverrides_IgnorePropagates(t *testing.T) {
	base := &StackOverrides{Ignore: true}
	overlay := &StackOverrides{}
	result := mergeOverrides(base, overlay)

	if !result.Ignore {
		t.Error("expected Ignore = true (propagated from base)")
	}
}

func TestMergeOverrides_DoesNotMutateInputs(t *testing.T) {
	base := &StackOverrides{
		Labels:                 []string{"a"},
		AdditionalProjectGlobs: []string{"x"},
	}
	overlay := &StackOverrides{
		Labels:                 []string{"b"},
		AdditionalProjectGlobs: []string{"y"},
	}
	origBaseLabels := len(base.Labels)
	origBaseGlobs := len(base.AdditionalProjectGlobs)

	_ = mergeOverrides(base, overlay)

	if len(base.Labels) != origBaseLabels {
		t.Error("mergeOverrides mutated base.Labels")
	}
	if len(base.AdditionalProjectGlobs) != origBaseGlobs {
		t.Error("mergeOverrides mutated base.AdditionalProjectGlobs")
	}
}

func TestLoadHierarchicalOverrides_SingleLevel(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, ".spacelift.yaml"), []byte(`space: "foo"`), 0644)
	os.WriteFile(filepath.Join(root, ".opentofu-version"), []byte("1.5.3\n"), 0644)

	overrides, err := loadHierarchicalOverrides(root, root)
	if err != nil {
		t.Fatal(err)
	}
	if overrides.Space != "foo" {
		t.Errorf("Space = %q, want %q", overrides.Space, "foo")
	}
	if overrides.TerraformVersion != "1.5.3" {
		t.Errorf("TerraformVersion = %q, want %q", overrides.TerraformVersion, "1.5.3")
	}
}

func TestLoadHierarchicalOverrides_MultiLevel(t *testing.T) {
	root := t.TempDir()
	mid := filepath.Join(root, "group")
	leaf := filepath.Join(mid, "stack")
	os.MkdirAll(leaf, 0755)

	os.WriteFile(filepath.Join(root, ".spacelift.yaml"), []byte(`
labels:
  - "root-label"
`), 0644)
	os.WriteFile(filepath.Join(root, ".opentofu-version"), []byte("1.5.3\n"), 0644)
	os.WriteFile(filepath.Join(mid, ".spacelift.yaml"), []byte(`
labels:
  - "group-label"
`), 0644)
	os.WriteFile(filepath.Join(leaf, ".spacelift.yaml"), []byte(`
labels:
  - "stack-label"
`), 0644)
	os.WriteFile(filepath.Join(leaf, ".opentofu-version"), []byte("1.8.0\n"), 0644)

	overrides, err := loadHierarchicalOverrides(leaf, root)
	if err != nil {
		t.Fatal(err)
	}

	if overrides.TerraformVersion != "1.8.0" {
		t.Errorf("TerraformVersion = %q, want %q (leaf wins)", overrides.TerraformVersion, "1.8.0")
	}
	wantLabels := []string{"root-label", "group-label", "stack-label"}
	if len(overrides.Labels) != len(wantLabels) {
		t.Fatalf("Labels = %v, want %v", overrides.Labels, wantLabels)
	}
	for i, l := range overrides.Labels {
		if l != wantLabels[i] {
			t.Errorf("Labels[%d] = %q, want %q", i, l, wantLabels[i])
		}
	}
}

func TestLoadHierarchicalOverrides_NoFiles(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "child")
	os.MkdirAll(child, 0755)

	overrides, err := loadHierarchicalOverrides(child, root)
	if err != nil {
		t.Fatal(err)
	}
	if overrides.TerraformVersion != "" {
		t.Error("expected empty overrides when no files exist")
	}
}

func TestLoadHierarchicalOverrides_SkipsMissingMiddle(t *testing.T) {
	root := t.TempDir()
	mid := filepath.Join(root, "group")
	leaf := filepath.Join(mid, "stack")
	os.MkdirAll(leaf, 0755)

	// Only root and leaf have configs; middle has none
	os.WriteFile(filepath.Join(root, ".spacelift.yaml"), []byte(`
labels:
  - "root"
`), 0644)
	os.WriteFile(filepath.Join(leaf, ".spacelift.yaml"), []byte(`
labels:
  - "leaf"
`), 0644)

	overrides, err := loadHierarchicalOverrides(leaf, root)
	if err != nil {
		t.Fatal(err)
	}
	wantLabels := []string{"root", "leaf"}
	if len(overrides.Labels) != len(wantLabels) {
		t.Fatalf("Labels = %v, want %v", overrides.Labels, wantLabels)
	}
}

func TestLoadStackOverrides_DriftSchedule(t *testing.T) {
	dir := t.TempDir()
	yamlContent := `
drift_schedule:
  - "0 */4 * * *"
drift_reconcile: true
`
	os.WriteFile(filepath.Join(dir, ".spacelift.yaml"), []byte(yamlContent), 0644)

	overrides, err := loadStackOverrides(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(overrides.DriftSchedule) != 1 || overrides.DriftSchedule[0] != "0 */4 * * *" {
		t.Errorf("DriftSchedule = %v, want [\"0 */4 * * *\"]", overrides.DriftSchedule)
	}
	if overrides.DriftReconcile == nil || !*overrides.DriftReconcile {
		t.Error("expected DriftReconcile = true")
	}
}

func TestMergeOverrides_DriftScheduleOverlayWins(t *testing.T) {
	base := &StackOverrides{
		DriftSchedule: []string{"0 0 * * *"},
	}
	overlay := &StackOverrides{
		DriftSchedule: []string{"0 */4 * * *"},
	}
	result := mergeOverrides(base, overlay)

	if len(result.DriftSchedule) != 1 || result.DriftSchedule[0] != "0 */4 * * *" {
		t.Errorf("DriftSchedule = %v, want [\"0 */4 * * *\"] (overlay replaces)", result.DriftSchedule)
	}
}

func TestMergeOverrides_DriftScheduleInherited(t *testing.T) {
	base := &StackOverrides{
		DriftSchedule:  []string{"0 0 * * *"},
		DriftReconcile: boolPtr(true),
	}
	overlay := &StackOverrides{}
	result := mergeOverrides(base, overlay)

	if len(result.DriftSchedule) != 1 || result.DriftSchedule[0] != "0 0 * * *" {
		t.Errorf("DriftSchedule = %v, want [\"0 0 * * *\"] (inherited from base)", result.DriftSchedule)
	}
	if result.DriftReconcile == nil || !*result.DriftReconcile {
		t.Error("expected DriftReconcile = true (inherited from base)")
	}
}

func TestMergeOverrides_DriftScheduleExplicitEmptyDisables(t *testing.T) {
	base := &StackOverrides{
		DriftSchedule:  []string{"0 */4 * * *"},
		DriftReconcile: boolPtr(true),
	}
	// Explicit empty slice (as produced by `drift_schedule: []` in YAML)
	overlay := &StackOverrides{
		DriftSchedule: []string{},
	}
	result := mergeOverrides(base, overlay)

	if len(result.DriftSchedule) != 0 {
		t.Errorf("DriftSchedule = %v, want [] (explicit empty overrides parent)", result.DriftSchedule)
	}
}

func TestLoadStackOverrides_DriftIgnoreState(t *testing.T) {
	dir := t.TempDir()
	yamlContent := `
drift_schedule:
  - "0 */4 * * *"
drift_ignore_state: true
`
	os.WriteFile(filepath.Join(dir, ".spacelift.yaml"), []byte(yamlContent), 0644)

	overrides, err := loadStackOverrides(dir)
	if err != nil {
		t.Fatal(err)
	}
	if overrides.DriftIgnoreState == nil || !*overrides.DriftIgnoreState {
		t.Error("expected DriftIgnoreState = true")
	}
}

func TestMergeOverrides_DriftIgnoreStateOverlayWins(t *testing.T) {
	base := &StackOverrides{
		DriftIgnoreState: boolPtr(true),
	}
	overlay := &StackOverrides{
		DriftIgnoreState: boolPtr(false),
	}
	result := mergeOverrides(base, overlay)

	if result.DriftIgnoreState == nil || *result.DriftIgnoreState != false {
		t.Error("expected DriftIgnoreState = false (overlay wins)")
	}
}

func TestLoadStackOverrides_OpenTofuNative(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".spacelift.yaml"), []byte("opentofu_native: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	overrides, err := loadStackOverrides(dir)
	if err != nil {
		t.Fatal(err)
	}
	if overrides.OpenTofuNative == nil || !*overrides.OpenTofuNative {
		t.Errorf("OpenTofuNative = %v, want true", overrides.OpenTofuNative)
	}
}

func TestMergeOverrides_OpenTofuNative(t *testing.T) {
	tests := []struct {
		name    string
		base    *bool
		overlay *bool
		want    *bool
	}{
		{"unset", nil, nil, nil},
		{"inherited", boolPtr(true), nil, boolPtr(true)},
		{"overlay wins", boolPtr(true), boolPtr(false), boolPtr(false)},
		{"overlay sets", nil, boolPtr(true), boolPtr(true)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mergeOverrides(&StackOverrides{OpenTofuNative: tt.base}, &StackOverrides{OpenTofuNative: tt.overlay}).OpenTofuNative
			if (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
				t.Errorf("OpenTofuNative = %v, want %v", got, tt.want)
			}
		})
	}
}
