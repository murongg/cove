package coveui

import (
	"context"
	"fmt"

	"strings"

	"cove/internal/components"
	"cove/internal/core"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func (r *remoteWorkspace) disabled() bool {
	r.status.Get()
	return !r.writable()
}

func (r *remoteWorkspace) unsupported(p components.Palette, key string, icon *ui.SVG) {
	components.IconButton(p, r.app.t(key), icon, false).Key("disabled-" + key).Disabled(true).Tooltip(r.app.t("hosts.unsupported"))
}

func (r *remoteWorkspace) render(p components.Palette) {
	a := r.app

	// Dependent fields belong to the selected host repository and provider.
	repo, provider := r.repo.Peek(), r.provider.Peek()
	ui.Effect(func() {
		if next := r.repo.Get(); next != repo {
			repo = next
			r.branch.Set("")
		}
		if next := r.provider.Get(); next != provider {
			provider = next
			r.model.Set("")
		}
	})
	a.renderResizableSidebarLayout(r.hidden, func() { a.renderSidebar(p) }, func() {
		ui.Dynamic(func() {
			r.layout.Get()
			if r.diff {
				ui.SplitPercent(a.sig.diffChatPct, func() { r.renderChats(p) }, func() { r.inspector(p) }).Reset(62).Style(s.Width(s.Fill), s.Height(s.Fill))
			} else {
				r.renderChats(p)
			}
		})
	})
}

func (r *remoteWorkspace) renderChats(p components.Palette) {
	a := r.app
	ui.Column().Key("remote-workspace").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Background)).Children(func() {
		r.tabBar(p)
		ui.Dynamic(func() {
			r.status.Get()
			if r.problem != "" {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(6, 16), s.Background(p.WarningBg)).Children(func() {
					ui.Text(r.problem).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(p.Text), s.SingleLine(true)).Tooltip(r.problem)
					if !r.online {
						components.GhostButton(p, a.t("chat.retryResponse"), icons.refresh, p.Text, false).OnClick(func() { a.switchHost(r.host) })
					} else {
						components.IconButton(p, a.t("menu.close"), icons.closeX, false).OnClick(func() { r.problem = ""; bumpSig(r.status) })
					}
				})
			}
		})

		if r.split {
			ui.SplitPercent(ui.NewSignal(float32(50)), func() { r.chat(p, r.active) }, func() { r.chat(p, r.second) }).Reset(50).Style(s.Width(s.Fill), s.Grow(1))
		} else {
			r.chat(p, r.active)
		}
	})
}

func (r *remoteWorkspace) tabBar(p components.Palette) {
	a := r.app
	bar := ui.Current().TitleBar()
	ui.Row().DragWindow().Style(s.Width(s.Fill), s.Height(func() s.Length { return s.Px(max(panelHeaderHeight, bar.Get().Height)) }), s.Align(s.End), s.Background(p.Stage), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.BorderSubtle), s.Gap(4), s.Padding(func() s.Edges {
		left, right := float32(8), float32(8)
		if r.hidden.Get() {
			left = workspaceTitleInset(bar.Get())
		}
		if !r.diff {
			right += bar.Get().Right
		}
		return s.Pad(4, right, 0, left)
	})).Children(func() {
		if r.hidden.Peek() {
			components.IconButton(p, a.t("tab.toggleSidebarLabel"), icons.panelLeft, false).Style(s.Margin(0, 0, 4, 0)).OnClick(a.ToggleSidebar)
			ui.Text(r.host.Name).Tooltip(r.host.URL).Style(s.Margin(0, 2, 10, 0), s.MaxWidth(110), s.TextColor(p.TextMuted), s.FontSize(11), s.SingleLine(true))
		}
		ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(3), s.Align(s.End), s.Height(s.Fill)).Children(func() {
				for _, id := range r.tabs {
					bg, border := s.Transparent, s.Transparent
					if id == r.active {
						bg, border = p.Background, p.Border
					}
					ui.Row().Key("remote-tab-"+id).Style(s.Height(32), s.Gap(4), s.Align(s.Center), s.Padding(0, 6, 0, 10), s.Radius(10, 10, 0, 0), s.Background(bg), s.BorderWidth(1, 1, 0, 1), s.BorderColor(border)).Children(func() {
						ui.ButtonBase().Key("open-"+id).Style(s.Padding(4, 0), s.Align(s.Center), s.Gap(6), s.MaxWidth(190)).OnClick(func() { r.selectTab(id) }).Children(func() {
							ui.Dynamic(func() {
								r.content.Get()
								for _, th := range r.snapshot.Threads {
									if th.ID == id {
										renderProviderIcon(Provider(th.Provider), 13, p)
										break
									}
								}
							})
							ui.Text(func() string {
								r.content.Get()
								for _, th := range r.snapshot.Threads {
									if th.ID == id {
										return th.Title
									}
								}
								return r.app.t("tab.newChat")
							}).Style(s.FontSize(12), s.TextColor(p.Text), s.SingleLine(true), s.MinWidth(0))
						})
						components.IconButton(p, r.app.t("menu.close"), icons.closeX, false).Key("close-"+id).Style(s.Width(20), s.Height(20)).OnClick(func() { r.closeTab(id) })
					})
				}
			})
		})
		ui.Row().Style(s.Gap(4), s.Margin(0, 0, 4, 0), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			components.IconButton(p, a.t("tab.newTabLabel"), icons.plus, false).OnClick(a.NewTab)
			components.IconButton(p, a.t("tab.splitChatLabel"), icons.split, r.split).Disabled(func() bool { r.content.Get(); return !r.split && len(r.snapshot.Threads) < 2 && r.active != "" }).OnClick(a.ToggleSplit)
			a.renderAppearanceButtons(p)
			ui.Dynamic(func() {
				r.changes.Get()
				label := a.t("diff.changes")
				if r.diff || len(r.files) > 0 {
					label = a.tf("tab.diffCount", map[string]any{"count": len(r.files)})
				}
				components.SecondaryButton(p, label, nil).Key("toggle-diff-btn").Disabled(r.active == "").OnClick(a.ToggleDiffPanel)
			})
		})
	})
}

func (r *remoteWorkspace) chat(p components.Palette, id string) {
	a := r.app
	pane := ui.Column().Key("remote-chat-"+id).Style(s.Width(s.Fill), s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Align(s.Center))
	size := pane.Size()
	compact := func() bool { return size.Get().Width < 480 }
	pane.Children(func() {
		if id == "" {
			r.newChat(p)
		} else {
			ui.Dynamic(func() {
				r.content.Get()
				if th := r.details[id]; th != nil {
					ui.Row().Style(s.Width(s.Fill), s.Padding(5, 12), s.Gap(6), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.BorderSubtle)).Children(func() {
						branch := th.Branch
						if branch == "" {
							branch = th.RepoName
						}
						if branch == "" {
							branch = a.t("blank.modeQuickChat")
						}
						ui.Row().Tooltip(th.WorktreePath).Style(s.Gap(5), s.Align(s.Center), s.Shrink(1), s.MinWidth(0), s.Padding(3, 8), s.Radius(components.RadiusPill), s.Background(p.SurfaceMuted)).Children(func() {
							ui.Icon(icons.branch).Style(s.FontSize(12), s.TextColor(p.TextMuted))
							ui.Text(branch).Style(s.MinWidth(0), s.SingleLine(true), s.Font(p.EffectiveMonoFont()), s.FontSize(11), s.TextColor(p.TextSecondary))
						})
						ui.Box().Style(s.Grow(1))
						if !compact() {
							components.GhostButton(p, a.t("handoff.open"), icons.arrowRight, p.TextSecondary, false).Disabled(true).Tooltip(a.t("hosts.unsupported"))
						} else {
							r.unsupported(p, "handoff.open", icons.arrowRight)
						}
						components.SegmentedWithDisabled(p, ui.NewSignal(0), false, 1, a.t("hosts.unsupported"), a.t("chat.modeChat"), a.t("chat.modeTUI"))
						if compact() {
							r.unsupported(p, "header.ide", icons.external)
						} else {
							components.GhostButton(p, a.t("header.ide"), icons.external, p.TextMuted, false).Disabled(true).Tooltip(a.t("hosts.unsupported"))
						}
						if th.Status == "running" || th.Status == "waiting" {
							components.SecondaryButton(p, a.t("chat.stop"), icons.stopSquare).Disabled(r.disabled).OnClick(func() {
								h := r.host
								r.write(func(ctx context.Context) error { return h.Cancel(ctx, id) }, nil)
							})
						}
					})
				}
			})
			list := ui.List(func() []core.Message {
				r.content.Get()
				if th := r.details[id]; th != nil {
					return th.Messages
				}
				return nil
			}, func(m core.Message) string { return m.ID }, func(m core.Message, _ ui.ListRow) {
				ui.Column().Key("remote-message-"+id+"-"+m.ID).Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.MaxWidth(720), s.Gap(10)).Children(func() {
						if m.Role == "user" {
							ui.Column().Style(s.Width(s.Fill), s.Align(s.End)).Children(func() {
								ui.Text(m.Text).Style(s.MaxWidth(s.Percent(92)), s.Background(p.SurfaceMuted), s.Radius(16), s.Padding(11, 15), s.TextColor(p.Text), s.FontSize(13))
							})
						} else {
							for i, tool := range m.Tools {
								ui.Text(tool.Label).Key(fmt.Sprintf("tool-%s-%d", m.ID, i)).Style(s.SingleLine(true), s.FontSize(12), s.TextColor(p.TextSecondary)).Tooltip(tool.Output)
							}
							// Remote Markdown must never resolve host paths with local file handlers.
							if m.Text != "" {
								markdown.View(m.Text, nil).Style(s.Width(s.Fill), s.FontWeight(components.WeightRegular))
							}
						}
						for _, q := range m.Questions {
							r.question(p, id, m.ID, q)
						}
					})
				})
			}).RowStyle(s.Width(s.Fill)).EstimatedRowHeight(110).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(20, 22), s.Gap(18))
			list.FollowEnd().Key("remote-history-" + id)
			ui.Dynamic(func() {
				r.content.Get()
				if th := r.details[id]; th != nil {
					r.pending(p, th)
				}
			})
		}
		r.composer(p, id, compact)
	})
}

func (r *remoteWorkspace) question(p components.Palette, id, message string, q core.Questionnaire) {
	if len(q.Items) == 0 {
		return
	}
	key := id + "-" + message + "-" + q.ID
	card := r.questions[key]
	if card == nil {
		card = newQuestionCardState(q.Items, true)
		card.ReplyAsMessage = q.Async
		r.questions[key] = card
	}
	answer := func(cancel bool) {
		in := core.AnswerQuestionInput{Cancel: cancel}
		if !cancel {
			in.Answers = card.questionAnswers()
		}
		if !in.Validate(q.Items, q.CanCancel || q.Async) {
			return
		}
		h := r.host
		r.write(func(ctx context.Context) error { return h.Answer(ctx, id, q.ID, in) }, func() { delete(r.questions, key) })
	}
	actions := questionActions{focus: func() {}, submit: func() { answer(false) }}
	if q.CanCancel || q.Async {
		actions.cancel = func() { answer(true) }
	}
	ui.Column().Key("remote-question-" + key).Disabled(r.disabled).Style(s.Width(s.Fill)).Children(func() {
		r.app.questionForm(p, "remote-"+id, key, nil, card, true, actions)
	})
}

func (r *remoteWorkspace) pending(p components.Palette, th *core.Thread) {
	a, h, id := r.app, r.host, th.ID
	var approvals []core.Approval
	for _, ap := range r.snapshot.Approvals {
		if ap.ThreadID == id && ap.Decision == "" {
			approvals = append(approvals, ap)
		}
	}
	if len(approvals)+len(th.QueuedMessages) == 0 {
		return
	}
	ui.ScrollView().Key("remote-pending-"+id).Style(s.Width(s.Fill), s.MaxWidth(740), s.MaxHeight(185), s.Padding(6, 16), s.Gap(6)).Children(func() {
		for _, ap := range approvals {
			components.Card(p).Key("approval-"+ap.ID).Style(s.Width(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
				ui.Text(ap.ToolName).Style(s.FontSize(13), s.TextColor(p.Warning))
				ui.Text(ap.Command).Style(s.Width(s.Fill), s.Font(p.EffectiveMonoFont()), s.FontSize(12), s.TextColor(p.Text))
				ui.Row().Style(s.Gap(6)).Children(func() {
					for _, d := range []struct{ label, value string }{{"chat.deny", "denied"}, {"chat.alwaysAllow", "always_allowed"}, {"chat.approve", "approved"}} {
						components.SecondaryButton(p, a.t(d.label), nil).Key(ap.ID + d.value).Disabled(r.disabled).OnClick(func() { r.write(func(ctx context.Context) error { return h.Decide(ctx, ap.ID, d.value) }, nil) })
					}
				})
			})
		}
		for _, m := range th.QueuedMessages {
			ui.Row().Key("queue-"+m.ID).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
				ui.Text(m.Text).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.SingleLine(true), s.TextColor(p.TextSecondary))
				for _, action := range []struct {
					name, label string
					icon        *ui.SVG
				}{{"promote", "chat.queuePromote", icons.arrowUp}, {"send", "chat.queueSendNow", icons.send}, {"remove", "chat.queueRemove", icons.closeX}} {
					label := a.t(action.label)
					tip := label
					if !th.CanManageQueue {
						tip = a.t("hosts.unsupported")
					}
					components.IconButton(p, label, action.icon, false).Key(m.ID + action.name).Tooltip(tip).Disabled(func() bool { return !th.CanManageQueue || r.disabled() }).OnClick(func() {
						if th.CanManageQueue {
							r.write(func(ctx context.Context) error { return h.Queue(ctx, id, m.ID, action.name) }, nil)
						}
					})
				}
			})
		}
	})
}

func (r *remoteWorkspace) composer(p components.Palette, id string, compact func() bool) {
	a := r.app
	draft := r.draft(id)
	ui.Column().Style(s.Width(s.Fill), s.MaxWidth(760), s.Padding(8, 16, 18, 16), s.NoShrink(true)).Children(func() {
		components.ComposerSurface(p).Children(func() {
			var area *ui.TextAreaElement
			area = ui.TextAreaBase(draft).Placeholder(func() string {
				if id != "" {
					return a.t("chat.composerPlaceholderQuick")
				}
				switch NewSessionMode(r.mode.Get()) {
				case NewSessionWorktree:
					return a.t("blank.placeholder")
				case NewSessionMainRepo:
					return a.t("chat.composerPlaceholderMainRepo")
				default:
					return a.t("blank.placeholderQuick")
				}
			}).Lines(2, 5).OnTextKey(func(k ui.TextKey) bool {
				if k.Key != ui.KeyEnter {
					return false
				}
				if k.Mods == ui.Cmd {
					start, end := area.TextSelection()
					area.ReplaceText(start, end, "\n")
				} else if k.Mods == 0 {
					r.send(id)
				} else {
					return false
				}
				return true
			})
			area.Key("remote-composer-"+id).Style(s.Width(s.Fill), s.FontSize(13), s.TextColor(p.Text))
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(5)).Children(func() {
				r.composerTools(p, id, compact)
				ui.Dynamic(func() {
					r.content.Get()
					title := a.t("chat.send")
					if id == "" {
						title = a.t("blank.startShort")
					} else if th := r.details[id]; th != nil && th.Status == "running" {
						title = a.t("chat.queue")
					}
					components.PrimaryButton(p, title, icons.send).Key("remote-send-" + id).Disabled(func() bool {
						if r.disabled() || strings.TrimSpace(draft.Get()) == "" {
							return true
						}
						if id != "" {
							return r.details[id] == nil
						}
						r.repo.Get()
						r.provider.Get()
						r.mode.Get()
						_, ok := r.creation()
						return !ok
					}).OnClick(func() { r.send(id) })
				})
			})
		})
	})
}

func (r *remoteWorkspace) composerTools(p components.Palette, id string, compact func() bool) {
	a := r.app
	hint := a.t("hosts.unsupported")
	// Keep Send reachable as the inspector or a second pane narrows the composer.
	ui.ScrollView().Scrollbars(false).Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.MinWidth(0), s.Grow(1), s.Height(30)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
			r.unsupported(p, "chat.attachFiles", icons.paperclip)
			r.unsupported(p, "goal.mode", icons.goal)
			ui.Show(compact, func() {
				r.unsupported(p, "chat.terminal", icons.terminal)
			}, func() {
				components.GhostButton(p, a.t("chat.terminal"), icons.terminal, p.TextMuted, false).Disabled(true).Tooltip(hint)
			})
			if id == "" {
				return
			}
			ui.Dynamic(func() {
				r.content.Get()
				th := r.details[id]
				if th == nil {
					return
				}
				provider := Provider(th.Provider)
				label := th.Model
				if label == "" {
					label = th.Provider
				}
				brandGhostButton(p, label+" ▾", provider, false).Disabled(true).Style(s.Disabled(s.Opacity(0.45))).Tooltip(hint)
				modeLabel, _ := a.composerMode(provider, th.PermissionMode, "", "")
				for _, choice := range th.Permissions {
					if choice.ID == th.PermissionMode {
						modeLabel = choice.Label
						break
					}
				}
				components.GhostButton(p, modeLabel+" ▾", icons.shield, p.TextMuted, false).Disabled(true).Tooltip(hint)
				components.GhostButton(p, "@git-diff", nil, p.TextMuted, false).Disabled(true).Tooltip(hint)
			})
		})
	})
}

func (r *remoteWorkspace) newChat(p components.Palette) {
	a := r.app
	ui.ScrollView().Key("remote-new").Style(s.Grow(1), s.Width(s.Fill), s.MaxWidth(610), s.Padding(24), s.Gap(14)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(28, 0, 6, 0), s.Gap(16)).Children(func() {
			ui.Dynamic(func() {
				icon, title := icons.chatIcon, "blank.title"
				switch NewSessionMode(r.mode.Get()) {
				case NewSessionMainRepo:
					icon, title = icons.folder, "blank.titleMainRepo"
				case NewSessionQuick:
					title = "blank.titleQuickChat"
				}
				renderNewChatHeading(p, icon, a.t(title), a.tf("hosts.runOn", map[string]any{"name": r.host.Name}))
			})
			ui.ScrollView().Scrollbars(false).Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.MaxWidth(s.Percent(100))).Children(func() {
				components.SegmentedWithDisabled(p, r.mode, false, int(NewSessionExistingWorktree), a.t("hosts.unsupported"), a.t("blank.modeNewWorktree"), a.t("blank.modeExistingWorktree"), a.t("blank.modeMainRepo"), a.t("blank.modeQuickChat"))
			})
		})
		ui.Dynamic(func() {
			r.catalog.Get()
			if NewSessionMode(r.mode.Get()) != NewSessionQuick {
				var names []string
				for _, repo := range r.snapshot.Repos {
					names = append(names, repoLabel(repo))
				}
				ui.Text(a.t("picker.selectRepo")).Style(s.FontSize(12), s.TextColor(p.TextSecondary))
				ui.Select(r.repo, names).Key("remote-repo").Disabled(len(names) == 0).Style(s.Width(s.Fill))
				if r.mode.Get() == 0 {
					for _, repo := range r.snapshot.Repos {
						if repoLabel(repo) == r.repo.Get() {
							if repo.NonGit {
								ui.Text(a.t("hosts.unsupported")).Style(s.TextColor(p.TextMuted), s.FontSize(12))
							} else {
								hint := a.t("picker.selectBranch")
								if repo.BaseBranch != "" {
									hint += " · " + repo.BaseBranch
								}
								components.TextField(p, "remote-base", r.branch, hint)
							}
						}
					}
				}
			}
			var providers, models []string
			for _, agent := range r.snapshot.Agents {
				if !agent.Enabled || !agent.Installed {
					continue
				}
				providers = append(providers, agent.ID)
				if agent.ID == r.provider.Get() {
					for _, m := range agent.Models {
						if m.ID != "" {
							models = append(models, m.ID)
						}
					}
				}
			}
			ui.Text(a.t("newWorktree.agentLabel")).Style(s.FontSize(12), s.TextColor(p.TextSecondary))
			if len(providers) == 0 {
				ui.Text(a.t("hosts.noAgent")).Style(s.FontSize(12), s.TextColor(p.TextMuted))
				return
			}
			ui.Select(r.provider, providers).Key("remote-agent").Style(s.Width(s.Fill))
			if len(models) > 0 {
				ui.Text(a.t("model.pickerTitle")).Style(s.FontSize(12), s.TextColor(p.TextSecondary))
				ui.Combobox(r.model, models).Placeholder(a.t("newWorktree.effortDefault")).Key("remote-model").Style(s.Width(s.Fill))
			}
		})
	})
}

func (r *remoteWorkspace) repoDialog(p components.Palette, open *ui.Signal[bool]) {
	a, h := r.app, r.host
	path := ui.NewSignal("")
	components.Modal(p, open, 460, a.t("blank.addRepoCTA"), func() {
		ui.Text(h.Name).Style(s.TextColor(p.TextSecondary), s.FontSize(12), s.SingleLine(true))
		submit := func() {
			dir := strings.TrimSpace(path.Peek())
			if dir == "" {
				return
			}
			var repo core.Repo
			r.write(func(ctx context.Context) error {
				var err error
				repo, err = h.RegisterRepo(ctx, dir)
				return err
			}, func() {
				open.Set(false)
				r.startInRepo(repo)
			})
		}
		components.TextField(p, "remote-repo-path", path, a.t("hosts.path")).OnSubmit(submit)
		ui.Dynamic(func() {
			r.status.Get()
			if r.problem != "" {
				ui.Text(r.problem).Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(p.Danger))
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			components.SecondaryButton(p, a.t("rename.cancel"), nil).OnClick(func() { open.Set(false) })
			components.PrimaryButton(p, a.t("blank.addRepoCTA"), nil).Disabled(func() bool { return r.disabled() || strings.TrimSpace(path.Get()) == "" }).OnClick(submit)
		})
	})
}

func (r *remoteWorkspace) startInRepo(repo core.Repo) {
	r.repo.Set(repoLabel(repo))
	if repo.NonGit {
		r.mode.Set(int(NewSessionMainRepo))
	} else {
		r.mode.Set(int(NewSessionWorktree))
	}
	r.selectTab("")
}
