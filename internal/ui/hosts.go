package coveui

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"cove/internal/components"
	"cove/internal/remote"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type hostPicker struct {
	current                *ui.Signal[*remoteWorkspace]
	sessions               map[string]*remoteWorkspace
	open, pairing          *ui.Signal[bool]
	address, code, problem *ui.Signal[string]
	saved                  []remote.Host
	path                   string
	cancel                 context.CancelFunc
	revision               *ui.Signal[int]
}

func newHostPicker() hostPicker {
	return hostPicker{current: ui.NewSignal[*remoteWorkspace](nil), sessions: map[string]*remoteWorkspace{}, open: ui.NewSignal(false), pairing: ui.NewSignal(false), address: ui.NewSignal(""), code: ui.NewSignal(""), problem: ui.NewSignal(""), revision: ui.NewSignal(0)}
}

func (a *App) loadHosts() {
	if a.PrefsPath == "" {
		return
	}
	p := &a.hosts
	p.path = filepath.Join(filepath.Dir(a.PrefsPath), "remote-hosts.json")
	list, err := remote.LoadHosts(p.path)
	if err != nil {
		p.problem.Set(err.Error())
		return
	}
	p.saved = list
}

func (a *App) saveHosts(list []remote.Host) {
	p := &a.hosts
	p.saved = list
	bumpSig(p.revision)
	path := p.path
	a.enqueuePersist(func() {
		if err := remote.SaveHosts(path, list); err != nil {
			a.postOnUI(func() { p.problem.Set(err.Error()); a.toast(err.Error()) })
		}
	})
}

func (a *App) pairHost() {
	p := &a.hosts
	addr, code := strings.TrimSpace(p.address.Peek()), strings.TrimSpace(p.code.Peek())
	if p.pairing.Peek() || addr == "" || code == "" {
		return
	}
	p.pairing.Set(true)
	p.problem.Set("")
	known := slices.Clone(p.saved)
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	go func() {
		h, err := remote.PairHost(ctx, addr, code, remote.DefaultHostname(), known...)
		a.postOnUI(func() {
			defer cancel()
			if ctx.Err() != nil {
				return
			}
			p.cancel = nil
			p.pairing.Set(false)
			if err != nil {
				if errors.Is(err, remote.ErrUnauthorized) {
					p.problem.Set(a.t("hosts.invalid"))
				} else {
					p.problem.Set(err.Error())
				}
				return
			}
			p.code.Set("")
			p.address.Set("")
			known = slices.DeleteFunc(known, func(item remote.Host) bool { return item.URL == h.URL })
			a.saveHosts(append(known, h))
			if p.open.Peek() {
				a.switchHost(h)
			}
		})
	}()
}

func (a *App) hostButton(pal components.Palette) {
	label := a.t("hosts.title")
	components.IconButton(pal, label, icons.globe, a.remoteWorkspace() != nil).Key("host-switcher").Tooltip(label).OnClick(func() {
		a.closeTransientMenus()
		a.hosts.open.Set(true)
	})
}

func (a *App) renderHosts(pal components.Palette) {
	p := &a.hosts
	components.Modal(pal, p.open, 470, a.t("hosts.title"), func() {
		ui.Dynamic(func() {
			p.revision.Get()
			current := p.current.Get()
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(210), s.Gap(4)).Children(func() {
				components.GhostButton(pal, a.t("hosts.local"), icons.logoMono, pal.Text, current == nil).Key("host-local").Disabled(p.pairing).OnClick(func() { a.switchHost(remote.Host{}) })
				for _, h := range p.saved {
					active := current != nil && current.host.URL == h.URL
					ui.Row().Key("host-"+h.URL).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
						ui.ButtonBase().Label(h.Name).Disabled(p.pairing).Style(s.Grow(1), s.MinWidth(0), s.Padding(7, 10), s.Radius(8), s.Hover(s.Background(pal.SurfaceHover))).OnClick(func() { a.switchHost(h) }).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
								ui.Text(h.Name).Style(s.FontSize(13), s.TextColor(pal.Text), s.SingleLine(true))
								ui.Text(h.URL).Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.SingleLine(true))
							})
							if active {
								ui.Icon(icons.check).Style(s.FontSize(13), s.TextColor(pal.Text))
							}
						})
						label := a.t("hosts.forget")
						components.IconButton(pal, label, icons.trash, false).Tooltip(label).Disabled(p.pairing).OnClick(func() {
							if active {
								a.switchHost(remote.Host{})
							}
							delete(p.sessions, h.URL)
							a.saveHosts(slices.DeleteFunc(slices.Clone(p.saved), func(item remote.Host) bool { return item.URL == h.URL }))
						})
					})
				}
			})
		})
		components.Divider(pal)
		ui.Text(a.t("hosts.hint")).Style(s.FontSize(12), s.TextColor(pal.TextSecondary), s.Width(s.Fill))
		components.TextField(pal, "host-address", p.address, a.t("settings.remote.customURLPlaceholder")).Disabled(p.pairing)
		components.TextField(pal, "host-code", p.code, a.t("hosts.code")).OnSubmit(a.pairHost).Disabled(p.pairing)
		ui.Show(func() bool { return p.problem.Get() != "" }, func() { ui.Text(p.problem).Style(s.Width(s.Fill), s.TextColor(pal.Danger), s.FontSize(12)) })
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			components.GhostButton(pal, a.t("menu.close"), nil, pal.TextSecondary, false).OnClick(func() { p.open.Set(false) })
			components.PrimaryButton(pal, a.t("hosts.pair"), icons.globe).Disabled(func() bool {
				return p.pairing.Get() || strings.TrimSpace(p.address.Get()) == "" || strings.TrimSpace(p.code.Get()) == ""
			}).OnClick(a.pairHost)
		})
	})
}
