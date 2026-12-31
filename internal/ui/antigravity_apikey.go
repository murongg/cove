package coveui

import (
	"os"
	"strings"

	"cove/internal/agent"
	"cove/internal/components"
	"cove/internal/config"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func maskAntigravityAPIKey(raw string) string {
	key := strings.TrimSpace(raw)
	if key == "" {
		return ""
	}
	runes := []rune(key)
	keep := 4
	if len(runes) <= 6 {
		keep = 2
	}
	if len(runes) <= keep {
		return strings.Repeat("•", len(runes))
	}
	return strings.Repeat("•", 12) + string(runes[len(runes)-keep:])
}

func (a *App) antigravityEffectiveAPIKey() string {
	if !a.AntigravityUseAPIKey {
		return ""
	}
	return strings.TrimSpace(a.AntigravityAPIKey)
}

func (a *App) applyAntigravityAuth(req *agent.RunRequest) {
	if req == nil || req.Provider != agent.ProviderAntigravity {
		return
	}
	if !a.AntigravityUseAPIKey {
		if strings.TrimSpace(a.AntigravityAPIKey) != "" {
			req.AuthMode = agent.AuthModeOAuthPersonal
		}
		return
	}
	req.AuthMode = agent.AuthModeGeminiAPIKey
	if key := strings.TrimSpace(a.AntigravityAPIKey); key != "" {
		base := req.Environment
		if base == nil {
			base = os.Environ()
		}
		req.Environment = agent.WithEnvVar(base, "GEMINI_API_KEY", key)
	}
}

func (a *App) invalidateAntigravityModels() {
	if a.modelCatalogs != nil {
		delete(a.modelCatalogs, modelCatalogKey{provider: ProviderAntigravity})
	}
	if a.CLIStatus != nil && a.CLIStatus[agent.ProviderAntigravity].Installed {
		a.refreshModelsAsync(ProviderAntigravity, "")
	}
}

// SetAntigravityUseAPIKey toggles Cove-scoped Gemini API key authentication
// for Antigravity without modifying ~/.gemini/antigravity-cli/settings.json.
func (a *App) SetAntigravityUseAPIKey(enabled bool) {
	if a.AntigravityUseAPIKey == enabled {
		return
	}
	a.AntigravityUseAPIKey = enabled
	if a.sig.antigravityUseAPIKey != nil {
		a.sig.antigravityUseAPIKey.Set(enabled)
	}
	a.savePreferences()
	a.invalidateAntigravityModels()
	a.markSettings()
	a.markChat()
	a.markOverlays()
}

// SaveAntigravityAPIKey stores rawKey in Cove's 0600 secret file alongside
// preferences.json. Saving a key when none was stored yet enables API key mode.
func (a *App) SaveAntigravityAPIKey(rawKey string) error {
	key := strings.TrimSpace(rawKey)
	if key == "" {
		return a.ClearAntigravityAPIKey()
	}
	if keyPath := config.AntigravityAPIKeyPath(a.PrefsPath); keyPath != "" {
		if err := config.SaveAntigravityAPIKey(keyPath, key); err != nil {
			a.toast(a.t("settings.agents.antigravityAPIKeySaveFailed"))
			return err
		}
	}
	hadKey := strings.TrimSpace(a.AntigravityAPIKey) != ""
	a.AntigravityAPIKey = key
	a.antigravityKeyEdit = false
	if a.sig.antigravityAPIKeyDraft != nil {
		a.sig.antigravityAPIKeyDraft.Set("")
	}
	if !hadKey && !a.AntigravityUseAPIKey {
		a.AntigravityUseAPIKey = true
		if a.sig.antigravityUseAPIKey != nil {
			a.sig.antigravityUseAPIKey.Set(true)
		}
		a.savePreferences()
	}
	a.invalidateAntigravityModels()
	a.markSettings()
	a.markChat()
	a.markOverlays()
	a.toast(a.t("settings.agents.antigravityAPIKeySaved"))
	return nil
}

// ClearAntigravityAPIKey deletes the saved Gemini API key and reverts
// Antigravity to default Google account authentication.
func (a *App) ClearAntigravityAPIKey() error {
	if keyPath := config.AntigravityAPIKeyPath(a.PrefsPath); keyPath != "" {
		if err := config.SaveAntigravityAPIKey(keyPath, ""); err != nil {
			a.toast(a.t("settings.agents.antigravityAPIKeySaveFailed"))
			return err
		}
	}
	a.AntigravityAPIKey = ""
	a.antigravityKeyEdit = false
	if a.sig.antigravityAPIKeyDraft != nil {
		a.sig.antigravityAPIKeyDraft.Set("")
	}
	if a.AntigravityUseAPIKey {
		a.AntigravityUseAPIKey = false
		if a.sig.antigravityUseAPIKey != nil {
			a.sig.antigravityUseAPIKey.Set(false)
		}
		a.savePreferences()
	}
	a.invalidateAntigravityModels()
	a.markSettings()
	a.markChat()
	a.markOverlays()
	a.toast(a.t("settings.agents.antigravityAPIKeyCleared"))
	return nil
}

func (a *App) ensureAntigravityAPIKeySignals() (*ui.Signal[bool], *ui.Signal[string]) {
	if a.sig.antigravityUseAPIKey == nil {
		a.sig.antigravityUseAPIKey = ui.NewSignal(a.AntigravityUseAPIKey)
	}
	if a.sig.antigravityAPIKeyDraft == nil {
		a.sig.antigravityAPIKeyDraft = ui.NewSignal("")
	}
	return a.sig.antigravityUseAPIKey, a.sig.antigravityAPIKeyDraft
}

func (a *App) renderAntigravityAPIKeySection(p components.Palette, keyPrefix string, indent float32) {
	useSig, draftSig := a.ensureAntigravityAPIKeySignals()
	hasKey := strings.TrimSpace(a.AntigravityAPIKey) != ""

	saveKey := func() {
		raw := strings.TrimSpace(draftSig.Peek())
		if raw == "" {
			return
		}
		_ = a.SaveAntigravityAPIKey(raw)
	}

	ui.Column().Key(keyPrefix+"section").Style(s.Width(s.Fill), s.Padding(0, 0, 0, indent), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Grow(1), s.MinWidth(0), s.Wrap(true)).Children(func() {
				ui.Text(a.t("settings.agents.antigravityAPIKeyTitle")).Style(
					s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.SingleLine(true),
				)
				if a.AntigravityUseAPIKey {
					if hasKey {
						components.Badge(p.SuccessBg, p.Success, a.t("settings.agents.antigravityAPIKeyActive"))
					} else {
						components.Badge(p.WarningBg, p.Warning, a.t("settings.agents.antigravityAPIKeyMissing"))
					}
				}
			})
			components.Switch(p, keyPrefix+"toggle", useSig, a.t("settings.agents.antigravityAPIKeyToggle"), func(on bool) {
				a.SetAntigravityUseAPIKey(on)
			})
		})

		ui.Text(a.t("settings.agents.antigravityAPIKeyDesc")).Style(
			s.FontSize(12), s.TextColor(p.TextSecondary), s.Width(s.Fill),
		)

		if hasKey && !a.antigravityKeyEdit {
			ui.Row().Key(keyPrefix+"saved-row").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Box().Style(
					s.Grow(1), s.MinWidth(0), s.Padding(7, 11), s.Radius(components.RadiusControl),
					s.Background(p.SurfaceMuted), s.BorderWidth(1), s.BorderColor(p.BorderSubtle),
				).Children(func() {
					ui.Text(maskAntigravityAPIKey(a.AntigravityAPIKey)).Style(
						s.Font(p.EffectiveMonoFont()), s.FontSize(12), s.TextColor(p.Text), s.SingleLine(true),
					)
				})
				components.SecondaryButton(p, a.t("settings.agents.antigravityAPIKeyReplace"), nil).Key(keyPrefix + "replace").Style(s.NoShrink(true)).OnClick(func() {
					a.antigravityKeyEdit = true
					draftSig.Set("")
					a.markSettings()
				})
				components.IconButton(p, a.t("settings.agents.antigravityAPIKeyDelete"), icons.trash, false).Key(keyPrefix + "delete").Tooltip(a.t("settings.agents.antigravityAPIKeyDelete")).OnClick(func() {
					_ = a.ClearAntigravityAPIKey()
				})
			})
		} else {
			ui.Row().Key(keyPrefix+"edit-row").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					components.TextField(p, keyPrefix+"input", draftSig, a.t("settings.agents.antigravityAPIKeyPlaceholder")).OnSubmit(saveKey)
				})
				ui.Dynamic(func() {
					canSave := strings.TrimSpace(draftSig.Get()) != ""
					components.PrimaryButton(p, a.t("settings.agents.antigravityAPIKeySave"), nil).Key(keyPrefix + "save").Style(s.NoShrink(true)).Disabled(!canSave).OnClick(saveKey)
				})
				if hasKey {
					components.GhostButton(p, a.t("common.cancel"), nil, p.TextSecondary, false).Key(keyPrefix + "cancel").Style(s.NoShrink(true)).OnClick(func() {
						a.antigravityKeyEdit = false
						draftSig.Set("")
						a.markSettings()
					})
				}
			})
		}
	})
}
