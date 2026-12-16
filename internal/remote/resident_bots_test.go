package remote

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"cove/internal/bots"
	"cove/internal/config"
	"cove/internal/core"
)

func TestResidentBotVisibility(t *testing.T) {
	t.Setenv("COVE_DISABLE_KEYCHAIN", "1")
	t.Setenv("COVE_BOTS_DIR", "")
	path := shortPreferences(t)
	root := filepath.Join(filepath.Dir(path), "bots")
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"ok":true,"result":[]}`) }))
	defer mock.Close()
	desktop, err := bots.NewManager(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	bot, err := desktop.CreateBot(bots.CreateBotInput{Name: "Synthetic"})
	if err != nil {
		t.Fatal(err)
	}
	auth, _ := NewAuthStore("")
	host, err := newResident(core.Options{PrefsPath: path}, auth, &approvalRunner{})
	if err != nil {
		t.Fatal(err)
	}
	defer host.close()
	m := host.botsMgr
	if m == nil || m.Store().Root() != root || m.BotByID(bot.ID) == nil {
		t.Fatal("resident did not load desktop bots")
	}
	_, err = desktop.ConfigureConnector(bot.ID, bots.ConnectorConfig{Kind: bots.ConnectorTelegram, Enabled: true, Settings: map[string]string{"api_base": mock.URL}}, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	second, err := desktop.CreateBot(bots.CreateBotInput{Name: "SyntheticTwo"})
	if err != nil {
		t.Fatal(err)
	}
	syncBots := func(want int) {
		t.Helper()
		if _, err := host.client.Sync(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		if m.BotByID(second.ID) == nil || m.Connectors().ActiveCount() != want {
			t.Fatalf("resident has %d bots and %d active connectors, want 2 and %d", len(m.Bots()), m.Connectors().ActiveCount(), want)
		}
	}
	syncBots(1)
	if _, err := desktop.TogglePause(bot.ID); err != nil {
		t.Fatal(err)
	}
	syncBots(0)
	if _, err := desktop.TogglePause(bot.ID); err != nil {
		t.Fatal(err)
	}
	syncBots(1)
	lease, err := host.client.Attach(t.Context(), "dev")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	off := false
	if err := lease.Save(config.WorkspaceUpdate{Index: config.Preferences{BotsResidentEnabled: &off}}); err != nil {
		t.Fatal(err)
	}
	syncBots(1)
	lease.Close()
	<-host.detached()
	syncBots(0)
	next, err := host.client.Attach(t.Context(), "dev")
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	syncBots(1)
	if err := desktop.RemoveConnector(bot.ID, bots.ConnectorTelegram); err != nil {
		t.Fatal(err)
	}
	syncBots(0)
}
