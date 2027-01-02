package coveui

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"cove/internal/bots"
	"github.com/egoist/mygo/ui"
)

func TestBotHeartbeatRefresh(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()
	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	a.InitBotsManager(mgr)
	b, err := mgr.CreateBot(bots.CreateBotInput{Name: "Mock checklist"})
	if err != nil {
		t.Fatal(err)
	}
	a.openBotChat(b.ID, "")
	st := a.bots
	st.inspectorOpen = true
	st.inspectorTab.Set(botInspMemory)
	tt.Frame()
	if err := mgr.UpdateHeartbeat(b.ID, "Mock update"); err != nil {
		t.Fatal(err)
	}
	st.memoryFileTab.Set(botMemHeartbeat)
	tt.Frame()
	if got := st.heartbeatDraft.Peek(); got != "Mock update" {
		t.Errorf("opened stale draft: %q", got)
	}
	write := func(text string) {
		t.Helper()
		path := filepath.Join(mgr.Store().BotDir(b.Slug), "HEARTBEAT.md")
		if err := os.WriteFile(path, []byte(text+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		mgr.SyncAllSidecars()
		tt.Frame()
	}
	write("External check")
	if got := st.heartbeatDraft.Peek(); got != "External check" {
		t.Errorf("visible draft did not refresh: %q", got)
	}
	st.memoryFileTab.Set(botMemSoul)
	tt.Frame()
	write("Hidden update")
	st.memoryFileTab.Set(botMemHeartbeat)
	tt.Frame()
	if got := st.heartbeatDraft.Peek(); got != "Hidden update" {
		t.Errorf("reopened stale draft: %q", got)
	}
	st.heartbeatDraft.Set("Local draft")
	st.memoryFileTab.Set(botMemSoul)
	tt.Frame()
	write("Another check")
	st.memoryFileTab.Set(botMemHeartbeat)
	tt.Frame()
	if st.heartbeatDraft.Peek() != "Local draft" {
		t.Fatal("external change replaced unsaved draft")
	}
	if _, ok := tt.Find(a.t("bots.unsaved")); !ok {
		t.Fatal("missing unsaved indication")
	}
}

func TestBotMemoryInspector(t *testing.T) {
	for _, tc := range []struct {
		name, locale string
		dark         bool
	}{
		{"dark-zh", "zh-Hans", true}, {"light-en", "en", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := newHeadlessApp(tc.dark, tc.locale)
			defer a.Close()
			mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
			if err != nil {
				t.Fatal(err)
			}
			a.InitBotsManager(mgr)
			b, err := mgr.CreateBot(bots.CreateBotInput{Name: "Atlas", Provider: "codex"})
			if err != nil {
				t.Fatal(err)
			}
			b.Memories = []bots.MemoryEntry{
				{ID: "first", Date: "2024-03-12", Fact: "预览环境使用浅色主题，导出时保留原始配色。"},
				{ID: "second", Date: "2024-03-12", Fact: "示例项目的文档放在 docs/ 目录下。"},
				{ID: "third", Date: "2024-03-10", Fact: "每周汇总按模块分组，先列出已经完成的事项，再列出待确认的问题和下周计划。"},
				{ID: "fourth", Date: "2024-03-10", Fact: "Sample Atlas uses a weekly digest."},
				{ID: "fifth", Date: "2024-03-06", Fact: "设计稿默认导出为 SVG。"},
			}
			for i := range 123 {
				id := "sample-" + strconv.Itoa(i)
				b.Memories = append(b.Memories, bots.MemoryEntry{ID: id, Date: "2024-02-28", Fact: "示例记录 " + strconv.Itoa(i)})
			}
			if err := mgr.Store().SaveBotMemory(b); err != nil {
				t.Fatal(err)
			}
			last := b.Memories[127].Fact
			a.openBotChat(b.ID, "")
			a.bots.inspectorOpen = true
			a.bots.inspectorTab.Set(botInspMemory)
			a.bots.memoryFileTab.Set(botMemMemory)
			tt.Frame()
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Advance(300 * time.Millisecond)
			}
			shot := func(name string) {
				if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
					savePNG(t, filepath.Join(dir, "memory-"+name+"-"+tc.name+".png"), tt.Image())
				}
			}
			fourth := b.Memories[3].Fact
			if _, ok := tt.Find(fourth); ok {
				t.Fatal("fourth memory visible in preview")
			}
			if _, ok := tt.Find(b.Memories[2].Fact); !ok {
				t.Fatal("third memory missing")
			}
			shot("preview")
			click(a.t("bots.memory.viewAll"))
			if _, ok := tt.Find(fourth); !ok {
				t.Fatal("missing older memory")
			}
			if _, ok := tt.Find(last); ok {
				t.Fatal("offscreen items mounted eagerly")
			}
			shot("all")

			tt.Type("aTLAs")
			tt.Frame()
			if _, ok := tt.Find("2024-03-12"); ok {
				t.Fatal("unmatched date group visible")
			}
			if _, ok := tt.Find(fourth); !ok {
				t.Fatal("case insensitive search missed fact")
			}
			if _, ok := tt.Find("1 / 128"); !ok {
				t.Error("search count missing")
			}
			shot("filter")
			tt.Type("zzz")
			tt.Frame()
			if _, ok := tt.Find(a.t("bots.memory.noResults")); !ok {
				t.Fatal("missing empty search state")
			}
			tt.Key(0, ui.KeyEscape)
			tt.Advance(300 * time.Millisecond)
			click(a.t("bots.memory.viewAll"))

			tt.Type(last)
			tt.Frame()
			click(last)
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("Updated")
			tt.Key(0, ui.KeyEnter)
			tt.Type("example")
			tt.Frame()
			click(a.t("common.save"))
			frameUntil(t, tt, "edited in place", func() bool { return !a.bots.memory.busy.Peek() })
			if got := mgr.MemoryEntries(b.ID)[127]; got.Fact != "Updated\nexample" || got.ID != "sample-122" {
				t.Fatalf("last memory = %+v", got)
			}
			tt.Key(0, ui.KeyEscape)
			tt.Advance(5 * time.Second)
			tt.Resize(880, 580)
			a.sig.botPanelWidth.Set(300)
			tt.Advance(300 * time.Millisecond)
			shot("narrow")
			short, found := tt.Find("SOUL")
			long, ok := tt.Find("HEARTBEAT")
			if !found || !ok || long.W <= short.W {
				t.Fatalf("narrow file tabs leave no extra space for HEARTBEAT: %v vs %v", long, short)
			}
			click(b.Memories[0].Fact)
			shot("edit")
			if _, ok := tt.Find(a.t("common.save")); !ok {
				t.Fatal("missing full memory editor")
			}
			click(a.t("common.cancel"))
			click(a.t("bots.memory.actions"))
			click(a.t("bots.forget"))
			shot("forget")
			if len(b.Memories) != 128 {
				t.Fatal("forgot before confirmation")
			}
			click(a.t("common.cancel"))
			click(a.t("bots.memory.actions"))
			click(a.t("bots.forget"))
			click(a.t("bots.forget"))
			frameUntil(t, tt, "memory removed", func() bool { return !a.bots.memory.busy.Peek() && len(mgr.MemoryEntries(b.ID)) == 127 })
			if mgr.MemoryEntries(b.ID)[0].ID != "second" {
				t.Fatal("wrong memory removed")
			}
		})
	}
}

func TestBotMemoryAddRetry(t *testing.T) {
	a, tt := newHeadlessApp(false, "en")
	defer a.Close()
	mgr, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	a.InitBotsManager(mgr)
	b, err := mgr.CreateBot(bots.CreateBotInput{Name: "Sample", Provider: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	b.Memories = nil
	a.openBotChat(b.ID, "")
	a.bots.inspectorOpen = true
	a.bots.inspectorTab.Set(botInspMemory)
	a.bots.memoryFileTab.Set(botMemMemory)
	tt.Frame()
	if _, ok := tt.Find(a.t("bots.memory.empty")); !ok {
		t.Fatal("missing empty state")
	}
	if _, ok := tt.Find(a.t("bots.memory.viewAll")); ok {
		t.Fatal("unexpected empty list action")
	}
	// Block the atomic rename with a directory at the destination.
	file := filepath.Join(mgr.Store().BotDir(b.Slug), "MEMORY.md")
	if err := os.Rename(file, file+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0700); err != nil {
		t.Fatal(err)
	}
	const fact = "Sample preference"
	st := &a.bots.memory
	st.draft.Set(fact)
	add := func() {
		tt.Frame()
		if err := tt.Click(a.t("bots.add")); err != nil {
			t.Fatal(err)
		}
		frameUntil(t, tt, "save settled", func() bool { return !st.busy.Peek() })
	}
	add()
	if len(mgr.MemoryEntries(b.ID)) != 0 || st.draft.Peek() != fact {
		t.Fatal("failed write changed memory or lost draft")
	}
	if err := os.Rename(file, file+".blocked"); err != nil {
		t.Fatal(err)
	}
	add()
	saved, err := mgr.Store().LoadBot(b.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Memories) != 1 || saved.Memories[0].Fact != fact || st.draft.Peek() != "" {
		t.Fatal("retry did not save exactly one fact")
	}
}
