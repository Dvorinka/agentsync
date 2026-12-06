package internal

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ThreadsOpts configures read-only T3 Code thread health inspection.
type ThreadsOpts struct {
	DBPath    string
	DaysStale int
}

// ThreadsReport is the structured output of `agentsync threads`.
type ThreadsReport struct {
	Command    string         `json:"command"`
	Status     string         `json:"status"` // ok | skipped | error
	DBPath     string         `json:"db_path,omitempty"`
	Table      string         `json:"table,omitempty"`
	DBBytes    int64          `json:"db_bytes,omitempty"`
	Total      int            `json:"total"`
	Active     int            `json:"active"`
	Archived   int            `json:"archived"`
	Stale      int            `json:"stale"`
	DaysStale  int            `json:"days_stale"`
	ByProvider map[string]int `json:"by_provider,omitempty"`
	Message    string         `json:"message,omitempty"`
}

// InspectThreads checks the T3 Code state SQLite DB (defaulting to statev2.sqlite,
// then state.sqlite) via sqlite3 CLI in read-only mode.
func InspectThreads(opts ThreadsOpts) ThreadsReport {
	days := opts.DaysStale
	if days <= 0 {
		days = 14
	}
	rep := ThreadsReport{Command: "threads", DaysStale: days}

	dbPath := opts.DBPath
	if dbPath == "" {
		home, _ := os.UserHomeDir()
		if home != "" {
			v2 := filepath.Join(home, ".t3", "userdata", "statev2.sqlite")
			v1 := filepath.Join(home, ".t3", "userdata", "state.sqlite")
			if _, err := os.Stat(v2); err == nil {
				dbPath = v2
			} else if _, err := os.Stat(v1); err == nil {
				dbPath = v1
			} else {
				dbPath = v2
			}
		}
	}
	rep.DBPath = dbPath
	if dbPath == "" {
		rep.Status = "skipped"
		rep.Message = "could not resolve T3 userdata path"
		return rep
	}
	info, err := os.Stat(dbPath)
	if err != nil {
		if os.IsNotExist(err) {
			rep.Status = "skipped"
			rep.Message = "sqlite database not found"
			return rep
		}
		rep.Status = "error"
		rep.Message = err.Error()
		return rep
	}
	rep.DBBytes = info.Size()

	sqliteBin, err := exec.LookPath("sqlite3")
	if err != nil {
		rep.Status = "skipped"
		rep.Message = "sqlite3 CLI not installed"
		return rep
	}

	tablesOut, err := exec.Command(sqliteBin, "-readonly", dbPath, ".tables").CombinedOutput()
	if err != nil {
		rep.Status = "error"
		rep.Message = fmt.Sprintf("sqlite3 .tables: %v", err)
		return rep
	}
	table := pickThreadsTable(string(tablesOut))
	if table == "" {
		rep.Status = "skipped"
		rep.Message = "no threads projection table found"
		return rep
	}
	rep.Table = table

	cutoff := time.Now().UTC().AddDate(0, 0, -days).Format(time.RFC3339)
	countSQL := fmt.Sprintf(
		"SELECT count(*), coalesce(sum(archived_at IS NULL AND deleted_at IS NULL),0), "+
			"coalesce(sum(archived_at IS NOT NULL AND deleted_at IS NULL),0), "+
			"coalesce(sum(archived_at IS NULL AND deleted_at IS NULL AND updated_at < '%s'),0) "+
			"FROM %s WHERE deleted_at IS NULL;",
		cutoff, table,
	)
	out, err := exec.Command(sqliteBin, "-readonly", "-separator", "|", dbPath, countSQL).CombinedOutput()
	if err != nil {
		rep.Status = "error"
		rep.Message = fmt.Sprintf("query threads: %v (%s)", err, strings.TrimSpace(string(out)))
		return rep
	}
	parts := strings.Split(strings.TrimSpace(string(out)), "|")
	if len(parts) == 4 {
		rep.Total, _ = strconv.Atoi(parts[0])
		rep.Active, _ = strconv.Atoi(parts[1])
		rep.Archived, _ = strconv.Atoi(parts[2])
		rep.Stale, _ = strconv.Atoi(parts[3])
	}

	if table == "orchestration_v2_projection_threads" {
		provSQL := fmt.Sprintf(
			"SELECT default_provider, count(*) FROM %s WHERE deleted_at IS NULL AND archived_at IS NULL GROUP BY default_provider;",
			table,
		)
		pout, err := exec.Command(sqliteBin, "-readonly", "-separator", "|", dbPath, provSQL).Output()
		if err == nil {
			byProv := map[string]int{}
			for _, line := range strings.Split(strings.TrimSpace(string(pout)), "\n") {
				if k, v, ok := strings.Cut(line, "|"); ok && k != "" {
					byProv[k], _ = strconv.Atoi(strings.TrimSpace(v))
				}
			}
			if len(byProv) > 0 {
				rep.ByProvider = byProv
			}
		}
	}

	rep.Status = "ok"
	return rep
}

func pickThreadsTable(tablesText string) string {
	have := map[string]bool{}
	for _, f := range strings.Fields(tablesText) {
		have[f] = true
	}
	for _, cand := range []string{"orchestration_v2_projection_threads", "projection_threads", "threads"} {
		if have[cand] {
			return cand
		}
	}
	return ""
}

// WriteThreads renders either JSON or human summary for `agentsync threads`.
func WriteThreads(w io.Writer, r ThreadsReport, asJSON bool) error {
	if asJSON {
		return WriteJSON(w, r)
	}
	if r.Status == "skipped" {
		fmt.Fprintf(w, "threads: skipped — %s (%s)\n", r.Message, r.DBPath)
		return nil
	}
	if r.Status == "error" {
		fmt.Fprintf(w, "threads: error — %s\n", r.Message)
		return nil
	}
	fmt.Fprintf(w, "threads (%s, %.1f MiB): total=%d active=%d archived=%d stale(>%dd)=%d\n",
		r.Table, float64(r.DBBytes)/(1024*1024), r.Total, r.Active, r.Archived, r.DaysStale, r.Stale)
	if len(r.ByProvider) > 0 {
		var bits []string
		for k, v := range r.ByProvider {
			bits = append(bits, fmt.Sprintf("%s=%d", k, v))
		}
		fmt.Fprintf(w, "providers: %s\n", strings.Join(bits, ", "))
	}
	return nil
}
