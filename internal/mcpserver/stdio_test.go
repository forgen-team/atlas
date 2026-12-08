package mcpserver

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// serveEnv makes the test binary run the server on stdin/stdout (see TestMain).
const serveEnv = "ATLAS_MCP_TEST_SERVE"

func TestMain(m *testing.M) {
	if dir := os.Getenv(serveEnv); dir != "" {
		srv := New(Options{DataDir: dir, Version: "test"})
		err := srv.Run(bg, &mcp.StdioTransport{})
		_ = srv.Close()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// rawClient speaks newline-delimited JSON-RPC to a server process, the way
// Claude Code does over stdio — no SDK on this side.
type rawClient struct {
	t      *testing.T
	in     io.WriteCloser
	out    *bufio.Reader
	nextID int
}

func (c *rawClient) send(msg map[string]any) {
	c.t.Helper()
	msg["jsonrpc"] = "2.0"
	b, err := json.Marshal(msg)
	if err != nil {
		c.t.Fatal(err)
	}
	if _, err := c.in.Write(append(b, '\n')); err != nil {
		c.t.Fatal(err)
	}
}

// request sends a request and reads lines until its response.
func (c *rawClient) request(method string, params any) map[string]any {
	c.t.Helper()
	c.nextID++
	id := c.nextID
	c.send(map[string]any{"id": id, "method": method, "params": params})
	for {
		line, err := c.out.ReadBytes('\n')
		if err != nil {
			c.t.Fatalf("%s: read: %v", method, err)
		}
		var msg map[string]any
		if err := json.Unmarshal(line, &msg); err != nil {
			c.t.Fatalf("%s: stdout carried a non-JSON line %q: %v", method, line, err)
		}
		if v, ok := msg["id"].(float64); ok && int(v) == id {
			if e, bad := msg["error"]; bad {
				c.t.Fatalf("%s: %v", method, e)
			}
			return msg["result"].(map[string]any)
		}
	}
}

func TestStdioRoundTrip(t *testing.T) {
	f := newFixture(t)
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), serveEnv+"="+f.dir)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := &rawClient{t: t, in: in, out: bufio.NewReader(out)}

	init := c.request("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "fake-claude", "version": "0"}})
	if info := init["serverInfo"].(map[string]any); info["name"] != "atlas" || !strings.Contains(fmt.Sprint(init["instructions"]), "impact") {
		t.Errorf("initialize: %v", init)
	}
	c.send(map[string]any{"method": "notifications/initialized", "params": map[string]any{}})

	tools := c.request("tools/list", map[string]any{})["tools"].([]any)
	if len(tools) != 5 {
		t.Errorf("tools/list: %d tools", len(tools))
	}
	res := c.request("tools/call", map[string]any{"name": "impact", "arguments": map[string]any{"files": []string{"orbit-api:src/payment/service.ts"}}})
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	summary, body, _ := strings.Cut(text, "\n")
	if res["isError"] == true || !strings.HasPrefix(summary, "Start points 1") || !json.Valid([]byte(body)) || !strings.Contains(body, "POST /v1/payments") {
		t.Errorf("tools/call impact: %s", text)
	}
	res = c.request("tools/call", map[string]any{"name": "find_code", "arguments": map[string]any{}})
	if res["isError"] != true {
		t.Errorf("missing query should be a tool error: %v", res)
	}

	_ = in.Close() // the client goes away → the server exits
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("server exit: %v\n%s", err, stderr.String())
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("server did not exit after stdin closed")
	}
}
