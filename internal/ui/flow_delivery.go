package coveui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"cove/internal/components"
	"cove/internal/config"
	"cove/internal/git"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func deliveryTimeout(action string) time.Duration {
	if action == "publish" {
		// Allow extra time for the push. Updating the same ref to the same SHA
		// is idempotent, so retrying the push after a timeout is safe.
		return 5 * time.Minute
	}
	return 2 * time.Minute
}

func (a *App) deliverFlow(f *config.Flow, action string) {
	if a.flowBusy(f) || f.Archived || f.Reviewed == "" {
		return
	}
	repo := a.repoByID(f.RepoID)
	if repo == nil || repo.RemoteHost != "github.com" || repo.RemoteSlug == "" {
		return
	}
	if action == "publish" && f.State != "merge" || action == "mergePR" && f.State != "ciPass" {
		return
	}
	d := git.Delivery{
		Root:     repo.Path,
		Repo:     repo.RemoteSlug,
		Base:     f.Base,
		Tree:     a.flowCheckout(f, 0),
		SHA:      f.Reviewed,
		Previous: f.PRHead,
		Title:    strings.TrimSpace(a.flowPRTitle(f).Peek()),
		Body:     a.flowPRBody(f),
		Number:   f.PRNumber,
	}
	if action == "publish" && d.Number == 0 && d.Title == "" {
		a.toast(a.t("flow.prTitle"))
		return
	}
	if f.PRRepo != "" {
		d.Repo = f.PRRepo
	}
	f.State, f.Phase, f.Error = "delivering", "merge", ""
	a.flowTransition(f)
	ctx, cancel := context.WithTimeout(a.flowCtx(), deliveryTimeout(action))
	go func() {
		defer cancel()
		number, state, err := d.Run(ctx, action)
		a.runOnUI(func() {
			if !a.flowInRuns(f) {
				return
			}
			if number > 0 {
				f.PRNumber, f.PRRepo, f.PRHead = number, d.Repo, d.SHA
			}
			if err != nil {
				f.State = "merge"
				if f.PRNumber > 0 && f.PRHead == d.SHA {
					f.State = "ciWait"
				}
				f.Error = err.Error()
			} else {
				f.State = state
			}
			a.flowTransition(f)
		})
	}()
}

// flowPRBody intentionally keeps the section headings ("## Goal", "## Tasks",
// "## Verification", "## Review") in English rather than following the local UI
// locale: a PR description is a shared GitHub collaboration artifact read by
// reviewers across locales, while the body content itself may be in any language.
func (a *App) flowPRBody(f *config.Flow) string {
	var parts []string
	if goal := strings.TrimSpace(f.Goal); goal != "" {
		parts = append(parts, "## Goal\n\n"+truncateRunes(goal, 1500))
	}
	if summary := strings.TrimSpace(taskSummary(f)); summary != "" {
		parts = append(parts, "## Tasks\n\n"+summary)
	}
	if report := strings.TrimSpace(a.flowReport(f, flowTest)); report != "" {
		parts = append(parts, "## Verification\n\n"+truncateRunes(report, 1000))
	}
	if report := strings.TrimSpace(a.flowReport(f, flowReview)); report != "" {
		parts = append(parts, "## Review\n\n"+truncateRunes(report, 1000))
	}
	return strings.Join(parts, "\n\n")
}

func (a *App) renderFlowDelivery(p components.Palette, f *config.Flow, state string) {
	if f.PRNumber > 0 {
		url := fmt.Sprintf("https://github.com/%s/pull/%d", f.PRRepo, f.PRNumber)
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			components.SecondaryButton(p, fmt.Sprintf("PR #%d", f.PRNumber), icons.external).Key("open-pr-" + f.ID).Tooltip(url).OnClick(func() { a.openExternalURL(url) })
			if state == "merge" {
				a.flowConfirm(p, "update-pr-"+f.ID, a.t("flow.updatePR"), func() { a.deliverFlow(f, "publish") })
			}
		})
		return
	}
	if state != "merge" {
		return
	}
	repo := a.repoByID(f.RepoID)
	if repo == nil || repo.RemoteHost != "github.com" || repo.RemoteSlug == "" {
		return
	}
	branch := a.flowCheckout(f, 0).Branch
	if branch == "" {
		branch = f.Base
	}
	meta := repo.RemoteSlug + " · " + branch + " → " + f.Base + " · " + truncateRunes(f.Reviewed, 10)
	components.Inset(p).Style(s.Padding(12), s.Gap(8)).Children(func() {
		ui.Text(meta).Tooltip(meta).Style(s.Width(s.Fill), s.MinWidth(0), s.SingleLine(true), s.Font(p.EffectiveMonoFont()), s.FontSize(12), s.TextColor(p.TextSecondary))
		components.TextField(p, "pr-title-"+f.ID, a.flowPRTitle(f), a.t("flow.prTitle"))
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			a.flowConfirm(p, "publish-"+f.ID, a.t("flow.publish"), func() { a.deliverFlow(f, "publish") })
		})
	})
}
