package internal

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSplitCommaList(t *testing.T) {
	got := SplitCommaList(" run_sql, describe_table_schema,,list_projects ")
	want := []string{"run_sql", "describe_table_schema", "list_projects"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestFilterToolsList(t *testing.T) {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      float64(1),
		"result": map[string]any{"tools": []any{
			map[string]any{"name": "run_sql"},
			map[string]any{"name": "drop_database"},
			map[string]any{"name": "list_projects"},
		}},
	}
	filterToolsList(resp, map[string]bool{"run_sql": true, "list_projects": true})
	tools := resp["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 2 || tools[0].(map[string]any)["name"] != "run_sql" || tools[1].(map[string]any)["name"] != "list_projects" {
		t.Fatalf("unexpected filtered tools: %#v", tools)
	}
}

func TestMCPProxyFiltersHTTPUpstream(t *testing.T) {
	var sawSession, sawProtocol string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("bad upstream json: %v", err)
			return
		}
		if sid := r.Header.Get("Mcp-Session-Id"); sid != "" {
			sawSession = sid
		}
		if pv := r.Header.Get("Mcp-Protocol-Version"); pv != "" {
			sawProtocol = pv
		}
		write := func(v map[string]any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}
		switch req["method"] {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "session-test")
			write(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": map[string]any{"protocolVersion": "2025-06-18"}})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			w.Header().Set("Content-Type", "text/event-stream")
			payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": map[string]any{"tools": []any{
				map[string]any{"name": "run_sql"}, map[string]any{"name": "drop_database"},
			}}})
			_, _ = w.Write([]byte("event: message\ndata: " + string(payload) + "\n\n"))
		case "tools/call":
			write(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": map[string]any{"ok": true}})
		default:
			write(map[string]any{"jsonrpc": "2.0", "id": req["id"], "error": map[string]any{"code": -32601, "message": "unknown"}})
		}
	}))
	defer server.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"run_sql","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"drop_database","arguments":{}}}`,
	}, "\n") + "\n"
	var output bytes.Buffer
	err := RunMCPProxy(strings.NewReader(input), &output, MCPProxyOpts{
		UpstreamURL: server.URL,
		AllowTools:  []string{"run_sql"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var responses []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatalf("bad output line %q: %v", line, err)
		}
		responses = append(responses, msg)
	}
	if len(responses) != 4 {
		t.Fatalf("response count = %d, want 4: %s", len(responses), output.String())
	}
	tools := responses[1]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != "run_sql" {
		t.Fatalf("tools/list was not filtered: %#v", responses[1])
	}
	if responses[3]["error"] == nil {
		t.Fatalf("disallowed tools/call was not blocked: %#v", responses[3])
	}
	if sawSession != "session-test" {
		t.Fatalf("upstream session header not propagated, got %q", sawSession)
	}
	if sawProtocol != "2025-06-18" {
		t.Fatalf("protocol header not propagated, got %q", sawProtocol)
	}
}
