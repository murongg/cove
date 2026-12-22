package coveui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"cove/internal/components"
	"cove/internal/process"
	"cove/internal/remote"
	"cove/internal/updater"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// UpdatePhase tracks the lifecycle of Cove's in-app online updater.
type UpdatePhase int

const (
	UpdateIdle UpdatePhase = iota
	UpdateChecking
	UpdateUpToDate
	UpdateAvailable
	UpdateDownloading
	UpdateVerifying
	UpdateReady
	UpdateError
)

// UpdateState holds transient UI & download progress for in-app updates.
type UpdateState struct {
	ModalOpen       bool
	Phase           UpdatePhase
	NoReleaseYet    bool
	Release         *updater.Release
	Staged          *updater.StagedUpdate
	Downloaded      int64
	Total           int64
	ErrorMsg        string
	Applying        bool
	ActiveRuns      int
	ExternalService bool
	cancel          context.CancelFunc
}

func (a *App) currentAppVersion() string {
	if strings.TrimSpace(a.AppVersion) != "" {
		return strings.TrimSpace(a.AppVersion)
	}
	return "dev"
}

func (a *App) updaterClient() *updater.Client {
	if a.Updater != nil {
		return a.Updater
	}
	return updater.NewClient()
}

// StartAutoUpdateCheck runs a single quiet background update check shortly
// after launch when auto-updates are enabled on a release build.
func (a *App) StartAutoUpdateCheck() {
	if a.DisableAutoUpdate || updater.IsDevVersion(a.currentAppVersion()) {
		return
	}
	ctx := a.lifecycleContext()
	go func() {
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		a.runOnUI(func() {
			if a.DisableAutoUpdate || ctx.Err() != nil || a.Update.Phase != UpdateIdle {
				return
			}
			a.CheckForUpdates(false)
		})
	}()
}

// CheckForUpdates queries GitHub Releases for a newer Cove build. When manual
// is true, the Software Update modal opens immediately and surfaces up-to-date
// or error states; background checks stay silent unless an update is found.
func (a *App) CheckForUpdates(manual bool) {
	if manual {
		a.LangPicker.Open = false
		a.closeFontPicker()
		a.closeModelPicker()
		a.CommandPalette.Open = false
		a.Update.ModalOpen = true
	}
	switch a.Update.Phase {
	case UpdateChecking, UpdateDownloading, UpdateVerifying:
		return
	case UpdateReady:
		return
	}

	client := a.updaterClient()
	curVer := a.currentAppVersion()
	a.Update.Phase = UpdateChecking
	a.Update.NoReleaseYet = false
	a.Update.ErrorMsg = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		res, err := client.Check(ctx, curVer)
		a.runOnUI(func() {
			if err != nil {
				if manual {
					a.Update.Phase = UpdateError
					a.Update.ErrorMsg = err.Error()
				} else {
					a.Update.Phase = UpdateIdle
				}
				return
			}
			if res.NoReleaseYet {
				a.Update.Phase = UpdateUpToDate
				a.Update.NoReleaseYet = true
				a.Update.Release = nil
				return
			}
			a.Update.Release = res.Release
			if res.UpdateAvailable && res.Release != nil {
				a.Update.Phase = UpdateAvailable
			} else {
				a.Update.Phase = UpdateUpToDate
			}
		})
	}()
}

// StartUpdateDownload downloads, SHA-256 verifies, and stages the pending
// release archive in a background goroutine with live progress reporting.
func (a *App) StartUpdateDownload() {
	rel := a.Update.Release
	if rel == nil || rel.AssetURL == "" {
		return
	}
	if a.Update.Phase == UpdateDownloading || a.Update.Phase == UpdateVerifying {
		return
	}
	if a.Update.cancel != nil {
		a.Update.cancel()
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.Update.cancel = cancel
	a.Update.Phase = UpdateDownloading
	a.Update.Downloaded = 0
	a.Update.Total = rel.AssetSize
	a.Update.ErrorMsg = ""

	client := a.updaterClient()
	stageFn := a.stageUpdateFunc
	if stageFn == nil {
		stageFn = updater.StageUpdate
	}

	go func() {
		cacheRoot, err := os.UserCacheDir()
		if err != nil || cacheRoot == "" {
			cacheRoot = os.TempDir()
		}
		destDir := filepath.Join(cacheRoot, "cove", "updates")

		archivePath, err := client.DownloadAndVerify(ctx, rel, destDir, func(downloaded, total int64) {
			// Avoid 20Hz full workspace a.Sync() during download; only refresh
			// the update modal and sidebar pill.
			a.postOnUI(func() {
				if a.Update.Phase == UpdateDownloading {
					a.Update.Downloaded = downloaded
					if total > 0 {
						a.Update.Total = total
					}
					a.markOverlays()
					a.markSidebar()
				}
			})
		})
		if err != nil {
			a.runOnUI(func() {
				a.Update.cancel = nil
				if errors.Is(err, context.Canceled) {
					a.Update.Phase = UpdateAvailable
					a.Update.Downloaded = 0
					return
				}
				a.Update.Phase = UpdateError
				a.Update.ErrorMsg = err.Error()
			})
			return
		}

		a.runOnUI(func() {
			a.Update.Phase = UpdateVerifying
		})

		staged, err := stageFn(archivePath, rel.Version, "")
		a.runOnUI(func() {
			a.Update.cancel = nil
			if err != nil {
				a.Update.Phase = UpdateError
				a.Update.ErrorMsg = err.Error()
				return
			}
			a.Update.Staged = staged
			a.Update.Phase = UpdateReady
			a.Update.Applying = false
			a.Update.ActiveRuns = 0
			a.Update.ExternalService = false
			a.refreshUpdateReadiness()
		})
	}()
}

// CancelUpdateDownload aborts an in-flight download and returns to UpdateAvailable.
func (a *App) CancelUpdateDownload() {
	if a.Update.cancel != nil {
		a.Update.cancel()
		a.Update.cancel = nil
	}
	if a.Update.Release != nil {
		a.Update.Phase = UpdateAvailable
	} else {
		a.Update.Phase = UpdateIdle
	}
	a.Update.Downloaded = 0
}

func (a *App) residentUpdateChecker() func(context.Context) (remote.SyncStatus, error) {
	if a.checkResidentUpdateFunc != nil {
		return a.checkResidentUpdateFunc
	}
	if a.Update.Staged != nil && a.Update.Staged.IsBundle && runtime.GOOS == "darwin" && a.resident != nil && a.resident.client != nil {
		client := a.resident.client
		return func(ctx context.Context) (remote.SyncStatus, error) {
			return client.Sync(ctx, nil)
		}
	}
	return nil
}

func (a *App) refreshUpdateReadiness() {
	checkFn := a.residentUpdateChecker()
	if checkFn == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		st, err := checkFn(ctx)
		if err != nil {
			return
		}
		a.runOnUI(func() {
			if a.Update.Phase != UpdateReady || a.Update.Applying {
				return
			}
			a.Update.ActiveRuns = st.ActiveRuns
			a.Update.ExternalService = !st.DesktopManaged
		})
	}()
}

// ApplyStagedUpdate swaps the verified update into place and relaunches Cove.
func (a *App) ApplyStagedUpdate() {
	a.applyStagedUpdate(false)
}

func (a *App) applyStagedUpdate(stopRuns bool) {
	if a.Update.Staged == nil || a.Update.Applying {
		return
	}
	checkFn := a.residentUpdateChecker()
	if checkFn == nil {
		a.finishApplyStagedUpdate(stopRuns)
		return
	}

	// Verify the macOS resident service before quitting so active turns or an
	// external `cove serve` daemon surface in the modal instead of silently
	// aborting the swap and reopening the previous version.
	a.Update.Applying = true
	a.markOverlays()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		st, err := checkFn(ctx)
		a.runOnUI(func() {
			a.Update.Applying = false
			if a.Update.Staged == nil || a.Update.Phase != UpdateReady {
				return
			}
			if err == nil {
				if !st.DesktopManaged {
					a.Update.ExternalService = true
					a.Update.ActiveRuns = st.ActiveRuns
					return
				}
				a.Update.ExternalService = false
				if !stopRuns && st.ActiveRuns > 0 {
					a.Update.ActiveRuns = st.ActiveRuns
					return
				}
				a.Update.ActiveRuns = 0
			}
			a.finishApplyStagedUpdate(stopRuns)
		})
	}()
}

func (a *App) finishApplyStagedUpdate(stopRuns bool) {
	if a.Update.Staged == nil {
		return
	}
	a.Update.Staged.StopActiveRuns = stopRuns
	applyFn := a.applyUpdateFunc
	if applyFn == nil {
		applyFn = updater.ApplyAndRelaunch
	}
	if err := applyFn(a.Update.Staged); err != nil {
		a.Update.Phase = UpdateError
		a.Update.ErrorMsg = err.Error()
		return
	}
	if a.quitAppFunc != nil {
		a.quitAppFunc()
		return
	}
	a.Close()
	mygo.App.Quit()
}

func (a *App) openExternalURL(url string) {
	if strings.TrimSpace(url) == "" {
		return
	}
	if a.openURLFunc != nil {
		a.openURLFunc(url)
		return
	}
	go func() {
		var cmd *exec.Cmd
		switch runtime.GOOS {
		case "darwin":
			cmd = exec.Command("open", url)
		case "windows":
			cmd = exec.Command("cmd", "/c", "start", "", url)
			process.HideConsoleWindow(cmd)
		default:
			cmd = exec.Command("xdg-open", url)
		}
		if err := cmd.Start(); err == nil {
			_ = cmd.Wait()
		}
	}()
}

func (a *App) shouldShowSidebarUpdatePill() bool {
	switch a.Update.Phase {
	case UpdateAvailable:
		return a.Update.Release != nil && a.Update.Release.Version != a.SkippedVersion
	case UpdateDownloading, UpdateVerifying, UpdateReady:
		return true
	default:
		return false
	}
}

func (a *App) updateProgressPct() int {
	if a.Update.Total <= 0 {
		return 0
	}
	pct := int((a.Update.Downloaded * 100) / a.Update.Total)
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

// renderSidebarUpdatePill draws a quiet, clickable update pill above the
// sidebar footer whenever a newer release is available, downloading, or ready.
func (a *App) renderSidebarUpdatePill(pal components.Palette) {
	if !a.shouldShowSidebarUpdatePill() {
		return
	}

	var label string
	switch a.Update.Phase {
	case UpdateDownloading, UpdateVerifying:
		label = a.tf("update.sidebarDownloading", map[string]any{"pct": a.updateProgressPct()})
	case UpdateReady:
		label = a.t("update.sidebarReady")
	default:
		ver := ""
		if a.Update.Release != nil {
			ver = a.Update.Release.Version
		}
		label = a.tf("update.sidebarPill", map[string]any{"version": ver})
	}

	// Outer padded wrapper avoids combining FillWidth() with horizontal Margin().
	ui.Box().Key("sidebar-update-wrap").Style(s.Width(s.Fill), s.Padding(0, 10, 6, 10), s.NoShrink(true)).Children(func() {
		btnAttrs := []s.Attr{
			s.Width(s.Fill),
			s.Padding(7, 10),
			s.Radius(10),
			s.BorderWidth(1),
			s.Justify(s.SpaceBetween),
			s.Align(s.Center),
			s.Gap(8),
			s.Cursor(s.CursorPointer),
			components.PressScale(0.98),
			components.HoverTransition,
		}
		if a.Update.Phase == UpdateReady {
			btnAttrs = append(btnAttrs, s.Background(pal.SuccessBg), s.BorderColor(pal.Success.Alpha(0.35)))
		} else {
			btnAttrs = append(btnAttrs, s.Background(pal.Surface), s.BorderColor(pal.Border), s.Hover(s.Background(pal.SurfaceHover), s.BorderColor(pal.BorderStrong)))
		}
		btn := ui.ButtonBase().Key("sidebar-update-pill").Label(label).Style(btnAttrs...).OnClick(func() {
			a.Update.ModalOpen = true
			if a.Update.Phase == UpdateReady {
				a.refreshUpdateReadiness()
			}
			a.markOverlays()
		})
		btn.Children(func() {
			ui.Row().Style(s.Gap(7), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
				switch a.Update.Phase {
				case UpdateDownloading, UpdateVerifying:
					ui.Spinner().Style(s.FontSize(11), s.TextColor(pal.TextSecondary))
				case UpdateReady:
					ui.Icon(icons.check).Style(s.FontSize(12), s.TextColor(pal.Success))
				default:
					ui.Box().Style(s.Width(7), s.Height(7), s.Radius(components.RadiusPill), s.Background(pal.Success), s.NoShrink(true))
				}
				fg := pal.Text
				if a.Update.Phase == UpdateReady {
					fg = pal.Success
				}
				ui.Text(label).Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(fg), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			})
			ui.Icon(icons.chevronR).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
		})
	})
}

// renderUpdateModal draws the Software Update modal overlay above either the
// main workspace or the Settings page.
func (a *App) renderUpdateModal(pal components.Palette) {
	components.Modal(pal, a.sig.updateModalOpen, 496, a.t("update.modalTitle"), func() {
		ui.Dynamic(func() {
			a.sig.overlayRev.Get()
			rel := a.Update.Release
			curVer := a.currentAppVersion()
			releasesURL := a.updaterClient().ReleasesPageURL()
			if rel != nil && rel.HTMLURL != "" {
				releasesURL = rel.HTMLURL
			}

			switch a.Update.Phase {
			case UpdateChecking, UpdateIdle:
				ui.Row().Style(s.Width(s.Fill), s.Padding(14, 4), s.Gap(12), s.Align(s.Center)).Children(func() {
					ui.Spinner().Style(s.FontSize(16), s.TextColor(pal.TextSecondary))
					ui.Column().Style(s.Gap(3)).Children(func() {
						ui.Text(a.t("update.checking")).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
						ui.Text(curVer).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.TextMuted))
					})
				})
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
					components.SecondaryButton(pal, a.t("update.later"), nil).OnClick(func() {
						a.Update.ModalOpen = false
						a.markOverlays()
					})
				})

			case UpdateUpToDate:
				ui.Row().Style(s.Width(s.Fill), s.Padding(8, 2), s.Gap(12), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Width(36), s.Height(36), s.Radius(10), s.Background(pal.SuccessBg), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
						ui.Icon(icons.check).Style(s.FontSize(16), s.TextColor(pal.Success))
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
						ui.Text(a.t("update.upToDateTitle")).Style(s.FontSize(14), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
						bodyKey := "update.upToDateBody"
						if a.Update.NoReleaseYet {
							bodyKey = "update.noReleaseBody"
						}
						ui.Text(a.tf(bodyKey, map[string]any{"version": curVer})).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
					})
				})
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Padding(4, 0, 0, 0)).Children(func() {
					components.GhostButton(pal, a.t("update.openReleases"), icons.external, pal.TextMuted, false).OnClick(func() {
						a.openExternalURL(releasesURL)
					})
					components.PrimaryButton(pal, a.t("update.later"), nil).OnClick(func() {
						a.Update.ModalOpen = false
						a.markOverlays()
					})
				})

			case UpdateAvailable, UpdateDownloading, UpdateVerifying:
				latestVer := ""
				if rel != nil {
					latestVer = rel.Version
				}
				// Header: Cove logo + release title + version pill.
				ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
					ui.Image(icons.logo).Style(s.Width(34), s.Height(34), s.NoShrink(true))
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
						ui.Text(a.tf("update.availableTitle", map[string]any{"version": latestVer})).
							Style(s.FontSize(14), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Box().Style(s.Padding(2, 7), s.Radius(components.RadiusPill), s.Background(pal.SurfaceMuted)).Children(func() {
								ui.Text(a.tf("update.versionTransition", map[string]any{
									"current": curVer,
									"latest":  latestVer,
								})).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.TextSecondary), s.SingleLine(true))
							})
							if rel != nil && rel.AssetSize > 0 {
								ui.Text(formatByteSize(rel.AssetSize)).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.TextMuted), s.SingleLine(true))
							}
						})
					})
				})

				// Scrollable release notes card.
				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					ui.Text(a.t("update.releaseNotes")).Style(s.FontSize(11), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextMuted))
					components.Inset(pal).Style(s.Width(s.Fill), s.Padding(10, 12)).Children(func() {
						ui.ScrollView().Key("update-notes-scroll").Style(s.MaxHeight(180), s.Width(s.Fill)).Children(func() {
							notes := ""
							if rel != nil {
								notes = strings.TrimSpace(rel.Notes)
							}
							if notes == "" {
								ui.Text(a.t("update.noNotes")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
							} else {
								opts := a.releaseNotesMarkdownOptions()
								defer a.bindRenderMarkdownContext(nil, nil, opts)()
								markdown.View(formatMarkdownGitHubLinks(notes), opts)
							}
						})
					})
				})

				if a.Update.Phase == UpdateDownloading || a.Update.Phase == UpdateVerifying {
					pct := a.updateProgressPct()
					statusText := a.tf("update.downloading", map[string]any{"version": latestVer})
					if a.Update.Phase == UpdateVerifying {
						statusText = a.t("update.verifying")
						pct = 100
					}
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(8)).Children(func() {
							ui.Text(statusText).Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.TextSecondary), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							if a.Update.Phase == UpdateDownloading && a.Update.Total > 0 {
								ui.Textf("%s / %s · %d%%", formatByteSize(a.Update.Downloaded), formatByteSize(a.Update.Total), pct).
									Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.FontFeatures(components.TabularNums), s.TextColor(pal.TextMuted), s.SingleLine(true), s.NoShrink(true))
							}
						})
						// Progress track + fill bar.
						ui.Box().Style(s.Width(s.Fill), s.Height(6), s.Radius(components.RadiusPill), s.Background(pal.SurfaceMuted), s.Overflow(s.Clip)).Children(func() {
							if pct > 0 {
								ui.Box().Style(s.Height(6), s.Width(s.Percent(float32(pct))), s.MinWidth(6), s.Radius(components.RadiusPill), s.Background(pal.PrimaryBg))
							}
						})
					})

					ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
						components.SecondaryButton(pal, a.t("rename.cancel"), nil).OnClick(func() {
							a.CancelUpdateDownload()
							a.markOverlays()
						})
					})
				} else {
					hasAsset := rel != nil && rel.AssetURL != ""
					if !hasAsset {
						ui.Text(a.t("update.noAssetHint")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
					}
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
						components.GhostButton(pal, a.t("update.skipVersion"), nil, pal.TextMuted, false).OnClick(func() {
							if rel != nil {
								a.SkippedVersion = rel.Version
								a.savePreferences()
							}
							a.Update.ModalOpen = false
							a.markOverlays()
							a.markSidebar()
						})
						ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
							components.SecondaryButton(pal, a.t("update.later"), nil).OnClick(func() {
								a.Update.ModalOpen = false
								a.markOverlays()
							})
							if hasAsset {
								components.PrimaryButton(pal, a.t("update.downloadAndInstall"), icons.download).OnClick(func() {
									a.StartUpdateDownload()
									a.markOverlays()
								})
							} else {
								components.PrimaryButton(pal, a.t("update.openReleases"), icons.external).OnClick(func() {
									a.openExternalURL(releasesURL)
								})
							}
						})
					})
				}

			case UpdateReady:
				latestVer := ""
				if a.Update.Staged != nil {
					latestVer = a.Update.Staged.Version
				} else if rel != nil {
					latestVer = rel.Version
				}
				ui.Row().Style(s.Width(s.Fill), s.Padding(8, 2), s.Gap(12), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Width(36), s.Height(36), s.Radius(10), s.Background(pal.SuccessBg), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
						ui.Icon(icons.check).Style(s.FontSize(16), s.TextColor(pal.Success))
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
						ui.Text(a.tf("update.readyTitle", map[string]any{"version": latestVer})).Style(s.FontSize(14), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text))
						ui.Text(a.t("update.readyBody")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
					})
				})
				if a.Update.ExternalService || a.Update.ActiveRuns > 0 {
					warnText := a.t("update.externalServiceWarning")
					if !a.Update.ExternalService {
						warnText = a.tf("update.busyWarning", map[string]any{"count": a.Update.ActiveRuns})
					}
					ui.Row().Style(
						s.Width(s.Fill),
						s.Padding(10, 12),
						s.Gap(10),
						s.Align(s.Start),
						s.Radius(components.RadiusControl),
						s.Background(pal.WarningBg),
						s.BorderWidth(1),
						s.BorderColor(pal.Warning.Alpha(0.32)),
					).Children(func() {
						ui.Icon(icons.alertCircle).Style(s.FontSize(14), s.TextColor(pal.Warning), s.AlignSelf(s.Start), s.Margin(2, 0, 0, 0), s.NoShrink(true))
						ui.Text(warnText).Style(s.FontSize(12), s.TextColor(pal.Text), s.Grow(1), s.MinWidth(0))
					})
				}
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
					if a.Update.Applying {
						ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(6, 4)).Children(func() {
							ui.Spinner().Style(s.FontSize(13), s.TextColor(pal.TextSecondary))
							ui.Text(a.t("update.preparing")).Style(s.FontSize(12), s.TextColor(pal.TextSecondary))
						})
					} else {
						components.SecondaryButton(pal, a.t("update.later"), nil).OnClick(func() {
							a.Update.ModalOpen = false
							a.markOverlays()
						})
						switch {
						case a.Update.ExternalService:
							components.PrimaryButton(pal, a.t("update.retry"), icons.refresh).OnClick(func() {
								a.ApplyStagedUpdate()
								a.markOverlays()
							})
						case a.Update.ActiveRuns > 0:
							components.PrimaryButton(pal, a.t("update.stopAndUpdate"), icons.refresh).OnClick(func() {
								a.applyStagedUpdate(true)
								a.markOverlays()
							})
						default:
							components.PrimaryButton(pal, a.t("update.restartAndUpdate"), icons.refresh).OnClick(func() {
								a.ApplyStagedUpdate()
								a.markOverlays()
							})
						}
					}
				})

			case UpdateError:
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text(a.t("update.errorTitle")).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(pal.Danger))
					if a.Update.ErrorMsg != "" {
						components.Inset(pal).Style(s.Width(s.Fill), s.Padding(8, 10)).Children(func() {
							ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(140)).Children(func() {
								ui.Text(a.Update.ErrorMsg).Style(s.Font(pal.EffectiveMonoFont()), s.FontSize(11), s.TextColor(pal.TextSecondary))
							})
						})
					}
				})
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Padding(4, 0, 0, 0)).Children(func() {
					components.GhostButton(pal, a.t("update.openReleases"), icons.external, pal.TextMuted, false).OnClick(func() {
						a.openExternalURL(releasesURL)
					})
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						components.SecondaryButton(pal, a.t("update.later"), nil).OnClick(func() {
							a.Update.ModalOpen = false
							a.markOverlays()
						})
						components.PrimaryButton(pal, a.t("update.retry"), icons.refresh).OnClick(func() {
							a.CheckForUpdates(true)
							a.markOverlays()
						})
					})
				})
			}
		})
	})
}

func (a *App) releaseNotesRepoSlug() string {
	repo := strings.TrimSpace(a.updaterClient().Repo)
	if repo == "" {
		repo = updater.DefaultRepo
	}
	return repo
}

// releaseNotesMarkdownOptions isolates release notes from the active workspace
// thread so backtick filenames, relative links, and bare #123 references never
// resolve against or open files from an unrelated local repository.
func (a *App) releaseNotesMarkdownOptions() *markdown.Options {
	repoSlug := a.releaseNotesRepoSlug()
	opts := &markdown.Options{
		Theme:      a.ReasoningMDOpts.Theme,
		Extensions: a.ReasoningMDOpts.Extensions,
		OnLink: func(rawURL string) {
			dest := cleanMarkdownDest(rawURL)
			lower := strings.ToLower(dest)
			if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
				a.openExternalURL(dest)
			}
		},
		LinkMenu: func(m *ui.Menu, rawURL string) {
			dest := cleanMarkdownDest(rawURL)
			lower := strings.ToLower(dest)
			if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
				m.Item(a.t("link.openInBrowser")).OnClick(func() {
					a.openExternalURL(dest)
				})
				m.Item(a.t("link.copyURL")).OnClick(func() {
					a.writeClipboardText(dest)
				})
				m.Separator()
				m.EditItems()
			}
		},
		LinkIcon: func(dest string, size float32) (markdown.InlineObject, bool) {
			return a.makeLinkIcon(a.webLinkIconSVG(dest), size)
		},
		Resolve: func(in parser.Inline) (string, bool) {
			return resolveGitHubReference(in, repoSlug)
		},
		LoadImage: func(rawURL string) (ui.ImageSource, error) {
			s := cleanMarkdownDest(rawURL)
			if !isRemoteOrDataImageURL(s) {
				return nil, os.ErrNotExist
			}
			return a.loadMarkdownImageAt(s, "")
		},
		Code:       a.ReasoningMDOpts.Code,
		CodeBlock:  a.ReasoningMDOpts.CodeBlock,
		Math:       a.ReasoningMDOpts.Math,
		InlineMath: a.ReasoningMDOpts.InlineMath,
	}
	if a.ReasoningMDOpts.HTML != nil {
		opts.HTML = func(raw string) {
			defer a.bindRenderMarkdownContext(nil, nil, opts)()
			a.ReasoningMDOpts.HTML(raw)
		}
	}
	return opts
}

func formatByteSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	const unit = 1024.0
	f := float64(n)
	if f < unit*unit {
		return fmt.Sprintf("%.1f KB", f/unit)
	}
	return fmt.Sprintf("%.1f MB", f/(unit*unit))
}
