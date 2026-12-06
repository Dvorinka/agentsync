package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCLIDispatch(t *testing.T) {
	if code := run(nil); code != 5 {
		t.Fatalf("empty args exit = %d, want 5", code)
	}
	if code := run([]string{"--help"}); code != 0 {
		t.Fatalf("--help exit = %d, want 0", code)
	}
	if code := run([]string{"version", "--json"}); code != 0 {
		t.Fatalf("version --json exit = %d, want 0", code)
	}
	if code := run([]string{"completion", "bash"}); code != 0 {
		t.Fatalf("completion bash exit = %d, want 0", code)
	}
	if code := run([]string{"completion", "invalid"}); code != 5 {
		t.Fatalf("completion invalid exit = %d, want 5", code)
	}
	if code := run([]string{"unknown-cmd"}); code != 5 {
		t.Fatalf("unknown cmd exit = %d, want 5", code)
	}

	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# Demo\n"), 0644)
	if code := run([]string{"repo", "--root", dir, "--fix", "--json"}); code != 0 && code != 1 {
		t.Fatalf("repo --fix exit = %d", code)
	}
}
