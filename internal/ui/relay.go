package coveui

import (
	"context"
	"maps"
	"slices"
	"strings"

	"cove/internal/components"
	"cove/internal/core"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type relayTarget struct {
	id, label, hostURL string
	local              *Thread
	remote             *remoteWorkspace
	connection         context.Context
}

type relayForm struct {
	targets       []*relayTarget
	selected      *ui.Signal[*relayTarget]
	text, problem *ui.Signal[string]
	sending       *ui.Signal[bool]
}

func (a *App) relayButton(p components.Palette, key string, tab *ChatTab, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	label := a.t("relay.open")
	components.IconButton(p, label, icons.arrowRight, false).Key("relay-" + key).Tooltip(label).OnClick(func() {
		f := &relayForm{selected: ui.NewSignal[*relayTarget](nil), text: ui.NewSignal(text), problem: ui.NewSignal(""), sending: ui.NewSignal(false)}
		for _, th := range a.Threads {
			if th.IsDemo || (tab.HostURL == "" && tab.ThreadID == th.ID) {
				continue
			}
			title, _ := sessionDisplayLabel(th, th.shortBranch())
			f.targets = append(f.targets, &relayTarget{id: th.ID, label: a.t("hosts.local") + " · " + title, local: th})
		}
		for _, url := range slices.Sorted(maps.Keys(a.hosts.sessions)) {
			r := a.remoteSession(url)
			if r == nil || !r.online || r.ctx == nil || r.ctx.Err() != nil {
				continue
			}
			for _, th := range r.snapshot.Threads {
				if th.ID == "" || (tab.HostURL == url && tab.ThreadID == th.ID) {
					continue
				}
				title := th.Title
				if th.CustomTitle != "" {
					title = th.CustomTitle
				}
				f.targets = append(f.targets, &relayTarget{id: th.ID, label: r.hostLabel() + " · " + title, hostURL: url, remote: r, connection: r.ctx})
			}
		}
		a.relay = f
		a.relayOpen.Set(true)
	})
}

func (a *App) renderRelayDialog(p components.Palette) {
	if a.relayOpen == nil {
		a.relayOpen = ui.NewSignal(false)
	}
	ui.Watch(a.relayOpen.Get, func(open, prev bool) {
		if prev && !open {
			a.relay = nil
		}
	})
	components.Modal(p, a.relayOpen, 520, a.t("relay.open"), func() {
		f := a.relay
		if f == nil {
			return
		}
		if len(f.targets) == 0 {
			ui.Text(a.t("relay.empty")).Style(s.FontSize(13), s.TextColor(p.TextSecondary))
		} else {
			ui.ScrollView().Key("relay-targets").Style(s.Width(s.Fill), s.MaxHeight(132), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					for _, target := range f.targets {
						ui.ButtonBase().Key("relay-to-"+target.hostURL+"#"+target.id).Label(target.label).Style(
							s.Width(s.Fill), s.Align(s.Center), s.Padding(7, 10), s.Gap(8), s.Radius(8), s.Cursor(s.CursorPointer),
							s.Background(func() s.Color {
								if f.selected.Get() == target {
									return p.SurfaceActive
								}
								return s.Transparent
							}),
							s.Hover(s.Background(p.SurfaceHover)),
						).Disabled(f.sending).OnClick(func() { f.selected.Set(target); f.problem.Set("") }).Children(func() {
							ui.Text(target.label).Style(s.MinWidth(0), s.Grow(1), s.FontSize(13), s.TextColor(p.Text), s.SingleLine(true))
							ui.Show(func() bool { return f.selected.Get() == target }, func() { ui.Icon(icons.check).Style(s.FontSize(14), s.TextColor(p.Text)) })
						})
					}
				})
			})
			ui.Text(func() string {
				if dst := f.selected.Get(); dst != nil {
					return dst.label + " · " + dst.hostURL + "#" + dst.id
				}
				return a.t("relay.choose")
			}).Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(p.TextSecondary))
			components.TextArea(p, "relay-preview", f.text, a.t("relay.message")).Lines(4, 6).ReadOnly(f.sending).Label(a.t("relay.message")).Style(s.Width(s.Fill))
			ui.Show(func() bool { return f.problem.Get() != "" }, func() {
				ui.Text(f.problem).Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(p.Danger))
			})
		}
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(8)).Children(func() {
			components.SecondaryButton(p, a.t("common.cancel"), nil).Key("relay-cancel").Disabled(f.sending).OnClick(func() { a.relayOpen.Set(false) })
			components.PrimaryButton(p, a.t("relay.send"), icons.send).Key("relay-submit").Disabled(func() bool {
				return f.sending.Get() || f.selected.Get() == nil || strings.TrimSpace(f.text.Get()) == ""
			}).OnClick(func() { a.sendRelay(f) })
		})
	})
}

func (th *Thread) blocksExternalPrompt() bool {
	// A new chat turn would close an active or starting agent terminal.
	return th.WorktreeCreating || th.Status == StatusWaiting || th.AgentTerm != nil || th.cancelTUIStart != nil
}

func (a *App) sendRelay(f *relayForm) {
	dst, text := f.selected.Peek(), strings.TrimSpace(f.text.Peek())
	if dst == nil || text == "" || f.sending.Peek() || a.relay != f {
		return
	}
	f.problem.Set("")
	done := func() {
		if a.relay == f {
			a.relayOpen.Set(false)
		}
		a.toast(a.tf("toast.sent", map[string]any{"model": dst.label}))
	}
	// Never inherit the source's permission mode, draft, files or control lease.
	if r := dst.remote; r != nil {
		if a.remoteSession(dst.hostURL) != r || dst.connection != r.ctx || !r.writable() || !slices.ContainsFunc(r.snapshot.Threads, func(th core.Thread) bool { return th.ID == dst.id }) {
			f.problem.Set(a.t("relay.unavailable"))
			return
		}
		h := r.host
		f.sending.Set(true)
		r.write(func(ctx context.Context) error {
			err := h.SendSoft(ctx, dst.id, core.SendMessageInput{Text: text}, false)
			if err != nil {
				a.postOnUI(func() {
					if a.relay == f {
						f.sending.Set(false)
						f.problem.Set(a.tf("relay.failed", map[string]any{"err": err.Error()}))
					}
				})
			}
			return err
		}, done)
		return
	}
	th := dst.local
	send := func() {
		if a.relay != f || f.selected.Peek() != dst || strings.TrimSpace(f.text.Peek()) != text {
			return
		}
		switch {
		case a.threadByID(dst.id) != th || th.IsDemo || a.isRemovingWorktree(th) || th.blocksExternalPrompt():
			f.problem.Set(a.t("relay.unavailable"))
		case th.worktreeMissing:
			f.problem.Set(a.t("chat.worktreeMissing"))
		default:
			if _, ok := a.isCLIInstalled(th.Provider); !ok {
				f.problem.Set(a.agentUnavailableLabel(th.Provider))
				return
			}
			if !a.sendOrQueuePrompt(nil, th, text, nil, nil) {
				f.problem.Set(a.t("relay.unavailable"))
				return
			}
			a.Sync()
			done()
		}
	}
	if th.ImportedDir != nil {
		a.checkHistoryDir(th, send)
		return
	}
	send()
}
