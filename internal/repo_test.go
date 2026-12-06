package internal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRepoChecksAndFix(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# Demo\n\nFollow repo conventions.\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".env\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".github", "workflows", "ci.yml"), []byte("name: ci\n"), 0644); err != nil {
		t.Fatal(err)
	}

	before := RunRepo(RepoOpts{Root: dir, Fix: false})
	if before.Summary.Warn != 2 || before.Summary.Fail != 0 {
		t.Fatalf("expected 2 warnings (missing CLAUDE.md + renovate.json), got %+v\n%+v", before.Summary, before.Findings)
	}

	fixed := RunRepo(RepoOpts{Root: dir, Fix: true})
	if fixed.Summary.Fixed != 2 || fixed.Summary.Warn != 0 || fixed.Summary.Fail != 0 {
		t.Fatalf("expected 2 fixes and 0 warns, got %+v\n%+v", fixed.Summary, fixed.Findings)
	}

	after := RunRepo(RepoOpts{Root: dir, Fix: false})
	if after.Summary.Warn != 0 || after.Summary.Fail != 0 {
		t.Fatalf("expected clean repo after --fix, got %+v\n%+v", after.Summary, after.Findings)
	}
}

func TestRunRepoFlagsLocalPathsAndStaleDependabot(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("See /home/alice/notes.txt\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte("@AGENTS.md\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "renovate.json"), []byte("{bad"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".github"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".github", "dependabot.yml"), []byte("version: 2\n"), 0644); err != nil {
		t.Fatal(err)
	}

	rep := RunRepo(RepoOpts{Root: dir})
	if rep.Summary.Fail == 0 {
		t.Fatalf("expected invalid renovate.json failure, got %+v", rep.Findings)
	}
	foundLocalPath := false
	foundDependabot := false
	for _, f := range rep.Findings {
		if f.Check == "agents-md.paths" && f.Status == SeverityWarn {
			foundLocalPath = true
		}
		if f.Check == "dependabot" && f.Status == SeverityWarn && strings.Contains(f.Message, "stale") {
			foundDependabot = true
		}
	}
	if !foundLocalPath || !foundDependabot {
		t.Fatalf("missing expected warnings: path=%v dependabot=%v findings=%+v", foundLocalPath, foundDependabot, rep.Findings)
	}
}
