package coveui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"cove/internal/agent"
	"cove/internal/components"
	"cove/internal/core"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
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

// renderRemoteTabBody renders one remote thread (or new-chat canvas) inside a
// unified cross-host ChatPane with pane/tab-scoped keys.
func (r *remoteWorkspace) renderRemoteTabBody(p components.Palette, pane *ChatPane, tab *ChatTab) {
	a := r.app
	if tab == nil {
		return
	}
	id := tab.ThreadID
	keyPrefix := "rtab-" + pane.ID + "-" + tab.ID

	// Dependent fields belong to the selected host repository and provider.
	repo, provider := r.repo.Peek(), r.provider.Peek()
	ui.Effect(func() {
		if next := r.repo.Get(); next != repo {
			repo = next
			r.branch.Set("")
			r.selectedWorktree.Set("")
			for _, rp := range r.snapshot.Repos {
				if repoLabel(rp) == next {
					r.loadWorktrees(rp.ID)
					break
				}
			}
		}
		if next := r.provider.Get(); next != provider {
			provider = next
			r.model.Set("")
			r.effortSig().Set("")
			r.permModeSig().Set("")
		}
	})

	paneCol := ui.Column().Key(keyPrefix).Style(s.Width(s.Fill), s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Align(s.Center), s.Background(p.Background))
	size := paneCol.Size()
	// Memoize the compact breakpoint so 1px window resizes or initial 0->width layout
	// measurements do not rebuild composer buttons unless crossing the 480px threshold.
	compactMemo := ui.NewMemo(func() bool {
		w := size.Get().Width
		return w > 0 && w < 480
	})
	compact := compactMemo.Get

	paneCol.Children(func() {
		// Connection / error / multi-client soft-control conflict banner.
		ui.Dynamic(func() {
			r.status.Get()
			if r.conflict != nil && (r.conflictThreadID == "" || r.conflictThreadID == id) {
				ui.Row().Key(keyPrefix+"-conflict").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(6, 16), s.Background(p.WarningBg)).Children(func() {
					ui.Text(a.tf("remote.controlConflict", map[string]any{"name": r.conflict.Controller.DeviceName})).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(p.Text), s.SingleLine(true))
					components.PrimaryButton(p, a.t("remote.takeControlAndRetry"), nil).Key(keyPrefix + "-take-retry").OnClick(func() {
						r.takeThreadControl(id)
					})
					components.IconButton(p, a.t("menu.close"), icons.closeX, false).Key(keyPrefix + "-conflict-close").OnClick(func() {
						r.conflict = nil
						r.conflictRetry = nil
						r.problem = ""
						bumpSig(r.status)
					})
				})
				return
			}
			if r.problem != "" {
				ui.Row().Key(keyPrefix+"-problem").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(6, 16), s.Background(p.WarningBg)).Children(func() {
					ui.Text(r.problem).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(p.Text), s.SingleLine(true)).Tooltip(r.problem)
					if !r.online {
						components.GhostButton(p, a.t("chat.retryResponse"), icons.refresh, p.Text, false).OnClick(func() { a.ensureRemoteSession(r.host) })
					} else {
						components.IconButton(p, a.t("menu.close"), icons.closeX, false).OnClick(func() { r.problem = ""; bumpSig(r.status) })
					}
				})
			}
		})

		if id == "" {
			r.newChat(p, keyPrefix)
			r.composer(p, keyPrefix, tab, "", compact)
			return
		}

		// Subheader with branch pill, PR badge, multi-client controller presence, Chat/TUI switch, Stop.
		ui.Dynamic(func() {
			r.content.Get()
			r.status.Get()
			th := r.details[id]
			if th == nil {
				return
			}
			ui.Row().Key(keyPrefix+"-subhdr").Style(s.Width(s.Fill), s.Padding(5, 12), s.Gap(6), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.BorderSubtle)).Children(func() {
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
				if th.PRNumber != "" {
					components.GhostButton(p, th.PRNumber, icons.pullRequest, p.Link, false).Key(keyPrefix + "-pr-btn").OnClick(func() {
						tab.RemoteInspectorTab = 2
						a.ShowDiff = true
						a.sig.showDiff.Set(true)
						r.loadPR(id, false)
						a.markDiff()
					})
				}
				// Multi-client thread controller presence badge.
				if ctrl, ok := r.controllers[id]; ok && ctrl.DeviceID != "" && (!r.meLoaded || ctrl.DeviceID != r.me.ID) {
					components.Badge(p.WarningBg, p.Warning, a.tf("remote.controlledByBadge", map[string]any{"name": ctrl.DeviceName}))
					components.GhostButton(p, a.t("remote.takeControl"), nil, p.TextSecondary, false).Key(keyPrefix + "-ctrl-take").OnClick(func() {
						r.takeThreadControl(id)
					})
				}
				ui.Box().Style(s.Grow(1))
				components.IconButton(p, a.t("menu.pin"), icons.pin, th.Pinned).Key(keyPrefix + "-pin").Disabled(r.disabled).OnClick(func() {
					r.togglePinThread(id, !th.Pinned)
				})
				modeSig := tab.ensureViewModeSig()
				components.Segmented(p, modeSig, false, a.t("chat.modeChat"), a.t("chat.modeTUI"))
				ui.Effect(func() {
					vm := modeSig.Get()
					if vm != tab.ViewMode {
						wasTUI := tab.ViewMode == 1
						tab.ViewMode = vm
						if wasTUI && vm == 0 {
							r.refresh(true)
						}
						a.markTabs()
					}
				})
				if compact() {
					r.unsupported(p, "header.ide", icons.external)
				} else {
					components.GhostButton(p, a.t("header.ide"), icons.external, p.TextMuted, false).Disabled(true).Tooltip(a.t("hosts.unsupported"))
				}
				if th.Status == "running" || th.Status == "waiting" {
					components.SecondaryButton(p, a.t("chat.stop"), icons.stopSquare).Key(keyPrefix + "-stop").Disabled(r.disabled).OnClick(func() {
						h := r.host
						r.write(func(ctx context.Context) error { return h.Cancel(ctx, id) }, nil)
					})
				}
			})
		})

		if tab.ViewMode == 1 {
			r.renderAgentTUI(p, pane, tab)
			return
		}

		// Rich remote message transcript.
		list := ui.List(func() []core.Message {
			r.content.Get()
			if th := r.details[id]; th != nil {
				return th.Messages
			}
			return nil
		}, func(m core.Message) string { return m.ID }, func(m core.Message, _ ui.ListRow) {
			r.renderRemoteMessage(p, keyPrefix, tab, id, m)
		}).RowStyle(s.Width(s.Fill)).EstimatedRowHeight(110).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(20, 22), s.Gap(18))
		list.FollowEnd().Key(keyPrefix + "-history-" + id)

		ui.Dynamic(func() {
			r.content.Get()
			if th := r.details[id]; th != nil {
				r.pending(p, keyPrefix, th)
			}
		})

		// Slide-up Remote Terminal Tray.
		ui.Show(func() bool { return tab.ensureShowTraySig().Get() }, func() {
			r.renderTerminalTray(p, pane, tab)
		})

		r.composer(p, keyPrefix, tab, id, compact)
	})
}

func (r *remoteWorkspace) renderRemoteMessage(p components.Palette, keyPrefix string, tab *ChatTab, threadID string, m core.Message) {
	a := r.app
	msgKey := keyPrefix + "-msg-" + m.ID
	ui.Column().Key(msgKey).Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(720), s.Align(s.Start), s.Gap(10)).Children(func() {
			if m.Role == "user" {
				ui.Column().Style(s.Width(s.Fill), s.Align(s.End), s.Gap(6)).Children(func() {
					if m.AttachedSummary != "" {
						components.Badge(p.SurfaceMuted, p.TextSecondary, m.AttachedSummary)
					}
					if len(m.Images) > 0 {
						r.renderRemoteMessageImages(p, msgKey, threadID, m)
					}
					if strings.TrimSpace(m.Text) != "" {
						ui.Text(m.Text).Style(s.MaxWidth(s.Percent(92)), s.Background(p.SurfaceMuted), s.Radius(16), s.Padding(11, 15), s.TextColor(p.Text), s.FontSize(13))
					}
					r.renderRemoteFileCards(p, msgKey, threadID, m)
					a.relayButton(p, msgKey, tab, m.Text)
				})
				return
			}

			// Assistant reasoning disclosure (state stored on r.expanded so streaming never collapses it).
			if len(m.ReasoningSteps) > 0 {
				rKey := "reason:" + threadID + ":" + m.ID
				lbl := a.t("chat.thinking")
				if m.ReasoningDuration != "" {
					lbl = a.tf("chat.thoughtFor", map[string]any{"duration": m.ReasoningDuration})
				}
				components.GhostButton(p, lbl, icons.chevronR, p.TextMuted, false).Key(msgKey + "-reason-btn").OnClick(func() {
					r.expanded[rKey] = !r.expanded[rKey]
					bumpSig(r.expandedRev)
				})
				ui.Show(func() bool { r.expandedRev.Get(); return r.expanded[rKey] }, func() {
					ui.Column().Key(msgKey+"-reason-body").Style(
						s.Width(s.Fill), s.Padding(6, 12), s.Gap(4),
						s.BorderWidth(0, 0, 0, 2), s.BorderColor(p.Border),
					).Children(func() {
						for i, step := range m.ReasoningSteps {
							ui.Text(step).Key(fmt.Sprintf("%s-rs-%d", msgKey, i)).Style(s.FontSize(12), s.TextColor(p.TextSecondary))
						}
					})
				})
			}

			// Plan steps checklist.
			if len(m.PlanSteps) > 0 {
				components.Inset(p).Key(msgKey+"-plan").Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(5)).Children(func() {
					for i, st := range m.PlanSteps {
						tone := p.TextSecondary
						marker := "○"
						switch st.Status {
						case "done":
							tone = p.Success
							marker = "✓"
						case "in_progress":
							tone = p.Text
							marker = "◉"
						case "failed":
							tone = p.Danger
							marker = "×"
						}
						ui.Row().Key(fmt.Sprintf("%s-ps-%d", msgKey, i)).Style(s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Text(marker).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(11), s.TextColor(tone))
							ui.Text(st.Title).Style(s.FontSize(12), s.TextColor(tone))
						})
					}
				})
			}

			// Collapsible tool call group.
			if len(m.Tools) > 0 {
				components.Card(p).Key(msgKey+"-tools").Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(4)).Children(func() {
					for i, tool := range m.Tools {
						tl := tool
						tKey := fmt.Sprintf("tool:%s:%s:%d", threadID, m.ID, i)
						ui.Column().Key(fmt.Sprintf("%s-tool-%d", msgKey, i)).Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
							ui.ButtonBase().Label(tl.Label).Style(
								s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(4, 4), s.Radius(6),
								s.Hover(s.Background(p.SurfaceHover)),
							).OnClick(func() {
								if tl.Output != "" {
									r.expanded[tKey] = !r.expanded[tKey]
									bumpSig(r.expandedRev)
								}
							}).Children(func() {
								icon := icons.check
								tint := p.Success
								if tl.Failed {
									icon = icons.alertCircle
									tint = p.Danger
								} else if tl.IsRunning {
									icon = icons.wrench
									tint = p.TextMuted
								}
								ui.Icon(icon).Style(s.FontSize(12), s.TextColor(tint))
								ui.Text(tl.Label).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(12), s.TextColor(p.Text))
								if tl.DurationText != "" {
									ui.Text(tl.DurationText).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(11), s.TextColor(p.TextMuted))
								}
							})
							ui.Show(func() bool { r.expandedRev.Get(); return r.expanded[tKey] }, func() {
								components.Inset(p).Style(s.Width(s.Fill), s.Padding(8, 10)).Children(func() {
									ui.Text(tl.Output).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(11), s.TextColor(p.TextSecondary))
								})
							})
						})
					}
				})
			}

			// Assistant markdown body (resolves file links through the host's scoped download API).
			if m.Text != "" {
				markdown.View(m.Text, r.messageMarkdownOptions(threadID, m)).Style(s.Width(s.Fill), s.FontWeight(components.WeightRegular))
			}

			if !m.IsStreaming {
				a.relayButton(p, msgKey, tab, m.Text)
			}

			// Inline images returned by the agent.
			if len(m.Images) > 0 {
				r.renderRemoteMessageImages(p, msgKey, threadID, m)
			}

			// Downloadable document/attachment cards.
			r.renderRemoteFileCards(p, msgKey, threadID, m)

			// Per-turn changed files chips (clicking opens remote File Browser).
			if len(m.ChangedFiles) > 0 {
				ui.Row().Key(msgKey+"-changed").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
					for i, cf := range m.ChangedFiles {
						f := cf
						components.GhostButton(p, fmt.Sprintf("%s +%d −%d", f.Path, f.Added, f.Deleted), icons.fileDiff, p.TextSecondary, false).Key(fmt.Sprintf("%s-cf-%d", msgKey, i)).OnClick(func() {
							r.openFileInInspector(tab, f.Path)
						})
					}
				})
			}

			if m.IsStreaming {
				ui.Text(a.t("chat.thinking")).Style(s.FontSize(11), s.TextColor(p.TextMuted))
			}

			for _, q := range m.Questions {
				r.question(p, keyPrefix, threadID, m.ID, q)
			}
		})
	})
}

func (r *remoteWorkspace) renderRemoteMessageImages(p components.Palette, msgKey, threadID string, m core.Message) {
	ui.Dynamic(func() {
		r.imageRev.Get()
		ui.Row().Key(msgKey+"-imgs").Style(s.Wrap(true), s.Gap(8)).Children(func() {
			for _, im := range m.Images {
				src := r.fetchMessageImage(threadID, m.ID, im.ID)
				if src == nil {
					components.Badge(p.SurfaceMuted, p.TextMuted, firstNonEmpty(im.Alt, im.ID))
					continue
				}
				imgSrc := src
				ui.Image(func() ui.ImageSource { return imgSrc }).Key(msgKey+"-img-"+im.ID).Style(s.MaxWidth(260), s.MaxHeight(180), s.Radius(10))
			}
		})
	})
}

func (r *remoteWorkspace) question(p components.Palette, keyPrefix, id, message string, q core.Questionnaire) {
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
	ui.Column().Key(keyPrefix + "-question-" + key).Disabled(r.disabled).Style(s.Width(s.Fill)).Children(func() {
		r.app.questionForm(p, keyPrefix+"-"+id, key, nil, card, true, actions)
	})
}

func (r *remoteWorkspace) pending(p components.Palette, keyPrefix string, th *core.Thread) {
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
	ui.ScrollView().Key(keyPrefix+"-pending-"+id).Style(s.Width(s.Fill), s.MaxWidth(740), s.MaxHeight(185), s.Padding(6, 16), s.Gap(6)).Children(func() {
		for _, ap := range approvals {
			approval := ap
			components.Card(p).Key(keyPrefix+"-approval-"+approval.ID).Style(s.Width(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
				ui.Text(approval.ToolName).Style(s.FontSize(13), s.TextColor(p.Warning))
				ui.Text(approval.Command).Style(s.Width(s.Fill), s.Font(p.EffectiveMonoFont()), s.FontSize(12), s.TextColor(p.Text))
				ui.Row().Style(s.Gap(6)).Children(func() {
					for _, d := range []struct{ label, value string }{{"chat.deny", "denied"}, {"chat.alwaysAllow", "always_allowed"}, {"chat.approve", "approved"}} {
						dec := d
						components.SecondaryButton(p, a.t(dec.label), nil).Key(keyPrefix + approval.ID + dec.value).Disabled(r.disabled).OnClick(func() {
							r.write(func(ctx context.Context) error { return h.Decide(ctx, approval.ID, dec.value) }, nil)
						})
					}
				})
			})
		}
		for _, m := range th.QueuedMessages {
			qm := m
			ui.Row().Key(keyPrefix+"-queue-"+qm.ID).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
				ui.Text(qm.Text).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.SingleLine(true), s.TextColor(p.TextSecondary))
				for _, action := range []struct {
					name, label string
					icon        *ui.SVG
				}{{"promote", "chat.queuePromote", icons.arrowUp}, {"send", "chat.queueSendNow", icons.send}, {"remove", "chat.queueRemove", icons.closeX}} {
					act := action
					label := a.t(act.label)
					tip := label
					if !th.CanManageQueue {
						tip = a.t("hosts.unsupported")
					}
					components.IconButton(p, label, act.icon, false).Key(keyPrefix + qm.ID + act.name).Tooltip(tip).Disabled(func() bool { return !th.CanManageQueue || r.disabled() }).OnClick(func() {
						if th.CanManageQueue {
							r.write(func(ctx context.Context) error { return h.Queue(ctx, id, qm.ID, act.name) }, nil)
						}
					})
				}
			})
		}
	})
}

func (r *remoteWorkspace) composer(p components.Palette, keyPrefix string, tab *ChatTab, id string, compact func() bool) {
	a := r.app
	draft := r.draft(id)
	modelMenuOpen := ui.NewSignal(false)
	modeMenuOpen := ui.NewSignal(false)
	repoMenuOpen := ui.NewSignal(false)
	branchMenuOpen := ui.NewSignal(false)
	wtMenuOpen := ui.NewSignal(false)
	slashRev := ui.NewSignal(0)
	var area *ui.TextAreaElement

	ui.Column().Style(s.Width(s.Fill), s.MaxWidth(784), s.Padding(8, 22, 16, 22), s.NoShrink(true), s.Gap(6)).Children(func() {
		// Slash command autocomplete popup when typing "/" at cursor on an active remote thread.
		if id != "" {
			ui.Dynamic(func() {
				r.content.Get()
				_ = slashRev.Get()
				text := draft.Get()
				th := r.details[id]
				if th == nil || len(th.AvailableCommands) == 0 || !strings.Contains(text, "/") {
					return
				}
				caret := utf8.RuneCountInString(text)
				focusedArea := (*ui.TextAreaElement)(nil)
				if area != nil && area.Valid() && area.Focused() {
					if area.Composing() {
						return
					}
					selStart, selEnd := area.TextSelection()
					if selStart != selEnd {
						return
					}
					caret = min(selEnd, utf8.RuneCountInString(text))
					focusedArea = area
				}
				start, end, query, ok := activeSlashToken(text, caret)
				if !ok {
					return
				}
				needle := strings.ToLower(query)
				var matches []agent.SlashCommand
				for _, cmd := range th.AvailableCommands {
					if needle == "" || strings.Contains(strings.ToLower(cmd.Name), needle) || strings.Contains(strings.ToLower(cmd.Description), needle) {
						matches = append(matches, cmd)
					}
				}
				if len(matches) == 0 {
					return
				}
				components.Card(p).Key(keyPrefix+"-slash-menu").Style(s.Width(s.Fill), s.Padding(6), s.Gap(2)).Children(func() {
					for i, cmd := range matches {
						if i >= 6 {
							break
						}
						cmdOpt := cmd
						ui.ButtonBase().Key(fmt.Sprintf("%s-sc-%s", keyPrefix, cmdOpt.Name)).Label("/"+cmdOpt.Name).KeepFocus().Style(
							s.Width(s.Fill), s.Padding(5, 8), s.Radius(8), s.Gap(8), s.Align(s.Center),
							s.Hover(s.Background(p.SurfaceHover)),
						).OnClick(func() {
							replacement := slashTokenReplacement(text, end, cmdOpt.Name)
							if focusedArea != nil && focusedArea.Valid() {
								focusedArea.Focus()
								focusedArea.ReplaceText(start, end, replacement)
							} else {
								runes := []rune(text)
								draft.Set(string(runes[:start]) + replacement + string(runes[end:]))
							}
						}).Children(func() {
							ui.Text("/"+cmdOpt.Name).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(p.Text))
							if cmdOpt.Description != "" {
								ui.Text(cmdOpt.Description).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(11), s.TextColor(p.TextMuted))
							}
						})
					}
				})
			})
		}

		// Quoted refs & attachment chips.
		ui.Dynamic(func() {
			r.content.Get()
			refs := r.quoted[id]
			atts := r.attachments[id]
			if len(refs) == 0 && len(atts) == 0 {
				return
			}
			ui.Row().Key(keyPrefix+"-chips").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
				for _, ref := range refs {
					rf := ref
					components.RemovableChip(p, keyPrefix+"-q-"+rf, "@"+rf, icons.closeX).OnClick(func() { r.removeQuotedRef(id, rf) })
				}
				for i, att := range atts {
					idx := i
					components.RemovableChip(p, fmt.Sprintf("%s-att-%d", keyPrefix, i), att.Name, icons.closeX).OnClick(func() {
						cur := r.attachments[id]
						if idx >= 0 && idx < len(cur) {
							r.attachments[id] = append(cur[:idx], cur[idx+1:]...)
							bumpSig(r.content)
						}
					})
				}
			})
		})

		dragOverSig := ui.NewSignal(false)
		c := ui.Current()
		surface := components.ComposerSurface(p).
			Style(s.Dynamic(func() s.Attr {
				if dragOverSig.Get() {
					return s.Of(s.BorderWidth(1.5), s.BorderColor(p.PrimaryBg))
				}
				return s.Attr{}
			}))
		if id != "" {
			surface.
				OnFileDrop(func(dropped []string) {
					dragOverSig.Set(false)
					if len(dropped) > 0 && r.writable() {
						r.addAttachmentPaths(id, dropped)
					}
				}).
				OnFileDragOver(func(over bool) {
					dragOverSig.Set(over && r.writable())
				})
		}
		surface.Children(func() {
			a.renderComposerDropBanner(p, dragOverSig)
			area = ui.TextAreaBase(draft).Placeholder(func() string {
				_ = a.sig.locale.Get()
				if id != "" {
					r.content.Get()
					if th := r.details[id]; th != nil && th.Status == "running" {
						return a.t("chat.composerPlaceholderRunning")
					}
					return a.t("chat.composerPlaceholderQuick")
				}
				r.catalog.Get()
				activeRepo := r.activeSelectedRepo()
				switch NewSessionMode(r.mode.Get()) {
				case NewSessionWorktree:
					return a.t("blank.placeholder")
				case NewSessionExistingWorktree:
					if wt := r.selectedWorktreeLabel(activeRepo); wt != "" {
						return a.tf("blank.placeholderExisting", map[string]any{"branch": wt})
					}
					return a.t("blank.placeholder")
				case NewSessionMainRepo:
					if activeRepo != nil {
						if activeRepo.NonGit {
							return a.tf("blank.placeholderFolder", map[string]any{"folder": activeRepo.Name})
						}
						return a.tf("blank.placeholderMainRepo", map[string]any{"repo": activeRepo.Name})
					}
					return a.t("chat.composerPlaceholderMainRepo")
				default:
					return a.t("blank.placeholderQuick")
				}
			}).Lines(2, 5).OnPaste(func(text string) bool {
				return r.handleComposerPaste(c, id, text)
			}).OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyTab && k.Mods == 0 && id != "" && !area.Composing() {
					txt := draft.Peek()
					selStart, selEnd := area.TextSelection()
					if selStart == selEnd {
						if start, end, query, ok := activeSlashToken(txt, selEnd); ok {
							if th := r.details[id]; th != nil {
								needle := strings.ToLower(query)
								for _, cmd := range th.AvailableCommands {
									if needle == "" || strings.Contains(strings.ToLower(cmd.Name), needle) || strings.Contains(strings.ToLower(cmd.Description), needle) {
										area.ReplaceText(start, end, slashTokenReplacement(txt, end, cmd.Name))
										return true
									}
								}
							}
						}
					}
				}
				if isSlashCaretNavKey(k.Key) && id != "" && strings.Contains(draft.Peek(), "/") {
					c.Post(func() {
						if area.Valid() {
							slashRev.Set(slashRev.Peek() + 1)
						}
					})
				}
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
			area.Key(keyPrefix + "-composer-" + id).Style(components.ComposerInputStyle(p))

			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
				if id == "" {
					r.newChatComposerTools(p, keyPrefix, compact, repoMenuOpen, branchMenuOpen, wtMenuOpen, modelMenuOpen, modeMenuOpen)
				} else {
					r.composerTools(p, keyPrefix, tab, id, compact, modelMenuOpen, modeMenuOpen)
				}
				r.composerCTA(p, keyPrefix, id, draft, compact)
			})
		})

		// Modals anchored to composer toolbar pills.
		if id == "" {
			r.newChatRepoPickerModal(p, keyPrefix, repoMenuOpen)
			r.newChatBranchPickerModal(p, keyPrefix, branchMenuOpen)
			r.newChatWorktreePickerModal(p, keyPrefix, wtMenuOpen)
			r.newChatAgentModelPickerModal(p, keyPrefix, modelMenuOpen)
			r.newChatModePickerModal(p, keyPrefix, modeMenuOpen)
		} else {
			r.modelPickerModal(p, keyPrefix, id, modelMenuOpen)
			r.modePickerModal(p, keyPrefix, id, modeMenuOpen)
		}
	})
}

func (r *remoteWorkspace) activeSelectedRepo() *core.Repo {
	sel := r.repo.Get()
	for i := range r.snapshot.Repos {
		if repoLabel(r.snapshot.Repos[i]) == sel {
			rp := r.snapshot.Repos[i]
			return &rp
		}
	}
	if len(r.snapshot.Repos) > 0 {
		rp := r.snapshot.Repos[0]
		return &rp
	}
	return nil
}

func (r *remoteWorkspace) selectedWorktreeLabel(repo *core.Repo) string {
	wtPath := strings.TrimSpace(r.selectedWorktree.Get())
	if wtPath == "" {
		return ""
	}
	if repo != nil {
		for _, wt := range r.worktrees[repo.ID] {
			if wt.Path == wtPath && strings.TrimSpace(wt.Branch) != "" {
				return wt.Branch
			}
		}
	}
	return filepath.Base(wtPath)
}

func (r *remoteWorkspace) composerCTA(p components.Palette, keyPrefix, id string, draft *ui.Signal[string], compact func() bool) {
	a := r.app
	ui.Dynamic(func() {
		r.content.Get()
		r.status.Get()
		_ = a.sig.locale.Get()
		hasDraft := strings.TrimSpace(draft.Get()) != "" || len(r.attachments[id]) > 0
		isNarrow := compact()

		if id != "" {
			th := r.details[id]
			isRunning := th != nil && th.Status == "running"
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				if isRunning && hasDraft {
					components.PrimaryButton(p, a.t("chat.queue"), icons.send).Key(keyPrefix + "-queue-" + id).Disabled(func() bool {
						return r.disabled() || r.details[id] == nil
					}).OnClick(func() { r.send(id) })
					components.IconButton(p, a.t("chat.stop"), icons.stopSquare, false).Key(keyPrefix + "-stop-icon-" + id).Disabled(r.disabled).OnClick(func() {
						h := r.host
						r.write(func(ctx context.Context) error { return h.Cancel(ctx, id) }, nil)
					})
					return
				}
				if isRunning {
					components.PrimaryButton(p, a.t("chat.stop"), icons.stopSquare).Key(keyPrefix + "-stop-cta-" + id).Disabled(r.disabled).OnClick(func() {
						h := r.host
						r.write(func(ctx context.Context) error { return h.Cancel(ctx, id) }, nil)
					})
					return
				}
				if !isNarrow {
					components.Keycap(p, "↵", false)
				}
				components.PrimaryButton(p, a.t("chat.send"), icons.send).Key(keyPrefix + "-send-" + id).Disabled(func() bool {
					return r.disabled() || !hasDraft || r.details[id] == nil
				}).OnClick(func() { r.send(id) })
			})
			return
		}

		// Remote New Chat launch CTA matching local chat.go mode-aware labels.
		r.catalog.Get()
		r.repo.Get()
		r.provider.Get()
		r.selectedWorktree.Get()
		curMode := NewSessionMode(r.mode.Get())
		activeRepo := r.activeSelectedRepo()
		startLabel := a.t("blank.startWorktree")
		switch curMode {
		case NewSessionExistingWorktree:
			if lbl := r.selectedWorktreeLabel(activeRepo); lbl != "" {
				startLabel = a.tf("blank.startSessionInWorktree", map[string]any{"branch": truncateRunes(lbl, 14)})
			} else {
				startLabel = a.t("blank.startShort")
			}
		case NewSessionMainRepo:
			if activeRepo != nil && activeRepo.NonGit {
				startLabel = a.t("blank.startFolder")
			} else {
				startLabel = a.t("blank.startMainRepo")
			}
		case NewSessionQuick:
			startLabel = a.t("blank.startQuickChat")
		}
		if isNarrow || len(a.Panes) > 1 {
			startLabel = a.t("blank.startShort")
		}
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			if !isNarrow && len(a.Panes) == 1 {
				components.Keycap(p, "↵", false)
			}
			components.PrimaryButton(p, startLabel, icons.send).Key(keyPrefix + "-send-" + id).Disabled(func() bool {
				if r.disabled() || !hasDraft {
					return true
				}
				_, ok := r.creation()
				return !ok
			}).OnClick(func() { r.send(id) })
		})
	})
}

func (r *remoteWorkspace) commitPreparedAttachments(id string, prepared []Attachment) int {
	if id == "" || len(prepared) == 0 {
		return 0
	}
	added := 0
	for _, att := range prepared {
		// Remote multipart upload transmits file bytes, so skip local directories.
		if att.IsDir || att.Path == "" {
			continue
		}
		if slices.ContainsFunc(r.attachments[id], func(existing Attachment) bool { return existing.Path == att.Path }) {
			continue
		}
		if att.ID == "" {
			att.ID = r.app.nextID("ratt")
		}
		r.attachments[id] = append(r.attachments[id], att)
		added++
	}
	return added
}

func (r *remoteWorkspace) addAttachmentPaths(id string, paths []string) {
	if id == "" || len(paths) == 0 {
		return
	}
	a := r.app
	if a.Win != nil {
		copied := slices.Clone(paths)
		go func() {
			prepared := prepareAttachmentsFromPaths(copied)
			if len(prepared) == 0 {
				return
			}
			a.postOnUI(func() {
				if r.commitPreparedAttachments(id, prepared) > 0 {
					bumpSig(r.content)
				}
			})
		}()
		return
	}
	if r.commitPreparedAttachments(id, prepareAttachmentsFromPaths(paths)) > 0 {
		bumpSig(r.content)
	}
}

func (r *remoteWorkspace) handleComposerPaste(c *ui.Context, id, text string) bool {
	if c == nil || id == "" || !r.writable() {
		return false
	}
	a := r.app
	data := c.Clipboard().Data(transfer.FileList, transfer.URIList, transfer.PNG)
	if files, err := data.Files(); err == nil && len(files) > 0 {
		if a.Win != nil {
			r.addAttachmentPaths(id, files)
			return true
		}
		if r.commitPreparedAttachments(id, prepareAttachmentsFromPaths(files)) > 0 {
			bumpSig(r.content)
			return true
		}
	}
	if pngBytes, err := data.Read(transfer.PNG); err == nil && len(pngBytes) > 0 {
		trimmed := strings.TrimSpace(text)
		if trimmed == "" || isLikelyImageURL(trimmed) {
			if a.Win != nil {
				dir := a.attachmentsCacheDir()
				attID := a.nextID("rimg")
				payload := slices.Clone(pngBytes)
				go func() {
					att, ok := preparePastedPNG(dir, attID, payload)
					if !ok {
						return
					}
					a.postOnUI(func() {
						if r.commitPreparedAttachments(id, []Attachment{att}) > 0 {
							bumpSig(r.content)
						}
					})
				}()
				return true
			}
			if att, ok := preparePastedPNG(a.attachmentsCacheDir(), a.nextID("rimg"), pngBytes); ok {
				if r.commitPreparedAttachments(id, []Attachment{att}) > 0 {
					bumpSig(r.content)
				}
				return true
			}
		}
	}
	return false
}

func (r *remoteWorkspace) newChatComposerTools(
	p components.Palette,
	keyPrefix string,
	compact func() bool,
	repoMenuOpen, branchMenuOpen, wtMenuOpen, modelMenuOpen, modeMenuOpen *ui.Signal[bool],
) {
	a := r.app
	ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
		ui.Dynamic(func() {
			r.catalog.Get()
			r.worktreeRev.Get()
			_ = a.sig.locale.Get()
			curMode := NewSessionMode(r.mode.Get())
			activeRepo := r.activeSelectedRepo()
			isCompact := compact() || len(a.Panes) > 1

			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(4), s.Align(s.Center)).Children(func() {
				repoDisplay := a.t("picker.selectRepo")
				if activeRepo != nil {
					repoDisplay = firstNonEmpty(activeRepo.Name, filepath.Base(activeRepo.Path))
					if isCompact {
						if parts := strings.Split(repoDisplay, "/"); len(parts) > 1 {
							repoDisplay = parts[len(parts)-1]
						}
					}
				}

				switch curMode {
				case NewSessionQuick:
					ui.Row().Key(keyPrefix+"-quick-pill").
						Style(s.Padding(4, 9), s.Gap(5), s.Radius(components.RadiusControl), s.Background(p.SurfaceMuted), s.Align(s.Center)).
						Children(func() {
							ui.Icon(icons.chatIcon).Style(s.FontSize(11), s.TextColor(p.TextMuted))
							ui.Text(a.t("blank.quickChatPill")).Style(s.FontSize(11), s.TextColor(p.TextSecondary), s.SingleLine(true))
						})

				case NewSessionMainRepo:
					components.GhostButton(p, repoDisplay+" ▾", icons.folder, p.TextMuted, repoMenuOpen.Get()).
						Key(keyPrefix + "-new-repo-btn").
						Disabled(len(r.snapshot.Repos) == 0).
						OnClick(func() { repoMenuOpen.Set(true) })
					if activeRepo != nil {
						var pillText string
						switch {
						case activeRepo.IsMultiRepo():
							pillText = a.tf("sidebar.multiRepoBadge", map[string]any{"count": len(activeRepo.SubRepos)})
						case activeRepo.NonGit:
							pillText = a.t("blank.folderPill")
						default:
							if br := strings.TrimSpace(activeRepo.BaseBranch); br != "" {
								pillText = a.tf("blank.mainDirPill", map[string]any{"branch": br})
							} else {
								pillText = a.t("blank.mainDirOnlyPill")
							}
						}
						ui.Row().Key(keyPrefix+"-maindir-pill").
							Style(s.Padding(4, 9), s.Gap(5), s.Radius(components.RadiusControl), s.Background(p.SurfaceMuted), s.Align(s.Center)).
							Children(func() {
								ui.Icon(icons.folder).Style(s.FontSize(11), s.TextColor(p.TextMuted))
								ui.Text(pillText).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(11), s.TextColor(p.Text), s.SingleLine(true))
							})
					}

				case NewSessionExistingWorktree:
					components.GhostButton(p, repoDisplay+" ▾", icons.folder, p.TextMuted, repoMenuOpen.Get()).
						Key(keyPrefix + "-new-repo-btn").
						Disabled(len(r.snapshot.Repos) == 0).
						OnClick(func() { repoMenuOpen.Set(true) })
					wtLabel := a.t("blank.noExistingWorktrees")
					if lbl := r.selectedWorktreeLabel(activeRepo); lbl != "" {
						wtLabel = truncateRunes(lbl, 18)
					}
					components.GhostButton(p, wtLabel+" ▾", icons.branch, p.TextMuted, wtMenuOpen.Get()).
						Key(keyPrefix + "-new-wt-btn").
						Disabled(activeRepo == nil || !activeRepo.SupportsWorktrees()).
						OnClick(func() {
							if activeRepo != nil {
								r.loadWorktrees(activeRepo.ID)
							}
							wtMenuOpen.Set(true)
						})

				default: // NewSessionWorktree
					components.GhostButton(p, repoDisplay+" ▾", icons.folder, p.TextMuted, repoMenuOpen.Get()).
						Key(keyPrefix + "-new-repo-btn").
						Disabled(len(r.snapshot.Repos) == 0).
						OnClick(func() { repoMenuOpen.Set(true) })
					if activeRepo != nil && activeRepo.IsMultiRepo() {
						ui.Row().Key(keyPrefix+"-multirepo-pill").
							Style(s.Padding(4, 9), s.Gap(5), s.Radius(components.RadiusControl), s.Background(p.SurfaceMuted), s.Align(s.Center)).
							Children(func() {
								ui.Icon(icons.branch).Style(s.FontSize(11), s.TextColor(p.TextMuted))
								ui.Text(a.tf("sidebar.multiRepoBadge", map[string]any{"count": len(activeRepo.SubRepos)})).
									Style(s.Font(p.EffectiveMonoFont()), s.FontSize(11), s.TextColor(p.Text), s.SingleLine(true))
							})
					} else if activeRepo != nil && !activeRepo.SupportsWorktrees() {
						ui.Row().Key(keyPrefix+"-nogit-pill").
							Style(s.Padding(4, 9), s.Gap(5), s.Radius(components.RadiusControl), s.Background(p.SurfaceMuted), s.Align(s.Center)).
							Children(func() {
								ui.Icon(icons.folder).Style(s.FontSize(11), s.TextColor(p.TextMuted))
								ui.Text(a.t("blank.folderPill")).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(11), s.TextColor(p.Text), s.SingleLine(true))
							})
					} else {
						brDisplay := strings.TrimSpace(r.branch.Get())
						if brDisplay == "" && activeRepo != nil {
							brDisplay = strings.TrimSpace(activeRepo.BaseBranch)
						}
						if brDisplay == "" {
							brDisplay = a.t("picker.selectBranch")
						}
						components.GhostButton(p, brDisplay+" ▾", icons.branch, p.TextMuted, branchMenuOpen.Get()).
							Key(keyPrefix + "-new-br-btn").
							Tooltip(a.t("picker.selectBranch")).
							Disabled(activeRepo == nil).
							OnClick(func() { branchMenuOpen.Set(true) })
					}
				}

				provID := r.provider.Get()
				if provID == "" {
					ui.Text(a.t("hosts.noAgent")).Style(s.FontSize(12), s.TextColor(p.TextMuted))
					return
				}
				mdlLbl := r.remoteModelDisplayLabel(provID, r.model.Get(), r.effortSig().Get(), isCompact)
				brandGhostButton(p, mdlLbl+" ▾", Provider(provID), modelMenuOpen.Get()).
					Key(keyPrefix + "-new-mdl-btn").
					OnClick(func() { modelMenuOpen.Set(true) })

				if !isCompact {
					prov := agent.Provider(provID)
					curPerm := agent.NormalizePermissionMode(prov, core.ParsePermissionMode(r.permModeSig().Get()))
					if strings.TrimSpace(r.permModeSig().Get()) == "" {
						curPerm = agent.DefaultPermissionMode(prov)
					}
					modeLbl, danger := a.composerMode(Provider(provID), curPerm, "", "")
					for _, ch := range r.remotePermissionChoices(provID, nil) {
						if ch.ID == curPerm && strings.TrimSpace(ch.Label) != "" {
							modeLbl = ch.Label
							break
						}
					}
					modeCol := p.TextMuted
					if danger {
						modeCol = p.Danger
					}
					components.GhostButton(p, modeLbl+" ▾", icons.shield, modeCol, modeMenuOpen.Get()).
						Key(keyPrefix + "-new-mode-btn").
						OnClick(func() { modeMenuOpen.Set(true) })
				}
			})
		})
	})
}

func (r *remoteWorkspace) composerTools(p components.Palette, keyPrefix string, tab *ChatTab, id string, compact func() bool, modelMenuOpen, modeMenuOpen *ui.Signal[bool]) {
	a := r.app
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Wrap(true), s.Align(s.Center), s.Gap(4)).Children(func() {
		// Attach files (multipart upload to remote host).
		ui.Dynamic(func() {
			r.content.Get()
			hasAtt := len(r.attachments[id]) > 0
			components.IconButton(p, a.t("chat.attachFiles"), icons.paperclip, hasAtt).Key(keyPrefix + "-attach").Disabled(func() bool { return r.disabled() || id == "" }).OnClick(func() {
				if a.Win == nil {
					return
				}
				go func() {
					paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.Win, Title: a.t("chat.attachFiles"), Multiple: true})
					if err != nil || len(paths) == 0 {
						return
					}
					prepared := prepareAttachmentsFromPaths(paths)
					if len(prepared) == 0 {
						return
					}
					a.postOnUI(func() {
						if r.commitPreparedAttachments(id, prepared) > 0 {
							bumpSig(r.content)
						}
					})
				}()
			})
		})

		// Remote Terminal Tray toggle.
		toggleTerm := func() {
			if tab == nil || id == "" {
				return
			}
			tab.ShowTray = !tab.ShowTray
			tab.ensureShowTraySig().Set(tab.ShowTray)
			if tab.ShowTray {
				a.track("terminal_opened")
				r.ensureTerminal(id, "shell", false)
			}
		}
		ui.Show(compact, func() {
			components.IconButton(p, a.t("chat.terminal"), icons.terminal, tab != nil && tab.ShowTray).Key(keyPrefix + "-term-sm").Disabled(func() bool { return id == "" }).OnClick(toggleTerm)
		}, func() {
			components.GhostButton(p, a.t("chat.terminal"), icons.terminal, p.TextMuted, tab != nil && tab.ShowTray).Key(keyPrefix + "-term").Disabled(func() bool { return id == "" }).OnClick(toggleTerm)
		})

		if id == "" {
			return
		}
		ui.Dynamic(func() {
			r.content.Get()
			_ = a.sig.locale.Get()
			th := r.details[id]
			if th == nil {
				return
			}
			isCompact := compact()
			provider := Provider(th.Provider)
			modelID := strings.TrimSpace(th.ModelID)
			if modelID == "" && strings.TrimSpace(th.Model) != "" {
				modelID = strings.TrimSpace(th.Model)
			}
			label := r.remoteModelDisplayLabel(th.Provider, modelID, th.Effort, isCompact)
			if th.ModelID == "" && strings.TrimSpace(th.Model) != "" {
				label = th.Model
			}
			brandGhostButton(p, label+" ▾", provider, modelMenuOpen.Get()).Key(keyPrefix + "-model-btn").Disabled(r.disabled).OnClick(func() {
				modelMenuOpen.Set(true)
			})
			if !isCompact {
				modeLabel, danger := a.composerMode(provider, th.PermissionMode, "", "")
				for _, choice := range r.remotePermissionChoices(th.Provider, th.Permissions) {
					if choice.ID == th.PermissionMode && strings.TrimSpace(choice.Label) != "" {
						modeLabel = choice.Label
						break
					}
				}
				modeCol := p.TextMuted
				if danger {
					modeCol = p.Danger
				}
				components.GhostButton(p, modeLabel+" ▾", icons.shield, modeCol, modeMenuOpen.Get()).Key(keyPrefix + "-mode-btn").Disabled(r.disabled).OnClick(func() {
					modeMenuOpen.Set(true)
				})
				if th.Workspace != "quick" {
					components.GhostButton(p, "@git-diff", nil, p.TextMuted, false).Key(keyPrefix + "-gitdiff").Disabled(r.disabled).OnClick(func() {
						r.addQuotedRef(id, "git-diff")
					})
				}
			}
		})
	})
}

func (r *remoteWorkspace) renderRemoteModelListPanel(
	p components.Palette,
	keyPrefix string,
	providerID string,
	activeModelID string,
	activeEffort string,
	searchSig *ui.Signal[string],
	onPick func(modelID, modelLabel, effort string),
) {
	a := r.app
	prov := Provider(providerID)
	choices := r.remoteModelChoices(providerID)

	ui.Row().Style(s.Width(s.Fill), s.Padding(2, 4), s.Gap(7), s.Align(s.Center)).Children(func() {
		renderProviderIcon(prov, 14, p)
		ui.Text(a.tf("model.selectModelFor", map[string]any{"agent": providerDisplayName(prov)})).
			Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.SingleLine(true))
	})

	applyCustom := func() {
		customID := strings.TrimSpace(searchSig.Peek())
		if customID == "" {
			return
		}
		searchSig.Set("")
		onPick(customID, customID, "")
	}
	ui.Row().Key(keyPrefix+"-custom-row").Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
		ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			input := components.SearchInput(p, searchSig, a.t("model.customPlaceholder"), icons.search)
			input.Key(keyPrefix + "-custom-input")
			input.OnSubmit(applyCustom)
		})
		components.SecondaryButton(p, a.t("model.customApply"), nil).
			Key(keyPrefix + "-custom-apply").
			OnClick(applyCustom)
	})
	components.MenuDivider(p)

	ui.Dynamic(func() {
		query := strings.ToLower(strings.TrimSpace(searchSig.Get()))
		ui.ScrollView().Key(keyPrefix+"-mscroll").Style(s.Width(s.Fill), s.MaxHeight(240)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				found := false
				for _, opt := range choices {
					m := opt
					dispLabel, _ := a.modelChoiceLabel(m)
					if query != "" && !strings.Contains(strings.ToLower(dispLabel), query) && !strings.Contains(strings.ToLower(m.ID), query) {
						continue
					}
					found = true
					matched, matchedEffort := m.MatchesModel(activeModelID, activeEffort)
					bg := s.Transparent
					if matched {
						bg = p.SurfaceActive
					}
					ic, icColor := modelIconAndColor(m.IconKind, p)
					ui.Column().Key(keyPrefix+"-mwrap-"+m.ID).Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						ui.ButtonBase().Key(keyPrefix+"-mopt-"+m.ID).Label(dispLabel).Style(
							s.Width(s.Fill), s.Padding(8, 10), s.Radius(9), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8),
							s.Cursor(s.CursorPointer), s.Background(bg), s.Hover(s.Background(p.SurfaceHover)),
						).OnClick(func() {
							eff := m.DefaultEffort
							if matched && matchedEffort != "" {
								eff = matchedEffort
							}
							onPick(m.ID, dispLabel, eff)
						}).Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.MinWidth(0)).Children(func() {
								renderBrandIcon(ic, 14, icColor)
								ui.Text(dispLabel).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.SingleLine(true), s.MinWidth(0))
							})
							if matched {
								ui.Icon(icons.check).Style(s.FontSize(13), s.TextColor(p.Success), s.NoShrink(true))
							}
						})
						if len(m.Efforts) > 0 && (matched || query != "") {
							ui.Row().Style(s.Padding(0, 10, 4, 28), s.Gap(4), s.Wrap(true)).Children(func() {
								for _, eff := range m.Efforts {
									e := eff
									effLbl := a.localizedEffortLabel(e.Level, e.Label)
									selected := matched && strings.EqualFold(matchedEffort, e.Level)
									btn := ui.ButtonBase().Key(keyPrefix+"-eff-"+m.ID+"-"+e.Level).Label(effLbl).Style(
										s.Padding(3, 8), s.Radius(7), s.BorderWidth(1), s.Cursor(s.CursorPointer),
									).OnClick(func() {
										targetID := m.ID
										if e.ModelID != "" {
											targetID = e.ModelID
										}
										onPick(targetID, dispLabel, e.Level)
									})
									fg := p.TextSecondary
									if selected {
										btn.Style(s.Background(p.PrimaryBg), s.BorderColor(p.PrimaryBg))
										fg = p.PrimaryText
									} else {
										btn.Style(s.Background(p.Surface), s.BorderColor(p.Border), s.Hover(s.Background(p.SurfaceHover)))
									}
									btn.Children(func() {
										ui.Text(effLbl).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(fg))
									})
								}
							})
						}
					})
				}
				if !found && query != "" {
					ui.Text(a.t("model.noModelsFound")).Style(s.Padding(8), s.FontSize(12), s.TextColor(p.TextMuted))
				}
			})
		})
	})
}

func (r *remoteWorkspace) modelPickerModal(p components.Palette, keyPrefix, id string, open *ui.Signal[bool]) {
	a := r.app
	searchSig := ui.NewSignal("")
	components.Modal(p, open, 440, a.t("model.pickerTitle"), func() {
		ui.Dynamic(func() {
			r.content.Get()
			th := r.details[id]
			if th == nil {
				return
			}
			r.renderRemoteModelListPanel(p, keyPrefix+"-thmdl", th.Provider, th.ModelID, th.Effort, searchSig, func(modelID, modelLabel, effort string) {
				r.updateThreadModel(id, modelID, modelLabel, effort)
				open.Set(false)
			})
		})
	})
}

func (r *remoteWorkspace) modePickerModal(p components.Palette, keyPrefix, id string, open *ui.Signal[bool]) {
	a := r.app
	components.Modal(p, open, 380, a.t("chat.permissionMode"), func() {
		ui.Dynamic(func() {
			r.content.Get()
			th := r.details[id]
			if th == nil {
				return
			}
			choices := r.remotePermissionChoices(th.Provider, th.Permissions)
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				for _, ch := range choices {
					c := ch
					active := th.PermissionMode == c.ID
					bg := s.Transparent
					if active {
						bg = p.SurfaceActive
					}
					ui.ButtonBase().Key(keyPrefix+"-popt-"+string(c.ID)).Label(c.Label).Style(
						s.Width(s.Fill), s.Padding(8, 10), s.Radius(8), s.Align(s.Center), s.Justify(s.SpaceBetween),
						s.Cursor(s.CursorPointer), s.Background(bg), s.Hover(s.Background(p.SurfaceHover)),
					).OnClick(func() {
						r.updateThreadPermissionMode(id, string(c.ID))
						open.Set(false)
					}).Children(func() {
						ui.Text(c.Label).Style(s.FontSize(13), s.TextColor(p.Text))
						if active {
							ui.Icon(icons.check).Style(s.FontSize(13), s.TextColor(p.Success))
						}
					})
				}
			})
		})
	})
}

func (r *remoteWorkspace) newChatRepoPickerModal(p components.Palette, keyPrefix string, open *ui.Signal[bool]) {
	a := r.app
	components.Modal(p, open, 440, a.t("picker.selectRepo"), func() {
		ui.Dynamic(func() {
			r.catalog.Get()
			curRepo := r.repo.Get()
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(260)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					for _, rp := range r.snapshot.Repos {
						repo := rp
						lbl := repoLabel(repo)
						name := firstNonEmpty(repo.Name, filepath.Base(repo.Path))
						active := curRepo == lbl
						bg := s.Transparent
						if active {
							bg = p.SurfaceActive
						}
						ui.ButtonBase().Key(keyPrefix+"-nrepo-"+lbl).Label(name).Style(
							s.Width(s.Fill), s.Padding(8, 10), s.Radius(8), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8),
							s.Cursor(s.CursorPointer), s.Background(bg), s.Hover(s.Background(p.SurfaceHover)),
						).OnClick(func() {
							r.repo.Set(lbl)
							open.Set(false)
						}).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
								ui.Text(name).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.SingleLine(true))
								if repo.Path != "" && repo.Path != name {
									ui.Text(repo.Path).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(11), s.TextColor(p.TextMuted), s.SingleLine(true))
								}
							})
							if active {
								ui.Icon(icons.check).Style(s.FontSize(13), s.TextColor(p.Success), s.NoShrink(true))
							}
						})
					}
				})
			})
		})
	})
}

func (r *remoteWorkspace) newChatBranchPickerModal(p components.Palette, keyPrefix string, open *ui.Signal[bool]) {
	a := r.app
	components.Modal(p, open, 400, a.t("picker.selectBranch"), func() {
		// Keep the custom branch TextField mounted outside the catalog Dynamic so
		// unrelated snapshot refreshes never steal input focus while typing.
		components.TextField(p, keyPrefix+"-base", r.branch, a.t("newWorktree.searchBranch")).OnSubmit(func() {
			open.Set(false)
		})
		ui.Dynamic(func() {
			r.catalog.Get()
			activeRepo := r.activeSelectedRepo()
			if activeRepo == nil {
				return
			}
			curBranch := strings.TrimSpace(r.branch.Get())
			branches := activeRepo.Branches
			if len(branches) == 0 && strings.TrimSpace(activeRepo.BaseBranch) != "" {
				branches = []string{activeRepo.BaseBranch}
			}
			if len(branches) == 0 {
				return
			}
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(200)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					for _, br := range branches {
						b := br
						active := curBranch == b || (curBranch == "" && b == activeRepo.BaseBranch)
						bg := s.Transparent
						if active {
							bg = p.SurfaceActive
						}
						ui.ButtonBase().Key(keyPrefix+"-nbr-"+b).Label(b).Style(
							s.Width(s.Fill), s.Padding(7, 10), s.Radius(8), s.Align(s.Center), s.Justify(s.SpaceBetween),
							s.Cursor(s.CursorPointer), s.Background(bg), s.Hover(s.Background(p.SurfaceHover)),
						).OnClick(func() {
							r.branch.Set(b)
							open.Set(false)
						}).Children(func() {
							ui.Text(b).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(12), s.TextColor(p.Text), s.SingleLine(true))
							if active {
								ui.Icon(icons.check).Style(s.FontSize(12), s.TextColor(p.Success))
							}
						})
					}
				})
			})
		})
	})
}

func (r *remoteWorkspace) newChatWorktreePickerModal(p components.Palette, keyPrefix string, open *ui.Signal[bool]) {
	a := r.app
	components.Modal(p, open, 460, a.t("picker.selectWorktree"), func() {
		ui.Dynamic(func() {
			r.catalog.Get()
			r.worktreeRev.Get()
			activeRepo := r.activeSelectedRepo()
			if activeRepo == nil {
				return
			}
			wts := r.worktrees[activeRepo.ID]
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(activeRepo.Name).Style(s.FontSize(12), s.TextColor(p.TextSecondary))
				components.IconButton(p, a.t("diff.refresh"), icons.refresh, false).Key(keyPrefix + "-wt-refresh").OnClick(func() {
					r.loadWorktrees(activeRepo.ID)
				})
			})
			if len(wts) == 0 {
				ui.Text(a.t("remote.noWorktrees")).Style(s.FontSize(12), s.TextColor(p.TextMuted))
				return
			}
			curWT := r.selectedWorktree.Get()
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(220)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					for _, wt := range wts {
						w := wt
						active := curWT == w.Path
						bg := s.Transparent
						if active {
							bg = p.SurfaceActive
						}
						lbl := firstNonEmpty(w.Branch, filepath.Base(w.Path))
						ui.ButtonBase().Key(keyPrefix+"-nwt-"+w.Path).Label(lbl).Style(
							s.Width(s.Fill), s.Padding(8, 10), s.Radius(8), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8),
							s.Cursor(s.CursorPointer), s.Background(bg), s.Hover(s.Background(p.SurfaceHover)),
						).OnClick(func() {
							r.selectedWorktree.Set(w.Path)
							open.Set(false)
						}).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
								ui.Text(lbl).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.SingleLine(true))
								ui.Text(w.Path).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(10.5), s.TextColor(p.TextMuted), s.SingleLine(true))
							})
							if active {
								ui.Icon(icons.check).Style(s.FontSize(12), s.TextColor(p.Success), s.NoShrink(true))
							}
						})
					}
				})
			})
		})
	})
}

func (r *remoteWorkspace) newChatAgentModelPickerModal(p components.Palette, keyPrefix string, open *ui.Signal[bool]) {
	a := r.app
	searchSig := ui.NewSignal("")
	viewingProvSig := ui.NewSignal("")
	components.Modal(p, open, 520, a.t("model.pickerTitle"), func() {
		ui.Dynamic(func() {
			r.catalog.Get()
			var enabledAgents []core.AgentInfo
			for _, ag := range r.snapshot.Agents {
				if ag.Enabled && ag.Installed {
					enabledAgents = append(enabledAgents, ag)
				}
			}
			if len(enabledAgents) == 0 {
				ui.Text(a.t("hosts.noAgent")).Style(s.FontSize(12), s.TextColor(p.TextMuted))
				return
			}
			activeProv := r.provider.Get()
			viewProv := viewingProvSig.Get()
			if viewProv == "" || !slices.ContainsFunc(enabledAgents, func(ag core.AgentInfo) bool { return ag.ID == viewProv }) {
				viewProv = activeProv
			}
			if viewProv == "" || !slices.ContainsFunc(enabledAgents, func(ag core.AgentInfo) bool { return ag.ID == viewProv }) {
				viewProv = enabledAgents[0].ID
			}
			activeModel := ""
			activeEffort := ""
			if viewProv == activeProv {
				activeModel = r.model.Get()
				activeEffort = r.effortSig().Get()
			}
			onPick := func(modelID, _ string, effort string) {
				r.provider.Set(viewProv)
				r.model.Set(modelID)
				r.effortSig().Set(effort)
				open.Set(false)
			}
			if len(enabledAgents) == 1 {
				r.renderRemoteModelListPanel(p, keyPrefix+"-nmdl", viewProv, activeModel, activeEffort, searchSig, onPick)
				return
			}
			ui.Row().Style(s.Width(s.Fill), s.Height(300), s.MinHeight(0), s.Gap(10), s.Align(s.Stretch)).Children(func() {
				ui.Column().Style(s.Width(150), s.NoShrink(true), s.MinHeight(0), s.Gap(6), s.Padding(2, 6, 2, 0), s.BorderWidth(0, 1, 0, 0), s.BorderColor(p.BorderSubtle)).Children(func() {
					ui.Text(a.t("newWorktree.agentLabel")).Style(s.Padding(0, 5), s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(p.TextMuted), s.SingleLine(true))
					ui.ScrollView().Key(keyPrefix+"-nag-scroll").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
							for _, ag := range enabledAgents {
								agentItem := ag
								name := firstNonEmpty(agentItem.Name, providerDisplayName(Provider(agentItem.ID)))
								brandGhostButton(p, name+" ›", Provider(agentItem.ID), agentItem.ID == viewProv).
									Key(keyPrefix+"-nag-"+agentItem.ID).
									Style(s.Width(s.Fill), s.Justify(s.Start)).
									OnClick(func() {
										viewingProvSig.Set(agentItem.ID)
									})
							}
						})
					})
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Gap(8)).Children(func() {
					r.renderRemoteModelListPanel(p, keyPrefix+"-nmdl", viewProv, activeModel, activeEffort, searchSig, onPick)
				})
			})
		})
	})
}

func (r *remoteWorkspace) newChatModePickerModal(p components.Palette, keyPrefix string, open *ui.Signal[bool]) {
	a := r.app
	components.Modal(p, open, 380, a.t("chat.permissionMode"), func() {
		ui.Dynamic(func() {
			r.catalog.Get()
			provID := r.provider.Get()
			prov := agent.Provider(provID)
			choices := r.remotePermissionChoices(provID, nil)
			curMode := agent.NormalizePermissionMode(prov, core.ParsePermissionMode(r.permModeSig().Get()))
			if strings.TrimSpace(r.permModeSig().Get()) == "" {
				curMode = agent.DefaultPermissionMode(prov)
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				for _, ch := range choices {
					c := ch
					active := curMode == c.ID
					bg := s.Transparent
					if active {
						bg = p.SurfaceActive
					}
					ui.ButtonBase().Key(keyPrefix+"-npopt-"+string(c.ID)).Label(c.Label).Style(
						s.Width(s.Fill), s.Padding(8, 10), s.Radius(8), s.Align(s.Center), s.Justify(s.SpaceBetween),
						s.Cursor(s.CursorPointer), s.Background(bg), s.Hover(s.Background(p.SurfaceHover)),
					).OnClick(func() {
						r.permModeSig().Set(string(c.ID))
						open.Set(false)
					}).Children(func() {
						ui.Text(c.Label).Style(s.FontSize(13), s.TextColor(p.Text))
						if active {
							ui.Icon(icons.check).Style(s.FontSize(13), s.TextColor(p.Success))
						}
					})
				}
			})
		})
	})
}

func (r *remoteWorkspace) newChat(p components.Palette, keyPrefix string) {
	a := r.app
	draft := r.draft("")
	ui.ScrollView().Key(keyPrefix+"-new").Style(s.Grow(1), s.Width(s.Fill), s.Padding(32, 24)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Dynamic(func() {
				r.catalog.Get()
				_ = a.sig.locale.Get()
				curMode := NewSessionMode(r.mode.Get())
				activeRepo := r.activeSelectedRepo()

				icon, title := icons.chatIcon, "blank.title"
				switch curMode {
				case NewSessionExistingWorktree:
					icon, title = icons.branch, "blank.titleExistingWorktree"
				case NewSessionMainRepo:
					icon = icons.folder
					if activeRepo != nil && activeRepo.IsMultiRepo() {
						title = "blank.titleMultiRepo"
					} else if activeRepo != nil && activeRepo.NonGit {
						title = "blank.titleFolder"
					} else {
						title = "blank.titleMainRepo"
					}
				case NewSessionQuick:
					title = "blank.titleQuickChat"
				}

				ui.Column().Style(s.Width(s.Fill), s.MaxWidth(580), s.Align(s.Center), s.Padding(28, 0, 12, 0), s.Gap(18)).Children(func() {
					renderNewChatHeading(p, icon, a.t(title), a.tf("hosts.runOn", map[string]any{"name": r.host.Name}))
					ui.ScrollView().Scrollbars(false).Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.MaxWidth(s.Percent(100))).Children(func() {
						components.Segmented(p, r.mode, false,
							a.t("blank.modeNewWorktree"),
							a.t("blank.modeExistingWorktree"),
							a.t("blank.modeMainRepo"),
							a.t("blank.modeQuickChat"),
						)
					})

					if len(r.snapshot.Repos) == 0 && curMode != NewSessionQuick {
						components.Inset(p).Key(keyPrefix+"-no-repo").Style(s.Width(s.Fill), s.Padding(16), s.Align(s.Center), s.Gap(8)).Children(func() {
							ui.Text(a.t("blank.noRepoTitle")).Style(s.FontSize(14), s.FontWeight(components.WeightMedium), s.TextColor(p.Text))
							ui.Text(a.t("blank.noRepoSubtitle")).Style(s.FontSize(12), s.TextColor(p.TextMuted), s.TextAlign(s.Center))
						})
					}

					// 4 clickable suggestion cards matching local New Chat canvas.
					suggestions := []string{
						a.t("blank.suggestion1"),
						a.t("blank.suggestion2"),
						a.t("blank.suggestion3"),
						a.t("blank.suggestion4"),
					}
					ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
						for i := 0; i < len(suggestions); i += 2 {
							ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
								for j := i; j < i+2 && j < len(suggestions); j++ {
									sug := suggestions[j]
									btn := ui.ButtonBase().Key(fmt.Sprintf("%s-sug-%d", keyPrefix, j)).
										Style(
											s.Grow(1),
											s.MinWidth(0),
											s.Padding(9, 13),
											s.Radius(12),
											s.Background(p.Surface),
											s.BorderWidth(1),
											s.BorderColor(p.Border),
											s.Justify(s.Start),
											s.Cursor(s.CursorPointer),
											s.Hover(s.Background(p.SurfaceMuted), s.BorderColor(p.BorderStrong)),
											components.HoverTransition,
											components.PressScale(0.985),
										).
										Label(sug)
									btn.Children(func() {
										ui.Text(sug).Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.SingleLine(true), s.MinWidth(0))
									})
									btn.OnClick(func() {
										draft.Set(sug)
									})
								}
							})
						}
					})
				})
			})
		})
	})
}

// repoDialog provides both manual host path entry AND an interactive remote
// directory browser powered by GET /api/v1/fs/list.
func (r *remoteWorkspace) repoDialog(p components.Palette, open *ui.Signal[bool]) {
	a, h := r.app, r.host
	path := ui.NewSignal("")
	listing := ui.NewSignal[*core.DirListing](nil)
	browsing := ui.NewSignal(false)
	browse := func(dir string) {
		if !r.online {
			return
		}
		browsing.Set(true)
		ctx := r.ctx
		go func() {
			res, err := h.ListDirectory(ctx, dir)
			r.post(ctx, func() {
				browsing.Set(false)
				if err == nil {
					listing.Set(&res)
					if path.Peek() == "" || dir != "" {
						path.Set(res.CurrentPath)
					}
				}
			})
		}()
	}
	components.Modal(p, open, 500, a.t("blank.addRepoCTA"), func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text(h.Name).Style(s.TextColor(p.TextSecondary), s.FontSize(12), s.SingleLine(true))
			components.SecondaryButton(p, a.t("remote.browseHostDirs"), icons.folder).Key("remote-browse-dirs").Disabled(browsing).OnClick(func() {
				browse(strings.TrimSpace(path.Peek()))
			})
		})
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
			cur := listing.Get()
			if cur == nil {
				return
			}
			components.Inset(p).Key("remote-dir-browser").Style(s.Width(s.Fill), s.Padding(8), s.Gap(4)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					if cur.ParentPath != "" {
						components.IconButton(p, a.t("remote.parentDir"), icons.arrowLeft, false).Key("rdir-up").OnClick(func() {
							browse(cur.ParentPath)
						})
					}
					ui.Text(cur.CurrentPath).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Font(p.EffectiveMonoFont()), s.FontSize(11), s.TextColor(p.TextSecondary))
					if cur.IsGitRepo {
						components.Badge(p.SuccessBg, p.Success, "Git")
					}
				})
				ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(160)).Children(func() {
					for _, ent := range cur.Entries {
						e := ent
						ui.ButtonBase().Key("rdir-"+e.Path).Label(e.Name).Style(
							s.Width(s.Fill), s.Padding(5, 8), s.Radius(6), s.Gap(6), s.Align(s.Center),
							s.Hover(s.Background(p.SurfaceHover)),
						).OnClick(func() {
							path.Set(e.Path)
							browse(e.Path)
						}).Children(func() {
							ui.Icon(icons.folder).Style(s.FontSize(12), s.TextColor(p.TextMuted))
							ui.Text(e.Name).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(12), s.TextColor(p.Text))
							if e.IsGitRepo {
								components.Badge(p.SuccessBg, p.Success, "Git")
							}
						})
					}
				})
			})
		})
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
	r.loadWorktrees(repo.ID)
	if !repo.SupportsWorktrees() {
		r.mode.Set(int(NewSessionMainRepo))
	} else {
		r.mode.Set(int(NewSessionWorktree))
	}
	r.selectTab("")
}

func (r *remoteWorkspace) startInExistingWorktree(repo core.Repo, wtPath string) {
	r.repo.Set(repoLabel(repo))
	r.selectedWorktree.Set(wtPath)
	r.mode.Set(int(NewSessionExistingWorktree))
	r.selectTab("")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
