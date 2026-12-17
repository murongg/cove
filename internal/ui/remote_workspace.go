package coveui

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"cove/internal/core"
	"cove/internal/remote"

	"github.com/egoist/mygo/ui"
)

// Keep host data entirely out of App.Threads. Those objects are persisted,
// scanned for worktrees, offered to local terminals and served to paired devices.
type remoteWorkspace struct {
	app                              *App
	host                             remote.Host
	ctx                              context.Context
	cancel                           context.CancelFunc
	snapshot                         core.Snapshot
	details                          map[string]*core.Thread
	drafts                           map[string]*ui.Signal[string]
	questions                        map[string]*QuestionCardState
	online, busy, started            bool
	problem                          string
	tabs                             []string
	active, second                   string
	split, diff                      bool
	hidden                           *ui.Signal[bool]
	files                            []core.DiffFile
	loadingDiff                      bool
	diffRequest                      int
	layout, content, status, changes *ui.Signal[int]
	query                            *ui.Signal[string]
	mode, filter                     *ui.Signal[int]
	folded                           map[string]bool
	sidebarRev                       *ui.Signal[int]
	repo, provider, model, branch    *ui.Signal[string]
	catalog                          *ui.Signal[int]

	stream                  context.Context
	refreshing, dirty, full bool
	writeCount              int
	bots                    *remoteBotsState
}

func (a *App) remoteWorkspace() *remoteWorkspace {
	if a.hosts.current == nil {
		return nil
	}
	return a.hosts.current.Peek()
}

func (a *App) switchHost(h remote.Host) {
	a.closeTransientMenus()
	a.CommandPalette.Open = false
	if a.ShowSettings {
		// Closing settings clears unread badges in the workspace it reveals.
		defer a.closeSettings()
	}
	a.hosts.open.Set(false)
	prev := a.remoteWorkspace()
	if a.OnRemoteModeChanged != nil && (prev != nil) != (h.URL != "") {
		a.OnRemoteModeChanged(h.URL != "")
	}
	if prev != nil {
		prev.cancel()
		prev.online = false
		prev.busy = false
		prev.diffRequest++
		prev.loadingDiff = false
	}
	if h.URL == "" {
		a.hosts.current.Set(nil)
		a.clearAutoUnreadVisibleThreads()
		a.Sync()
		return
	}
	r := a.hosts.sessions[h.URL]
	// A re-paired address may now point to another workspace. Never reuse
	// its drafts, cached messages or callbacks across credentials.
	if r == nil || r.host != h {
		r = &remoteWorkspace{
			app:    a,
			host:   h,
			hidden: ui.NewSignal(false), filter: ui.NewSignal(0), sidebarRev: ui.NewSignal(0), folded: map[string]bool{},
			details:   make(map[string]*core.Thread),
			drafts:    make(map[string]*ui.Signal[string]),
			questions: make(map[string]*QuestionCardState),
			catalog:   ui.NewSignal(0),
			layout:    ui.NewSignal(0), content: ui.NewSignal(0), status: ui.NewSignal(0), changes: ui.NewSignal(0), query: ui.NewSignal(""),
			mode: ui.NewSignal(0), repo: ui.NewSignal(""), provider: ui.NewSignal(""), model: ui.NewSignal(""), branch: ui.NewSignal(""),
		}
		a.hosts.sessions[h.URL] = r
	}
	r.problem = ""
	r.ctx, r.cancel = context.WithCancel(a.lifecycleContext())

	if a.activePage != "" && a.activePage != "bots" {
		a.setActivePage("")
	}
	a.hosts.current.Set(r)
	bumpSig(r.status)
	go r.connect(r.ctx, h)
	go r.connectBots(r.ctx, h)
}

func (r *remoteWorkspace) post(ctx context.Context, fn func()) {
	r.app.postOnUI(func() {
		// A previous connection can finish after switching away and back to the same host.
		if ctx.Err() == nil && r.ctx == ctx {
			fn()
		}
	})
}

func (r *remoteWorkspace) connect(ctx context.Context, h remote.Host) {
	delay := time.Second
	for ctx.Err() == nil {
		snap, err := h.Snapshot(ctx)
		if err == nil {
			delay = time.Second
			stream, stop := context.WithCancel(ctx)
			r.post(ctx, func() {
				r.stream = stream
				r.refreshing, r.dirty, r.full = false, false, false
				r.online = true
				r.problem = ""
				r.applySnapshot(snap)
				r.refresh(false)
				if r.diff {
					r.loadDiff()
				}
				bumpSig(r.status)
			})
			err = h.Watch(stream, snap.EventSeq, func(kind string) {
				r.post(ctx, func() {
					if stream.Err() == nil {
						r.refresh(kind != "message.delta")
					}
				})
			})
			stop()
		}
		if ctx.Err() != nil {
			return
		}
		r.post(ctx, func() {
			r.online = false
			r.problem = r.app.t("hosts.reconnecting")
			if errors.Is(err, remote.ErrUnauthorized) {
				r.fail(err)
			}
			bumpSig(r.status)
		})
		if errors.Is(err, remote.ErrUnauthorized) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(15*time.Second, delay*2)
	}
}

// Coalesce SSE bursts without restarting the timer for every token. Only
// one fetch runs at a time, and a snapshot supersedes detail-only requests.
func (r *remoteWorkspace) refresh(full bool) {
	if !r.online {
		return
	}
	r.full = r.full || full
	if r.refreshing {
		r.dirty = true
		return
	}
	r.refreshing = true
	ctx, stream := r.ctx, r.stream
	time.AfterFunc(120*time.Millisecond, func() {
		if stream.Err() != nil {
			return
		}
		r.post(ctx, func() {
			if stream.Err() == nil {
				r.fetch(stream)
			}
		})
	})
}

func (r *remoteWorkspace) fetch(stream context.Context) {
	ids := [2]string{r.active, r.second}
	h, ctx, full, writes := r.host, r.ctx, r.full, r.writeCount
	r.full, r.dirty = false, false
	go func() {
		var snap core.Snapshot
		var err error
		if full {
			snap, err = h.Snapshot(stream)
		}
		details := make(map[string]*core.Thread)
		for _, id := range ids {
			if id == "" || err != nil {
				continue
			}
			if full && !slices.ContainsFunc(snap.Threads, func(th core.Thread) bool { return th.ID == id }) {
				continue
			}
			th, e := h.Thread(stream, id)
			if e != nil {
				err = e
				break
			}
			details[id] = &th
		}
		r.post(ctx, func() {
			if stream.Err() != nil {
				return
			}
			r.refreshing = false
			// A snapshot taken before a successful creation must not close its new tab.
			if writes == r.writeCount {
				if err != nil {
					r.fail(err)
					bumpSig(r.status)
				} else {
					for id, th := range details {
						r.details[id] = th
					}
					if full {
						r.applySnapshot(snap)
					} else {
						bumpSig(r.content)
					}
				}
			}
			if r.dirty {
				r.refresh(r.full)
			}
		})
	}()
}

func (r *remoteWorkspace) applySnapshot(s core.Snapshot) {
	catalogChanged := !reflect.DeepEqual(r.snapshot.Repos, s.Repos) || !reflect.DeepEqual(r.snapshot.Agents, s.Agents)
	r.snapshot = s
	firstStart := !r.started
	if catalogChanged {
		bumpSig(r.catalog)
	}
	oldCount := len(r.tabs)
	if !r.started {
		r.started = true
		if len(s.Threads) > 0 {
			r.active = s.Threads[0].ID
		}
		r.tabs = []string{r.active}
		bumpSig(r.layout)
	}
	if (catalogChanged || firstStart) && r.bots != nil {
		r.syncRemoteBotCreateProvider()
		bumpSig(r.bots.rev)
	}
	valid := func(id string) bool {
		return id == "" || slices.ContainsFunc(s.Threads, func(th core.Thread) bool { return th.ID == id })
	}
	r.tabs = slices.DeleteFunc(r.tabs, func(id string) bool { return !valid(id) })
	if len(r.tabs) < oldCount {
		bumpSig(r.layout)
	}
	if !valid(r.active) || !valid(r.second) {
		r.second = ""
		r.split = false
		if !valid(r.active) {
			r.selectTab("")
		}
		bumpSig(r.layout)
	}
	if r.repo.Peek() == "" && len(s.Repos) > 0 {
		r.repo.Set(repoLabel(s.Repos[0]))
	}
	if r.provider.Peek() == "" {
		for _, ag := range s.Agents {
			if ag.Enabled && ag.Installed {
				r.provider.Set(ag.ID)
				break
			}
		}
	}
	bumpSig(r.sidebarRev)
	bumpSig(r.content)
}

func repoLabel(repo core.Repo) string {
	if repo.Path != "" {
		return repo.Path
	}
	return repo.Name
}

func (r *remoteWorkspace) draft(id string) *ui.Signal[string] {
	if r.drafts[id] == nil {
		r.drafts[id] = ui.NewSignal("")
	}
	return r.drafts[id]
}

func (r *remoteWorkspace) selectTab(id string) {
	if !slices.Contains(r.tabs, id) {
		r.tabs = append(r.tabs, id)
	}
	if r.split && r.second == id {
		r.second = r.active
	}
	r.active = id
	r.files = nil
	r.diffRequest++
	r.loadingDiff = false
	if id == "" {
		r.diff = false
	}
	if r.diff {
		r.loadDiff()
	}
	bumpSig(r.layout)
	r.refresh(false)
}

func (r *remoteWorkspace) closeTab(id string) {
	r.tabs = slices.DeleteFunc(r.tabs, func(v string) bool { return v == id })
	if r.split && (id == r.second || id == r.active) {
		if id == r.active {
			r.active = r.second
		}
		r.split = false
		r.second = ""
	}
	if len(r.tabs) == 0 {
		r.tabs = []string{""}
	}
	if !slices.Contains(r.tabs, r.active) {
		r.active = r.tabs[len(r.tabs)-1]
	}
	r.selectTab(r.active)
}

func (r *remoteWorkspace) toggleSplit() {
	if r.split {
		r.split = false
		r.second = ""
	} else {
		for _, id := range r.tabs {
			if id != r.active && id != "" {
				r.second = id
				break
			}
		}
		if r.second == "" {
			for _, th := range r.snapshot.Threads {
				if th.ID != r.active {
					r.second = th.ID
					break
				}
			}
		}
		if r.second == "" {
			return
		}
		if !slices.Contains(r.tabs, r.second) {
			r.tabs = append(r.tabs, r.second)
		}
		r.split = true
		r.diff = false
	}
	bumpSig(r.layout)
	r.refresh(false)
}

func (r *remoteWorkspace) toggleDiff() {
	if r.active == "" {
		return
	}
	r.diff = !r.diff
	if r.diff {
		r.split = false
		r.second = ""
		r.loadDiff()
	}
	bumpSig(r.layout)
}

func (r *remoteWorkspace) loadDiff() {
	if r.active == "" || !r.online {
		return
	}
	r.diffRequest++
	n, ctx, h, id := r.diffRequest, r.ctx, r.host, r.active
	r.loadingDiff = true
	bumpSig(r.changes)
	go func() {
		files, err := h.Diffs(ctx, id)
		r.post(ctx, func() {
			if r.diffRequest != n {
				return
			}
			r.loadingDiff = false
			if err != nil {
				r.fail(err)
				bumpSig(r.status)
			} else {
				r.files = files
			}
			bumpSig(r.changes)
		})
	}()
}

func (r *remoteWorkspace) fail(err error) {
	if errors.Is(err, remote.ErrUnauthorized) {
		r.cancel()
		r.busy = false
		r.online = false
		r.problem = r.app.t("hosts.revoked")
		return
	}
	r.problem = err.Error()
}

func (r *remoteWorkspace) writable() bool { return r.online && !r.busy && r.ctx.Err() == nil }

// Never replay a mutation on reconnect. A lost response can mean a successful
// commit or a queued message. Keep the draft until the host acknowledges it.
func (r *remoteWorkspace) write(run func(context.Context) error, success func()) {
	if !r.writable() {
		return
	}
	ctx := r.ctx
	r.busy = true
	r.problem = ""
	bumpSig(r.status)
	go func() {
		err := run(ctx)
		r.post(ctx, func() {
			r.busy = false
			if err != nil {
				r.fail(err)
			} else {
				r.writeCount++
				if success != nil {
					success()
				}
			}
			bumpSig(r.status)
			r.refresh(true)
		})
	}()
}

func (r *remoteWorkspace) send(id string) {
	draft := r.draft(id)
	raw := draft.Peek()
	text := strings.TrimSpace(raw)
	if text == "" || !r.writable() {
		return
	}
	h := r.host
	clearDraft := func() {
		if draft.Peek() == raw {
			draft.Set("")
		}
	}
	if id != "" {
		th := r.details[id]
		if th == nil {
			return
		}
		in := core.SendMessageInput{Text: text, PermissionMode: string(th.PermissionMode)}
		r.write(func(ctx context.Context) error { return h.Send(ctx, id, in) }, clearDraft)
		return
	}
	in, ok := r.creation()
	if !ok {
		return
	}
	in.Prompt = text
	var th core.Thread
	r.write(func(ctx context.Context) error {
		var err error
		th, err = h.CreateThread(ctx, in)
		return err
	}, func() {
		clearDraft()
		if th.ID != "" {
			r.details[th.ID] = &th
			if r.active == "" {
				r.tabs = slices.DeleteFunc(r.tabs, func(id string) bool { return id == "" })
				r.selectTab(th.ID)
			}
		}
	})
}

func (r *remoteWorkspace) creation() (core.CreateThreadInput, bool) {
	in := core.CreateThreadInput{Provider: r.provider.Peek()}
	switch NewSessionMode(r.mode.Peek()) {
	case NewSessionWorktree:
		in.WorkspaceMode = "worktree"
	case NewSessionMainRepo:
		in.WorkspaceMode = "main"
	case NewSessionQuick:
		in.WorkspaceMode = "quick"
	default:
		return in, false
	}
	if !slices.ContainsFunc(r.snapshot.Agents, func(ag core.AgentInfo) bool { return ag.ID == in.Provider && ag.Enabled && ag.Installed }) {
		return in, false
	}
	if model := r.model.Peek(); model != "" {
		in.ModelID = &model
	}
	if in.WorkspaceMode == "quick" {
		return in, true
	}
	for _, repo := range r.snapshot.Repos {
		if repoLabel(repo) == r.repo.Peek() {
			in.RepoName = repo.ID
			if in.RepoName == "" {
				in.RepoName = repo.Name
			}
			if repo.NonGit && in.WorkspaceMode == "worktree" {
				return in, false
			}
			if in.WorkspaceMode == "worktree" {
				in.BaseBranch = strings.TrimSpace(r.branch.Peek())
			}
			return in, in.RepoName != ""
		}
	}
	return in, false
}
