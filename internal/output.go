package internal

import (
	"encoding/json"
	"fmt"
	"io"
)

// WriteJSON encodes any payload with stable two-space indentation.
func WriteJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// WriteReport renders either structured JSON or a concise human summary.
func WriteReport(w io.Writer, r Report, asJSON bool) error {
	if asJSON {
		return WriteJSON(w, r)
	}
	for _, f := range r.Findings {
		if f.Status == SeverityOK {
			continue
		}
		tag := string(f.Status)
		if f.Fixed {
			tag += "+fixed"
		}
		if f.Path != "" {
			fmt.Fprintf(w, "[%-10s] %-10s %s — %s (%s)\n", tag, f.Scope, f.Check, f.Message, f.Path)
		} else {
			fmt.Fprintf(w, "[%-10s] %-10s %s — %s\n", tag, f.Scope, f.Check, f.Message)
		}
	}
	fmt.Fprintf(w, "%s: %d ok · %d warn · %d fail · %d skipped",
		r.Command, r.Summary.OK, r.Summary.Warn, r.Summary.Fail, r.Summary.Skipped)
	if r.Summary.Fixed > 0 {
		fmt.Fprintf(w, " · %d fixed", r.Summary.Fixed)
	}
	fmt.Fprintln(w)
	return nil
}
