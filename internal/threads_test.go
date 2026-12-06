package internal

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInspectThreadsMissingDBSkips(t *testing.T) {
	rep := InspectThreads(ThreadsOpts{DBPath: filepath.Join(t.TempDir(), "missing.sqlite")})
	if rep.Status != "skipped" {
		t.Fatalf("status = %q, want skipped", rep.Status)
	}
}

func TestInspectThreadsLiveSQLiteFixture(t *testing.T) {
	sqliteBin, err := exec.LookPath("sqlite3")
	if err != nil {
		// Still assert graceful skip if sqlite3 isn't installed in a minimal image.
		rep := InspectThreads(ThreadsOpts{DBPath: filepath.Join(t.TempDir(), "x.sqlite")})
		if rep.Status != "skipped" {
			t.Fatalf("status = %q, want skipped", rep.Status)
		}
		return
	}

	db := filepath.Join(t.TempDir(), "statev2.sqlite")
	now := time.Now().UTC().Format(time.RFC3339)
	old := time.Now().UTC().AddDate(0, 0, -30).Format(time.RFC3339)
	schema := `
CREATE TABLE orchestration_v2_projection_threads (
  thread_id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL,
  title TEXT NOT NULL,
  default_provider TEXT NOT NULL,
  runtime_mode TEXT NOT NULL,
  interaction_mode TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  archived_at TEXT,
  deleted_at TEXT,
  payload_json TEXT NOT NULL
);
INSERT INTO orchestration_v2_projection_threads VALUES
  ('t1','p1','Recent','codex','full-access','default','` + now + `','` + now + `',NULL,NULL,'{}'),
  ('t2','p1','Stale','claude','full-access','default','` + old + `','` + old + `',NULL,NULL,'{}'),
  ('t3','p1','Archived','codex','full-access','default','` + old + `','` + old + `','` + now + `',NULL,'{}'),
  ('t4','p1','Deleted','codex','full-access','default','` + old + `','` + old + `',NULL,'` + now + `','{}');
`
	if out, err := exec.Command(sqliteBin, db, schema).CombinedOutput(); err != nil {
		t.Fatalf("seed sqlite: %v (%s)", err, out)
	}

	rep := InspectThreads(ThreadsOpts{DBPath: db, DaysStale: 14})
	if rep.Status != "ok" || rep.Total != 3 || rep.Active != 2 || rep.Archived != 1 || rep.Stale != 1 {
		t.Fatalf("unexpected thread stats: %+v", rep)
	}
	if rep.ByProvider["codex"] != 1 || rep.ByProvider["claude"] != 1 {
		t.Fatalf("unexpected provider breakdown: %+v", rep.ByProvider)
	}

	var buf bytes.Buffer
	if err := WriteThreads(&buf, rep, true); err != nil {
		t.Fatal(err)
	}
	var decoded ThreadsReport
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil || decoded.Active != 2 {
		t.Fatalf("invalid JSON output: %s (%v)", buf.String(), err)
	}
}

func TestCompletionScripts(t *testing.T) {
	for _, sh := range []string{"bash", "zsh", "fish"} {
		out, err := Completion(sh)
		if err != nil {
			t.Fatalf("Completion(%q): %v", sh, err)
		}
		if !strings.Contains(out, "doctor") || !strings.Contains(out, "repo") || !strings.Contains(out, "threads") {
			t.Fatalf("%s completion missing expected commands", sh)
		}
	}
	if _, err := Completion("pwsh"); err == nil {
		t.Fatal("expected error for unknown shell")
	}
}
