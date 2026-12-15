package coveui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"cove/internal/bots"
	"cove/internal/components"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type botGoalEditor struct {
	bot, edit, helper, expanded string
	helperCreatedAt             time.Time
	draft                       *ui.Signal[string]
	mode, limit                 *ui.Signal[int]
	limits                      []int
}

func (e *botGoalEditor) open(botID string, g bots.Goal) {
	*e = botGoalEditor{bot: botID, edit: g.ID, helper: g.Helper, helperCreatedAt: g.HelperCreatedAt, draft: ui.NewSignal(g.Objective)}
}

func (a *App) renderBotGoals(pal components.Palette, b *bots.Bot, board bots.GoalBoard, peers []*bots.Bot, e *botGoalEditor, composer *ui.Signal[string], refresh func(), apply func(bots.GoalChange, func())) {
	if e.bot != b.ID {
		*e = botGoalEditor{bot: b.ID}
	}
	t := func(key string) string { return a.t("bots.goals." + key) }
	modes := []string{"passive", "suggest", "auto"}
	if board.Mode == "" {
		board.Mode = "suggest"
		board.Limit = 6
	}
	if board.Day != time.Now().Format(time.DateOnly) {
		board.Used = 0
	}
	closeEditor := func() { *e = botGoalEditor{bot: b.ID}; refresh() }
	hint := func(label string) {
		ui.Text(label).Style(s.Width(s.Fill), s.TextColor(pal.TextSecondary), s.FontSize(12))
	}
	button := func(key, label string, click func()) {
		components.GhostButton(pal, label, nil, pal.TextSecondary, false).Key("goal-" + b.ID + "-" + key).OnClick(click)
	}
	row := func(children func()) {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(4)).Children(children)
	}
	supported := bots.SupportsGoals(b.Provider)
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
		ui.Text(t("title")).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted))
		button("settings", t("settings"), func() {
			if e.mode != nil {
				e.mode = nil
				refresh()
				return
			}
			e.mode = ui.NewSignal(max(0, slices.Index(modes, board.Mode)))
			// The API accepts every limit from 1 to 24. Keep the selection stable across refreshes.
			e.limits = []int{1, 3, 6, 12, 24}
			i, found := slices.BinarySearch(e.limits, board.Limit)
			if !found {
				e.limits = slices.Insert(e.limits, i, board.Limit)
			}
			e.limit = ui.NewSignal(i)
			refresh()
		})
		if supported && e.draft == nil {
			button("new", t("new"), func() { e.open(b.ID, bots.Goal{}); refresh() })
		}
	})
	if !supported {
		hint(t("unsupported"))
	}
	if e.mode != nil {
		components.Card(pal).Key("goal-settings-" + b.ID).Style(s.Padding(12)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				components.Segmented(pal, e.mode, true, t("passive"), t("suggest"), t("auto"))
				ui.Dynamic(func() { hint(t(modes[e.mode.Get()] + "Hint")) })
				hint(t("budget"))
				var labels []string
				for _, n := range e.limits {
					labels = append(labels, strconv.Itoa(n))
				}
				components.Segmented(pal, e.limit, true, labels...)
				row(func() {
					components.PrimaryButton(pal, a.t("common.save"), nil).Key("goal-save-settings-" + b.ID).OnClick(func() {
						apply(bots.GoalChange{Action: "settings", Mode: modes[e.mode.Peek()], Limit: e.limits[e.limit.Peek()]}, func() { e.mode = nil; refresh() })
					})
					button("cancel-settings", a.t("common.cancel"), func() { e.mode = nil; refresh() })
				})
			})
		})
	} else if len(board.Goals) > 0 || e.draft != nil {
		hint(fmt.Sprintf("%s · %s %d/%d", t(board.Mode), t("today"), board.Used, board.Limit))
	}
	if e.draft != nil {
		if e.helper != "" && !slices.ContainsFunc(peers, func(peer *bots.Bot) bool {
			return peer.ID == e.helper && peer.CreatedAt.Equal(e.helperCreatedAt) && !peer.Paused && bots.SupportsGoals(peer.Provider)
		}) {
			e.helper, e.helperCreatedAt = "", time.Time{}
		}
		components.Inset(pal).Key("goal-form-" + b.ID).Style(s.Padding(10)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				components.TextArea(pal, "goal-input-"+b.ID, e.draft, t("placeholder")).Style(s.Width(s.Fill))
				if board.Mode == "auto" && len(peers) > 1 {
					hint(t("helper"))
					row(func() {
						for _, peer := range peers {
							if peer.ID == b.ID || peer.Paused || !bots.SupportsGoals(peer.Provider) {
								continue
							}
							components.GhostButton(pal, peer.Name, nil, pal.TextSecondary, e.helper == peer.ID).Key("goal-peer-" + b.ID + "-" + peer.ID).OnClick(func() {
								if e.helper == peer.ID {
									e.helper, e.helperCreatedAt = "", time.Time{}
								} else {
									e.helper, e.helperCreatedAt = peer.ID, peer.CreatedAt
								}
								refresh()
							})
						}
					})
				}
				row(func() {
					label, action := t("create"), "create"
					if e.edit != "" {
						label, action = a.t("common.save"), "edit"
					}
					components.PrimaryButton(pal, label, nil).Key("goal-submit-" + b.ID).OnClick(func() {
						if text := strings.TrimSpace(e.draft.Peek()); text != "" {
							draft := e.draft
							apply(bots.GoalChange{Action: action, ID: e.edit, Objective: text, Helper: e.helper, HelperCreatedAt: e.helperCreatedAt}, func() {
								if draft == e.draft {
									closeEditor()
								}
							})
						}
					})
					button("cancel", a.t("common.cancel"), closeEditor)
				})
			})
		})
	}
	for _, g := range board.Goals {
		components.Card(pal).Key("goal-" + b.ID + "-" + g.ID).Style(s.Padding(12)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(7)).Children(func() {
				ui.Text(g.Objective).Style(s.Width(s.Fill), s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
				status := a.t("goal.active")
				switch {
				case g.Status == "done":
					status = a.t("goal.complete")
				case g.Status == "stopped":
					status = t("stopped")
				case g.Status == "paused" || b.Paused || board.Mode == "passive":
					status = a.t("goal.paused")
				case g.RunID != "":
					status = a.t("status.running")
				case board.Used >= board.Limit:
					status = a.t("goal.budgetLimited")
				case !g.NextRun.IsZero():
					status = t("nextRun") + " · " + g.NextRun.Local().Format("01-02 15:04")
				}
				if g.Helper != "" {
					status += " · " + g.Helper
				}
				hint(status)
				if g.Error != "" {
					ui.Text(g.Error).Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(pal.Warning))
				}
				if len(g.Journal) > 0 {
					last := g.Journal[0]
					if last.Finding != "" {
						hint(t("finding") + " · " + last.Finding)
					}
					if last.Next != "" {
						hint(t("next") + " · " + last.Next)
					} else {
						hint(last.Progress)
					}
				}
				action := func(key, label string) {
					button(g.ID+"-"+key, label, func() { apply(bots.GoalChange{Action: key, ID: g.ID, Text: g.Skill}, nil) })
				}
				row(func() {
					if g.Status == "active" || g.Status == "paused" {
						if g.Status == "active" {
							action("pause", a.t("goal.pause"))
						} else {
							action("resume", a.t("goal.resume"))
						}
						button(g.ID+"-edit", a.t("approval.edit"), func() { e.open(b.ID, g); refresh() })
						action("stop", a.t("chat.stop"))
					} else {
						action("remove", a.t("bots.auto.deleteBtn"))
					}
					if len(g.Journal) > 0 {
						button(g.ID+"-journal", t("journal"), func() {
							if e.expanded == g.ID {
								e.expanded = ""
							} else {
								e.expanded = g.ID
							}
							refresh()
						})
					}
				})
				if len(g.Journal) > 0 && g.Journal[0].Proposal != "" && supported {
					proposal := g.Journal[0].Proposal
					hint(t("proposal") + " · " + proposal)
					button(g.ID+"-adopt", t("adopt"), func() { e.open(b.ID, bots.Goal{Objective: proposal}); refresh() })
				}
				if g.Skill != "" {
					hint(t("skill") + " · " + g.Skill)
					row(func() { action("accept", t("accept")); action("dismiss", t("dismiss")) })
				}
				if e.expanded == g.ID {
					for i, entry := range g.Journal {
						components.Inset(pal).Key(fmt.Sprintf("goal-log-%s-%d", g.ID, i)).Style(s.Padding(10)).Children(func() {
							ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
								hint(entry.At.Local().Format("01-02 15:04") + " · " + entry.Plan)
								ui.Text(entry.Progress).Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(pal.Text))
								if entry.Reflection != "" {
									hint(t("reflection") + " · " + entry.Reflection)
								}
								if i > 0 && entry.Proposal != "" {
									hint(t("proposal") + " · " + entry.Proposal)
								}
								if i > 0 && entry.Finding != "" {
									hint(entry.Finding)
								}
								if entry.Source != "" {
									hint(entry.Source)
								}
								if entry.Next != "" {
									if i > 0 {
										hint(t("next") + " · " + entry.Next)
									}
									if i == 0 && composer != nil {
										button(g.ID+"-compose", t("compose"), func() { composer.Set(strings.TrimSpace(composer.Peek() + "\n" + entry.Next)) })
									}
								}
							})
						})
					}
				}
			})
		})
	}
}
