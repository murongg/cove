package coveui

import (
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

// renderSidebarHostSwitcher renders a compact monochrome pill strip at the top
// of the sidebar so users can browse This Computer or any paired remote host
// while keeping cross-host tabs open in the unified pane layout.
func (a *App) renderSidebarHostSwitcher(pal components.Palette) {
	ui.Dynamic(func() {
		a.hosts.revision.Get()
		cur := a.hosts.current.Get()
		if len(a.hosts.saved) == 0 && cur == nil {
			return
		}
		ui.ScrollView().Key("sidebar-host-switcher").Scrollbars(false).Style(
			s.Direction(s.Horizontal), s.Overflow(s.ScrollX),
			s.Width(s.Fill), s.Padding(6, 8, 2, 8), s.NoShrink(true),
		).Children(func() {
			ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
				renderPill := func(key, label, tip string, active, isRemote, online bool, onClick func()) {
					bg, fg, border := pal.SurfaceMuted, pal.TextSecondary, s.Transparent
					if active {
						bg, fg, border = pal.Surface, pal.Text, pal.Border
					}
					ui.ButtonBase().Key(key).Label(label).Tooltip(tip).Style(
						s.Padding(4, 9), s.Radius(components.RadiusPill),
						s.Background(bg), s.BorderWidth(1), s.BorderColor(border),
						s.Align(s.Center), s.Gap(5), s.NoShrink(true),
						s.Hover(s.Background(pal.SurfaceHover)),
					).OnClick(onClick).Children(func() {
						if isRemote {
							dot := pal.TextMuted
							if online {
								dot = pal.Success
							}
							ui.Box().Style(s.Width(6), s.Height(6), s.Radius(components.RadiusPill), s.Background(dot), s.NoShrink(true))
						} else {
							ui.Icon(icons.logoMono).Style(s.FontSize(11), s.TextColor(fg))
						}
						ui.Text(label).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(fg), s.SingleLine(true), s.MaxWidth(100))
					})
				}
				renderPill("host-sw-local", a.t("hosts.local"), a.t("hosts.local"), cur == nil, false, true, func() {
					a.switchHost(remote.Host{})
				})
				for _, saved := range a.hosts.saved {
					h := saved
					rw := a.hosts.sessions[h.URL]
					online := false
					if rw != nil {
						rw.status.Get()
						online = rw.online
					}
					renderPill("host-sw-"+h.URL, h.Name, h.URL, cur != nil && cur.host.URL == h.URL, true, online, func() {
						a.switchHost(h)
					})
				}
			})
		})
	})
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
	ctx := a.lifecycleContext()
	go func() {
		h, err := remote.PairHost(ctx, addr, code, remote.DefaultHostname(), known...)
		a.postOnUI(func() {
			if ctx.Err() != nil {
				return
			}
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
			// The dialog can close while pairing. Merge into the latest list so
			// concurrent renames and removals survive this response.
			known = slices.DeleteFunc(slices.Clone(p.saved), func(item remote.Host) bool { return item.URL == h.URL })
			a.saveHosts(append(known, h))
			if p.open.Peek() {
				a.switchHost(h)
			}
		})
	}()
}

// Device settings belong to this client, including while viewing a remote host.
func (a *App) renderHostSettings(pal components.Palette) {
	p := &a.hosts
	components.SettingRow(pal, a.t("hosts.title"), a.t("hosts.description"), func() {
		components.SecondaryButton(pal, a.t("hosts.add"), icons.plus).Key("add-host").Disabled(p.pairing).OnClick(func() {
			p.problem.Set("")
			p.code.Set("")
			p.open.Set(true)
		})
	})
	ui.Dynamic(func() {
		p.revision.Get()
		current := p.current.Get()
		if len(p.saved) == 0 && current == nil {
			return
		}
		components.Inset(pal).Style(s.Width(s.Fill), s.Padding(4, 12), s.Gap(0)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Width(s.Fill), s.Padding(8, 0), s.Gap(9)).Children(func() {
				ui.Icon(icons.logoMono).Style(s.FontSize(16), s.TextColor(pal.TextSecondary))
				ui.Text(a.t("hosts.local")).Style(s.Grow(1), s.FontSize(13), s.TextColor(pal.Text))
				if current == nil {
					components.Badge(pal.SurfaceActive, pal.TextSecondary, a.t("hosts.active"))
				} else {
					components.SecondaryButton(pal, a.t("hosts.return"), icons.arrowLeft).Key("host-local").Label(a.t("hosts.local")).OnClick(func() { a.switchHost(remote.Host{}) })
				}
			})
			for _, h := range p.saved {
				components.Divider(pal)
				a.renderHostRow(pal, h, current)
			}
		})
	})
}

func (a *App) renderHostRow(pal components.Palette, h remote.Host, current *remoteWorkspace) {
	p := &a.hosts
	active := current != nil && current.host.URL == h.URL
	rename, forget := ui.NewSignal(false), ui.NewSignal(false)
	name := ui.NewSignal(h.Name)
	ui.Row().Key("host-"+h.URL).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(8, 0)).Children(func() {
		connect := func() { a.switchHost(h) }
		ui.ButtonBase().Key("select").Label(h.Name).Tooltip(h.URL).Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(9), s.Radius(6), s.Hover(s.Background(pal.SurfaceHover))).OnClick(connect).Children(func() {
			ui.Icon(icons.globe).Style(s.FontSize(16), s.TextColor(pal.TextSecondary))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(h.Name).Style(s.FontSize(13), s.TextColor(pal.Text), s.SingleLine(true))
				ui.Text(h.URL).Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.SingleLine(true))
			})
		})
		if active {
			ui.Dynamic(func() {
				current.status.Get()
				if current.online {
					components.Badge(pal.SuccessBg, pal.Success, a.t("hosts.active"))
				} else {
					components.SecondaryButton(pal, a.t("chat.retryResponse"), icons.refresh).OnClick(connect)
				}
			})
		} else {
			components.SecondaryButton(pal, a.t("hosts.connect"), nil).Key("connect").OnClick(connect)
		}
		components.IconButton(pal, a.t("hosts.rename")+" "+h.Name, icons.edit, false).Key("rename").Tooltip(a.t("hosts.rename")).OnClick(func() { name.Set(h.Name); rename.Set(true) })
		components.IconButton(pal, a.t("hosts.forget")+" "+h.Name, icons.trash, false).Key("forget").Tooltip(a.t("hosts.forget")).OnClick(func() { forget.Set(true) })
		components.Modal(pal, rename, 400, a.t("hosts.rename"), func() {
			save := func() {
				v := strings.TrimSpace(name.Peek())
				if v == "" {
					return
				}
				list := slices.Clone(p.saved)
				for i := range list {
					if list[i].URL == h.URL {
						list[i].Name = v
					}
				}
				if session := p.sessions[h.URL]; session != nil {
					session.host.Name = v
				}
				rename.Set(false)
				a.saveHosts(list)
			}
			components.TextField(pal, "host-name", name, a.t("hosts.name")).OnSubmit(save).Label(a.t("hosts.name"))
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
				components.SecondaryButton(pal, a.t("rename.cancel"), nil).OnClick(func() { rename.Set(false) })
				components.PrimaryButton(pal, a.t("rename.save"), nil).Disabled(func() bool { return strings.TrimSpace(name.Get()) == "" }).OnClick(save)
			})
		})
		components.Modal(pal, forget, 400, a.t("hosts.forget")+" · "+h.Name, func() {
			ui.Text(h.URL).Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(pal.TextSecondary))
			ui.Text(a.t("hosts.forgetHint")).Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(pal.TextSecondary))
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
				components.SecondaryButton(pal, a.t("rename.cancel"), nil).OnClick(func() { forget.Set(false) })
				components.PrimaryButton(pal, a.t("hosts.forget"), icons.trash).OnClick(func() {
					forget.Set(false)
					if active {
						a.switchHost(remote.Host{})
					}
					delete(p.sessions, h.URL)
					a.markSidebar()
					a.saveHosts(slices.DeleteFunc(slices.Clone(p.saved), func(item remote.Host) bool { return item.URL == h.URL }))
				})
			})
		})
	})
}

func (a *App) renderHosts(pal components.Palette) {
	p := &a.hosts
	components.Modal(pal, p.open, 470, a.t("hosts.add"), func() {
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
