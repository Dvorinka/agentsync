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
	DBPath       string
	DaysStale    int
	StallMinutes int
}

// ThreadIssue is one watchdog-worthy thread/run condition. It deliberately
// carries metadata only, never message or event payload text.
type ThreadIssue struct {
	Kind         string `json:"kind"`
	ThreadID     string `json:"thread_id"`
	Title        string `json:"title,omitempty"`
	Provider     string `json:"provider,omitempty"`
	Status       string `json:"status,omitempty"`
	ItemCount    int    `json:"item_count,omitempty"`
	LastActivity string `json:"last_activity,omitempty"`
	Detail       string `json:"detail"`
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
	Watchdog   []ThreadIssue  `json:"watchdog,omitempty"`
	Message    string         `json:"message,omitempty"`
}

// InspectThreads checks the T3 Code state SQLite DB (defaulting to statev2.sqlite,
// then state.sqlite) via sqlite3 CLI in read-only mode.
func InspectThreads(opts ThreadsOpts) ThreadsReport {
	days := opts.DaysStale
	if days <= 0 {
		days = 14
	}
	stallMinutes := opts.StallMinutes
	if stallMinutes <= 0 {
		stallMinutes = 30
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

	if table == "orchestration_v2_projection_threads" {
		rep.Watchdog = inspectThreadWatchdog(sqliteBin, dbPath, stallMinutes)
	}

	rep.Status = "ok"
	return rep
}

func sqliteQuery(sqliteBin, dbPath, query string) (string, error) {
	out, err := exec.Command(sqliteBin, "-readonly", "-separator", "\x1f", dbPath, query).CombinedOutput()
	return string(out), err
}

func splitRows(output string) [][]string {
	var rows [][]string
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		if line == "" {
			continue
		}
		rows = append(rows, strings.Split(line, "\x1f"))
	}
	return rows
}

func parseT3Time(raw string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05Z07:00"} {
		if ts, err := time.Parse(layout, raw); err == nil {
			return ts
		}
	}
	return time.Time{}
}

func inspectThreadWatchdog(sqliteBin, dbPath string, stallMinutes int) []ThreadIssue {
	cutoff := time.Now().UTC().Add(-time.Duration(stallMinutes) * time.Minute)
	var issues []ThreadIssue
	issues = append(issues, stalledRuns(sqliteBin, dbPath, cutoff)...)
	issues = append(issues, lowItemSubagents(sqliteBin, dbPath, cutoff)...)
	issues = append(issues, consecutiveFailedRuns(sqliteBin, dbPath)...)
	issues = append(issues, quotaFailures(sqliteBin, dbPath)...)
	return issues
}

func stalledRuns(sqliteBin, dbPath string, cutoff time.Time) []ThreadIssue {
	query := `
SELECT t.thread_id, t.title, r.provider, r.status, r.requested_at,
       coalesce(max(e.occurred_at), r.requested_at), coalesce(c.item_count, 0)
FROM orchestration_v2_projection_runs r
JOIN orchestration_v2_projection_threads t ON t.thread_id = r.thread_id
LEFT JOIN orchestration_v2_projection_thread_item_counts c ON c.thread_id = t.thread_id
LEFT JOIN orchestration_v2_events e ON e.run_id = r.run_id
WHERE t.deleted_at IS NULL AND t.archived_at IS NULL
  AND r.status IN ('queued','preparing','starting','running','waiting')
GROUP BY t.thread_id, t.title, r.provider, r.status, r.requested_at, c.item_count;`
	out, err := sqliteQuery(sqliteBin, dbPath, query)
	if err != nil {
		return nil
	}
	var issues []ThreadIssue
	for _, row := range splitRows(out) {
		if len(row) < 7 {
			continue
		}
		last := parseT3Time(row[5])
		if last.IsZero() || last.After(cutoff) {
			continue
		}
		items, _ := strconv.Atoi(row[6])
		issues = append(issues, ThreadIssue{
			Kind: "stalled_run", ThreadID: row[0], Title: row[1], Provider: row[2], Status: row[3],
			ItemCount: items, LastActivity: row[5],
			Detail: "active run has no recorded activity past the stall threshold",
		})
	}
	return issues
}

func lowItemSubagents(sqliteBin, dbPath string, cutoff time.Time) []ThreadIssue {
	query := `
SELECT t.thread_id, t.title, t.default_provider, t.updated_at, c.item_count
FROM orchestration_v2_projection_threads t
JOIN orchestration_v2_projection_thread_item_counts c ON c.thread_id = t.thread_id
WHERE t.deleted_at IS NULL AND t.archived_at IS NULL
  AND c.item_count <= 5
  AND json_extract(t.payload_json, '$.lineage.relationshipToParent') = 'subagent'
  AND EXISTS (
    SELECT 1 FROM orchestration_v2_projection_runs r
    WHERE r.thread_id = t.thread_id
      AND r.ordinal = (SELECT max(ordinal) FROM orchestration_v2_projection_runs WHERE thread_id = t.thread_id)
      AND r.status IN ('queued','preparing','starting','running','waiting')
  );`
	out, err := sqliteQuery(sqliteBin, dbPath, query)
	if err != nil {
		return nil
	}
	var issues []ThreadIssue
	for _, row := range splitRows(out) {
		if len(row) < 5 {
			continue
		}
		updated := parseT3Time(row[3])
		if updated.IsZero() || updated.After(cutoff) {
			continue
		}
		items, _ := strconv.Atoi(row[4])
		issues = append(issues, ThreadIssue{
			Kind: "low_item_subagent", ThreadID: row[0], Title: row[1], Provider: row[2],
			ItemCount: items, LastActivity: row[3],
			Detail: "active subagent has five or fewer items and is past the stall threshold",
		})
	}
	return issues
}

func consecutiveFailedRuns(sqliteBin, dbPath string) []ThreadIssue {
	query := `
WITH recent AS (
  SELECT t.thread_id, t.title, r.provider, r.status, r.requested_at, r.ordinal,
         row_number() OVER (PARTITION BY t.thread_id ORDER BY r.ordinal DESC) rn
  FROM orchestration_v2_projection_threads t
  JOIN orchestration_v2_projection_runs r ON r.thread_id = t.thread_id
  WHERE t.deleted_at IS NULL AND t.archived_at IS NULL
    AND r.status NOT IN ('queued','rolled_back')
)
SELECT thread_id, title, provider, status, requested_at, ordinal FROM recent WHERE rn <= 2
ORDER BY thread_id, ordinal DESC;`
	out, err := sqliteQuery(sqliteBin, dbPath, query)
	if err != nil {
		return nil
	}
	byThread := map[string][][]string{}
	for _, row := range splitRows(out) {
		if len(row) >= 6 {
			byThread[row[0]] = append(byThread[row[0]], row)
		}
	}
	var issues []ThreadIssue
	for tid, rows := range byThread {
		if len(rows) < 2 || rows[0][3] != "failed" || rows[1][3] != "failed" {
			continue
		}
		issues = append(issues, ThreadIssue{
			Kind: "consecutive_failures", ThreadID: tid, Title: rows[0][1], Provider: rows[0][2],
			Status: "failed", LastActivity: rows[0][4],
			Detail: "latest two non-queued runs failed consecutively",
		})
	}
	return issues
}

func quotaFailures(sqliteBin, dbPath string) []ThreadIssue {
	query := `
SELECT t.thread_id, t.title, r.provider, r.status, r.requested_at
FROM orchestration_v2_projection_runs r
JOIN orchestration_v2_projection_threads t ON t.thread_id = r.thread_id
WHERE t.deleted_at IS NULL AND t.archived_at IS NULL
  AND r.ordinal = (SELECT max(ordinal) FROM orchestration_v2_projection_runs WHERE thread_id = t.thread_id)
  AND r.status = 'failed'
  AND (lower(r.payload_json) LIKE '%individual quota%'
       OR lower(r.payload_json) LIKE '%quota reached%'
       OR lower(r.payload_json) LIKE '%usage limit%');`
	out, err := sqliteQuery(sqliteBin, dbPath, query)
	if err != nil {
		return nil
	}
	var issues []ThreadIssue
	for _, row := range splitRows(out) {
		if len(row) < 5 {
			continue
		}
		issues = append(issues, ThreadIssue{
			Kind: "provider_quota", ThreadID: row[0], Title: row[1], Provider: row[2], Status: row[3],
			LastActivity: row[4], Detail: "failed run payload mentions provider quota or usage limit",
		})
	}
	return issues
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
	for _, issue := range r.Watchdog {
		fmt.Fprintf(w, "watchdog %-20s %s — %s (%s)\n", issue.Kind, issue.ThreadID, issue.Detail, issue.Title)
	}
	return nil
}
