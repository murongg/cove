package coveui

import (
	"strings"

	"cove/internal/agent"
	"cove/internal/components"

	"github.com/egoist/mygo/ui"
)

// ModelPickerState tracks the floating Agent/Model selector popover and its
// cascading Thinking-effort side submenu. Blank tabs pick both vendor agent and
// model; active sessions stay bound to their vendor agent (matching Orca) and
// offer a one-click handoff to open another agent in the same worktree.
type ModelPickerState struct {
	Open        bool
	ForSettings bool
	PaneID      string
	TabID       string
	IsBlankTab  bool
	Provider    Provider
	Anchor      ui.Rect
	SubmenuIdx  int     // Index in choices whose Thinking-effort side card is open (-1 = none)
	SubmenuTopY float32 // Vertical alignment anchor for the floating Thinking-effort card
}

func (a *App) modelsForProvider(p Provider) []agent.ModelChoice {
	if p == "" {
		return nil
	}
	if list := a.ProviderModels[p]; len(list) > 0 {
		return list
	}
	return agent.DefaultModels(agent.Provider(p))
}

func (a *App) canSelectAgent(p Provider) bool {
	_, installed := a.isCLIInstalled(p)
	return a.EnabledAgents[p] && installed
}

func (a *App) selectableAgents() []modelOption {
	var agents []modelOption
	for _, opt := range availableModels {
		if a.canSelectAgent(opt.Provider) {
			agents = append(agents, opt)
		}
	}
	return agents
}

func (a *App) preferredAgent(agents []modelOption) modelOption {
	for _, opt := range agents {
		if opt.Provider == a.LastProvider {
			return opt
		}
	}
	if len(agents) > 0 {
		return agents[0]
	}
	return modelOption{}
}

func (a *App) syncBlankAgent(tab *ChatTab) modelOption {
	agents := a.selectableAgents()
	for _, opt := range agents {
		if opt.Provider == tab.NewProvider {
			return opt
		}
	}
	opt := a.preferredAgent(agents)
	if opt.Provider != tab.NewProvider {
		// Model IDs and permission modes belong to the selected provider.
		tab.NewProvider = opt.Provider
		tab.NewModelID = a.defaultModelIDFor(opt.Provider)
		tab.NewEffort = a.defaultEffortFor(opt.Provider)
		tab.NewMode = agent.DefaultPermissionMode(agent.Provider(opt.Provider))
	}
	return opt
}

func (a *App) agentUnavailableLabel(c *ui.Context, p Provider) string {
	if p == "" {
		return a.t(c, "cli.noAvailableAgent")
	}
	return a.tf(c, "cli.agentNotDetected", map[string]any{"agent": providerDisplayName(p)})
}

func (a *App) renderAgentUnavailable(c *ui.Context, pal components.Palette, p Provider) {
	ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
		ui.Text(c, a.agentUnavailableLabel(c, p)).FontSize(12).TextColor(pal.TextSecondary)
		if components.GhostButton(c, pal, a.t(c, "cli.openAgentSettings"), icons.sliders, pal.Text, false) {
			a.closeModelPicker()
			a.SettingsSearch = ""
			a.SettingsSection = settingsSecAgents
			a.OpenSettings()
		}
	})
}

func (a *App) defaultModelIDFor(p Provider) string {
	if a.DefaultModels == nil {
		return ""
	}
	return a.DefaultModels[p]
}

func (a *App) defaultEffortFor(p Provider) string {
	if a.DefaultEfforts == nil {
		return ""
	}
	return a.DefaultEfforts[p]
}

func providerDisplayName(p Provider) string {
	for _, m := range availableModels {
		if m.Provider == p {
			return m.Name
		}
	}
	return string(p)
}

func (a *App) localizedEffortLabel(c *ui.Context, level, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "low":
		return a.t(c, "model.effort.low")
	case "medium":
		return a.t(c, "model.effort.medium")
	case "high":
		return a.t(c, "model.effort.high")
	case "xhigh", "extra_high", "extra-high":
		return a.t(c, "model.effort.xhigh")
	case "max":
		return a.t(c, "model.effort.max")
	case "ultra":
		return a.t(c, "model.effort.ultra")
	default:
		if fallback != "" {
			return fallback
		}
		return level
	}
}

func (a *App) modelDisplayLabel(c *ui.Context, p Provider, modelID, effort string) (baseLabel, effortLabel string) {
	if strings.TrimSpace(modelID) == "" {
		return a.t(c, "model.default"), ""
	}
	for _, m := range a.modelsForProvider(p) {
		if matched, activeLvl := m.MatchesModel(modelID, effort); matched {
			if activeLvl != "" {
				return m.Label, a.localizedEffortLabel(c, activeLvl, activeLvl)
			}
			return m.Label, ""
		}
	}
	if effort != "" {
		return modelID, a.localizedEffortLabel(c, effort, effort)
	}
	return modelID, ""
}

// composerModelLabel formats the concise pill label shown on the composer bar,
// e.g. "Claude", "Claude Opus · High", or "Gemini 4 Neon · High".
func (a *App) composerModelLabel(c *ui.Context, p Provider, modelID, effort string, compact bool) string {
	provName := providerDisplayName(p)
	if compact {
		if modelID != "" {
			return truncateRunes(modelID, 12)
		}
		return provName
	}
	if strings.TrimSpace(modelID) == "" {
		return provName
	}
	baseLbl, effLbl := a.modelDisplayLabel(c, p, modelID, effort)
	name := baseLbl
	if !strings.HasPrefix(strings.ToLower(name), strings.ToLower(provName)) && p != ProviderAntigravity && p != ProviderOpenCode && p != ProviderHermes {
		name = provName + " · " + name
	}
	if effLbl != "" {
		return truncateRunes(name, 16) + " · " + effLbl
	}
	return truncateRunes(name, 20)
}

// SimplePickerState tracks the lightweight floating dropdown for selecting a
// repository, base branch, or permission mode on the composer bar.
type SimplePickerState struct {
	Open   bool
	Kind   string // "repo", "branch", or "mode"
	PaneID string
	TabID  string
	Anchor ui.Rect
}

// anchoredPopoverCard places a floating popover directly above anchor by
// pinning its bottom edge (never setting both Top and Bottom, which would
// stretch the card in absolute layout). Falling back below anchor only occurs
// when the trigger sits near the top of the window without enough vertical room.
func anchoredPopoverCard(c *ui.Context, pal components.Palette, key string, anchor ui.Rect, cardW, minAbove float32, zIndex int, winBounds ui.Rect) (ui.Element, float32, float32) {
	const pad float32 = 10
	const gap float32 = 6
	px := components.ClampX(anchor.X, cardW, pad, winBounds)
	if winBounds.H > 0 && anchor.Y >= minAbove {
		bottom := max(pad, winBounds.H-anchor.Y+gap)
		maxH := max(float32(120), anchor.Y-gap-pad)
		card := components.MenuCardBottom(c, pal, key, px, bottom, cardW, zIndex).MaxHeight(maxH)
		approxTop := max(pad, anchor.Y-gap-minAbove)
		return card, px, approxTop
	}
	py := max(pad, anchor.Y+anchor.H+gap)
	if winBounds.H > 0 && py+120+pad > winBounds.H {
		py = max(pad, winBounds.H-120-pad)
	}
	return components.MenuCard(c, pal, key, px, py, cardW, zIndex), px, py
}

func (a *App) openSimplePicker(kind string, pane *ChatPane, tab *ChatTab, anchor ui.Rect) {
	a.closeTabContextMenu()
	a.closeModelPicker()
	a.SimplePicker = SimplePickerState{
		Open:   true,
		Kind:   kind,
		PaneID: pane.ID,
		TabID:  tab.ID,
		Anchor: anchor,
	}
}

func (a *App) renderSimplePickerPopover(c *ui.Context, pal components.Palette, winBounds ui.Rect) {
	if !a.SimplePicker.Open {
		return
	}
	if c.Shortcut(0, ui.KeyEscape) {
		a.SimplePicker.Open = false
		return
	}
	_, _, tab := a.findPaneAndTab(a.SimplePicker.PaneID, a.SimplePicker.TabID)
	if tab == nil {
		a.SimplePicker.Open = false
		return
	}
	if a.SimplePicker.Kind == "mode" {
		a.renderModePickerPopover(c, pal, tab, winBounds)
		return
	}
	if len(a.Repos) == 0 {
		a.SimplePicker.Open = false
		return
	}

	const cardW float32 = 250

	if components.MenuBackdrop(c, "simple-picker-backdrop", 80) {
		a.SimplePicker.Open = false
		return
	}

	titleKey := "picker.selectRepo"
	switch a.SimplePicker.Kind {
	case "branch":
		titleKey = "picker.selectBranch"
	case "worktree":
		titleKey = "picker.selectWorktree"
	}

	card, _, _ := anchoredPopoverCard(c, pal, "simple-picker-card", a.SimplePicker.Anchor, cardW, 180, 81, winBounds)
	card.Padding(8).Gap(6).Children(func() {
		ui.Text(c, a.t(c, titleKey)).FontSize(11).FontWeight(600).TextColor(pal.TextMuted).Padding(0, 4)

		ui.Scroll(c.Key("simple-picker-scroll")).MaxHeight(196).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				if a.SimplePicker.Kind == "repo" {
					curIdx := tab.NewRepoIdx % len(a.Repos)
					for i, r := range a.Repos {
						idx := i
						selected := idx == curIdx
						row := ui.ButtonBase(c.Key("pick-repo-"+r.ID)).
							FillWidth().
							Padding(7, 9).
							Radius(8).
							Justify(ui.SpaceBetween).
							AlignItems(ui.Center).
							Gap(8).
							Cursor(ui.CursorPointer).
							Label(r.Name)
						if selected {
							row.Background(pal.SurfaceMuted)
						} else if row.Hovered() {
							row.Background(pal.SurfaceHover)
						}
						row.Children(func() {
							ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
								ui.Icon(c, icons.folder).FontSize(12).TextColor(pal.TextMuted)
								ui.Text(c, r.Name).FontSize(12).FontWeight(500).TextColor(pal.Text).SingleLine().Grow(1).MinWidth(0)
							})
							if selected {
								ui.Icon(c, icons.check).FontSize(12).TextColor(pal.Success)
							}
						})
						if row.Clicked() {
							tab.NewRepoIdx = idx
							tab.NewBranchIdx = a.preferredBranchIndex(a.Repos[idx])
							if tab.NewSessionMode == NewSessionExistingWorktree {
								tab.clearWorktreeTarget()
								a.syncExistingWorktreeTarget(tab, a.Repos[idx])
							}
							a.SimplePicker.Open = false
						}
					}
					return
				}

				repo := a.Repos[tab.NewRepoIdx%len(a.Repos)]
				if a.SimplePicker.Kind == "worktree" {
					opts := a.existingWorktreesForRepo(repo.ID)
					if len(opts) == 0 {
						ui.Text(c, a.t(c, "blank.noExistingWorktrees")).FontSize(12).TextColor(pal.TextMuted).Padding(8, 8)
						return
					}
					curKey := normalizeWorktreeKey(repo.ID, tab.TargetWorktreePath, tab.TargetBranch)
					for _, opt := range opts {
						o := opt
						key := normalizeWorktreeKey(o.RepoID, o.WorktreePath, o.Branch)
						selected := tab.TargetWorktreePath != "" && key == curKey
						row := ui.ButtonBase(c.Key("pick-wt-"+key)).
							FillWidth().
							Padding(7, 9).
							Radius(8).
							Justify(ui.SpaceBetween).
							AlignItems(ui.Center).
							Gap(8).
							Cursor(ui.CursorPointer).
							Label(o.ShortBranch)
						if selected {
							row.Background(pal.SurfaceMuted)
						} else if row.Hovered() {
							row.Background(pal.SurfaceHover)
						}
						row.Children(func() {
							ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
								ui.Icon(c, icons.branch).FontSize(12).TextColor(pal.TextMuted)
								ui.Text(c, o.ShortBranch).Font(pal.EffectiveMonoFont()).FontSize(12).TextColor(pal.Text).SingleLine().Grow(1).MinWidth(0)
							})
							if selected {
								ui.Icon(c, icons.check).FontSize(12).TextColor(pal.Success)
							}
						})
						if row.Clicked() {
							tab.NewSessionMode = NewSessionExistingWorktree
							tab.TargetRepoID = o.RepoID
							tab.TargetBranch = o.Branch
							tab.TargetBaseBranch = o.BaseBranch
							tab.TargetWorktreePath = o.WorktreePath
							tab.TargetIsDemo = o.IsDemo
							a.SimplePicker.Open = false
						}
					}
					return
				}

				branches := a.repoBranches(repo)
				curIdx := tab.NewBranchIdx % len(branches)
				for i, br := range branches {
					idx := i
					selected := idx == curIdx
					row := ui.ButtonBase(c.Key("pick-br-"+br)).
						FillWidth().
						Padding(7, 9).
						Radius(8).
						Justify(ui.SpaceBetween).
						AlignItems(ui.Center).
						Gap(8).
						Cursor(ui.CursorPointer).
						Label(br)
					if selected {
						row.Background(pal.SurfaceMuted)
					} else if row.Hovered() {
						row.Background(pal.SurfaceHover)
					}
					row.Children(func() {
						ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
							ui.Icon(c, icons.branch).FontSize(12).TextColor(pal.TextMuted)
							ui.Text(c, br).Font(pal.EffectiveMonoFont()).FontSize(12).TextColor(pal.Text).SingleLine().Grow(1).MinWidth(0)
						})
						if selected {
							ui.Icon(c, icons.check).FontSize(12).TextColor(pal.Success)
						}
					})
					if row.Clicked() {
						tab.NewBranchIdx = idx
						a.rememberRepoBranch(repo, br)
						a.SimplePicker.Open = false
					}
				}
			})
		})
	})
}

func (a *App) renderModePickerPopover(c *ui.Context, pal components.Palette, tab *ChatTab, winBounds ui.Rect) {
	var prov Provider
	var curMode agent.PermissionMode
	var boundThread *Thread
	if tab.ThreadID != "" {
		boundThread = a.threadByID(tab.ThreadID)
	}
	if boundThread != nil {
		prov = boundThread.Provider
		curMode = agent.NormalizePermissionMode(agent.Provider(prov), boundThread.Mode)
	} else {
		prov = a.syncBlankAgent(tab).Provider
		if prov == "" {
			a.SimplePicker.Open = false
			return
		}
		curMode = agent.NormalizePermissionMode(agent.Provider(prov), tab.NewMode)
	}

	choices := agent.PermissionChoices(agent.Provider(prov))
	const cardW float32 = 356

	if components.MenuBackdrop(c, "simple-picker-backdrop", 80) {
		a.SimplePicker.Open = false
		return
	}

	card, _, _ := anchoredPopoverCard(c, pal, "mode-picker-card", a.SimplePicker.Anchor, cardW, 220, 81, winBounds)
	card.Padding(10).Gap(6).Children(func() {
		ui.Row(c).FillWidth().Padding(2, 4).Gap(7).AlignItems(ui.Center).Children(func() {
			renderProviderIcon(c, prov, 14, pal)
			ui.Text(c, a.tf(c, "picker.selectModeFor", map[string]any{"agent": providerDisplayName(prov)})).
				FontSize(12).
				FontWeight(600).
				TextColor(pal.Text).
				SingleLine()
		})

		ui.Scroll(c.Key("mode-picker-scroll")).MaxHeight(320).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Gap(3).Children(func() {
				for _, ch := range choices {
					opt := ch
					selected := opt.ID == curMode
					lbl := a.t(c, opt.LabelKey)
					desc := a.t(c, opt.DescKey)

					row := ui.ButtonBase(c.Key("perm-"+string(prov)+"-"+string(opt.ID))).
						FillWidth().
						Padding(8, 10).
						Radius(9).
						Justify(ui.SpaceBetween).
						AlignItems(ui.Center).
						Gap(8).
						Cursor(ui.CursorPointer).
						Label(lbl)
					if selected {
						row.Background(pal.SurfaceMuted)
					} else if row.Hovered() {
						row.Background(pal.SurfaceHover)
					}
					row.Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
								titleCol := pal.Text
								if opt.Danger {
									titleCol = pal.Danger
								}
								ui.Text(c, lbl).FontSize(12).FontWeight(600).TextColor(titleCol).SingleLine().Shrink(0)
								ui.Text(c, opt.FlagHint).Font(pal.EffectiveMonoFont()).FontSize(10).TextColor(pal.TextMuted).SingleLine().Grow(1).MinWidth(0)
							})
							ui.Text(c, desc).FontSize(11).TextColor(pal.TextMuted)
						})
						if selected {
							checkCol := pal.Success
							if opt.Danger {
								checkCol = pal.Danger
							}
							ui.Icon(c, icons.check).FontSize(12).TextColor(checkCol)
						}
					})
					if row.Clicked() {
						if boundThread != nil {
							boundThread.Mode = opt.ID
							if !boundThread.IsDemo {
								a.savePreferences()
							}
						} else {
							tab.NewMode = opt.ID
						}
						a.SimplePicker.Open = false
					}
				}
			})
		})
	})
}

func (a *App) openModelPicker(pane *ChatPane, tab *ChatTab, isBlank bool, curProv Provider, curModelID, curEffort string, anchor ui.Rect) {
	a.closeTabContextMenu()
	a.SimplePicker.Open = false
	a.ModelPicker = ModelPickerState{
		Open:       true,
		PaneID:     pane.ID,
		TabID:      tab.ID,
		IsBlankTab: isBlank,
		Provider:   curProv,
		Anchor:     anchor,
		SubmenuIdx: -1,
	}
	_ = curModelID
	_ = curEffort
}

func (a *App) closeModelPicker() {
	a.ModelPicker.Open = false
	a.ModelPicker.ForSettings = false
	a.ModelPicker.SubmenuIdx = -1
}

func (a *App) openSettingsModelPicker(prov Provider, anchor ui.Rect) {
	a.LangPicker.Open = false
	a.closeFontPicker()
	if _, installed := a.isCLIInstalled(prov); !installed {
		a.closeModelPicker()
		return
	}
	if a.ModelPicker.Open && a.ModelPicker.ForSettings && a.ModelPicker.Provider == prov {
		a.closeModelPicker()
		return
	}
	a.ModelPicker = ModelPickerState{
		Open:        true,
		ForSettings: true,
		Provider:    prov,
		Anchor:      anchor,
		SubmenuIdx:  -1,
	}
}

// setDefaultModelForProvider updates a single agent's persisted default model
// and thinking effort without disturbing LastProvider, and syncs open blank
// tabs that were still tracking the previous default for that agent.
func (a *App) setDefaultModelForProvider(prov Provider, modelID, effort string) {
	if prov == "" {
		return
	}
	modelID = strings.TrimSpace(modelID)
	effort = strings.TrimSpace(effort)
	if modelID == "" {
		effort = ""
	}
	if a.DefaultModels == nil {
		a.DefaultModels = map[Provider]string{}
	}
	if a.DefaultEfforts == nil {
		a.DefaultEfforts = map[Provider]string{}
	}
	prevModel := a.DefaultModels[prov]
	prevEffort := a.DefaultEfforts[prov]
	if modelID == "" {
		delete(a.DefaultModels, prov)
		delete(a.DefaultEfforts, prov)
	} else {
		a.DefaultModels[prov] = modelID
		if effort == "" {
			delete(a.DefaultEfforts, prov)
		} else {
			a.DefaultEfforts[prov] = effort
		}
	}

	// Propagate to untouched blank tabs bound to this provider so returning
	// from Settings immediately reflects the newly configured default.
	for _, pane := range a.Panes {
		for _, tab := range pane.Tabs {
			if tab.ThreadID != "" {
				continue
			}
			tabProv := a.syncBlankAgent(tab).Provider
			if tabProv != prov {
				continue
			}
			if (tab.NewModelID == prevModel && tab.NewEffort == prevEffort) || (tab.NewModelID == "" && tab.NewEffort == "") {
				tab.NewModelID = modelID
				tab.NewEffort = effort
			}
		}
	}

	a.savePreferences()
}

// settingsDefaultModelDisplay formats the current default model label and brand
// icon for an agent's dropdown trigger in Settings -> Agents.
func (a *App) settingsDefaultModelDisplay(c *ui.Context, pal components.Palette, prov Provider) (string, *ui.SVG, ui.Color) {
	modelID := a.defaultModelIDFor(prov)
	effort := a.defaultEffortFor(prov)
	baseLbl, effLbl := a.modelDisplayLabel(c, prov, modelID, effort)
	label := baseLbl
	if effLbl != "" {
		label = baseLbl + " · " + effLbl
	}
	iconKind := string(prov)
	if strings.TrimSpace(modelID) != "" {
		for _, ch := range a.modelsForProvider(prov) {
			if matched, _ := ch.MatchesModel(modelID, effort); matched && ch.IconKind != "" {
				iconKind = ch.IconKind
				break
			}
		}
	}
	ic, col := modelIconAndColor(iconKind, pal)
	return label, ic, col
}

func (a *App) applyPickedModel(c *ui.Context, prov Provider, modelID, effort string) {
	modelID = strings.TrimSpace(modelID)
	effort = strings.TrimSpace(effort)
	if a.DefaultModels == nil {
		a.DefaultModels = map[Provider]string{}
	}
	if a.DefaultEfforts == nil {
		a.DefaultEfforts = map[Provider]string{}
	}

	_, _, tab := a.findPaneAndTab(a.ModelPicker.PaneID, a.ModelPicker.TabID)
	if tab != nil {
		if a.ModelPicker.IsBlankTab || tab.ThreadID == "" {
			tab.NewProvider = prov
			tab.NewModelID = modelID
			tab.NewEffort = effort
			tab.NewMode = agent.NormalizePermissionMode(agent.Provider(prov), tab.NewMode)
			a.rememberModelSelection(prov, modelID, effort, false)
		} else if th := a.threadByID(tab.ThreadID); th != nil {
			// Active sessions remain bound to their original vendor so CLI session
			// resumption IDs never cross incompatible backends.
			prov = th.Provider
			th.ModelID = modelID
			th.Effort = effort
			th.ModelLabel = a.composerModelLabel(c, prov, modelID, effort, false)
			a.rememberModelSelection(prov, modelID, effort, false)
		}
	}
	a.savePreferences()
	a.closeModelPicker()
}

// handoffWorktreeToAgent opens a fresh agent session bound to targetProv in a
// new tab sharing src's exact Git worktree and branch (Orca-style handoff).
func (a *App) handoffWorktreeToAgent(c *ui.Context, pane *ChatPane, src *Thread, targetProv Provider) {
	if src == nil {
		return
	}
	modelID := a.defaultModelIDFor(targetProv)
	effort := a.defaultEffortFor(targetProv)
	displayLabel := a.composerModelLabel(c, targetProv, modelID, effort, false)

	th := &Thread{
		ID:           a.nextID("th"),
		RepoID:       src.RepoID,
		Title:        src.Title,
		Branch:       src.Branch,
		BaseBranch:   src.BaseBranch,
		WorktreePath: src.WorktreePath,
		Workspace:    src.workspaceMode(),
		Provider:     targetProv,
		ModelID:      modelID,
		Effort:       effort,
		ModelLabel:   displayLabel,
		Mode:         agent.NormalizePermissionMode(agent.Provider(targetProv), src.Mode),
		Status:       StatusReady,
		IsDemo:       src.IsDemo,
		Files:        src.Files,
	}
	a.Threads = append([]*Thread{th}, a.Threads...)
	if pane == nil {
		pane = a.focusedPane()
	}
	a.openThreadInPane(pane, th.ID)
	if !th.IsDemo {
		a.savePreferences()
		if th.hasGitRepo() {
			a.refreshThreadDiffsAsync(th, nil, false)
		}
	}
	a.closeModelPicker()
}

func (a *App) renderModelPickerPopover(c *ui.Context, pal components.Palette, winBounds ui.Rect) {
	if !a.ModelPicker.Open || a.ModelPicker.ForSettings {
		return
	}
	if c.Shortcut(0, ui.KeyEscape) {
		a.closeModelPicker()
		return
	}

	pane, _, tab := a.findPaneAndTab(a.ModelPicker.PaneID, a.ModelPicker.TabID)
	if tab == nil {
		a.closeModelPicker()
		return
	}

	isBlank := a.ModelPicker.IsBlankTab || tab.ThreadID == ""
	var boundThread *Thread
	var activeProv Provider
	var activeModelID, activeEffort string
	if isBlank {
		activeProv = a.syncBlankAgent(tab).Provider
		activeModelID = tab.NewModelID
		if activeModelID == "" {
			activeModelID = a.defaultModelIDFor(activeProv)
		}
		activeEffort = tab.NewEffort
		if activeEffort == "" {
			activeEffort = a.defaultEffortFor(activeProv)
		}
	} else {
		boundThread = a.threadByID(tab.ThreadID)
		if boundThread == nil {
			a.closeModelPicker()
			return
		}
		activeProv = boundThread.Provider
		activeModelID = boundThread.ModelID
		activeEffort = boundThread.Effort
	}

	agents := a.selectableAgents()
	cardW := float32(318)
	if isBlank {
		switch {
		case len(agents) >= 5:
			cardW = 472
		case len(agents) > 3:
			cardW = 384
		}
	}

	if components.MenuBackdrop(c, "model-picker-backdrop", 80) {
		a.closeModelPicker()
		return
	}

	viewingProv := activeProv
	if isBlank && a.canSelectAgent(a.ModelPicker.Provider) {
		viewingProv = a.ModelPicker.Provider
	}

	_, installed := a.isCLIInstalled(viewingProv)
	var choices []agent.ModelChoice
	if installed {
		choices = a.modelsForProvider(viewingProv)
	}
	if a.ModelPicker.SubmenuIdx >= len(choices) {
		a.ModelPicker.SubmenuIdx = -1
	}

	card, px, py := anchoredPopoverCard(c, pal, "model-picker-card", a.ModelPicker.Anchor, cardW, 240, 81, winBounds)
	card.Padding(10).Gap(8).Children(func() {
		if viewingProv == "" {
			a.renderAgentUnavailable(c, pal, "")
			return
		}
		if isBlank && len(agents) > 1 {
			ui.Text(c, a.t(c, "model.pickerTitle")).
				FontSize(12).
				FontWeight(600).
				TextColor(pal.TextMuted).
				Padding(0, 4)

			provIdx := 0
			provLabels := make([]string, len(agents))
			for i, m := range agents {
				provLabels[i] = m.Name
				if m.Provider == viewingProv {
					provIdx = i
				}
			}
			prevIdx := provIdx
			components.Segmented(c, pal, &provIdx, true, provLabels...)
			if provIdx != prevIdx {
				a.ModelPicker.Provider = agents[provIdx].Provider
				a.ModelPicker.SubmenuIdx = -1
				viewingProv = a.ModelPicker.Provider
				choices = a.modelsForProvider(viewingProv)
			}
		} else {
			ui.Row(c).FillWidth().Padding(2, 4).Gap(7).AlignItems(ui.Center).Children(func() {
				renderProviderIcon(c, viewingProv, 14, pal)
				ui.Text(c, a.tf(c, "model.selectModelFor", map[string]any{"agent": providerDisplayName(viewingProv)})).
					FontSize(12).
					FontWeight(600).
					TextColor(pal.Text).
					SingleLine()
			})
		}

		if !installed {
			a.renderAgentUnavailable(c, pal, viewingProv)
		}
		a.renderModelChoiceList(c, pal, "mdl-", viewingProv, choices, activeProv, activeModelID, activeEffort, py, 210, func(modelID, effort string) {
			a.applyPickedModel(c, viewingProv, modelID, effort)
		})

		if !isBlank && boundThread != nil {
			var others []modelOption
			for _, m := range agents {
				if m.Provider != viewingProv {
					others = append(others, m)
				}
			}
			if len(others) > 0 {
				components.MenuDivider(c, pal)
				ui.Column(c).FillWidth().Gap(6).Padding(2, 2, 0, 2).Children(func() {
					ui.Text(c, a.t(c, "model.handoffTitle")).FontSize(11).TextColor(pal.TextMuted).SingleLine()
					ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
						for _, other := range others {
							o := other
							if brandSecondaryButton(c, pal, o.Name, o.Provider) {
								a.handoffWorktreeToAgent(c, pane, boundThread, o.Provider)
							}
						}
					})
				})
			}
		}
	})

	// Floating Thinking-effort cascading side submenu card (matches reference design).
	a.renderThinkingEffortSubmenu(c, pal, "eff-", viewingProv, choices, activeProv, activeModelID, activeEffort, px, py, cardW, 82, winBounds, func(modelID, effort string) {
		a.applyPickedModel(c, viewingProv, modelID, effort)
	})
}

// renderSettingsModelPickerPopover renders the floating default-model selector
// anchored to an agent's Default model dropdown inside Settings -> Agents.
func (a *App) renderSettingsModelPickerPopover(c *ui.Context, pal components.Palette, winBounds ui.Rect) {
	if !a.ModelPicker.Open || !a.ModelPicker.ForSettings {
		return
	}
	prov := a.ModelPicker.Provider
	if _, installed := a.isCLIInstalled(prov); !installed {
		a.closeModelPicker()
		return
	}
	choices := a.modelsForProvider(prov)
	if a.ModelPicker.SubmenuIdx >= len(choices) {
		a.ModelPicker.SubmenuIdx = -1
	}

	activeModelID := a.defaultModelIDFor(prov)
	activeEffort := a.defaultEffortFor(prov)

	const cardW float32 = 304
	const pad float32 = 12
	const gap float32 = 6
	anchor := a.ModelPicker.Anchor
	rawX := anchor.X
	if anchor.W > 0 {
		rawX = anchor.X + anchor.W - cardW
	}

	ui.Overlay(c, func() {
		if components.MenuBackdrop(c, "settings-model-picker-backdrop", 115) {
			a.closeModelPicker()
			return
		}

		// Prefer opening below the trigger like standard Settings dropdowns, but
		// flip upward with explicit Top(py) when near the bottom of the window
		// (ui.Overlay does not guarantee full-viewport bottom anchoring).
		listH := min(float32(230), float32(len(choices)*35+max(0, len(choices)-1)*2))
		estH := float32(54) + listH
		rawY := anchor.Y + anchor.H + gap
		if winBounds.H > 0 && rawY+estH+pad > winBounds.H && anchor.Y >= estH+gap+pad {
			rawY = anchor.Y - gap - estH
		}
		px, py := components.ClampPosition(rawX, rawY, cardW, estH, pad, winBounds)
		card := components.MenuCard(c, pal, "settings-model-picker-card", px, py, cardW, 116)

		onSelect := func(modelID, effort string) {
			a.setDefaultModelForProvider(prov, modelID, effort)
			a.closeModelPicker()
		}

		card.Padding(10).Gap(8).Children(func() {
			ui.Row(c).FillWidth().Padding(2, 4).Gap(7).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
					renderProviderIcon(c, prov, 14, pal)
					ui.Text(c, a.tf(c, "model.selectModelFor", map[string]any{"agent": providerDisplayName(prov)})).
						FontSize(12).
						FontWeight(600).
						TextColor(pal.Text).
						SingleLine()
				})
				if prov == ProviderCodex || prov == ProviderAntigravity || prov == ProviderOpenCode || prov == ProviderHermes {
					refBtn := ui.ButtonBase(c.Key("set-refresh-models-"+string(prov))).
						Size(22, 22).
						Radius(6).
						Center().
						Cursor(ui.CursorPointer).
						Label(a.t(c, "newWorktree.refreshModels"))
					if refBtn.Hovered() {
						refBtn.Background(pal.SurfaceHover)
					}
					refBtn.Children(func() {
						ui.Icon(c, icons.refresh).FontSize(12).TextColor(pal.TextMuted)
					})
					if refBtn.Clicked() {
						a.refreshModelsForProviderAsync(prov)
					}
				}
			})

			a.renderModelChoiceList(c, pal, "set-mdl-", prov, choices, prov, activeModelID, activeEffort, py, 230, onSelect)
		})

		a.renderThinkingEffortSubmenu(c, pal, "set-eff-", prov, choices, prov, activeModelID, activeEffort, px, py, cardW, 117, winBounds, onSelect)
	})
}

func (a *App) renderModelChoiceList(
	c *ui.Context,
	pal components.Palette,
	keyPrefix string,
	viewingProv Provider,
	choices []agent.ModelChoice,
	activeProv Provider,
	activeModelID, activeEffort string,
	fallbackY, maxH float32,
	onSelect func(modelID, effort string),
) {
	ui.Scroll(c.Key(keyPrefix + "scroll")).MaxHeight(maxH).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			for i, ch := range choices {
				idx := i
				choice := ch
				matched, matchedEffort := choice.MatchesModel(activeModelID, activeEffort)
				selected := viewingProv == activeProv && matched
				hasEfforts := len(choice.Efforts) > 0
				subOpen := a.ModelPicker.SubmenuIdx == idx

				label := choice.Label
				if choice.ID == "" {
					label = a.t(c, "model.default")
				}
				ic, icColor := modelIconAndColor(choice.IconKind, pal)

				// Inline muted effort hint beside the model name (e.g. "Gemini 4 Neon  High").
				inlineEffort := ""
				if hasEfforts {
					lvl := choice.DefaultEffort
					if selected && matchedEffort != "" {
						lvl = matchedEffort
					}
					if lvl != "" {
						inlineEffort = a.localizedEffortLabel(c, lvl, lvl)
					}
				}

				row := ui.ButtonBase(c.Key(keyPrefix+string(viewingProv)+"-"+choice.ID)).
					FillWidth().
					Padding(8, 10).
					Radius(9).
					Justify(ui.SpaceBetween).
					AlignItems(ui.Center).
					Gap(8).
					Cursor(ui.CursorPointer).
					Label(label)
				if subOpen || selected {
					row.Background(pal.SurfaceMuted)
				} else if row.Hovered() {
					row.Background(pal.SurfaceHover)
				}
				row.Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
						renderBrandIcon(c, ic, 14, icColor)
						ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(pal.Text).SingleLine()
						if inlineEffort != "" {
							ui.Text(c, inlineEffort).FontSize(12).TextColor(pal.TextMuted).SingleLine()
						}
					})
					if hasEfforts {
						ui.Icon(c, icons.chevronR).FontSize(12).TextColor(pal.TextMuted)
					} else if selected {
						ui.Icon(c, icons.check).FontSize(12).TextColor(pal.Success)
					}
				})

				if row.Hovered() {
					if hasEfforts {
						a.ModelPicker.SubmenuIdx = idx
						if rb := row.Bounds(); rb.H > 0 {
							a.ModelPicker.SubmenuTopY = rb.Y
						} else {
							a.ModelPicker.SubmenuTopY = fallbackY + 44
						}
					} else {
						a.ModelPicker.SubmenuIdx = -1
					}
				}
				if row.Clicked() {
					if hasEfforts {
						a.ModelPicker.SubmenuIdx = idx
						if rb := row.Bounds(); rb.H > 0 {
							a.ModelPicker.SubmenuTopY = rb.Y
						} else {
							a.ModelPicker.SubmenuTopY = fallbackY + 44
						}
					} else {
						onSelect(choice.ID, "")
					}
				}
			}
		})
	})
}

func (a *App) renderThinkingEffortSubmenu(
	c *ui.Context,
	pal components.Palette,
	keyPrefix string,
	viewingProv Provider,
	choices []agent.ModelChoice,
	activeProv Provider,
	activeModelID, activeEffort string,
	px, py, cardW float32,
	zIndex int,
	winBounds ui.Rect,
	onSelect func(modelID, effort string),
) {
	if a.ModelPicker.SubmenuIdx < 0 || a.ModelPicker.SubmenuIdx >= len(choices) {
		return
	}
	ch := choices[a.ModelPicker.SubmenuIdx]
	if len(ch.Efforts) == 0 {
		return
	}
	const subW float32 = 178
	subH := float32(46 + len(ch.Efforts)*34)
	subX := px + cardW + 6
	if winBounds.W > 0 && subX+subW+10 > winBounds.W {
		subX = max(10, px-subW-6)
	}
	subY := a.ModelPicker.SubmenuTopY - 8
	if subY < 10 {
		subY = py
	}
	subX, subY = components.ClampPosition(subX, subY, subW, subH, 10, winBounds)

	matched, matchedEffort := ch.MatchesModel(activeModelID, activeEffort)
	isActiveGroup := viewingProv == activeProv && matched

	components.MenuCard(c, pal, keyPrefix+"card", subX, subY, subW, zIndex).Padding(8).Gap(4).Children(func() {
		ui.Row(c).FillWidth().Padding(4, 8, 6, 8).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, a.t(c, "model.thinkingEffort")).FontSize(12).FontWeight(500).TextColor(pal.TextMuted).SingleLine()
			ui.Icon(c, icons.info).FontSize(13).TextColor(pal.TextMuted)
		})

		for _, eff := range ch.Efforts {
			opt := eff
			optLabel := a.localizedEffortLabel(c, opt.Level, opt.Label)
			checked := isActiveGroup && strings.EqualFold(matchedEffort, opt.Level)

			row := ui.ButtonBase(c.Key(keyPrefix+ch.ID+"-"+opt.Level)).
				FillWidth().
				Padding(7, 8).
				Radius(8).
				Justify(ui.SpaceBetween).
				AlignItems(ui.Center).
				Gap(8).
				Cursor(ui.CursorPointer).
				Label(optLabel)
			if row.Hovered() {
				row.Background(pal.SurfaceHover)
			}
			row.Children(func() {
				weight := 400
				if checked {
					weight = 600
				}
				ui.Text(c, optLabel).FontSize(13).FontWeight(weight).TextColor(pal.Text).SingleLine()
				if checked {
					ui.Icon(c, icons.check).FontSize(13).TextColor(pal.Text)
				}
			})
			if row.Clicked() {
				targetID := ch.ID
				if opt.ModelID != "" {
					targetID = opt.ModelID
				}
				onSelect(targetID, opt.Level)
			}
		}
	})
}
