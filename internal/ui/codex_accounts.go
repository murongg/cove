package coveui

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"cove/internal/agent"
	"cove/internal/components"
	"cove/internal/config"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func normalizeCodexAccounts(in []config.CodexAccount) []config.CodexAccount {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]config.CodexAccount, 0, len(in))
	for _, acc := range in {
		id := strings.TrimSpace(acc.ID)
		name := strings.TrimSpace(acc.Name)
		home := strings.TrimSpace(acc.CodexHome)
		if id == "" || name == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, config.CodexAccount{
			ID:        id,
			Name:      name,
			CodexHome: home,
		})
	}
	return out
}

func (a *App) findCodexAccount(id string) *config.CodexAccount {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	for i := range a.CodexAccounts {
		if a.CodexAccounts[i].ID == id {
			return &a.CodexAccounts[i]
		}
	}
	return nil
}

// effectiveCodexAccountID resolves the Codex account ID for th (falling back to
// the global DefaultCodexAccount when the thread has no explicit override or
// its referenced account was removed).
func (a *App) effectiveCodexAccountID(th *Thread) string {
	if th != nil {
		if id := strings.TrimSpace(th.CodexAccountID); id != "" && a.findCodexAccount(id) != nil {
			return id
		}
	}
	if id := strings.TrimSpace(a.DefaultCodexAccount); id != "" && a.findCodexAccount(id) != nil {
		return id
	}
	return ""
}

// effectiveCodexAccountIDForTab resolves the Codex account ID for a tab
// (bound thread when present, otherwise tab.NewCodexAccountID or default).
func (a *App) effectiveCodexAccountIDForTab(tab *ChatTab, th *Thread) string {
	if th != nil {
		return a.effectiveCodexAccountID(th)
	}
	if tab != nil {
		if id := strings.TrimSpace(tab.NewCodexAccountID); id != "" && a.findCodexAccount(id) != nil {
			return id
		}
	}
	if id := strings.TrimSpace(a.DefaultCodexAccount); id != "" && a.findCodexAccount(id) != nil {
		return id
	}
	return ""
}

// effectiveCodexHome returns the expanded CODEX_HOME directory for accountID,
// or "" when accountID is the default (~/.codex / $CODEX_HOME) account.
func (a *App) effectiveCodexHome(accountID string) string {
	acc := a.findCodexAccount(accountID)
	if acc == nil {
		return ""
	}
	return agent.ExpandCodexHome(acc.CodexHome)
}

// applyCodexAccount injects CODEX_HOME into req.Environment when req.Provider
// is ProviderCodex and accountID resolves to an isolated CODEX_HOME directory.
func (a *App) applyCodexAccount(req *agent.RunRequest, accountID string) {
	if req == nil || req.Provider != agent.ProviderCodex {
		return
	}
	dir := a.effectiveCodexHome(accountID)
	if dir == "" {
		return
	}
	base := req.Environment
	if base == nil {
		base = os.Environ()
	}
	req.Environment = agent.WithEnvVar(base, "CODEX_HOME", dir)
}

func (a *App) codexAccountAuth(accountID string) agent.CodexAuthInfo {
	if a.codexAuthByAccount != nil {
		if info, ok := a.codexAuthByAccount[accountID]; ok {
			return info
		}
	}
	return agent.CodexAuthInfo{State: agent.AuthStateUnknown}
}

func (a *App) codexAccountLabel(accountID string) string {
	if acc := a.findCodexAccount(accountID); acc != nil {
		return acc.Name
	}
	if info := a.codexAccountAuth(""); info.Email != "" {
		return info.Email
	}
	return a.t("settings.agents.codexAccountDefault")
}

func (a *App) codexAccountCompactLabel(accountID string) string {
	if acc := a.findCodexAccount(accountID); acc != nil {
		return truncateRunes(acc.Name, 14)
	}
	if info := a.codexAccountAuth(""); info.Email != "" {
		local, _, _ := strings.Cut(info.Email, "@")
		if local != "" {
			return truncateRunes(local, 14)
		}
	}
	return a.t("settings.agents.codexAccountDefaultShort")
}

func defaultCodexHomeForName(name string) string {
	slug := sanitizeAccountSlug(name)
	if slug == "" {
		slug = "account"
	}
	return "~/.codex-" + slug
}

func sanitizeAccountSlug(raw string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlnum {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func (a *App) refreshCodexAccountsAuth() {
	accounts := slices.Clone(a.CodexAccounts)
	go func() {
		results := make(map[string]agent.CodexAuthInfo, len(accounts)+1)
		results[""] = agent.ProbeCodexAuth("")
		for _, acc := range accounts {
			results[acc.ID] = agent.ProbeCodexAuth(acc.CodexHome)
		}
		a.runOnUI(func() {
			a.codexAuthByAccount = results
			if def, ok := results[""]; ok && a.DefaultCodexAccount == "" {
				if a.CLIAuth == nil {
					a.CLIAuth = make(map[agent.Provider]agent.AuthStatus)
				}
				a.CLIAuth[agent.ProviderCodex] = agent.AuthStatus{
					Provider: agent.ProviderCodex,
					State:    def.State,
					Source:   def.Source,
				}
			} else if a.DefaultCodexAccount != "" {
				if sel, ok := results[a.DefaultCodexAccount]; ok {
					if a.CLIAuth == nil {
						a.CLIAuth = make(map[agent.Provider]agent.AuthStatus)
					}
					a.CLIAuth[agent.ProviderCodex] = agent.AuthStatus{
						Provider: agent.ProviderCodex,
						State:    sel.State,
						Source:   sel.Source,
					}
				}
			}
			a.markSettings()
			a.markChat()
		})
	}()
}

// AddCodexAccount adds a new isolated Codex account profile backed by codexHome.
func (a *App) AddCodexAccount(name, codexHome string) (config.CodexAccount, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return config.CodexAccount{}, errors.New("account name is required")
	}
	codexHome = strings.TrimSpace(codexHome)
	if codexHome == "" {
		codexHome = defaultCodexHomeForName(name)
	}
	acc := config.CodexAccount{
		ID:        "codex-" + strings.ToLower(rand.Text()[:8]),
		Name:      name,
		CodexHome: codexHome,
	}
	a.CodexAccounts = append(a.CodexAccounts, acc)
	a.codexAddingAccount = false
	if a.codexAccountNameEdit != nil {
		a.codexAccountNameEdit.Set("")
	}
	if a.codexAccountHomeEdit != nil {
		a.codexAccountHomeEdit.Set("")
	}
	a.savePreferences()
	a.refreshCodexAccountsAuth()
	a.markSettings()
	a.markChat()
	a.toast(a.tf("settings.agents.codexAccountAdded", map[string]any{"name": acc.Name}))
	return acc, nil
}

// RemoveCodexAccount removes the custom Codex account profile with id.
func (a *App) RemoveCodexAccount(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	idx := -1
	for i := range a.CodexAccounts {
		if a.CodexAccounts[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	a.cancelCodexLogin(id)
	a.CodexAccounts = append(a.CodexAccounts[:idx], a.CodexAccounts[idx+1:]...)
	if a.DefaultCodexAccount == id {
		a.DefaultCodexAccount = ""
	}
	for _, th := range a.Threads {
		if th.CodexAccountID == id {
			th.CodexAccountID = ""
		}
	}
	for _, p := range a.Panes {
		for _, tab := range p.Tabs {
			if tab.NewCodexAccountID == id {
				tab.NewCodexAccountID = ""
			}
		}
	}
	a.savePreferences()
	a.invalidateCodexCatalogs()
	a.refreshCodexAccountsAuth()
	a.refreshCodexQuotaAfterAccountChange()
	a.markSettings()
	a.markChat()
}

// SetDefaultCodexAccount selects the workspace-wide default Codex account ID
// ("" selects the default ~/.codex / $CODEX_HOME account).
func (a *App) SetDefaultCodexAccount(id string) {
	id = strings.TrimSpace(id)
	if id != "" && a.findCodexAccount(id) == nil {
		return
	}
	if a.DefaultCodexAccount == id {
		return
	}
	a.DefaultCodexAccount = id
	a.savePreferences()
	a.invalidateCodexCatalogs()
	a.refreshCodexAccountsAuth()
	a.refreshCodexQuotaAfterAccountChange()
	a.markSettings()
	a.markChat()
	a.toast(a.tf("settings.agents.codexAccountDefaultSet", map[string]any{"name": a.codexAccountLabel(id)}))
}

// SetTabCodexAccount binds accountID to the tab's thread (or blank tab draft).
func (a *App) SetTabCodexAccount(tab *ChatTab, th *Thread, accountID string) {
	accountID = strings.TrimSpace(accountID)
	if accountID != "" && a.findCodexAccount(accountID) == nil {
		return
	}
	if th != nil {
		if th.CodexAccountID == accountID {
			return
		}
		th.CodexAccountID = accountID
		// Force next turn/model check to reload with the new CODEX_HOME.
		th.cacheGeneration = rand.Text()
		a.savePreferences()
		a.invalidateCodexModelsForHome(a.effectiveCodexHome(accountID))
	} else if tab != nil {
		if tab.NewCodexAccountID == accountID {
			return
		}
		tab.NewCodexAccountID = accountID
		a.invalidateCodexModelsForHome(a.effectiveCodexHome(accountID))
	}
	a.markChat()
	a.markSettings()
}

func (a *App) invalidateCodexModelsForHome(codexHome string) {
	if a.modelCatalogs != nil {
		for k := range a.modelCatalogs {
			if k.provider == ProviderCodex && k.codexHome == codexHome {
				delete(a.modelCatalogs, k)
			}
		}
	}
	if a.CLIStatus != nil && a.CLIStatus[agent.ProviderCodex].Installed {
		a.refreshModelsAsyncForHome(ProviderCodex, "", codexHome)
	}
}

func (a *App) invalidateCodexCatalogs() {
	if a.modelCatalogs != nil {
		for k := range a.modelCatalogs {
			if k.provider == ProviderCodex {
				delete(a.modelCatalogs, k)
			}
		}
	}
	if a.CLIStatus != nil && a.CLIStatus[agent.ProviderCodex].Installed {
		a.refreshModelsAsyncForHome(ProviderCodex, "", a.effectiveCodexHome(a.DefaultCodexAccount))
	}
}

func (a *App) refreshCodexQuotaAfterAccountChange() {
	if !a.quotaListable(ProviderCodex) {
		return
	}
	a.clearAgentQuota(ProviderCodex)
	a.refreshAgentQuotas(true)
}

func (a *App) startCodexLogin(accountID string) {
	if a.codexLoginCancel != nil && a.codexLoginCancel[accountID] != nil {
		return
	}
	cli := a.CLIStatus[agent.ProviderCodex]
	if !cli.Installed || cli.InWSL() || cli.Path == "" {
		a.toast(a.t("toast.codexLoginFailed"))
		return
	}
	codexHome := a.effectiveCodexHome(accountID)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	if a.codexLoginCancel == nil {
		a.codexLoginCancel = make(map[string]context.CancelFunc)
	}
	a.codexLoginCancel[accountID] = cancel
	a.markSettings()

	run := a.codexLoginFn
	if run == nil {
		run = agent.RunCodexLogin
	}
	go func() {
		err := run(ctx, cli.Path, codexHome)
		a.runOnUI(func() {
			if a.codexLoginCancel == nil || a.codexLoginCancel[accountID] == nil {
				return
			}
			delete(a.codexLoginCancel, accountID)
			cancel()
			switch {
			case err == nil:
				a.toast(a.t("toast.codexLoginSuccess"))
				a.refreshCodexAccountsAuth()
				a.invalidateCodexModelsForHome(codexHome)
				if accountID == a.DefaultCodexAccount {
					a.refreshCodexQuotaAfterAccountChange()
				}
			case errors.Is(err, context.Canceled):
				a.toast(a.t("toast.codexLoginCancelled"))
			default:
				a.toast(a.t("toast.codexLoginFailed"))
			}
			a.markSettings()
			a.markChat()
		})
	}()
}

func (a *App) cancelCodexLogin(accountID string) {
	if a.codexLoginCancel == nil {
		return
	}
	if cancel := a.codexLoginCancel[accountID]; cancel != nil {
		delete(a.codexLoginCancel, accountID)
		cancel()
		a.markSettings()
	}
}

func (a *App) startCodexLogout(accountID string) {
	cli := a.CLIStatus[agent.ProviderCodex]
	if !cli.Installed || cli.InWSL() || cli.Path == "" {
		return
	}
	codexHome := a.effectiveCodexHome(accountID)
	run := a.codexLogoutFn
	if run == nil {
		run = agent.RunCodexLogout
	}
	go func() {
		err := run(context.Background(), cli.Path, codexHome)
		a.runOnUI(func() {
			if err != nil {
				a.toast(a.t("toast.codexLogoutFailed"))
				return
			}
			a.toast(a.t("toast.codexLogoutSuccess"))
			a.refreshCodexAccountsAuth()
			if accountID == a.DefaultCodexAccount {
				a.refreshCodexQuotaAfterAccountChange()
			}
			a.markSettings()
			a.markChat()
		})
	}()
}

func (a *App) pickCodexAccountDir(homeSig *ui.Signal[string]) {
	if a.Win == nil || homeSig == nil {
		return
	}
	title := a.t("settings.agents.codexAccountBrowseTitle")
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:    a.Win,
			Title:     title,
			Directory: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		picked := paths[0]
		a.runOnUI(func() {
			homeSig.Set(picked)
			a.markSettings()
		})
	}()
}

func (a *App) ensureCodexAccountSignals() (*ui.Signal[string], *ui.Signal[string]) {
	if a.codexAccountNameEdit == nil {
		a.codexAccountNameEdit = ui.NewSignal("")
	}
	if a.codexAccountHomeEdit == nil {
		a.codexAccountHomeEdit = ui.NewSignal("")
	}
	return a.codexAccountNameEdit, a.codexAccountHomeEdit
}

func (a *App) renderCodexAccountsSection(p components.Palette, keyPrefix string, indent float32) {
	nameSig, homeSig := a.ensureCodexAccountSignals()

	ui.Column().Key(keyPrefix+"section").Style(s.Width(s.Fill), s.Padding(0, 0, 0, indent), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(a.t("settings.agents.codexAccountsTitle")).Style(
					s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.SingleLine(true),
				)
				ui.Text(a.t("settings.agents.codexAccountsDesc")).Style(
					s.FontSize(12), s.TextColor(p.TextSecondary), s.Width(s.Fill),
				)
			})
			if !a.codexAddingAccount {
				components.SecondaryButton(p, a.t("settings.agents.codexAccountAdd"), icons.plus).
					Key(keyPrefix + "add-btn").
					Style(s.NoShrink(true)).
					OnClick(func() {
						a.codexAddingAccount = true
						nameSig.Set("")
						homeSig.Set("")
						a.markSettings()
					})
			}
		})

		components.Inset(p).Style(s.Padding(8, 10), s.Gap(6)).Children(func() {
			// Default (~/.codex) account row.
			a.renderCodexAccountRow(p, keyPrefix+"default", config.CodexAccount{
				ID:   "",
				Name: a.t("settings.agents.codexAccountDefault"),
			}, true)

			for _, acc := range a.CodexAccounts {
				a.renderCodexAccountRow(p, keyPrefix+acc.ID, acc, false)
			}
		})

		if a.codexAddingAccount {
			saveAccount := func() {
				name := strings.TrimSpace(nameSig.Peek())
				if name == "" {
					return
				}
				_, _ = a.AddCodexAccount(name, homeSig.Peek())
			}
			components.Inset(p).Key(keyPrefix+"add-form").Style(s.Padding(10, 12), s.Gap(8)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						components.TextField(p, keyPrefix+"name-input", nameSig, a.t("settings.agents.codexAccountNamePlaceholder")).OnSubmit(saveAccount)
					})
					ui.Box().Style(s.Grow(2), s.MinWidth(0)).Children(func() {
						components.TextField(p, keyPrefix+"home-input", homeSig, a.t("settings.agents.codexAccountHomePlaceholder")).OnSubmit(saveAccount)
					})
					components.SecondaryButton(p, a.t("settings.agents.codexAccountBrowse"), icons.folder).
						Key(keyPrefix + "browse-btn").
						Style(s.NoShrink(true)).
						OnClick(func() { a.pickCodexAccountDir(homeSig) })
				})
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(8)).Children(func() {
					components.GhostButton(p, a.t("common.cancel"), nil, p.TextSecondary, false).
						Key(keyPrefix + "cancel-btn").
						OnClick(func() {
							a.codexAddingAccount = false
							nameSig.Set("")
							homeSig.Set("")
							a.markSettings()
						})
					ui.Dynamic(func() {
						canSave := strings.TrimSpace(nameSig.Get()) != ""
						components.PrimaryButton(p, a.t("common.save"), nil).
							Key(keyPrefix + "save-btn").
							Disabled(!canSave).
							OnClick(saveAccount)
					})
				})
			})
		}
	})
}

func (a *App) renderCodexAccountRow(p components.Palette, rowKey string, acc config.CodexAccount, isDefaultSlot bool) {
	isActive := a.DefaultCodexAccount == acc.ID
	info := a.codexAccountAuth(acc.ID)
	loggingIn := a.codexLoginCancel != nil && a.codexLoginCancel[acc.ID] != nil

	displayPath := acc.CodexHome
	if isDefaultSlot {
		displayPath = "~/.codex"
		if env := strings.TrimSpace(os.Getenv("CODEX_HOME")); env != "" {
			displayPath = env
		}
	} else if displayPath == "" {
		displayPath = defaultCodexHomeForName(acc.Name)
	}

	ui.Row().Key(rowKey).Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(10),
		s.Padding(6, 8),
		s.Radius(components.RadiusControl),
		s.Background(func() s.Color {
			if isActive {
				return p.Surface
			}
			return s.Transparent
		}()),
		s.BorderWidth(func() float32 {
			if isActive {
				return 1
			}
			return 0
		}()),
		s.BorderColor(p.BorderSubtle),
	).Children(func() {
		ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Text(acc.Name).Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.SingleLine(true))
				if isActive {
					components.Badge(p.SurfaceMuted, p.Text, a.t("settings.agents.codexAccountActiveBadge"))
				}
				switch info.State {
				case agent.AuthStateAuthenticated:
					lbl := a.t("settings.agents.authReady")
					if info.Email != "" {
						lbl = info.Email
						if info.PlanType != "" {
							lbl += " · " + info.PlanType
						}
					} else if info.Source != "" {
						lbl = info.Source
					}
					components.Badge(p.SuccessBg, p.Success, lbl)
				case agent.AuthStateUnauthenticated:
					components.Badge(p.WarningBg, p.Warning, a.t("settings.agents.authMissing"))
				}
			})
			ui.Text(displayPath).Style(s.Font(p.EffectiveMonoFont()), s.FontSize(11), s.TextColor(p.TextMuted), s.SingleLine(true))
		})

		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			if !isActive {
				components.GhostButton(p, a.t("settings.agents.codexAccountSetDefault"), nil, p.TextSecondary, false).
					Key(rowKey + "-default").
					OnClick(func() { a.SetDefaultCodexAccount(acc.ID) })
			}
			if loggingIn {
				ui.Spinner().Style(s.FontSize(12), s.TextColor(p.TextMuted))
				components.GhostButton(p, a.t("common.cancel"), nil, p.TextSecondary, false).
					Key(rowKey + "-login-cancel").
					OnClick(func() { a.cancelCodexLogin(acc.ID) })
			} else if info.State == agent.AuthStateAuthenticated && info.HasTokens {
				components.GhostButton(p, a.t("settings.agents.codexLogout"), nil, p.TextSecondary, false).
					Key(rowKey + "-logout").
					OnClick(func() { a.startCodexLogout(acc.ID) })
			} else {
				components.SecondaryButton(p, a.t("settings.agents.codexLogin"), nil).
					Key(rowKey + "-login").
					OnClick(func() { a.startCodexLogin(acc.ID) })
			}
			if !isDefaultSlot {
				components.IconButton(p, a.t("settings.agents.codexAccountRemove"), icons.trash, false).
					Key(rowKey + "-remove").
					Tooltip(a.t("settings.agents.codexAccountRemove")).
					OnClick(func() { a.RemoveCodexAccount(acc.ID) })
			}
		})
	})
}

func (a *App) codexHomePathForDisplay(codexHome string) string {
	dir := agent.ExpandCodexHome(codexHome)
	if dir == "" {
		return "~/.codex"
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, err := filepath.Rel(home, dir); err == nil && !strings.HasPrefix(rel, "..") {
			return "~/" + rel
		}
	}
	return dir
}

func (a *App) renderCodexAccountPickerPopover(p components.Palette, tab *ChatTab, winBounds ui.Rect) {
	boundThread := a.threadByID(tab.ThreadID)
	curID := a.effectiveCodexAccountIDForTab(tab, boundThread)

	const cardW float32 = 280
	components.MenuBackdrop("simple-picker-backdrop", 80, func() {
		a.SimplePicker.Open = false
		a.markOverlays()
	})

	card, _, _ := anchoredPopoverCard(p, "codex-acct-picker-card", a.SimplePicker.Anchor, cardW, 200, 81, winBounds)
	card.Style(s.Padding(8), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(2, 6), s.Gap(7), s.Align(s.Center)).Children(func() {
			renderProviderIcon(ProviderCodex, 14, p)
			ui.Text(a.t("picker.selectCodexAccount")).
				Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.SingleLine(true))
		})

		renderItem := func(key string, acc config.CodexAccount, isDefault bool) {
			selected := curID == acc.ID
			info := a.codexAccountAuth(acc.ID)
			sub := ""
			if info.Email != "" {
				sub = info.Email
				if info.PlanType != "" {
					sub += " · " + info.PlanType
				}
			} else if isDefault {
				sub = "~/.codex"
			} else {
				sub = acc.CodexHome
			}
			var bg s.Color = s.Transparent
			if selected {
				bg = p.SurfaceMuted
			}
			ui.ButtonBase().Key(key).Label(acc.Name).Style(
				s.Width(s.Fill),
				s.Padding(7, 10),
				s.Radius(8),
				s.Justify(s.SpaceBetween),
				s.Gap(8),
				s.Align(s.Center),
				s.Cursor(s.CursorPointer),
				s.Background(bg),
				s.Hover(s.Background(p.SurfaceHover)),
				components.HoverTransition,
			).OnClick(func() {
				a.SetTabCodexAccount(tab, boundThread, acc.ID)
				a.SimplePicker.Open = false
				a.markOverlays()
			}).Children(func() {
				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Icon(icons.user).Style(s.FontSize(13), s.TextColor(p.TextSecondary), s.NoShrink(true))
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
						ui.Text(acc.Name).Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.SingleLine(true))
						if sub != "" {
							ui.Text(sub).Style(s.FontSize(11), s.TextColor(p.TextMuted), s.SingleLine(true))
						}
					})
				})
				if selected {
					ui.Icon(icons.check).Style(s.FontSize(13), s.TextColor(p.Text), s.NoShrink(true))
				}
			})
		}

		ui.ScrollView().Key("codex-acct-picker-scroll").Style(s.MaxHeight(220), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				renderItem("codex-acct-opt-default", config.CodexAccount{
					ID:   "",
					Name: a.t("settings.agents.codexAccountDefault"),
				}, true)
				for _, acc := range a.CodexAccounts {
					renderItem("codex-acct-opt-"+acc.ID, acc, false)
				}
			})
		})

		components.MenuDivider(p)
		components.MenuItem(p, "codex-acct-opt-manage", icons.settings, a.t("picker.manageCodexAccounts"), "", nil).OnClick(func() {
			a.SimplePicker.Open = false
			a.SettingsSection = settingsSecAgents
			a.OpenSettings()
			a.markOverlays()
		})
	})
}
