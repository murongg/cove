package coveui

import (
	"fmt"
	"strings"

	"cove/internal/components"
	"cove/internal/core"
	"cove/internal/git"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (r *remoteWorkspace) loadPR(threadID string, refresh bool) {
	if !r.online || threadID == "" {
		return
	}
	h, ctx := r.host, r.ctx
	r.prLoading[threadID] = true
	bumpSig(r.prRev)
	go func() {
		pr, err := h.ThreadPR(ctx, threadID, refresh)
		r.post(ctx, func() {
			r.prLoading[threadID] = false
			if err != nil {
				r.fail(err)
				bumpSig(r.status)
			} else {
				r.prs[threadID] = &pr
			}
			bumpSig(r.prRev)
		})
	}()
}

func (r *remoteWorkspace) loadPRRunLogs(threadID, runID string) {
	if !r.online || threadID == "" || runID == "" {
		return
	}
	h, ctx := r.host, r.ctx
	r.prLogs[runID] = r.app.t("hosts.loading")
	bumpSig(r.prRev)
	go func() {
		logs, err := h.PRRunLogs(ctx, threadID, runID)
		r.post(ctx, func() {
			if err != nil {
				r.prLogs[runID] = err.Error()
			} else if strings.TrimSpace(logs) == "" {
				r.prLogs[runID] = "(empty log output)"
			} else {
				r.prLogs[runID] = logs
			}
			bumpSig(r.prRev)
		})
	}()
}

func (r *remoteWorkspace) rerunPRRun(threadID, runID string) {
	if !r.writable() || threadID == "" || runID == "" {
		return
	}
	h, ctx := r.host, r.ctx
	go func() {
		err := h.PRRunRerun(ctx, threadID, runID)
		r.post(ctx, func() {
			if err != nil {
				r.fail(err)
				bumpSig(r.status)
			} else {
				r.app.toast(r.app.t("remote.prRerunStarted"))
				r.loadPR(threadID, true)
			}
		})
	}()
}

func (r *remoteWorkspace) renderPRTab(pal components.Palette, threadID string) {
	a := r.app
	if threadID == "" {
		ui.Text(a.t("remote.prNone")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
		return
	}
	if _, loaded := r.prs[threadID]; !loaded && !r.prLoading[threadID] {
		r.loadPR(threadID, false)
	}
	ui.Dynamic(func() {
		r.prRev.Get()
		pr := r.prs[threadID]
		loading := r.prLoading[threadID]

		ui.Row().Key("rpr-hdr-"+threadID).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(a.t("remote.prTitle")).Style(s.Grow(1), s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
			components.IconButton(pal, a.t("diff.refresh"), icons.refresh, false).Key("rpr-refresh").Disabled(func() bool { return r.disabled() || loading }).OnClick(func() {
				r.loadPR(threadID, true)
			})
		})

		if loading && pr == nil {
			ui.Text(a.t("hosts.loading")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
			return
		}
		if pr == nil || !pr.Found {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(8, 0)).Children(func() {
				ui.Text(a.t("remote.prNone")).Style(s.FontSize(12), s.TextColor(pal.TextSecondary))
			})
			return
		}

		ui.ScrollView().Key("rpr-body-"+threadID).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				// PR header summary card.
				components.Card(pal).Style(s.Width(s.Fill), s.Padding(12), s.Gap(6)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
						ui.Text(pr.Number).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.Link))
						stateBg, stateFg := pal.SuccessBg, pal.Success
						switch strings.ToUpper(pr.State) {
						case "MERGED":
							stateBg, stateFg = pal.SurfaceMuted, pal.TextSecondary
						case "CLOSED":
							stateBg, stateFg = pal.DangerBg, pal.Danger
						}
						if pr.IsDraft {
							components.Badge(pal.SurfaceMuted, pal.TextMuted, "Draft")
						} else if pr.State != "" {
							components.Badge(stateBg, stateFg, pr.State)
						}
						if pr.CI != "" {
							ciBg, ciFg := pal.SurfaceMuted, pal.TextSecondary
							switch git.CheckState(pr.CI) {
							case git.CheckPassed:
								ciBg, ciFg = pal.SuccessBg, pal.Success
							case git.CheckFailed:
								ciBg, ciFg = pal.DangerBg, pal.Danger
							case git.CheckPending:
								ciBg, ciFg = pal.WarningBg, pal.Warning
							}
							components.Badge(ciBg, ciFg, "CI: "+pr.CI)
						}
					})
					if pr.Title != "" {
						ui.Text(pr.Title).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
					}
					if pr.ReviewDecision != "" {
						ui.Text(pr.ReviewDecision).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
					}
					if len(pr.Checks) > 0 || len(pr.Comments) > 0 {
						components.PrimaryButton(pal, a.t("remote.fixPR"), icons.wrench).Key("rpr-fix").Disabled(r.disabled).OnClick(func() {
							prompt := buildRemoteFixPRPrompt(pr)
							r.draft(threadID).Set(prompt)
							r.send(threadID)
						})
					}
				})

				// CI checks list.
				if len(pr.Checks) > 0 {
					ui.Text(a.t("remote.prChecks")).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextSecondary))
					for i, chk := range pr.Checks {
						check := chk
						dotColor := pal.TextMuted
						switch check.State {
						case git.CheckPassed:
							dotColor = pal.Success
						case git.CheckFailed:
							dotColor = pal.Danger
						case git.CheckPending:
							dotColor = pal.Warning
						}
						components.Inset(pal).Key(fmt.Sprintf("rpr-chk-%d-%s", i, check.Name)).Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(6)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
								ui.Box().Style(s.Width(7), s.Height(7), s.Radius(components.RadiusPill), s.Background(dotColor), s.NoShrink(true))
								ui.Text(check.Name).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(12), s.TextColor(pal.Text))
								if check.State == git.CheckFailed && check.RunID != "" {
									components.GhostButton(pal, a.t("remote.prLogs"), nil, pal.TextSecondary, false).Key("rpr-log-" + check.RunID).OnClick(func() {
										r.loadPRRunLogs(threadID, check.RunID)
									})
									components.GhostButton(pal, a.t("remote.prRerun"), icons.refresh, pal.TextSecondary, false).Key("rpr-rerun-" + check.RunID).Disabled(r.disabled).OnClick(func() {
										r.rerunPRRun(threadID, check.RunID)
									})
								}
							})
							if check.RunID != "" {
								if logs := r.prLogs[check.RunID]; logs != "" {
									ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(140), s.Padding(6), s.Radius(6), s.Background(pal.Background)).Children(func() {
										ui.Text(logs).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(10), s.TextColor(pal.TextSecondary))
									})
								}
							}
						})
					}
				}

				// Review comments list.
				if len(pr.Comments) > 0 {
					ui.Text(a.t("remote.prComments")).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextSecondary))
					for i, cmt := range pr.Comments {
						components.Inset(pal).Key(fmt.Sprintf("rpr-cmt-%d", i)).Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(4)).Children(func() {
							loc := cmt.Path
							if cmt.Line > 0 {
								loc = fmt.Sprintf("%s:%d", cmt.Path, cmt.Line)
							}
							if loc != "" {
								ui.Text(loc).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.TextMuted))
							}
							ui.Text(cmt.Body).Style(s.FontSize(12), s.TextColor(pal.Text))
						})
					}
				}
			})
		})
	})
}

func buildRemoteFixPRPrompt(pr *core.PRDetails) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Please address the failing CI checks and review feedback on PR %s (%s):\n\n", pr.Number, pr.Title))
	for _, c := range pr.Checks {
		if c.State == git.CheckFailed {
			b.WriteString(fmt.Sprintf("- Failing check: %s\n", c.Name))
		}
	}
	for _, cm := range pr.Comments {
		if cm.Outdated {
			continue
		}
		if cm.Path != "" {
			b.WriteString(fmt.Sprintf("- Review comment (%s:%d): %s\n", cm.Path, cm.Line, strings.TrimSpace(cm.Body)))
		} else {
			b.WriteString(fmt.Sprintf("- Review comment: %s\n", strings.TrimSpace(cm.Body)))
		}
	}
	return b.String()
}
