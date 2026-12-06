package internal

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"time"
)

// MCPProxyOpts configures a stdio-to-Streamable-HTTP MCP filtering proxy.
type MCPProxyOpts struct {
	UpstreamURL string
	AllowTools  []string
	HeaderEnv   []string
	HeaderFile  []string
}

type mcpHTTPUpstream struct {
	url             string
	headers         map[string]string
	client          *http.Client
	sessionID       string
	protocolVersion string
}

// SplitCommaList parses one comma-separated CLI flag into trimmed non-empty items.
func SplitCommaList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// RunMCPProxy serves newline-delimited MCP JSON-RPC on stdio while forwarding
// to one Streamable HTTP upstream. Only allowlisted tools are exposed or callable.
func RunMCPProxy(in io.Reader, out io.Writer, opts MCPProxyOpts) error {
	if strings.TrimSpace(opts.UpstreamURL) == "" {
		return fmt.Errorf("--upstream is required")
	}
	if len(opts.AllowTools) == 0 {
		return fmt.Errorf("--allow is required")
	}
	headers, err := resolveUpstreamHeaders(opts)
	if err != nil {
		return err
	}
	upstream := &mcpHTTPUpstream{
		url:     opts.UpstreamURL,
		headers: headers,
		client:  &http.Client{Timeout: 60 * time.Second},
	}
	allow := map[string]bool{}
	for _, name := range opts.AllowTools {
		allow[name] = true
	}

	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	enc := json.NewEncoder(out)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var msg map[string]any
		if err := json.Unmarshal(line, &msg); err != nil {
			_ = enc.Encode(rpcError(nil, -32700, "parse error"))
			continue
		}
		method, _ := msg["method"].(string)
		id, hasID := msg["id"]
		expectResponse := hasID && id != nil

		if method == "tools/call" && !toolCallAllowed(msg, allow) {
			_ = enc.Encode(rpcError(id, -32601, "tool is not exposed by this MCP profile"))
			continue
		}

		upResp, err := upstream.roundTrip(msg, expectResponse)
		if err != nil {
			if expectResponse {
				_ = enc.Encode(rpcError(id, -32000, "upstream MCP request failed"))
			}
			continue
		}
		if !expectResponse {
			continue
		}
		if upResp == nil {
			_ = enc.Encode(rpcError(id, -32000, "upstream MCP returned no response"))
			continue
		}
		if method == "tools/list" {
			filterToolsList(upResp, allow)
		}
		if err := enc.Encode(upResp); err != nil {
			return err
		}
	}
	err = scanner.Err()
	if closeErr := upstream.closeSession(); err == nil && closeErr != nil {
		err = closeErr
	}
	return err
}

func resolveUpstreamHeaders(opts MCPProxyOpts) (map[string]string, error) {
	headers := map[string]string{}
	for _, spec := range opts.HeaderEnv {
		key, envName, ok := strings.Cut(spec, "=")
		if !ok || key == "" || envName == "" {
			return nil, fmt.Errorf("invalid --header-env %q (want KEY=ENVVAR)", spec)
		}
		value := strings.TrimSpace(os.Getenv(envName))
		if value == "" {
			return nil, fmt.Errorf("environment variable %s for upstream header %s is empty", envName, key)
		}
		headers[key] = value
	}
	for _, spec := range opts.HeaderFile {
		key, path, ok := strings.Cut(spec, "=")
		if !ok || key == "" || path == "" {
			return nil, fmt.Errorf("invalid --header-file %q (want KEY=PATH)", spec)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read upstream header file for %s: %w", key, err)
		}
		value := strings.TrimSpace(string(raw))
		if value == "" {
			return nil, fmt.Errorf("upstream header file for %s is empty", key)
		}
		headers[key] = value
	}
	return headers, nil
}

func toolCallAllowed(msg map[string]any, allow map[string]bool) bool {
	params, _ := msg["params"].(map[string]any)
	name, _ := params["name"].(string)
	return name != "" && allow[name]
}

func filterToolsList(resp map[string]any, allow map[string]bool) {
	result, _ := resp["result"].(map[string]any)
	if result == nil {
		return
	}
	tools, _ := result["tools"].([]any)
	filtered := make([]any, 0, len(tools))
	for _, rawTool := range tools {
		tool, _ := rawTool.(map[string]any)
		name, _ := tool["name"].(string)
		if allow[name] {
			filtered = append(filtered, rawTool)
		}
	}
	result["tools"] = filtered
}

func rpcError(id any, code int, message string) map[string]any {
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	}
}

func (u *mcpHTTPUpstream) roundTrip(msg map[string]any, expectResponse bool) (map[string]any, error) {
	body, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, u.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	for key, value := range u.headers {
		req.Header.Set(key, value)
	}
	if u.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", u.sessionID)
	}
	if u.protocolVersion != "" && msg["method"] != "initialize" {
		req.Header.Set("Mcp-Protocol-Version", u.protocolVersion)
	}

	resp, err := u.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		u.sessionID = sid
	}
	if resp.StatusCode == http.StatusAccepted && !expectResponse {
		return nil, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("upstream HTTP %d", resp.StatusCode)
	}
	if !expectResponse {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, nil
	}

	var out map[string]any
	contentType := resp.Header.Get("Content-Type")
	if strings.HasPrefix(contentType, "text/event-stream") {
		out, err = readSSEResponse(resp.Body, msg["id"])
	} else {
		err = json.NewDecoder(resp.Body).Decode(&out)
	}
	if err != nil {
		return nil, err
	}
	if msg["method"] == "initialize" {
		if result, _ := out["result"].(map[string]any); result != nil {
			if version, _ := result["protocolVersion"].(string); version != "" {
				u.protocolVersion = version
			}
		}
	}
	return out, nil
}

func (u *mcpHTTPUpstream) closeSession() error {
	if u.sessionID == "" {
		return nil
	}
	req, err := http.NewRequest(http.MethodDelete, u.url, nil)
	if err != nil {
		return err
	}
	for key, value := range u.headers {
		req.Header.Set(key, value)
	}
	req.Header.Set("Mcp-Session-Id", u.sessionID)
	if u.protocolVersion != "" {
		req.Header.Set("Mcp-Protocol-Version", u.protocolVersion)
	}
	resp, err := u.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("close upstream MCP session: HTTP %d", resp.StatusCode)
	}
	return nil
}

func readSSEResponse(r io.Reader, wantID any) (map[string]any, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var data strings.Builder
	flush := func() (map[string]any, bool) {
		if data.Len() == 0 {
			return nil, false
		}
		payload := data.String()
		data.Reset()
		var msg map[string]any
		if err := json.Unmarshal([]byte(payload), &msg); err != nil {
			return nil, false
		}
		return msg, true
	}
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data:") {
			part := strings.TrimPrefix(line, "data:")
			part = strings.TrimPrefix(part, " ")
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(part)
			continue
		}
		if line != "" {
			continue
		}
		if msg, ok := flush(); ok && reflect.DeepEqual(msg["id"], wantID) {
			return msg, nil
		}
	}
	if msg, ok := flush(); ok && reflect.DeepEqual(msg["id"], wantID) {
		return msg, nil
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("upstream SSE stream ended without matching response")
}
