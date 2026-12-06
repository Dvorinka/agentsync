package internal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManifestCheckEnforcesHarnessPolicy(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config.toml")
	secret := "napi_abcdefghijklmnopqrstuvwxyz1234567890"
	configBody := `[mcp_servers.neon]
command = "neon-mcp"
[mcp_servers.retired]
command = "superset"
token = "` + secret + `"
`
	if err := os.WriteFile(config, []byte(configBody), 0600); err != nil {
		t.Fatal(err)
	}
	skills := filepath.Join(root, "skills")
	if err := os.MkdirAll(filepath.Join(skills, "core"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skills, "core", "SKILL.md"), []byte("core skill"), 0644); err != nil {
		t.Fatal(err)
	}
	tokenFile := filepath.Join(root, "token")
	if err := os.WriteFile(tokenFile, []byte("token-file-material\n"), 0600); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(root, "harness.yml")
	manifestBody := `version: 1
token_budgets:
  codex: 1
forbidden_patterns: [superset]
harnesses:
  codex:
    config: ` + config + `
    skills_dir: ` + skills + `
    canonical_skills: [core, missing-skill]
    approved_mcp: [neon]
mcp_servers:
  neon:
    secret_refs:
      Authorization: ${file:` + tokenFile + `}
`
	if err := os.WriteFile(manifest, []byte(manifestBody), 0600); err != nil {
		t.Fatal(err)
	}
	rep := RunManifestCheck(manifest)
	checks := map[string]Severity{}
	for _, f := range rep.Findings {
		checks[f.Check] = f.Status
		if strings.Contains(f.Message, secret) || strings.Contains(f.Message, "token-file-material") {
			t.Fatalf("secret material leaked in finding: %+v", f)
		}
	}
	for check, want := range map[string]Severity{
		"forbidden-pattern": SeverityFail,
		"plaintext-secret":  SeverityWarn,
		"unapproved-mcp":    SeverityFail,
		"canonical-skill":   SeverityOK, // overwritten below because duplicate check names use last value
		"token-budget":      SeverityWarn,
		"secret-ref":        SeverityOK,
	} {
		if check == "canonical-skill" {
			continue
		}
		if checks[check] != want {
			t.Fatalf("%s = %s, want %s; findings %+v", check, checks[check], want, rep.Findings)
		}
	}
	var sawMissingSkill bool
	for _, f := range rep.Findings {
		if f.Check == "canonical-skill" && f.Status == SeverityFail && strings.Contains(f.Message, "missing-skill") {
			sawMissingSkill = true
		}
	}
	if !sawMissingSkill {
		t.Fatalf("missing canonical skill not reported: %+v", rep.Findings)
	}
}

func TestManifestCheckMissingManifestSkips(t *testing.T) {
	rep := RunManifestCheck(filepath.Join(t.TempDir(), "absent.yml"))
	if len(rep.Findings) != 1 || rep.Findings[0].Status != SeveritySkip {
		t.Fatalf("missing manifest should skip once: %+v", rep)
	}
}

func TestExtractMCPServerNamesJSONAndTOML(t *testing.T) {
	jsonNames := extractMCPServerNames([]byte(`{"mcpServers":{"neon":{},"relay":{}}}`))
	if len(jsonNames) != 2 || jsonNames[0] != "neon" || jsonNames[1] != "relay" {
		t.Fatalf("json names %v", jsonNames)
	}
	tomlNames := extractMCPServerNames([]byte("[mcp_servers.neon]\n[mcp_servers.relay]\n"))
	if len(tomlNames) != 2 || tomlNames[0] != "neon" || tomlNames[1] != "relay" {
		t.Fatalf("toml names %v", tomlNames)
	}
}

func TestApplyManifestLinksCanonicalSkillWithoutOverwrite(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config.toml")
	if err := os.WriteFile(config, []byte("[mcp_servers.neon]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root, "source-skills")
	if err := os.MkdirAll(filepath.Join(source, "core"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "core", "SKILL.md"), []byte("core"), 0644); err != nil {
		t.Fatal(err)
	}
	skills := filepath.Join(root, "harness-skills")
	manifest := filepath.Join(root, "harness.yml")
	body := `harnesses:
  codex:
    config: ` + config + `
    skills_dir: ` + skills + `
    skill_source: ` + source + `
    canonical_skills: [core]
    approved_mcp: [neon]
`
	if err := os.WriteFile(manifest, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	dry := ApplyManifest(manifest, true)
	if _, err := os.Lstat(filepath.Join(skills, "core")); !os.IsNotExist(err) {
		t.Fatalf("dry-run created skill link: %+v", dry.Findings)
	}
	applied := ApplyManifest(manifest, false)
	if _, err := os.Stat(filepath.Join(skills, "core", "SKILL.md")); err != nil {
		t.Fatalf("apply did not link canonical skill: %v; %+v", err, applied.Findings)
	}
	var fixed bool
	for _, f := range applied.Findings {
		if f.Check == "canonical-skill" && f.Fixed {
			fixed = true
		}
	}
	if !fixed {
		t.Fatalf("apply did not report fixed canonical skill: %+v", applied.Findings)
	}
}
