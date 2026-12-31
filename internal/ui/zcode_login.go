package coveui

import (
	"context"
	"errors"
	"strings"
	"time"

	"cove/internal/agent"
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// agentModelReady validates the selected ZCode model against the native
// catalog, not locally cached credentials or quota. Other agents retain their
// existing availability contract.
func (a *App) agentModelReady(prov Provider, model string) bool {
	if prov != ProviderZCode {
		return true
	}
	st := a.CLIStatus[agent.ProviderZCode]
	if !st.Installed || st.InWSL() {
		return true
	}
	c := a.modelCatalogs[modelCatalogKey{provider: ProviderZCode}]
	if c == nil && a.Win == nil {
		return true
	} // headless fixtures
	if c == nil || c.status != st || c.loading || !c.verified {
		return false
	}
	for _, ch := range c.models {
		provider, id, qualified := strings.Cut(model, "::")
		cp, ci, cq := strings.Cut(ch.ID, "::")
		if ch.ID == model || (qualified && cq && cp == provider && strings.EqualFold(ci, id)) {
			return true
		}
	}
	return false
}

func (a *App) renderAgentAuth(p components.Palette, prov Provider) {
	if prov == ProviderAntigravity && a.AntigravityUseAPIKey {
		if strings.TrimSpace(a.AntigravityAPIKey) != "" {
			components.Badge(p.SuccessBg, p.Success, a.t("settings.agents.antigravityAPIKeyBadge"))
		} else {
			components.Badge(p.WarningBg, p.Warning, a.t("settings.agents.antigravityAPIKeyMissingBadge"))
		}
		return
	}
	if prov != ProviderZCode {
		if auth, ok := a.CLIAuth[agent.Provider(prov)]; ok {
			switch auth.State {
			case agent.AuthStateAuthenticated:
				components.Badge(p.SuccessBg, p.Success, a.t("settings.agents.authReady"))
			case agent.AuthStateConfigured:
				components.Badge(p.SurfaceMuted, p.TextSecondary, a.t("settings.agents.authConfigured"))
			case agent.AuthStateUnauthenticated:
				components.Badge(p.WarningBg, p.Warning, a.t("settings.agents.authMissing"))
			}
		}
		return
	}
	model := a.defaultModelIDFor(prov)
	c := a.modelCatalogs[modelCatalogKey{provider: prov}]
	if a.zcodeLoginCancel != nil {
		ui.Spinner().Style(s.FontSize(12), s.TextColor(p.TextMuted))
		ui.Text(a.t("settings.agents.zcodeReauthorizationPending")).Style(s.FontSize(11), s.TextColor(p.TextSecondary))
		components.GhostButton(p, a.t("common.cancel"), nil, p.TextSecondary, false).Key("zcode-cli-auth-cancel").OnClick(func() {
			if cancel := a.zcodeLoginCancel; cancel != nil {
				cancel()
			}
		})
		return
	}
	if c != nil && c.verified && a.agentModelReady(prov, model) {
		components.Badge(p.SuccessBg, p.Success, a.t("settings.agents.zcodeModelReady"))
		return
	}
	if c == nil || c.loading {
		if a.Win != nil {
			ui.Spinner().Style(s.FontSize(12), s.TextColor(p.TextMuted))
			return
		}
	}
	// Sign in only when the selected provider is BigModel's account-based
	// plan or no provider has been selected/configured. An explicit API
	// provider must never be forced through this OAuth flow.
	plan := strings.HasPrefix(model, "account:bigmodel-")
	unknown := model == "" && (c == nil || len(c.models) == 0)
	if c != nil && c.failed {
		components.Badge(p.WarningBg, p.Warning, a.t("settings.agents.zcodeProbeFailed"))
	} else if c != nil && c.verified {
		components.Badge(p.WarningBg, p.Warning, a.t("settings.agents.zcodeModelUnavailable"))
	} else {
		components.Badge(p.SurfaceMuted, p.TextSecondary, a.t("settings.agents.authConfigured"))
	}
	if plan || unknown {
		components.GhostButton(p, a.t("settings.agents.zcodeLogin"), nil, p.Text, false).Key("zcode-cli-auth-bigmodel").OnClick(func() { a.startZCodeBigModelLogin() })
	}
}

func (a *App) startZCodeBigModelLogin() {
	if a.zcodeLoginCancel != nil {
		return
	}
	cli := a.CLIStatus[agent.ProviderZCode]
	if !cli.Installed || cli.InWSL() || cli.Path == "" {
		a.toast(a.t("toast.zcodeReauthorizationFailed"))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	a.zcodeLoginCancel = cancel
	a.markSettings()
	a.markOnboarding()
	run := a.zcodeLoginFn
	if run == nil {
		run = agent.RunZCodeBigModelLogin
	}
	go func() {
		err := run(ctx, cli.Path)
		a.runOnUI(func() {
			if a.zcodeLoginCancel == nil {
				return // the app is closing
			}
			a.zcodeLoginCancel = nil
			cancel()
			// Credential presence is still a local, unverified status. The
			// next turn checks the live registry before attempting to send.
			switch {
			case err == nil:
				a.toast(a.t("toast.zcodeReauthorizationSuccess"))
				a.RefreshCLIStatus()
				a.refreshZCodeQuotaAfterLogin()
			case errors.Is(err, context.Canceled):
				a.toast(a.t("toast.zcodeReauthorizationCancelled"))
			default:
				// OAuth output can contain login URLs or other sensitive data.
				// Do not echo raw process output or credentials into the UI.
				a.toast(a.t("toast.zcodeReauthorizationFailed"))
			}
			a.markSettings()
			a.markOnboarding()
		})
	}()
}
