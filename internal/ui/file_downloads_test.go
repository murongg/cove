package coveui

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cove/internal/core"
	"cove/internal/remote"

	"github.com/egoist/mygo/ui"
)

type stubFileBackend struct {
	thread core.Thread
}

func (b stubFileBackend) Bus() *core.EventBus { return nil }
func (b stubFileBackend) Snapshot() core.Snapshot {
	return core.Snapshot{Threads: []core.Thread{b.thread}}
}
func (b stubFileBackend) RefreshAllThreadDiffs(context.Context) {}
func (b stubFileBackend) ListDirectory(string) (core.DirListing, error) {
	return core.DirListing{}, nil
}
func (b stubFileBackend) RegisterRepo(context.Context, string) (core.Repo, error) {
	return core.Repo{}, nil
}
func (b stubFileBackend) CreateThread(context.Context, core.CreateThreadInput) (core.Thread, error) {
	return core.Thread{}, nil
}
func (b stubFileBackend) ThreadByID(id string) (core.Thread, error) {
	if id == b.thread.ID {
		return b.thread, nil
	}
	return core.Thread{}, core.ErrThreadNotFound
}
func (b stubFileBackend) UpdateThread(context.Context, string, core.UpdateThreadInput) (core.Thread, error) {
	return b.thread, nil
}
func (b stubFileBackend) DeleteThread(context.Context, string, bool, bool) error { return nil }
func (b stubFileBackend) RefreshThreadDiffs(context.Context, string) ([]core.DiffFile, error) {
	return nil, nil
}
func (b stubFileBackend) ThreadFileDiff(context.Context, string, string) (core.DiffFile, error) {
	return core.DiffFile{}, nil
}
func (b stubFileBackend) SendMessage(context.Context, string, core.SendMessageInput) (core.Message, error) {
	return core.Message{}, nil
}
func (b stubFileBackend) CancelThread(string) error { return nil }
func (b stubFileBackend) AnswerQuestion(context.Context, string, string, core.AnswerQuestionInput) error {
	return nil
}
func (b stubFileBackend) ResolveApproval(string, string) (core.Approval, error) {
	return core.Approval{}, nil
}
func (b stubFileBackend) CommitAndPush(context.Context, string, string) (string, error) {
	return "", nil
}
func (b stubFileBackend) CreatePR(context.Context, string, string, string) (core.PRResult, error) {
	return core.PRResult{}, nil
}

func TestLocalDeliverableFileCardPreviewAndSaveCopy(t *testing.T) {
	dir := t.TempDir()
	pdfBytes := []byte("%PDF-1.4\n% synthetic quotation fixture\n%%EOF\n")
	pdfPath := filepath.Join(dir, "quotation.pdf")
	if err := os.WriteFile(pdfPath, pdfBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	goPath := filepath.Join(dir, "main.go")
	if err := os.WriteFile(goPath, []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	md := "报价单已生成：[报价单.pdf](quotation.pdf)，代码见 [main.go](main.go)。"
	got := extractLinkedLocalDeliverableFiles(md, dir)
	if len(got) != 1 || got[0] != pdfPath {
		t.Fatalf("extractLinkedLocalDeliverableFiles = %v, want [%s]", got, pdfPath)
	}

	app := NewApp()
	app.DisableLiveTerminal()
	var opened []string
	app.openURLFunc = func(u string) { opened = append(opened, u) }

	saveTarget := filepath.Join(t.TempDir(), "saved-quotation.pdf")
	app.saveFileDialogFunc = func(defaultName string) (string, error) {
		if defaultName != "quotation.pdf" {
			t.Errorf("defaultName = %q, want quotation.pdf", defaultName)
		}
		return saveTarget, nil
	}

	th := app.activeThread()
	if th == nil {
		t.Fatal("expected active thread")
	}
	th.WorktreePath = dir
	th.Messages = []*Message{{
		ID:     "m-pdf",
		IsUser: false,
		Text:   md,
	}}
	app.Sync()

	for _, mode := range []int{1, 2} {
		app.ThemeMode = mode
		tester := ui.NewTester(app.View, 1280, 800)
		if shotDir := os.Getenv("COVE_SCREENSHOT_DIR"); shotDir != "" {
			tag := "light"
			if mode == 2 {
				tag = "dark"
			}
			savePNG(t, filepath.Join(shotDir, "local-file-card-"+tag+".png"), tester.Image())
		}
		if err := tester.Click(app.t("file.preview") + " quotation.pdf"); err != nil {
			t.Fatalf("mode %d: could not click local file preview button: %v", mode, err)
		}
		if len(opened) == 0 || opened[len(opened)-1] != pdfPath {
			t.Fatalf("mode %d: opened = %v, want %s", mode, opened, pdfPath)
		}
		if err := tester.Click(app.t("file.saveCopy") + " quotation.pdf"); err != nil {
			t.Fatalf("mode %d: could not click local file save copy button: %v", mode, err)
		}
		copied, err := os.ReadFile(saveTarget)
		if err != nil {
			t.Fatalf("mode %d: saved copy missing: %v", mode, err)
		}
		if !bytes.Equal(copied, pdfBytes) {
			t.Fatalf("mode %d: saved copy bytes mismatch", mode)
		}
	}
}

func TestRemoteMessageFileLinkPreviewAndDownload(t *testing.T) {
	dir := t.TempDir()
	pdfBytes := []byte("%PDF-1.4\n% remote synthetic quotation\n%%EOF\n")
	pdfPath := filepath.Join(dir, "quote.pdf")
	if err := os.WriteFile(pdfPath, pdfBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	auth, err := remote.NewAuthStore(filepath.Join(dir, "devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := auth.ExchangePairingCode(auth.CreatePairingCode(time.Minute), "Desktop Test")
	if err != nil {
		t.Fatal(err)
	}

	srv := remote.NewServer(stubFileBackend{thread: core.Thread{
		ID:           "th-remote",
		Title:        "Quotation Task",
		WorktreePath: dir,
		Status:       "ready",
		Messages: []core.Message{{
			ID:   "msg-1",
			Role: "assistant",
			Text: "Here is your quotation: [quote.pdf](quote.pdf)",
		}},
	}}, auth)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	host := remote.Host{URL: ts.URL, Name: "Remote Host", Token: token}
	detail, err := host.Thread(t.Context(), "th-remote")
	if err != nil {
		t.Fatalf("host.Thread failed: %v", err)
	}
	if len(detail.Messages) != 1 || len(detail.Messages[0].Files) != 1 {
		t.Fatalf("expected 1 remote message file, got %+v", detail.Messages)
	}
	mf := detail.Messages[0].Files[0]

	if matched, ok := matchRemoteMessageFile(detail.Messages[0], "quote.pdf"); !ok || matched.ID != mf.ID {
		t.Fatalf("matchRemoteMessageFile failed: ok=%v matched=%+v", ok, matched)
	}
	if _, ok := matchRemoteMessageFile(detail.Messages[0], "https://example.test/quote.pdf"); ok {
		t.Fatal("https URL must not match local MessageFile")
	}

	app := NewApp()
	app.DisableLiveTerminal()
	var openedPath string
	app.openURLFunc = func(u string) { openedPath = u }

	saveTarget := filepath.Join(t.TempDir(), "downloaded-quote.pdf")
	app.saveFileDialogFunc = func(defaultName string) (string, error) {
		if defaultName != "quote.pdf" {
			t.Errorf("defaultName = %q, want quote.pdf", defaultName)
		}
		return saveTarget, nil
	}

	rw := &remoteWorkspace{
		app:              app,
		host:             host,
		ctx:              t.Context(),
		snapshot:         core.Snapshot{Threads: []core.Thread{detail}},
		details:          map[string]*core.Thread{detail.ID: &detail},
		drafts:           map[string]*ui.Signal[string]{},
		quoted:           map[string][]string{},
		attachments:      map[string][]Attachment{},
		questions:        map[string]*QuestionCardState{},
		downloadingFiles: map[string]bool{},
		online:           true,
		tabs:             []string{detail.ID},
		active:           detail.ID,
		hidden:           ui.NewSignal(false),
		layout:           ui.NewSignal(0),
		content:          ui.NewSignal(0),
		status:           ui.NewSignal(0),
		changes:          ui.NewSignal(0),
		query:            ui.NewSignal(""),
		mode:             ui.NewSignal(0),
		filter:           ui.NewSignal(0),
		folded:           map[string]bool{},
		sidebarRev:       ui.NewSignal(0),
		repo:             ui.NewSignal(""),
		provider:         ui.NewSignal(""),
		model:            ui.NewSignal(""),
		branch:           ui.NewSignal(""),
		selectedWorktree: ui.NewSignal(""),
		catalog:          ui.NewSignal(0),
		controllers:      map[string]remote.ThreadController{},
		terminals:        map[string]*remoteTerminalHandle{},
		terminalRev:      ui.NewSignal(0),
		worktrees:        map[string][]core.WorktreeEntry{},
		worktreeRev:      ui.NewSignal(0),
		fileDir:          map[string]string{},
		fileEntries:      map[string][]core.FileEntry{},
		openFile:         map[string]*core.FileContent{},
		fileDraft:        map[string]*ui.Signal[string]{},
		fileDirty:        map[string]bool{},
		fileRev:          ui.NewSignal(0),
		prs:              map[string]*core.PRDetails{},
		prLoading:        map[string]bool{},
		prLogs:           map[string]string{},
		prRev:            ui.NewSignal(0),
		adminRev:         ui.NewSignal(0),
		imageCache:       map[string]ui.ImageSource{},
		imageLoading:     map[string]bool{},
		imageRev:         ui.NewSignal(0),
		reviewRev:        ui.NewSignal(0),
		expanded:         map[string]bool{},
		expandedRev:      ui.NewSignal(0),
		slashSel:         ui.NewSignal(0),
	}
	app.hosts.sessions[host.URL] = rw
	app.hosts.current.Set(rw)
	app.Panes[0].Tabs = []*ChatTab{{ID: "rtab-1", HostURL: host.URL, ThreadID: detail.ID}}
	app.Panes[0].ActiveTab = 0
	app.Sync()

	// 1. Clicking Markdown link calls OnLink -> downloads to temp cache -> opens via openURLFunc.
	opts := rw.messageMarkdownOptions(detail.ID, detail.Messages[0])
	opts.OnLink("quote.pdf")
	if openedPath == "" {
		t.Fatal("expected remote PDF preview to open downloaded temp file")
	}
	previewData, err := os.ReadFile(openedPath)
	if err != nil || !bytes.Equal(previewData, pdfBytes) {
		t.Fatalf("preview file read err=%v len=%d", err, len(previewData))
	}

	// 2. Render remote workspace in Light & Dark modes and click Download button on the card.
	for _, mode := range []int{1, 2} {
		app.ThemeMode = mode
		tester := ui.NewTester(app.View, 1280, 800)
		if shotDir := os.Getenv("COVE_SCREENSHOT_DIR"); shotDir != "" {
			tag := "light"
			if mode == 2 {
				tag = "dark"
			}
			savePNG(t, filepath.Join(shotDir, "remote-file-card-"+tag+".png"), tester.Image())
		}
		if err := tester.Click(app.t("file.download") + " quote.pdf"); err != nil {
			t.Fatalf("mode %d: could not click remote file download button: %v", mode, err)
		}
		saved, err := os.ReadFile(saveTarget)
		if err != nil || !bytes.Equal(saved, pdfBytes) {
			t.Fatalf("mode %d: downloaded file err=%v len=%d", mode, err, len(saved))
		}
	}
}
