package internal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// HarnessManifest is the declarative harness policy consumed by `agentsync check`.
type HarnessManifest struct {
	Version           int                        `yaml:"version"`
	TokenBudgets      map[string]int             `yaml:"token_budgets"`
	ForbiddenPatterns []string                   `yaml:"forbidden_patterns"`
	Harnesses         map[string]ManifestHarness `yaml:"harnesses"`
	MCPServers        map[string]ManifestMCP     `yaml:"mcp_servers"`
}

type ManifestHarness struct {
	Config          string   `yaml:"config"`
	SkillsDir       string   `yaml:"skills_dir"`
	SkillSource     string   `yaml:"skill_source"`
	CanonicalSkills []string `yaml:"canonical_skills"`
	ApprovedMCP     []string `yaml:"approved_mcp"`
}

type ManifestMCP struct {
	SecretRefs map[string]string `yaml:"secret_refs"`
}

var (
	secretFileRefRe = regexp.MustCompile(`^\$\{file:(.+)\}$`)
	tomlMCPRe       = regexp.MustCompile(`(?m)^\s*\[mcp_servers\.([^.\]\s]+)`)
)

// RunManifestCheck validates harnesses against ~/.config/tdvorak/harness.yml
// (or an explicit manifest path). It is read-only and never reports secret values.
func RunManifestCheck(manifestPath string) Report {
	return runManifest(manifestPath, false, false)
}

// ApplyManifest validates the manifest and safely links missing canonical skills
// from each harness's skill_source (default ~/.agents/skills). It never removes
// or overwrites existing paths.
func ApplyManifest(manifestPath string, dryRun bool) Report {
	return runManifest(manifestPath, true, dryRun)
}

func runManifest(manifestPath string, apply, dryRun bool) Report {
	rep := Report{Command: "check"}
	if apply {
		rep.Command = "apply"
	}
	if manifestPath == "" {
		home, _ := os.UserHomeDir()
		manifestPath = filepath.Join(home, ".config", "tdvorak", "harness.yml")
	}
	manifestPath = expandHomePath(manifestPath)
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		status := SeverityFail
		if os.IsNotExist(err) {
			status = SeveritySkip
		}
		rep.Findings = []Finding{{Scope: "manifest", Check: "load", Status: status, Path: manifestPath, Message: "harness manifest not readable"}}
		rep.Summary = Summarize(rep.Findings)
		return rep
	}
	var manifest HarnessManifest
	if err := yaml.Unmarshal(raw, &manifest); err != nil {
		rep.Findings = []Finding{{Scope: "manifest", Check: "parse", Status: SeverityFail, Path: manifestPath, Message: "malformed harness manifest YAML"}}
		rep.Summary = Summarize(rep.Findings)
		return rep
	}
	var findings []Finding
	findings = append(findings, Finding{Scope: "manifest", Check: "parse", Status: SeverityOK, Path: manifestPath, Message: "valid harness manifest"})
	for _, name := range sortedKeys(manifest.Harnesses) {
		findings = append(findings, checkManifestHarness(name, manifest.Harnesses[name], manifest, apply, dryRun)...)
	}
	for _, name := range sortedKeys(manifest.MCPServers) {
		findings = append(findings, checkManifestMCP(name, manifest.MCPServers[name])...)
	}
	rep.Findings = findings
	rep.Summary = Summarize(findings)
	return rep
}

func checkManifestHarness(name string, h ManifestHarness, manifest HarnessManifest, apply, dryRun bool) []Finding {
	var out []Finding
	scope := "harness." + name
	configPath := expandHomePath(h.Config)
	var configBytes int64
	var raw []byte
	if configPath == "" {
		out = append(out, Finding{Scope: scope, Check: "config", Status: SeverityWarn, Message: "no config path declared"})
	} else if b, err := os.ReadFile(configPath); err != nil {
		out = append(out, Finding{Scope: scope, Check: "config", Status: SeverityWarn, Path: configPath, Message: "declared config not present"})
	} else {
		raw = b
		configBytes = int64(len(b))
		out = append(out, Finding{Scope: scope, Check: "config", Status: SeverityOK, Path: configPath, Message: "declared config present"})
		lower := bytes.ToLower(b)
		for _, pattern := range manifest.ForbiddenPatterns {
			if pattern != "" && bytes.Contains(lower, bytes.ToLower([]byte(pattern))) {
				out = append(out, Finding{Scope: scope, Check: "forbidden-pattern", Status: SeverityFail, Path: configPath, Message: fmt.Sprintf("forbidden pattern %q present", pattern)})
			}
		}
		if secretScanHit(b) {
			out = append(out, secretFinding(scope, "plaintext-secret", configPath))
		}
	}

	if len(h.ApprovedMCP) > 0 && len(raw) > 0 {
		approved := map[string]bool{}
		for _, server := range h.ApprovedMCP {
			approved[server] = true
		}
		for _, server := range extractMCPServerNames(raw) {
			if !approved[server] {
				out = append(out, Finding{Scope: scope, Check: "unapproved-mcp", Status: SeverityFail, Path: configPath, Message: fmt.Sprintf("MCP server %q is not approved for this harness", server)})
			}
		}
	}

	skillsDir := expandHomePath(h.SkillsDir)
	var skillBytes int64
	for _, skill := range h.CanonicalSkills {
		skillPath := filepath.Join(skillsDir, skill, "SKILL.md")
		info, err := os.Stat(skillPath)
		if err != nil && apply {
			fixed, fixErr := linkCanonicalSkill(skillsDir, h.SkillSource, skill, dryRun)
			if fixErr != nil {
				out = append(out, Finding{Scope: scope, Check: "canonical-skill", Status: SeverityFail, Path: skillPath, Message: fmt.Sprintf("canonical skill %q missing: %v", skill, fixErr)})
				continue
			}
			if fixed {
				out = append(out, Finding{Scope: scope, Check: "canonical-skill", Status: SeverityOK, Path: skillPath, Message: fmt.Sprintf("canonical skill %q linked", skill), Fixed: true})
				continue
			}
			out = append(out, Finding{Scope: scope, Check: "canonical-skill", Status: SeverityWarn, Path: skillPath, Message: fmt.Sprintf("canonical skill %q would be linked", skill)})
			continue
		}
		if err != nil {
			out = append(out, Finding{Scope: scope, Check: "canonical-skill", Status: SeverityFail, Path: skillPath, Message: fmt.Sprintf("canonical skill %q missing", skill)})
			continue
		}
		skillBytes += info.Size()
		out = append(out, Finding{Scope: scope, Check: "canonical-skill", Status: SeverityOK, Path: skillPath, Message: fmt.Sprintf("canonical skill %q present", skill)})
	}
	if budget := manifest.TokenBudgets[name]; budget > 0 {
		estimate := int((configBytes + skillBytes) / 4)
		if estimate > budget {
			out = append(out, Finding{Scope: scope, Check: "token-budget", Status: SeverityWarn, Message: fmt.Sprintf("static instruction/token estimate %d exceeds budget %d", estimate, budget)})
		} else {
			out = append(out, Finding{Scope: scope, Check: "token-budget", Status: SeverityOK, Message: fmt.Sprintf("static instruction/token estimate %d within budget %d", estimate, budget)})
		}
	}
	return out
}

func linkCanonicalSkill(skillsDir, sourceDir, skill string, dryRun bool) (bool, error) {
	if skillsDir == "" || skill == "" || strings.Contains(skill, "/") || strings.Contains(skill, "\\") {
		return false, fmt.Errorf("invalid skill or skills_dir")
	}
	if sourceDir == "" {
		sourceDir = "~/.agents/skills"
	}
	source := filepath.Join(expandHomePath(sourceDir), skill)
	info, err := os.Stat(source)
	if err != nil || !info.IsDir() {
		return false, fmt.Errorf("source skill unavailable")
	}
	link := filepath.Join(skillsDir, skill)
	if _, err := os.Lstat(link); err == nil {
		return false, fmt.Errorf("target exists but is unreadable or broken")
	}
	if dryRun {
		return false, nil
	}
	if err := os.MkdirAll(skillsDir, 0755); err != nil {
		return false, err
	}
	if err := os.Symlink(source, link); err != nil {
		return false, err
	}
	return true, nil
}

func checkManifestMCP(name string, server ManifestMCP) []Finding {
	var out []Finding
	scope := "mcp." + name
	for _, key := range sortedKeys(server.SecretRefs) {
		ref := server.SecretRefs[key]
		match := secretFileRefRe.FindStringSubmatch(strings.TrimSpace(ref))
		if len(match) != 2 {
			out = append(out, Finding{Scope: scope, Check: "secret-ref", Status: SeverityFail, Message: fmt.Sprintf("%s must use ${file:...} secret binding", key)})
			continue
		}
		path := expandHomePath(match[1])
		info, err := os.Stat(path)
		if err != nil {
			out = append(out, Finding{Scope: scope, Check: "secret-ref", Status: SeverityFail, Path: path, Message: fmt.Sprintf("%s secret file missing", key)})
			continue
		}
		if info.Mode().Perm()&0077 != 0 {
			out = append(out, Finding{Scope: scope, Check: "secret-ref", Status: SeverityFail, Path: path, Message: fmt.Sprintf("%s secret file is group/world-readable", key)})
		} else {
			out = append(out, Finding{Scope: scope, Check: "secret-ref", Status: SeverityOK, Path: path, Message: fmt.Sprintf("%s uses private file binding", key)})
		}
	}
	return out
}

func extractMCPServerNames(raw []byte) []string {
	seen := map[string]bool{}
	var js any
	if json.Unmarshal(raw, &js) == nil {
		walkJSONMCP(js, seen)
	}
	for _, match := range tomlMCPRe.FindAllSubmatch(raw, -1) {
		seen[string(match[1])] = true
	}
	return sortedKeys(seen)
}

func walkJSONMCP(v any, seen map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		for key, value := range x {
			if key == "mcpServers" || key == "mcp_servers" {
				if servers, ok := value.(map[string]any); ok {
					for name := range servers {
						seen[name] = true
					}
				}
			}
			walkJSONMCP(value, seen)
		}
	case []any:
		for _, value := range x {
			walkJSONMCP(value, seen)
		}
	}
}

func expandHomePath(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if path == "~" {
				return home
			}
			return filepath.Join(home, strings.TrimPrefix(path, "~/"))
		}
	}
	return path
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
