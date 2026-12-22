package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCodexLargePluginCatalog(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture launcher")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "mock-codex")
	const script = `#!/bin/sh
read -r init
echo '{"id":1,"result":{}}'
read -r initialized
read -r skills
echo '{"id":2,"result":{"data":[]}}'
read -r plugins
echo '{"id":3,"error":{"code":-32601,"message":"Method not found"}}'
read -r catalog
case "$catalog" in *plugin/list*) ;; *) exit 1 ;; esac
cat catalog.json
read -r apps
echo '{"id":5,"result":{"data":[]}}'
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	frame := `{"id":4,"result":{"marketplaces":[{"plugins":[{"name":"unused","description":"` + strings.Repeat("x", defaultAgentLineLimit) + `"},{"id":"sample@mock","name":"sample","installed":true,"enabled":true}]}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "catalog.json"), []byte(frame), 0600); err != nil {
		t.Fatal(err)
	}
	items, err := FetchCodexMentions(t.Context(), CLIStatus{Path: bin, Installed: true}, dir)
	if err != nil || len(items) != 1 || items[0].Name != "sample" {
		t.Fatalf("plugins: %+v, %v", items, err)
	}
}

func TestCodexMentions(t *testing.T) {
	rpc := modelProbeRPC{request: func(build func(int64) map[string]any) (json.RawMessage, error) {
		switch build(1)["method"] {
		case "skills/list":
			return json.RawMessage(`{"data":[{"skills":[{"name":"sample","path":"/mock/SKILL.md"}]}]}`), nil
		case "plugin/installed":
			return json.RawMessage(`{"marketplaces":[{"plugins":[{"id":"example@mock","name":"example","installed":true,"enabled":true,"interface":{"displayName":"Example Plugin"}},{"id":"other@mock","name":"other","installed":true,"enabled":false}]}]}`), nil
		case "app/list":
			return json.RawMessage(`{"data":[{"id":"connector_mock","name":"Mock App","isEnabled":true,"isAccessible":true},{"id":"disabled","name":"Disabled","isEnabled":true}]}`), nil
		}
		t.Fatalf("unexpected method: %s", build(1)["method"])
		return nil, nil
	}}
	items := codexMentions(rpc, "/mock")
	want := map[string]string{"Example Plugin": "[@example](plugin://example@mock)", "Mock App": "[$mock-app](app://connector_mock)", "sample": "/skill:sample"}
	if len(items) != len(want) {
		t.Fatalf("items: %+v", items)
	}
	for _, item := range items {
		if item.Insert != want[item.Name] {
			t.Errorf("unexpected item %+v", item)
		}
		delete(want, item.Name)
	}
	if len(want) > 0 {
		t.Fatal(want)
	}
}
