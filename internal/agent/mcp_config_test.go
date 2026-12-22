package agent

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestClaudeAndCodexMCPConfigEncoding(t *testing.T) {
	servers := []map[string]any{
		{
			"name": "context7",
			"type": "http",
			"url":  "https://mcp.context7.com/mcp",
		},
		{
			"name": "Internal Docs",
			"type": "http",
			"url":  "https://docs.example.test/mcp",
			"headers": map[string]string{
				"Authorization": "Bearer sec_synthetic_mcp_token",
				"X-Tenant":      "acme",
			},
		},
	}

	// 1. Claude temp file encoding & cleanup.
	path, cleanup, err := writeClaudeMCPConfigFile(servers)
	if err != nil || path == "" {
		t.Fatalf("writeClaudeMCPConfigFile: path=%q err=%v", path, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read temp mcp config: %v", err)
	}
	var parsed struct {
		MCPServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal claude mcp config: %v", err)
	}
	if parsed.MCPServers["context7"].URL != "https://mcp.context7.com/mcp" {
		t.Fatalf("unexpected context7 entry: %+v", parsed.MCPServers["context7"])
	}
	docs := parsed.MCPServers["internal_docs"]
	if docs.URL != "https://docs.example.test/mcp" || docs.Headers["Authorization"] != "Bearer sec_synthetic_mcp_token" || docs.Headers["X-Tenant"] != "acme" {
		t.Fatalf("unexpected internal_docs entry: %+v", docs)
	}
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected temp mcp config file deleted by cleanup, stat err=%v", err)
	}

	// 2. Codex args + env (secret token must live in env, never argv!).
	args, env := codexMCPArgsAndEnv(servers)
	joinedArgs := strings.Join(args, " ")
	if strings.Contains(joinedArgs, "sec_synthetic_mcp_token") {
		t.Fatalf("bearer token must never appear in codex argv: %s", joinedArgs)
	}
	if !strings.Contains(joinedArgs, `mcp_servers.context7.url="https://mcp.context7.com/mcp"`) {
		t.Fatalf("missing context7 url arg: %s", joinedArgs)
	}
	if !strings.Contains(joinedArgs, `mcp_servers.internal_docs.bearer_token_env_var="COVE_MCP_TOKEN_1"`) {
		t.Fatalf("missing bearer_token_env_var arg: %s", joinedArgs)
	}
	if !slices.Contains(env, "COVE_MCP_TOKEN_1=sec_synthetic_mcp_token") {
		t.Fatalf("expected COVE_MCP_TOKEN_1 in env, got %v", env)
	}

	// 3. Codex app-server args must keep default when empty and prepend -c overrides when set.
	if def := buildCodexAppServerArgs(RunRequest{}); !slices.Equal(def, []string{"app-server", "--stdio"}) {
		t.Fatalf("unexpected default codex app-server args: %v", def)
	}
	withMCP := buildCodexAppServerArgs(RunRequest{MCPServers: servers})
	if len(withMCP) < 4 || withMCP[len(withMCP)-2] != "app-server" || withMCP[len(withMCP)-1] != "--stdio" {
		t.Fatalf("expected app-server --stdio at end of codex args, got %v", withMCP)
	}
}

func TestACPMCPServersNormalizesHeadersArray(t *testing.T) {
	in := []map[string]any{
		{
			"name": "vercel",
			"type": "http",
			"url":  "https://mcp.vercel.com",
			"headers": map[string]string{
				"Authorization": "Bearer tok_synthetic",
				"X-Trace":       "123",
			},
		},
	}
	out := acpMCPServers(in)
	if len(out) != 1 {
		t.Fatalf("expected 1 server, got %d", len(out))
	}
	srv, ok := out[0].(map[string]any)
	if !ok {
		t.Fatalf("unexpected entry type %T", out[0])
	}
	hdrs, ok := srv["headers"].([]map[string]string)
	if !ok || len(hdrs) != 2 {
		t.Fatalf("expected ACP HttpHeader slice of len 2, got %#v", srv["headers"])
	}
	if hdrs[0]["name"] != "Authorization" || hdrs[0]["value"] != "Bearer tok_synthetic" {
		t.Fatalf("unexpected first header: %+v", hdrs[0])
	}
	// Original input map must remain unmutated.
	if _, stillMap := in[0]["headers"].(map[string]string); !stillMap {
		t.Fatalf("acpMCPServers mutated caller input headers")
	}
}

func TestACPMCPServersNormalizesStdioEnvArray(t *testing.T) {
	in := []map[string]any{
		{
			"name":    "feishu-docs",
			"type":    "stdio",
			"command": "lark-mcp",
			"args":    []string{"mcp", "-t", "preset.doc.default"},
			"env": map[string]string{
				"APP_ID":     "cli_synthetic",
				"APP_SECRET": "sec_synthetic",
			},
		},
		{
			"name":    "playwright",
			"type":    "stdio",
			"command": "playwright-mcp",
		},
	}
	out := acpMCPServers(in)
	if len(out) != 2 {
		t.Fatalf("expected 2 servers, got %d", len(out))
	}
	feishu, ok := out[0].(map[string]any)
	if !ok {
		t.Fatalf("unexpected entry type %T", out[0])
	}
	envs, ok := feishu["env"].([]map[string]string)
	if !ok || len(envs) != 2 {
		t.Fatalf("expected ACP EnvVariable slice of len 2, got %#v", feishu["env"])
	}
	if envs[0]["name"] != "APP_ID" || envs[0]["value"] != "cli_synthetic" || envs[1]["name"] != "APP_SECRET" || envs[1]["value"] != "sec_synthetic" {
		t.Fatalf("unexpected normalized env: %+v", envs)
	}
	if _, stillMap := in[0]["env"].(map[string]string); !stillMap {
		t.Fatalf("acpMCPServers mutated caller input env")
	}
	pw, ok := out[1].(map[string]any)
	if !ok {
		t.Fatalf("unexpected second entry type %T", out[1])
	}
	pwEnvs, ok := pw["env"].([]map[string]string)
	if !ok || len(pwEnvs) != 0 {
		t.Fatalf("expected empty ACP EnvVariable slice for stdio server without env, got %#v", pw["env"])
	}
	pwArgs, ok := pw["args"].([]string)
	if !ok || len(pwArgs) != 0 {
		t.Fatalf("expected empty ACP args slice for stdio server without args, got %#v", pw["args"])
	}
}

func TestClaudeAndCodexStdioMCPConfig(t *testing.T) {
	servers := []map[string]any{
		{
			"name":    "local-fs",
			"type":    "stdio",
			"command": "npx",
			"args":    []string{"-y", "@modelcontextprotocol/server-filesystem", "/tmp/demo"},
			"env":     map[string]string{"DEMO_API_KEY": "secret_synthetic_value"},
		},
	}

	raw, ok := claudeMCPConfigJSON(servers)
	if !ok {
		t.Fatalf("claudeMCPConfigJSON stdio: expected ok=true")
	}
	var parsed struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal claude stdio config: %v", err)
	}
	srv, ok := parsed.MCPServers["local-fs"]
	if !ok || srv["command"] != "npx" {
		t.Fatalf("unexpected claude stdio entry: %+v", srv)
	}

	args, env := codexMCPArgsAndEnv(servers)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, `mcp_servers.local-fs.command="npx"`) {
		t.Fatalf("expected codex stdio command arg, got %v", args)
	}
	if !strings.Contains(joined, `mcp_servers.local-fs.args=["-y","@modelcontextprotocol/server-filesystem","/tmp/demo"]`) {
		t.Fatalf("expected codex stdio args array, got %v", args)
	}
	if !strings.Contains(joined, `mcp_servers.local-fs.env_vars=["DEMO_API_KEY"]`) {
		t.Fatalf("expected codex stdio env_vars reference, got %v", args)
	}
	if strings.Contains(joined, "secret_synthetic_value") {
		t.Fatalf("stdio env secret must not leak into codex argv: %v", args)
	}
	if len(env) != 1 || env[0] != "DEMO_API_KEY=secret_synthetic_value" {
		t.Fatalf("expected secret in extraEnv, got %v", env)
	}
}

func TestStartSubprocessWithEnvForwardsExtraEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix sh env check")
	}
	var lines []string
	handle, err := startSubprocessWithEnv(
		context.Background(),
		"/bin/sh",
		[]string{"-c", `printf '%s=%s\n' "$APP_ID" "$APP_SECRET"`},
		RunRequest{},
		[]string{"APP_ID=cli_synthetic", "APP_SECRET=sec_synthetic"},
		nil,
		func(line string, _ func(Event)) {
			lines = append(lines, line)
		},
		func(Event) {},
	)
	if err != nil {
		t.Fatalf("startSubprocessWithEnv: %v", err)
	}
	<-handle.Done()
	if !slices.Contains(lines, "cli_synthetic=sec_synthetic") {
		t.Fatalf("expected forwarded extraEnv in subprocess output, got %v", lines)
	}
}
