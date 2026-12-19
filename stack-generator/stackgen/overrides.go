package stackgen

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// --- Per-stack overrides ---

// StackOverrides holds optional per-stack configuration overrides
// read from .spacelift.yaml or .spacelift.json.
//
// Overrides are resolved hierarchically: files at parent directories are
// merged bottom-up so that more-specific (deeper) values win. String and
// *bool fields use "last non-zero wins". Labels and AdditionalProjectGlobs
// accumulate (append) through the hierarchy. LabelsReplace, when set at
// any level, replaces all accumulated labels from that point.
//
// OpenTofuNative renders the stack with the native OpenTofu vendor
// (`opentofu {}` block) instead of the Terraform vendor with
// terraform_workflow_tool = "OPEN_TOFU". Only set it after the stack has been
// migrated to the OpenTofu vendor in Spacelift.
type StackOverrides struct {
	TerraformVersion       string
	TerragruntVersion      string
	UseTofu                bool
	Autodeploy             *bool    `yaml:"autodeploy" json:"autodeploy"`
	AllowRunPromotion      *bool    `yaml:"allow_run_promotion" json:"allow_run_promotion"`
	ManageState            *bool    `yaml:"manage_state" json:"manage_state"`
	ProtectFromDeletion    *bool    `yaml:"protect_from_deletion" json:"protect_from_deletion"`
	Space                  string   `yaml:"space" json:"space"`
	WorkerPoolID           string   `yaml:"worker_pool_id" json:"worker_pool_id"`
	Labels                 []string `yaml:"labels" json:"labels"`
	LabelsReplace          []string `yaml:"labels_replace" json:"labels_replace"`
	AdditionalProjectGlobs []string `yaml:"additional_project_globs" json:"additional_project_globs"`
	DriftSchedule          []string `yaml:"drift_schedule" json:"drift_schedule"`
	DriftReconcile         *bool    `yaml:"drift_reconcile" json:"drift_reconcile"`
	DriftIgnoreState       *bool    `yaml:"drift_ignore_state" json:"drift_ignore_state"`
	OpenTofuNative         *bool    `yaml:"opentofu_native" json:"opentofu_native"`
	Ignore                 bool     `yaml:"ignore" json:"ignore"`
}

// knownOverrideFields lists all recognized fields in .spacelift.yaml / .spacelift.json.
var knownOverrideFields = map[string]bool{
	"autodeploy":               true,
	"allow_run_promotion":      true,
	"manage_state":             true,
	"protect_from_deletion":    true,
	"space":                    true,
	"worker_pool_id":           true,
	"labels":                   true,
	"labels_replace":           true,
	"additional_project_globs": true,
	"drift_schedule":           true,
	"drift_reconcile":          true,
	"drift_ignore_state":       true,
	"opentofu_native":          true,
	"ignore":                   true,
}

// loadStackOverrides reads a .spacelift.yaml (or .spacelift.json) file from the
// given directory and returns parsed overrides. Returns an empty StackOverrides
// if no config file exists. Unknown fields produce an error.
// TerraformVersion and TerragruntVersion are pulled from .opentofu-version
// and .terragrunt-version files instead.
//
// .terraform-version files are deliberately not read here. Other tools (such
// as tenv) read them, and reading them here would couple the Spacelift tool
// choice to those pins: a bare .terraform-version would set UseTofu=false and
// flip the stack to TERRAFORM_FOSS, whose supported range tops out at 1.5.7.
// A .opentofu-version at the override root can supply a default for every
// stack.
func loadStackOverrides(dir string) (*StackOverrides, error) {
	overrides := &StackOverrides{}
	// Check for JSON
	jsonPath := filepath.Join(dir, ".spacelift.json")
	if data, err := os.ReadFile(jsonPath); err == nil {
		if overrides, err = parseOverridesJSON(jsonPath, data); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	// YAML takes precedence
	yamlPath := filepath.Join(dir, ".spacelift.yaml")
	if data, err := os.ReadFile(yamlPath); err == nil {
		if overrides, err = parseOverridesYAML(yamlPath, data); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	// Check for custom tofu version
	tofuVersionPath := filepath.Join(dir, ".opentofu-version")
	if data, err := os.ReadFile(tofuVersionPath); err == nil {
		overrides.TerraformVersion = strings.TrimSpace(string(data))
		overrides.UseTofu = true
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	// Check for custom terragrunt version
	terragruntVersionPath := filepath.Join(dir, ".terragrunt-version")
	if data, err := os.ReadFile(terragruntVersionPath); err == nil {
		overrides.TerragruntVersion = strings.TrimSpace(string(data))
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	return overrides, nil
}

func parseOverridesYAML(path string, data []byte) (*StackOverrides, error) {
	var overrides StackOverrides
	if err := yaml.Unmarshal(data, &overrides); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	var raw map[string]interface{}
	if err := yaml.Unmarshal(data, &raw); err == nil {
		if err := checkUnknownFields(path, raw); err != nil {
			return nil, err
		}
	}
	return &overrides, nil
}

func parseOverridesJSON(path string, data []byte) (*StackOverrides, error) {
	var overrides StackOverrides
	if err := json.Unmarshal(data, &overrides); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err == nil {
		if err := checkUnknownFields(path, raw); err != nil {
			return nil, err
		}
	}
	return &overrides, nil
}

type UnknownFieldsError struct {
	Path   string
	Fields []string
}

func (e UnknownFieldsError) Error() string {
	return fmt.Sprintf("parsing %s: unknown fields %v", e.Path, e.Fields)
}

func checkUnknownFields(path string, raw map[string]interface{}) error {
	unknown := UnknownFieldsError{Path: path}
	for key := range raw {
		if !knownOverrideFields[key] {
			unknown.Fields = append(unknown.Fields, key)
		}
	}
	if len(unknown.Fields) != 0 {
		return unknown
	}
	return nil
}

// mergeOverrides produces a new StackOverrides by overlaying `overlay` on top
// of `base`. Scalar fields in overlay win when non-zero; slice fields (Labels,
// AdditionalProjectGlobs) accumulate; LabelsReplace replaces all prior labels.
func mergeOverrides(base, overlay *StackOverrides) *StackOverrides {
	result := *base

	// set UseTofu at the same time, since it's set by a similar process
	if overlay.TerraformVersion != "" {
		result.TerraformVersion = overlay.TerraformVersion
		result.UseTofu = overlay.UseTofu
	}
	if overlay.TerragruntVersion != "" {
		result.TerragruntVersion = overlay.TerragruntVersion
	}
	if overlay.Autodeploy != nil {
		result.Autodeploy = overlay.Autodeploy
	}
	if overlay.AllowRunPromotion != nil {
		result.AllowRunPromotion = overlay.AllowRunPromotion
	}
	if overlay.ManageState != nil {
		result.ManageState = overlay.ManageState
	}
	if overlay.ProtectFromDeletion != nil {
		result.ProtectFromDeletion = overlay.ProtectFromDeletion
	}
	if overlay.Space != "" {
		result.Space = overlay.Space
	}
	if overlay.WorkerPoolID != "" {
		result.WorkerPoolID = overlay.WorkerPoolID
	}

	if len(overlay.LabelsReplace) > 0 {
		result.Labels = nil
		result.LabelsReplace = overlay.LabelsReplace
	}
	if len(overlay.Labels) > 0 {
		if len(result.LabelsReplace) > 0 {
			result.LabelsReplace = append(append([]string{}, result.LabelsReplace...), overlay.Labels...)
		} else {
			result.Labels = append(append([]string{}, result.Labels...), overlay.Labels...)
		}
	}

	if len(overlay.AdditionalProjectGlobs) > 0 {
		result.AdditionalProjectGlobs = append(
			append([]string{}, result.AdditionalProjectGlobs...),
			overlay.AdditionalProjectGlobs...,
		)
	}

	if overlay.DriftSchedule != nil {
		result.DriftSchedule = append([]string{}, overlay.DriftSchedule...)
	}
	if overlay.DriftReconcile != nil {
		result.DriftReconcile = overlay.DriftReconcile
	}
	if overlay.DriftIgnoreState != nil {
		result.DriftIgnoreState = overlay.DriftIgnoreState
	}

	if overlay.OpenTofuNative != nil {
		result.OpenTofuNative = overlay.OpenTofuNative
	}

	if overlay.Ignore {
		result.Ignore = true
	}

	return &result
}

// loadHierarchicalOverrides loads .spacelift.yaml files from rootDir down to
// dir, merging each level so that deeper directories override shallower ones.
func loadHierarchicalOverrides(dir string, rootDir string) (*StackOverrides, error) {
	dir = filepath.Clean(dir)
	rootDir = filepath.Clean(rootDir)

	var chain []string
	current := dir
	for {
		chain = append([]string{current}, chain...)
		if current == rootDir {
			break
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}

	merged := &StackOverrides{}
	for _, d := range chain {
		local, err := loadStackOverrides(d)
		if err != nil {
			return nil, err
		}
		merged = mergeOverrides(merged, local)
	}
	return merged, nil
}
