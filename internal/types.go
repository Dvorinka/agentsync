package internal

// Severity classifies a single diagnostic finding.
type Severity string

const (
	SeverityOK   Severity = "ok"
	SeverityWarn Severity = "warn"
	SeverityFail Severity = "fail"
	SeveritySkip Severity = "skip"
)

// Finding is one concrete check outcome reported by doctor/repo/threads.
type Finding struct {
	Scope   string   `json:"scope"`
	Check   string   `json:"check"`
	Status  Severity `json:"status"`
	Path    string   `json:"path,omitempty"`
	Message string   `json:"message"`
	Fixed   bool     `json:"fixed,omitempty"`
}

// Summary aggregates Finding statuses across a report.
type Summary struct {
	OK      int `json:"ok"`
	Warn    int `json:"warn"`
	Fail    int `json:"fail"`
	Skipped int `json:"skipped"`
	Fixed   int `json:"fixed,omitempty"`
}

// Report is the top-level JSON contract for doctor and repo runs.
type Report struct {
	Command  string    `json:"command"`
	Summary  Summary   `json:"summary"`
	Findings []Finding `json:"findings"`
}

// Summarize computes status counts for a slice of findings.
func Summarize(findings []Finding) Summary {
	var s Summary
	for _, f := range findings {
		switch f.Status {
		case SeverityOK:
			s.OK++
		case SeverityWarn:
			s.Warn++
		case SeverityFail:
			s.Fail++
		case SeveritySkip:
			s.Skipped++
		}
		if f.Fixed {
			s.Fixed++
		}
	}
	return s
}

// ExitCode returns 2 on failures, 1 on warnings (when strict or treatWarnAsOne), else 0.
func (s Summary) ExitCode(strict bool) int {
	if s.Fail > 0 {
		return 2
	}
	if strict && s.Warn > 0 {
		return 1
	}
	return 0
}
