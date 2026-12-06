package internal

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// RepoOpts controls agentsync repo inspection and safe auto-fixes.
type RepoOpts struct {
	Root string
	Fix  bool
}

var (
	localPathRefRe = regexp.MustCompile(`(?m)(/home/[A-Za-z0-9._-]+/|/Users/[A-Za-z0-9._-]+/|/tmp/[A-Za-z0-9._/-]+)`)
)

const defaultRenovateJSON = `{
  "$schema": "https://docs.renovatebot.com/renovate-schema.json",
  "extends": ["config:recommended"],
  "minimumReleaseAge": "7 days"
}
`

// RunRepo audits repository agent instructions, shims, dependency automation, and CI workflows.
func RunRepo(opts RepoOpts) Report {
	root := opts.Root
	if root == "" {
		root = "."
	}
	var findings []Finding
	findings = append(findings, checkAgentsMD(root)...)
	findings = append(findings, checkClaudeShim(root, opts.Fix)...)
	findings = append(findings, checkGitignore(root)...)
	findings = append(findings, checkDepAutomation(root, opts.Fix)...)
	findings = append(findings, checkCIWorkflows(root)...)
	return Report{
		Command:  "repo",
		Summary:  Summarize(findings),
		Findings: findings,
	}
}

func checkAgentsMD(root string) []Finding {
	p := filepath.Join(root, "AGENTS.md")
	raw, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return []Finding{{Scope: "repo", Check: "agents-md", Status: SeverityWarn, Path: p, Message: "missing AGENTS.md"}}
		}
		return []Finding{{Scope: "repo", Check: "agents-md", Status: SeverityFail, Path: p, Message: err.Error()}}
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return []Finding{{Scope: "repo", Check: "agents-md", Status: SeverityWarn, Path: p, Message: "AGENTS.md is empty"}}
	}
	var out []Finding
	if m := localPathRefRe.FindString(string(raw)); m != "" {
		out = append(out, Finding{Scope: "repo", Check: "agents-md.paths", Status: SeverityWarn, Path: p, Message: fmt.Sprintf("workstation-specific path reference %q found in AGENTS.md", m)})
	}
	if rawSecretRe.Match(raw) {
		out = append(out, Finding{Scope: "repo", Check: "agents-md.secrets", Status: SeverityFail, Path: p, Message: "possible raw secret found in AGENTS.md"})
	}
	if len(out) == 0 {
		out = append(out, Finding{Scope: "repo", Check: "agents-md", Status: SeverityOK, Path: p, Message: "present and portable"})
	}
	return out
}

func checkClaudeShim(root string, fix bool) []Finding {
	agentsPath := filepath.Join(root, "AGENTS.md")
	claudePath := filepath.Join(root, "CLAUDE.md")
	_, agentsErr := os.Stat(agentsPath)
	raw, claudeErr := os.ReadFile(claudePath)
	if os.IsNotExist(claudeErr) {
		if fix && agentsErr == nil {
			if werr := os.WriteFile(claudePath, []byte("@AGENTS.md\n"), 0644); werr != nil {
				return []Finding{{Scope: "repo", Check: "claude-shim", Status: SeverityFail, Path: claudePath, Message: werr.Error()}}
			}
			return []Finding{{Scope: "repo", Check: "claude-shim", Status: SeverityOK, Path: claudePath, Message: "created @AGENTS.md shim", Fixed: true}}
		}
		return []Finding{{Scope: "repo", Check: "claude-shim", Status: SeverityWarn, Path: claudePath, Message: "missing CLAUDE.md shim (run with --fix to create @AGENTS.md)"}}
	}
	if claudeErr != nil {
		return []Finding{{Scope: "repo", Check: "claude-shim", Status: SeverityFail, Path: claudePath, Message: claudeErr.Error()}}
	}
	text := strings.TrimSpace(string(raw))
	if agentsErr == nil && !strings.Contains(text, "@AGENTS.md") {
		return []Finding{{Scope: "repo", Check: "claude-shim", Status: SeverityWarn, Path: claudePath, Message: "CLAUDE.md exists alongside AGENTS.md without @AGENTS.md reference"}}
	}
	return []Finding{{Scope: "repo", Check: "claude-shim", Status: SeverityOK, Path: claudePath, Message: "ok"}}
}

func checkGitignore(root string) []Finding {
	p := filepath.Join(root, ".gitignore")
	raw, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return []Finding{{Scope: "repo", Check: "gitignore", Status: SeverityWarn, Path: p, Message: "missing .gitignore"}}
		}
		return []Finding{{Scope: "repo", Check: "gitignore", Status: SeverityFail, Path: p, Message: err.Error()}}
	}
	hasEnv := false
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == ".env" || line == ".env*" || line == "*.env" || strings.HasPrefix(line, ".env.") {
			hasEnv = true
			break
		}
	}
	if !hasEnv {
		return []Finding{{Scope: "repo", Check: "gitignore", Status: SeverityWarn, Path: p, Message: ".gitignore does not ignore .env files"}}
	}
	return []Finding{{Scope: "repo", Check: "gitignore", Status: SeverityOK, Path: p, Message: "ignores .env"}}
}

func checkDepAutomation(root string, fix bool) []Finding {
	renovateCandidates := []string{
		filepath.Join(root, "renovate.json"),
		filepath.Join(root, ".github", "renovate.json"),
	}
	var renovatePath string
	for _, cand := range renovateCandidates {
		if _, err := os.Stat(cand); err == nil {
			renovatePath = cand
			break
		}
	}
	dependabotPath := filepath.Join(root, ".github", "dependabot.yml")
	_, depErr := os.Stat(dependabotPath)
	hasDependabot := depErr == nil

	var out []Finding
	if renovatePath != "" {
		raw, err := os.ReadFile(renovatePath)
		if err != nil {
			out = append(out, Finding{Scope: "repo", Check: "renovate", Status: SeverityFail, Path: renovatePath, Message: err.Error()})
		} else if !json.Valid(raw) {
			out = append(out, Finding{Scope: "repo", Check: "renovate", Status: SeverityFail, Path: renovatePath, Message: "invalid JSON in Renovate config"})
		} else {
			out = append(out, Finding{Scope: "repo", Check: "renovate", Status: SeverityOK, Path: renovatePath, Message: "valid JSON"})
		}
		if hasDependabot {
			out = append(out, Finding{Scope: "repo", Check: "dependabot", Status: SeverityWarn, Path: dependabotPath, Message: "stale dependabot.yml coexists with Renovate"})
		}
		return out
	}

	if hasDependabot {
		return []Finding{{Scope: "repo", Check: "dependabot", Status: SeverityWarn, Path: dependabotPath, Message: "legacy dependabot.yml present without Renovate config"}}
	}

	target := filepath.Join(root, "renovate.json")
	if fix {
		if err := os.WriteFile(target, []byte(defaultRenovateJSON), 0644); err != nil {
			return []Finding{{Scope: "repo", Check: "renovate", Status: SeverityFail, Path: target, Message: err.Error()}}
		}
		return []Finding{{Scope: "repo", Check: "renovate", Status: SeverityOK, Path: target, Message: "created renovate.json", Fixed: true}}
	}
	return []Finding{{Scope: "repo", Check: "renovate", Status: SeverityWarn, Path: target, Message: "no Renovate config found (run with --fix to create renovate.json)"}}
}

func checkCIWorkflows(root string) []Finding {
	wfDir := filepath.Join(root, ".github", "workflows")
	ents, err := os.ReadDir(wfDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []Finding{{Scope: "repo", Check: "ci", Status: SeverityWarn, Path: wfDir, Message: "no .github/workflows directory"}}
		}
		return []Finding{{Scope: "repo", Check: "ci", Status: SeverityFail, Path: wfDir, Message: err.Error()}}
	}
	ymls := 0
	for _, ent := range ents {
		if !ent.IsDir() && (strings.HasSuffix(ent.Name(), ".yml") || strings.HasSuffix(ent.Name(), ".yaml")) {
			ymls++
		}
	}
	if ymls == 0 {
		return []Finding{{Scope: "repo", Check: "ci", Status: SeverityWarn, Path: wfDir, Message: "no workflow YAML files found"}}
	}
	return []Finding{{Scope: "repo", Check: "ci", Status: SeverityOK, Path: wfDir, Message: fmt.Sprintf("%d workflow file(s)", ymls)}}
}
