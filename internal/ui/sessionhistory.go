package coveui

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"cove/internal/agent"
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type historyWorkspace struct {
	repoID, cwd, branch, baseBranch string
	mode                            WorkspaceMode
}

type sessionHistoryPicker struct {
	ctx       context.Context
	cancel    context.CancelFunc
	source    agent.SessionHistory
	provider  Provider
	bin       string
	workspace historyWorkspace
	sessions  []agent.HistorySession
	next      string
	busy      bool
	err       error
}

func (a *App) sessionHistoryWorkspace() (historyWorkspace, bool) {
	if th := a.activeThread(); th != nil && !th.IsDemo && filepath.IsAbs(th.WorktreePath) {
		return historyWorkspace{th.RepoID, th.WorktreePath, th.Branch, th.BaseBranch, th.workspaceMode()}, true
	}
	tab := a.activeTab()
	if tab != nil {
		if !tab.TargetIsDemo && filepath.IsAbs(tab.TargetWorktreePath) {
			return historyWorkspace{tab.TargetRepoID, tab.TargetWorktreePath, tab.TargetBranch, tab.TargetBaseBranch, WorkspaceWorktree}, true
		}
		if i := tab.NewRepoIdx; i >= 0 && i < len(a.Repos) {
			repo := a.Repos[i]
			if !repo.IsDemo && filepath.IsAbs(repo.Path) {
				return historyWorkspace{repo.ID, repo.Path, repo.BaseBranch, repo.BaseBranch, WorkspaceMainRepo}, true
			}
		}
	}
	return historyWorkspace{}, false
}

func (a *App) sessionHistoryActions(workspace historyWorkspace, group string, match func(...string) bool) []paletteItem {
	source, ok := a.Runner.(agent.SessionHistory)
	if !ok {
		return nil
	}
	var items []paletteItem
	for _, provider := range []Provider{ProviderOhMyPi, ProviderCodeBuddy} {
		cli := a.CLIStatus[agent.Provider(provider)]
		if !cli.Installed || cli.Path == "" {
			continue
		}
		label := a.tf("history.import", map[string]any{"agent": providerDisplayName(provider)})
		if !match(label, string(provider), agent.BinaryName(agent.Provider(provider))) {
			continue
		}
		items = append(items, paletteItem{
			id: "history-" + string(provider), group: group, label: label, subtitle: workspace.cwd,
			provider: provider, hasProv: true,
			run: func() {
				a.closeSessionHistory()
				ctx, cancel := context.WithCancel(context.Background())
				picker := &sessionHistoryPicker{
					ctx: ctx, cancel: cancel, source: source,
					provider: provider, bin: cli.Path, workspace: workspace,
				}
				a.sessionHistory = picker
				a.fetchSessionHistory(picker)
			},
		})
	}
	return items
}

func (a *App) closeSessionHistory() {
	if picker := a.sessionHistory; picker != nil {
		a.sessionHistory = nil
		picker.cancel()
		a.markOverlays()
	}
}

func sessionHistoryPathMatches(cwd, listed string) bool {
	if listed == "" {
		return true
	}
	left, right := filepath.Clean(cwd), filepath.Clean(listed)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right
}

func (a *App) fetchSessionHistory(picker *sessionHistoryPicker) {
	if picker.busy {
		return
	}
	picker.busy, picker.err = true, nil
	a.markOverlays()
	cursor := picker.next
	go func() {
		page, err := picker.source.ListSessions(picker.ctx, agent.Provider(picker.provider), picker.bin, picker.workspace.cwd, cursor)
		a.runOnUI(func() {
			if a.sessionHistory != picker {
				return
			}
			picker.busy, picker.err = false, err
			if err == nil {
				seen := make(map[string]bool, len(picker.sessions))
				for _, session := range picker.sessions {
					seen[session.ID] = true
				}
				for _, session := range page.Sessions {
					if session.ID != "" && !seen[session.ID] && sessionHistoryPathMatches(picker.workspace.cwd, session.Cwd) {
						picker.sessions = append(picker.sessions, session)
						seen[session.ID] = true
					}
				}
				picker.next = page.NextCursor
				if picker.next == cursor {
					picker.next = ""
				}
			}
			a.markOverlays()
		})
	}()
}

func (a *App) openHistoryThread(provider Provider, sessionID string) bool {
	for _, th := range a.Threads {
		if th.Provider == provider && th.SessionID == sessionID && !th.ForkPending {
			a.closeSessionHistory()
			a.ShowSettings = false
			a.openThreadInPane(a.focusedPane(), th.ID)
			a.Sync()
			return true
		}
	}
	return false
}

func (a *App) importSessionHistory(picker *sessionHistoryPicker, session agent.HistorySession) {
	if picker.busy || a.openHistoryThread(picker.provider, session.ID) {
		return
	}
	picker.busy, picker.err = true, nil
	a.markOverlays()
	go func() {
		history, err := picker.source.LoadSession(picker.ctx, agent.Provider(picker.provider), picker.bin, picker.workspace.cwd, session.ID)
		a.runOnUI(func() {
			if a.sessionHistory != picker {
				return
			}
			picker.busy, picker.err = false, err
			if err != nil {
				a.markOverlays()
				return
			}
			if a.openHistoryThread(picker.provider, session.ID) {
				return
			}
			ws := picker.workspace
			th := &Thread{
				ID: a.nextID("th"), Title: a.historySessionTitle(session), RepoID: ws.repoID,
				WorktreePath: ws.cwd, Workspace: ws.mode, Branch: ws.branch, BaseBranch: ws.baseBranch,
				Provider: picker.provider, SessionID: session.ID, Status: StatusReady, Mode: agent.ModeAsk,
				ModelLabel: providerDisplayName(picker.provider),
			}
			for _, message := range history {
				th.Messages = append(th.Messages, &Message{ID: a.nextID("msg"), IsUser: message.IsUser, Text: message.Text})
			}
			a.Threads = append([]*Thread{th}, a.Threads...)
			a.openHistoryThread(picker.provider, session.ID)
			a.savePreferences()
		})
	}()
}

func (a *App) historySessionTitle(session agent.HistorySession) string {
	if title := strings.TrimSpace(session.Title); title != "" {
		return title
	}
	return a.t("tab.newChat")
}

func (a *App) renderSessionHistory(pal components.Palette) {
	open := a.sig.sessionHistoryOpen
	ui.Effect(func() {
		if !open.Get() {
			a.closeSessionHistory()
		}
	})
	components.Modal(pal, open, 504, "", func() {
		ui.Dynamic(func() {
			a.sig.overlayRev.Get()
			picker := a.sessionHistory
			if picker == nil {
				return
			}
			ui.Text(a.tf("history.import", map[string]any{"agent": providerDisplayName(picker.provider)})).
				Style(s.FontSize(15), s.FontWeight(components.WeightMedium), s.LetterSpacing(components.TrackingHeading), s.TextColor(pal.Text))
			ui.Text(picker.workspace.cwd).Style(s.FontSize(11), s.Font(pal.EffectiveMonoFont()), s.TextColor(pal.TextMuted), s.SingleLine(true), s.MinWidth(0))
			if len(picker.sessions) > 0 {
				ui.ScrollView().Key("agent-history-list").Style(s.Width(s.Fill), s.MaxHeight(296)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						for _, session := range picker.sessions {
							date := ""
							if updated, err := time.Parse(time.RFC3339, session.UpdatedAt); err == nil {
								date = updated.Local().Format("2006-01-02")
							}
							components.MenuItem(pal, "history-session-"+session.ID, nil, a.historySessionTitle(session), date, nil).OnClick(func() {
								a.importSessionHistory(picker, session)
							})
						}
					})
				})
			}
			switch {
			case picker.busy:
				ui.Text(a.t("history.loading")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
			case errors.Is(picker.err, agent.ErrSessionListUnsupported):
				ui.Text(a.t("history.unsupported")).Style(s.FontSize(12), s.TextColor(pal.TextSecondary))
			case picker.err != nil:
				ui.Text(a.tf("history.error", map[string]any{"error": picker.err.Error()})).
					Style(s.FontSize(12), s.TextColor(pal.Danger), s.MaxLines(3))
			case len(picker.sessions) == 0 && picker.next == "":
				ui.Text(a.t("history.empty")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
			}
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
				if !picker.busy && picker.next != "" {
					components.SecondaryButton(pal, a.t("history.more"), nil).OnClick(func() { a.fetchSessionHistory(picker) })
				}
				components.SecondaryButton(pal, a.t("rename.cancel"), nil).OnClick(a.closeSessionHistory)
			})
		})
	})
}
