package internal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// DoctorOpts controls where agentsync doctor looks for configs, skills, memory, and bins.
type DoctorOpts struct {
	Home      string
	SkillsDir string
	MemoryDir string
	BinDir    string
	PathEnv   string
	Strict    bool
	RunLeaks  bool // allow invoking external gitleaks if installed
}

var (
	wikiLinkRe = regexp.MustCompile(`\[\[([a-zA-Z0-9_./-]+?)\]\]`)
	// Split literal prefixes so scanners do not false-positive on the regex source.
	rawSecretRe        = regexp.MustCompile(`(` + `sk-ant-` + `|` + `sk-proj-` + `|` + `ghp_` + `|` + `github_pat_` + `|` + `sntrys_` + `|` + `rly_` + `|` + `napi_` + `)[A-Za-z0-9_-]{20,}`)
	secretAssignmentRe = regexp.MustCompile(`(?i)(authorization|api[_-]?key|access[_-]?token|secret|password)["']?\s*[:=]\s*["']?(?:bearer\s+)?[A-Za-z0-9_.-]{20,}`)
)

// RunDoctor executes harness, skill, memory, and local binary audits.
func RunDoctor(opts DoctorOpts) Report {
	opts = doctorDefaults(opts)
	var findings []Finding
	findings = append(findings, checkHarnesses(opts.Home, opts.PathEnv)...)
	findings = append(findings, checkSkills(opts.Home, opts.SkillsDir)...)
	findings = append(findings, checkMemory(opts.MemoryDir, opts.RunLeaks)...)
	findings = append(findings, checkBins(opts.BinDir, opts.PathEnv)...)
	return Report{
		Command:  "doctor",
		Summary:  Summarize(findings),
		Findings: findings,
	}
}

func doctorDefaults(opts DoctorOpts) DoctorOpts {
	if opts.Home == "" {
		opts.Home, _ = os.UserHomeDir()
	}
	if opts.SkillsDir == "" && opts.Home != "" {
		opts.SkillsDir = filepath.Join(opts.Home, ".agents", "skills")
	}
	if opts.MemoryDir == "" && opts.Home != "" {
		opts.MemoryDir = filepath.Join(opts.Home, "agent-memory")
	}
	if opts.BinDir == "" && opts.Home != "" {
		opts.BinDir = filepath.Join(opts.Home, ".local", "bin")
	}
	if opts.PathEnv == "" {
		opts.PathEnv = os.Getenv("PATH")
	}
	return opts
}

func configRootFor(home string) string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" && home == "" {
		return xdg
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" && home != "" {
		if defHome, _ := os.UserHomeDir(); defHome == home {
			return xdg
		}
	}
	return filepath.Join(home, ".config")
}

func secretScanHit(raw []byte) bool {
	return rawSecretRe.Match(raw) || secretAssignmentRe.Match(raw)
}

func secretFinding(scope, check, path string) Finding {
	status := SeverityWarn
	message := "plaintext credential-like value in user-private config (prefer env reference or token file)"
	if info, err := os.Stat(path); err != nil || info.Mode().Perm()&0077 != 0 {
		status = SeverityFail
		message = "credential-like value in group/world-readable config (chmod 600 and prefer env reference or token file)"
	}
	return Finding{Scope: scope, Check: check, Status: status, Path: path, Message: message}
}

func checkHarnesses(home, pathEnv string) []Finding {
	if home == "" {
		return []Finding{{Scope: "harness", Check: "home", Status: SeveritySkip, Message: "home directory unresolved"}}
	}
	cfgRoot := configRootFor(home)
	jsonFiles := []struct {
		name string
		path string
	}{
		{"claude.settings", filepath.Join(home, ".claude", "settings.json")},
		{"claude.settings.local", filepath.Join(home, ".claude", "settings.local.json")},
		{"codex.hooks", filepath.Join(home, ".codex", "hooks.json")},
		{"gemini.settings", filepath.Join(home, ".gemini", "settings.json")},
		{"opencode.config", filepath.Join(cfgRoot, "opencode", "opencode.json")},
		{"devin.mcp", filepath.Join(cfgRoot, "devin", "mcp_config.json")},
		{"t3.settings", filepath.Join(home, ".t3", "userdata", "settings.json")},
	}
	var out []Finding
	for _, jf := range jsonFiles {
		raw, err := os.ReadFile(jf.path)
		if err != nil {
			if os.IsNotExist(err) {
				out = append(out, Finding{Scope: "harness", Check: jf.name, Status: SeveritySkip, Path: jf.path, Message: "not present"})
				continue
			}
			out = append(out, Finding{Scope: "harness", Check: jf.name, Status: SeverityFail, Path: jf.path, Message: err.Error()})
			continue
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			out = append(out, Finding{Scope: "harness", Check: jf.name, Status: SeverityFail, Path: jf.path, Message: fmt.Sprintf("invalid JSON: %v", err)})
			continue
		}
		if secretScanHit(raw) {
			out = append(out, secretFinding("harness", jf.name+".secrets", jf.path))
		} else {
			out = append(out, Finding{Scope: "harness", Check: jf.name, Status: SeverityOK, Path: jf.path, Message: "valid JSON"})
		}
		out = append(out, checkMCPCommands(jf.name, jf.path, doc, pathEnv)...)
	}

	codexToml := filepath.Join(home, ".codex", "config.toml")
	if raw, err := os.ReadFile(codexToml); err != nil {
		if os.IsNotExist(err) {
			out = append(out, Finding{Scope: "harness", Check: "codex.config", Status: SeveritySkip, Path: codexToml, Message: "not present"})
		} else {
			out = append(out, Finding{Scope: "harness", Check: "codex.config", Status: SeverityFail, Path: codexToml, Message: err.Error()})
		}
	} else if len(bytes.TrimSpace(raw)) == 0 {
		out = append(out, Finding{Scope: "harness", Check: "codex.config", Status: SeverityWarn, Path: codexToml, Message: "empty config.toml"})
	} else if secretScanHit(raw) {
		out = append(out, secretFinding("harness", "codex.config.secrets", codexToml))
	} else {
		out = append(out, Finding{Scope: "harness", Check: "codex.config", Status: SeverityOK, Path: codexToml, Message: "present and clean"})
	}

	instructions := []struct {
		name string
		path string
	}{
		{"claude.instructions", filepath.Join(home, ".claude", "CLAUDE.md")},
		{"codex.instructions", filepath.Join(home, ".codex", "AGENTS.md")},
		{"gemini.instructions", filepath.Join(home, ".gemini", "GEMINI.md")},
		{"opencode.instructions", filepath.Join(cfgRoot, "opencode", "AGENTS.md")},
	}
	for _, ins := range instructions {
		info, err := os.Stat(ins.path)
		if err != nil {
			if os.IsNotExist(err) {
				out = append(out, Finding{Scope: "harness", Check: ins.name, Status: SeveritySkip, Path: ins.path, Message: "not present"})
				continue
			}
			out = append(out, Finding{Scope: "harness", Check: ins.name, Status: SeverityFail, Path: ins.path, Message: err.Error()})
			continue
		}
		if info.Size() == 0 {
			out = append(out, Finding{Scope: "harness", Check: ins.name, Status: SeverityWarn, Path: ins.path, Message: "empty instruction file"})
		} else {
			out = append(out, Finding{Scope: "harness", Check: ins.name, Status: SeverityOK, Path: ins.path, Message: fmt.Sprintf("%d B", info.Size())})
		}
	}
	return out
}

func checkMCPCommands(prefix, cfgPath string, doc map[string]any, pathEnv string) []Finding {
	var out []Finding
	for _, key := range []string{"mcpServers", "mcp"} {
		rawMap, ok := doc[key].(map[string]any)
		if !ok {
			continue
		}
		names := make([]string, 0, len(rawMap))
		for k := range rawMap {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, srv := range names {
			entry, ok := rawMap[srv].(map[string]any)
			if !ok {
				continue
			}
			cmdStr, _ := entry["command"].(string)
			if cmdStr == "" {
				if cmdArr, ok := entry["command"].([]any); ok && len(cmdArr) > 0 {
					cmdStr, _ = cmdArr[0].(string)
				}
			}
			if cmdStr == "" {
				continue
			}
			if !commandExists(cmdStr, pathEnv) {
				out = append(out, Finding{
					Scope:   "mcp",
					Check:   prefix + "." + srv,
					Status:  SeverityWarn,
					Path:    cfgPath,
					Message: fmt.Sprintf("MCP command %q not found on PATH", cmdStr),
				})
			} else {
				out = append(out, Finding{
					Scope:   "mcp",
					Check:   prefix + "." + srv,
					Status:  SeverityOK,
					Path:    cfgPath,
					Message: fmt.Sprintf("MCP command %q resolved", cmdStr),
				})
			}
		}
	}
	return out
}

func commandExists(cmd, pathEnv string) bool {
	if strings.ContainsRune(cmd, '/') {
		info, err := os.Stat(cmd)
		return err == nil && !info.IsDir()
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, cmd))
		if err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
			return true
		}
	}
	return false
}

func checkSkills(home, skillsDir string) []Finding {
	var out []Finding
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		if os.IsNotExist(err) {
			out = append(out, Finding{Scope: "skills", Check: "dir", Status: SeveritySkip, Path: skillsDir, Message: "skills directory not present"})
		} else {
			out = append(out, Finding{Scope: "skills", Check: "dir", Status: SeverityFail, Path: skillsDir, Message: err.Error()})
		}
	} else {
		broken := 0
		missingDoc := 0
		oversized := 0
		badFrontmatter := 0
		seenNames := map[string]string{}
		dupCount := 0
		for _, ent := range entries {
			p := filepath.Join(skillsDir, ent.Name())
			linfo, err := os.Lstat(p)
			if err != nil {
				continue
			}
			if linfo.Mode()&os.ModeSymlink != 0 {
				if _, err := os.Stat(p); err != nil {
					broken++
					out = append(out, Finding{Scope: "skills", Check: "symlink", Status: SeverityFail, Path: p, Message: "broken skill symlink"})
					continue
				}
			}
			info, err := os.Stat(p)
			if err != nil || !info.IsDir() {
				continue
			}
			mdPath := filepath.Join(p, "SKILL.md")
			raw, err := os.ReadFile(mdPath)
			if err != nil {
				missingDoc++
				out = append(out, Finding{Scope: "skills", Check: "skill-md", Status: SeverityWarn, Path: p, Message: "missing SKILL.md"})
				continue
			}
			if len(raw) > 32*1024 {
				oversized++
				out = append(out, Finding{Scope: "skills", Check: "budget", Status: SeverityWarn, Path: mdPath, Message: fmt.Sprintf("SKILL.md is %d B (>32 KiB)", len(raw))})
			}
			name, hasDesc := parseSkillFrontmatter(string(raw))
			if name == "" || !hasDesc {
				badFrontmatter++
				out = append(out, Finding{Scope: "skills", Check: "frontmatter", Status: SeverityWarn, Path: mdPath, Message: "missing YAML frontmatter name or description"})
			} else if prev, dup := seenNames[name]; dup {
				dupCount++
				out = append(out, Finding{Scope: "skills", Check: "duplicate", Status: SeverityWarn, Path: mdPath, Message: fmt.Sprintf("duplicate skill name %q (also in %s)", name, prev)})
			} else {
				seenNames[name] = p
			}
		}
		if broken == 0 && missingDoc == 0 && oversized == 0 && badFrontmatter == 0 && dupCount == 0 {
			out = append(out, Finding{Scope: "skills", Check: "summary", Status: SeverityOK, Path: skillsDir, Message: fmt.Sprintf("%d skills clean", len(seenNames))})
		}
	}

	if home != "" {
		for _, sub := range []string{".claude/skills", ".codex/skills", ".gemini/skills"} {
			dir := filepath.Join(home, sub)
			ents, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			brokenHere := 0
			for _, ent := range ents {
				p := filepath.Join(dir, ent.Name())
				if linfo, err := os.Lstat(p); err == nil && linfo.Mode()&os.ModeSymlink != 0 {
					if _, err := os.Stat(p); err != nil {
						brokenHere++
						out = append(out, Finding{Scope: "skills", Check: "harness-symlink", Status: SeverityFail, Path: p, Message: "broken symlink in harness skills dir"})
					}
				}
			}
			if brokenHere == 0 {
				out = append(out, Finding{Scope: "skills", Check: "harness-symlink", Status: SeverityOK, Path: dir, Message: "all symlinks valid"})
			}
		}
	}
	return out
}

func parseSkillFrontmatter(content string) (name string, hasDesc bool) {
	trimmed := strings.TrimSpace(content)
	if !strings.HasPrefix(trimmed, "---") {
		return "", false
	}
	rest := trimmed[3:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", false
	}
	block := rest[:end]
	for _, line := range strings.Split(block, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch k {
		case "name":
			name = v
		case "description":
			hasDesc = hasDesc || len(line) > len("description:")
		}
	}
	return name, hasDesc
}

func checkMemory(memoryDir string, runLeaks bool) []Finding {
	if _, err := os.Stat(memoryDir); err != nil {
		if os.IsNotExist(err) {
			return []Finding{{Scope: "memory", Check: "dir", Status: SeveritySkip, Path: memoryDir, Message: "agent-memory directory not present"}}
		}
		return []Finding{{Scope: "memory", Check: "dir", Status: SeverityFail, Path: memoryDir, Message: err.Error()}}
	}
	var out []Finding
	indexPath := filepath.Join(memoryDir, "MEMORY.md")
	if raw, err := os.ReadFile(indexPath); err != nil {
		out = append(out, Finding{Scope: "memory", Check: "index", Status: SeverityFail, Path: indexPath, Message: fmt.Sprintf("missing or unreadable: %v", err)})
	} else {
		n := len(raw)
		switch {
		case n > 4096:
			out = append(out, Finding{Scope: "memory", Check: "index-size", Status: SeverityFail, Path: indexPath, Message: fmt.Sprintf("MEMORY.md is %d B (>4096 B hard budget)", n)})
		case n > 3800:
			out = append(out, Finding{Scope: "memory", Check: "index-size", Status: SeverityWarn, Path: indexPath, Message: fmt.Sprintf("MEMORY.md is %d B (approaching 4096 B cap)", n)})
		default:
			out = append(out, Finding{Scope: "memory", Check: "index-size", Status: SeverityOK, Path: indexPath, Message: fmt.Sprintf("%d B / 4096 B", n)})
		}
	}

	brokenLinks := 0
	_ = filepath.WalkDir(memoryDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "archive" || name == "scripts" || name == "graphify-out" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		for _, target := range extractWikiLinks(string(raw)) {
			targetPath := filepath.Join(memoryDir, target+".md")
			if _, statErr := os.Stat(targetPath); statErr != nil {
				brokenLinks++
				out = append(out, Finding{
					Scope:   "memory",
					Check:   "wiki-link",
					Status:  SeverityFail,
					Path:    p,
					Message: fmt.Sprintf("dangling link [[%s]] -> %s missing", target, target+".md"),
				})
			}
		}
		return nil
	})
	if brokenLinks == 0 {
		out = append(out, Finding{Scope: "memory", Check: "wiki-link", Status: SeverityOK, Path: memoryDir, Message: "all active wiki-links resolve"})
	}

	if runLeaks {
		if gl, err := exec.LookPath("gitleaks"); err != nil {
			out = append(out, Finding{Scope: "memory", Check: "gitleaks", Status: SeveritySkip, Path: memoryDir, Message: "gitleaks not installed"})
		} else {
			cmd := exec.Command(gl, "detect", "--no-git", "--source", memoryDir, "--redact")
			if res, err := cmd.CombinedOutput(); err != nil {
				out = append(out, Finding{Scope: "memory", Check: "gitleaks", Status: SeverityFail, Path: memoryDir, Message: fmt.Sprintf("gitleaks flagged secret(s): %s", strings.TrimSpace(string(res)))})
			} else {
				out = append(out, Finding{Scope: "memory", Check: "gitleaks", Status: SeverityOK, Path: memoryDir, Message: "0 leaks"})
			}
		}
	}
	return out
}

func extractWikiLinks(md string) []string {
	var links []string
	inFence := false
	for _, line := range strings.Split(md, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		// Strip inline backtick spans before scanning [[...]].
		cleaned := stripInlineCode(line)
		for _, m := range wikiLinkRe.FindAllStringSubmatch(cleaned, -1) {
			if len(m) == 2 {
				links = append(links, m[1])
			}
		}
	}
	return links
}

func stripInlineCode(s string) string {
	var b strings.Builder
	inCode := false
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			inCode = !inCode
			continue
		}
		if !inCode {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func checkBins(binDir, pathEnv string) []Finding {
	ents, err := os.ReadDir(binDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []Finding{{Scope: "bin", Check: "dir", Status: SeveritySkip, Path: binDir, Message: "local bin dir not present"}}
		}
		return []Finding{{Scope: "bin", Check: "dir", Status: SeverityFail, Path: binDir, Message: err.Error()}}
	}
	cleanBinDir := filepath.Clean(binDir)
	var otherPathDirs []string
	seenDir := map[string]bool{cleanBinDir: true}
	binDirIdx := -1
	pathDirs := filepath.SplitList(pathEnv)
	for i, d := range pathDirs {
		if d == "" {
			continue
		}
		cd := filepath.Clean(d)
		if cd == cleanBinDir && binDirIdx == -1 {
			binDirIdx = i
			continue
		}
		if !seenDir[cd] {
			seenDir[cd] = true
			otherPathDirs = append(otherPathDirs, cd)
		}
	}

	var out []Finding
	issues := 0
	for _, ent := range ents {
		p := filepath.Join(binDir, ent.Name())
		linfo, err := os.Lstat(p)
		if err != nil {
			continue
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			if _, err := os.Stat(p); err != nil {
				issues++
				out = append(out, Finding{Scope: "bin", Check: "symlink", Status: SeverityFail, Path: p, Message: "broken symlink"})
				continue
			}
		}
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		if info.Mode()&0111 == 0 {
			if strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			issues++
			out = append(out, Finding{Scope: "bin", Check: "perm", Status: SeverityWarn, Path: p, Message: "file in bin dir is not executable"})
			continue
		}
		for i, od := range pathDirs {
			if od == "" {
				continue
			}
			cd := filepath.Clean(od)
			if cd == cleanBinDir {
				continue
			}
			cand := filepath.Join(cd, ent.Name())
			if ci, err := os.Stat(cand); err == nil && !ci.IsDir() && ci.Mode()&0111 != 0 {
				issues++
				kind := "duplicate binary in PATH"
				if binDirIdx == -1 || i < binDirIdx {
					kind = "shadowed earlier in PATH"
				}
				out = append(out, Finding{
					Scope:   "bin",
					Check:   "shadow",
					Status:  SeverityWarn,
					Path:    p,
					Message: fmt.Sprintf("%s by %s", kind, cand),
				})
				break
			}
		}
		_ = otherPathDirs
	}
	if issues == 0 {
		out = append(out, Finding{Scope: "bin", Check: "summary", Status: SeverityOK, Path: binDir, Message: fmt.Sprintf("%d binaries clean", len(ents))})
	}
	return out
}
