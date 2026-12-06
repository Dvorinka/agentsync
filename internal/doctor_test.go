package internal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunDoctorCleanFixture(t *testing.T) {
	home := t.TempDir()
	skills := filepath.Join(home, ".agents", "skills")
	memory := filepath.Join(home, "agent-memory")
	binDir := filepath.Join(home, ".local", "bin")
	otherBin := filepath.Join(home, "other-bin")

	for _, d := range []string{
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".codex"),
		filepath.Join(skills, "demo-skill"),
		filepath.Join(memory, "topics"),
		filepath.Join(memory, "graphify-out", "obsidian"),
		binDir,
		otherBin,
	} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}

	// Generated Obsidian export uses short links; checkMemory must ignore graphify-out/.
	if err := os.WriteFile(filepath.Join(memory, "graphify-out", "obsidian", "note.md"), []byte("- [[short-name]]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// Hidden metadata files in binDir (like .release-version) are not warned as non-executable binaries.
	if err := os.WriteFile(filepath.Join(binDir, ".meta-version"), []byte("1.0\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Valid harness config referencing an existing executable on PATH
	toolPath := filepath.Join(otherBin, "dummy-mcp")
	if err := os.WriteFile(toolPath, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	settings := `{"mcpServers":{"demo":{"command":"dummy-mcp"}}}`
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(settings), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte("model = \"o3\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skills, "demo-skill", "SKILL.md"), []byte("---\nname: demo-skill\ndescription: Clean skill\n---\nBody\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(memory, "topics", "go.md"), []byte("# Go\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(memory, "MEMORY.md"), []byte("- [[topics/go]]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "mytool"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}

	rep := RunDoctor(DoctorOpts{
		Home:      home,
		SkillsDir: skills,
		MemoryDir: memory,
		BinDir:    binDir,
		PathEnv:   binDir + string(os.PathListSeparator) + otherBin,
	})
	if rep.Summary.Fail != 0 || rep.Summary.Warn != 0 {
		t.Fatalf("expected clean report, got summary=%+v findings=%+v", rep.Summary, rep.Findings)
	}
	if rep.Summary.ExitCode(true) != 0 {
		t.Fatalf("expected exit 0, got %d", rep.Summary.ExitCode(true))
	}
}

func TestRunDoctorDetectsBreakage(t *testing.T) {
	home := t.TempDir()
	skills := filepath.Join(home, ".agents", "skills")
	memory := filepath.Join(home, "agent-memory")
	binDir := filepath.Join(home, ".local", "bin")
	shadowBin := filepath.Join(home, "shadow-bin")

	for _, d := range []string{
		filepath.Join(home, ".claude"),
		skills,
		memory,
		binDir,
		shadowBin,
	} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}

	// Malformed JSON
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte("{bad"), 0644); err != nil {
		t.Fatal(err)
	}
	// Broken skill symlink
	if err := os.Symlink(filepath.Join(home, "nonexistent"), filepath.Join(skills, "broken")); err != nil {
		t.Fatal(err)
	}
	// Dangling wiki link (but ignore code-fenced [[not-a-link]])
	memContent := "- [[topics/missing]]\n```\n[[ignored/in-code]]\n```\n`[[ignored-inline]]`\n"
	if err := os.WriteFile(filepath.Join(memory, "MEMORY.md"), []byte(memContent), 0644); err != nil {
		t.Fatal(err)
	}
	// Shadowed binary
	if err := os.WriteFile(filepath.Join(binDir, "dup"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shadowBin, "dup"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}

	rep := RunDoctor(DoctorOpts{
		Home:      home,
		SkillsDir: skills,
		MemoryDir: memory,
		BinDir:    binDir,
		PathEnv:   shadowBin + string(os.PathListSeparator) + binDir,
	})
	if rep.Summary.Fail < 3 {
		t.Fatalf("expected >=3 failures (JSON, symlink, dangling link), got %+v\n%+v", rep.Summary, rep.Findings)
	}
	if rep.Summary.Warn < 1 {
		t.Fatalf("expected shadowed bin warning, got %+v", rep.Summary)
	}
	for _, f := range rep.Findings {
		if strings.Contains(f.Message, "ignored") {
			t.Fatalf("code block/inline wiki-link falsely checked: %+v", f)
		}
	}
}

func TestSecretScanHitAndPermissionSeverity(t *testing.T) {
	raw := []byte("[mcp_servers.Neon.http_headers]\nAuthorization = \"Bearer napi_abcdefghijklmnopqrstuvwxyz1234567890\"\n")
	if !secretScanHit(raw) {
		t.Fatal("authorization bearer assignment not detected")
	}

	private := filepath.Join(t.TempDir(), "private.toml")
	if err := os.WriteFile(private, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if got := secretFinding("harness", "test", private); got.Status != SeverityWarn {
		t.Fatalf("private plaintext secret should warn, got %+v", got)
	}

	shared := filepath.Join(t.TempDir(), "shared.toml")
	if err := os.WriteFile(shared, raw, 0644); err != nil {
		t.Fatal(err)
	}
	got := secretFinding("harness", "test", shared)
	if got.Status != SeverityFail {
		t.Fatalf("group/world-readable secret should fail, got %+v", got)
	}
	if strings.Contains(got.Message, "napi_") || strings.Contains(got.Message, "abcdefghijklmnopqrstuvwxyz") {
		t.Fatalf("secret value leaked into finding message: %q", got.Message)
	}
}
