package bots

import (
	"testing"
)

func newOrderTestManager(t *testing.T) *Manager {
	t.Helper()
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return mgr
}

func orderTestNames(mgr *Manager) []string {
	out := make([]string, 0)
	for _, b := range mgr.Bots() {
		out = append(out, b.Name)
	}
	return out
}

func orderTestCreate(t *testing.T, mgr *Manager, name string) *Bot {
	t.Helper()
	b, err := mgr.CreateBot(CreateBotInput{Name: name, Provider: "claude", OwnerName: "Owner"})
	if err != nil {
		t.Fatalf("CreateBot %s: %v", name, err)
	}
	return b
}

func TestMoveBotPersistsAcrossReload(t *testing.T) {
	mgr := newOrderTestManager(t)
	dir := mgr.Store().Root()
	for _, name := range []string{"Alpha", "Bravo", "Charlie"} {
		orderTestCreate(t, mgr, name)
	}
	assertOrder := func(want []string, label string) {
		t.Helper()
		got := orderTestNames(mgr)
		if len(got) != len(want) {
			t.Fatalf("%s: order %v, want %v", label, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: order %v, want %v", label, got, want)
			}
		}
	}
	assertOrder([]string{"Alpha", "Bravo", "Charlie"}, "initial")

	var alphaID, bravoID string
	for _, b := range mgr.Bots() {
		switch b.Name {
		case "Alpha":
			alphaID = b.ID
		case "Bravo":
			bravoID = b.ID
		}
	}
	if alphaID == "" || bravoID == "" {
		t.Fatal("missing test bots")
	}

	if mgr.MoveBot(alphaID, -1) {
		t.Fatal("moving the first bot up must be a no-op")
	}
	assertOrder([]string{"Alpha", "Bravo", "Charlie"}, "no-op up keeps order")

	if !mgr.MoveBot(bravoID, 1) {
		t.Fatal("moving the middle bot down must succeed")
	}
	assertOrder([]string{"Alpha", "Charlie", "Bravo"}, "after down")

	if !mgr.MoveBot(bravoID, -1) {
		t.Fatal("moving back up must succeed")
	}
	assertOrder([]string{"Alpha", "Bravo", "Charlie"}, "after up")

	// A fresh Manager over the same store must observe the persisted order.
	mgr2, err := NewManager(dir, NewMemorySecretStore())
	if err != nil {
		t.Fatalf("reload NewManager: %v", err)
	}
	if got := orderTestNames(mgr2); len(got) != 3 || got[0] != "Alpha" || got[1] != "Bravo" || got[2] != "Charlie" {
		t.Fatalf("reloaded order %v, want Alpha/Bravo/Charlie", got)
	}
}

func TestSetBotPinnedPersistsAndReorders(t *testing.T) {
	mgr := newOrderTestManager(t)
	dir := mgr.Store().Root()
	for _, name := range []string{"Alpha", "Bravo", "Charlie"} {
		orderTestCreate(t, mgr, name)
	}

	var bravo *Bot
	for _, b := range mgr.Bots() {
		if b.Name == "Bravo" {
			bravo = b
		}
	}
	if bravo == nil {
		t.Fatal("missing Bravo")
	}
	if !mgr.CanMoveBot(bravo.ID, -1) {
		t.Fatal("unpinned bots can move freely within their group")
	}
	if !mgr.SetBotPinned(bravo.ID, true) {
		t.Fatal("pinning must succeed")
	}
	if got := orderTestNames(mgr); len(got) != 3 || got[0] != "Bravo" || got[1] != "Alpha" || got[2] != "Charlie" {
		t.Fatalf("pinned order %v, want Bravo first", got)
	}
	// Bravo now leads the pinned group: still cannot move further up.
	if mgr.CanMoveBot(bravo.ID, -1) {
		t.Fatal("first visible bot cannot move up")
	}
	// Relative moves stay inside the pinned group.
	if mgr.CanMoveBot(bravo.ID, 1) {
		t.Fatal("lone pinned bot cannot move down into the unpinned group")
	}

	var alpha *Bot
	for _, b := range mgr.Bots() {
		if b.Name == "Alpha" {
			alpha = b
		}
	}
	if alpha == nil {
		t.Fatal("missing Alpha")
	}
	if !mgr.SetBotPinned(alpha.ID, true) {
		t.Fatal("pinning Alpha must succeed")
	}
	if !mgr.MoveBot(alpha.ID, -1) {
		t.Fatal("Alpha should swap with Bravo inside the pinned group")
	}
	if got := orderTestNames(mgr); len(got) != 3 || got[0] != "Alpha" || got[1] != "Bravo" || got[2] != "Charlie" {
		t.Fatalf("pinned-group order %v, want Alpha/Bravo/Charlie", got)
	}

	// Unpinning drops the bot to the top of the unpinned group.
	if !mgr.SetBotPinned(alpha.ID, false) {
		t.Fatal("unpinning must succeed")
	}
	if got := orderTestNames(mgr); len(got) != 3 || got[0] != "Bravo" || got[1] != "Alpha" || got[2] != "Charlie" {
		t.Fatalf("after unpin %v, want Bravo/Alpha/Charlie", got)
	}

	// Flag and order must survive a reload.
	mgr2, err := NewManager(dir, NewMemorySecretStore())
	if err != nil {
		t.Fatalf("reload NewManager: %v", err)
	}
	got := mgr2.Bots()
	if len(got) != 3 || got[0].Name != "Bravo" || !got[0].Pinned || got[1].Name != "Alpha" || got[1].Pinned {
		t.Fatalf("reloaded pinned state %+v, want Bravo pinned then Alpha unpinned", got)
	}
}
