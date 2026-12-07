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
	"cove/internal/updater"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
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
	ModalOpen    bool
	Phase        UpdatePhase
	NoReleaseYet bool
	Release      *updater.Release
	Staged       *updater.StagedUpdate
	Downloaded   int64
	Total        int64
	ErrorMsg     string
	cancel       context.CancelFunc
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
	go func() {
		time.Sleep(3 * time.Second)
		a.runOnUI(func() {
			if a.DisableAutoUpdate || a.Update.Phase != UpdateIdle {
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
			a.runOnUI(func() {
				if a.Update.Phase == UpdateDownloading {
					a.Update.Downloaded = downloaded
					if total > 0 {
						a.Update.Total = total
					}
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

// ApplyStagedUpdate swaps the verified update into place and relaunches Cove.
func (a *App) ApplyStagedUpdate() {
	if a.Update.Staged == nil {
		return
	}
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
		_ = cmd.Start()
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
func (a *App) renderSidebarUpdatePill(c *ui.Context, pal components.Palette) {
	if !a.shouldShowSidebarUpdatePill() {
		return
	}

	var label string
	switch a.Update.Phase {
	case UpdateDownloading, UpdateVerifying:
		label = a.tf(c, "update.sidebarDownloading", map[string]any{"pct": a.updateProgressPct()})
	case UpdateReady:
		label = a.t(c, "update.sidebarReady")
	default:
		ver := ""
		if a.Update.Release != nil {
			ver = a.Update.Release.Version
		}
		label = a.tf(c, "update.sidebarPill", map[string]any{"version": ver})
	}

	// Outer padded wrapper avoids combining FillWidth() with horizontal Margin().
	ui.Box(c.Key("sidebar-update-wrap")).FillWidth().Padding(0, 10, 6, 10).Shrink(0).Children(func() {
		btn := ui.ButtonBase(c.Key("sidebar-update-pill")).
			FillWidth().
			Padding(7, 10).
			Radius(10).
			Background(pal.Surface).
			Border(1, pal.Border).
			Justify(ui.SpaceBetween).
			AlignItems(ui.Center).
			Gap(8).
			Cursor(ui.CursorPointer).
			Label(label)
		if a.Update.Phase == UpdateReady {
			btn.Background(pal.SuccessBg).BorderColor(pal.Success.Alpha(0.35))
		} else if btn.Hovered() {
			btn.Background(pal.SurfaceHover).BorderColor(pal.BorderStrong)
		}
		btn.Transition(components.HoverTransition)
		components.ApplyPressScale(btn, 0.98)
		btn.Children(func() {
			ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
				switch a.Update.Phase {
				case UpdateDownloading, UpdateVerifying:
					ui.Spinner(c).FontSize(11).TextColor(pal.TextSecondary)
				case UpdateReady:
					ui.Icon(c, icons.check).FontSize(12).TextColor(pal.Success)
				default:
					ui.Box(c).Size(7, 7).Radius(components.RadiusPill).Background(pal.Success).Shrink(0)
				}
				fg := pal.Text
				if a.Update.Phase == UpdateReady {
					fg = pal.Success
				}
				ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(fg).SingleLine().Grow(1).MinWidth(0)
			})
			ui.Icon(c, icons.chevronR).FontSize(11).TextColor(pal.TextMuted)
		})
		if btn.Clicked() {
			a.Update.ModalOpen = true
		}
	})
}

// renderUpdateModal draws the Software Update modal overlay above either the
// main workspace or the Settings page.
func (a *App) renderUpdateModal(c *ui.Context, pal components.Palette) {
	if !a.Update.ModalOpen {
		return
	}

	components.Modal(c, pal, &a.Update.ModalOpen, 496, a.t(c, "update.modalTitle"), func() {
		rel := a.Update.Release
		curVer := a.currentAppVersion()
		releasesURL := a.updaterClient().ReleasesPageURL()
		if rel != nil && rel.HTMLURL != "" {
			releasesURL = rel.HTMLURL
		}

		switch a.Update.Phase {
		case UpdateChecking, UpdateIdle:
			ui.Row(c).FillWidth().Padding(14, 4).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c).FontSize(16).TextColor(pal.TextSecondary)
				ui.Column(c).Gap(3).Children(func() {
					ui.Text(c, a.t(c, "update.checking")).FontSize(13).FontWeight(600).TextColor(pal.Text)
					ui.Text(c, curVer).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted)
				})
			})
			ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
				if components.SecondaryButton(c, pal, a.t(c, "update.later"), nil) {
					a.Update.ModalOpen = false
				}
			})

		case UpdateUpToDate:
			ui.Row(c).FillWidth().Padding(8, 2).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(36, 36).Radius(10).Background(pal.SuccessBg).Center().Shrink(0).Children(func() {
					ui.Icon(c, icons.check).FontSize(16).TextColor(pal.Success)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Text(c, a.t(c, "update.upToDateTitle")).FontSize(14).FontWeight(600).TextColor(pal.Text)
					bodyKey := "update.upToDateBody"
					if a.Update.NoReleaseYet {
						bodyKey = "update.noReleaseBody"
					}
					ui.Text(c, a.tf(c, bodyKey, map[string]any{"version": curVer})).FontSize(12).TextColor(pal.TextMuted)
				})
			})
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Padding(4, 0, 0, 0).Children(func() {
				if components.GhostButton(c, pal, a.t(c, "update.openReleases"), icons.external, pal.TextMuted, false) {
					a.openExternalURL(releasesURL)
				}
				if components.PrimaryButton(c, pal, a.t(c, "update.later"), nil) {
					a.Update.ModalOpen = false
				}
			})

		case UpdateAvailable, UpdateDownloading, UpdateVerifying:
			latestVer := ""
			if rel != nil {
				latestVer = rel.Version
			}
			// Header: Cove logo + release title + version pill.
			ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Image(c, icons.logo).Size(34, 34).Shrink(0)
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					ui.Text(c, a.tf(c, "update.availableTitle", map[string]any{"version": latestVer})).
						FontSize(14).FontWeight(600).TextColor(pal.Text)
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Padding(2, 7).Radius(components.RadiusPill).Background(pal.SurfaceMuted).Children(func() {
							ui.Text(c, a.tf(c, "update.versionTransition", map[string]any{
								"current": curVer,
								"latest":  latestVer,
							})).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextSecondary).SingleLine()
						})
						if rel != nil && rel.AssetSize > 0 {
							ui.Text(c, formatByteSize(rel.AssetSize)).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
						}
					})
				})
			})

			// Scrollable release notes card.
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				ui.Text(c, a.t(c, "update.releaseNotes")).FontSize(11).FontWeight(500).TextColor(pal.TextMuted)
				components.Inset(c, pal).FillWidth().Padding(10, 12).Children(func() {
					ui.Scroll(c.Key("update-notes-scroll")).MaxHeight(180).FillWidth().Children(func() {
						notes := ""
						if rel != nil {
							notes = strings.TrimSpace(rel.Notes)
						}
						if notes == "" {
							ui.Text(c, a.t(c, "update.noNotes")).FontSize(12).TextColor(pal.TextMuted)
						} else {
							markdown.View(c, notes, &a.ReasoningMDOpts)
						}
					})
				})
			})

			if a.Update.Phase == UpdateDownloading || a.Update.Phase == UpdateVerifying {
				pct := a.updateProgressPct()
				statusText := a.tf(c, "update.downloading", map[string]any{"version": latestVer})
				if a.Update.Phase == UpdateVerifying {
					statusText = a.t(c, "update.verifying")
					pct = 100
				}
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						ui.Text(c, statusText).FontSize(12).FontWeight(500).TextColor(pal.TextSecondary).SingleLine()
						if a.Update.Phase == UpdateDownloading && a.Update.Total > 0 {
							ui.Text(c, fmt.Sprintf("%s / %s · %d%%", formatByteSize(a.Update.Downloaded), formatByteSize(a.Update.Total), pct)).
								Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
						}
					})
					// Progress track + fill bar.
					track := ui.Box(c).FillWidth().Height(6).Radius(components.RadiusPill).Background(pal.SurfaceMuted).Clip()
					trackW := track.Bounds().W
					track.Children(func() {
						fillW := trackW * float32(pct) / 100
						if fillW < 6 && pct > 0 {
							fillW = 6
						}
						if fillW > 0 {
							ui.Box(c).Height(6).Width(fillW).Radius(components.RadiusPill).Background(pal.PrimaryBg)
						}
					})
				})

				ui.Row(c).FillWidth().Justify(ui.End).Padding(4, 0, 0, 0).Children(func() {
					if components.SecondaryButton(c, pal, a.t(c, "rename.cancel"), nil) {
						a.CancelUpdateDownload()
					}
				})
			} else {
				hasAsset := rel != nil && rel.AssetURL != ""
				if !hasAsset {
					ui.Text(c, a.t(c, "update.noAssetHint")).FontSize(12).TextColor(pal.TextMuted)
				}
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Padding(4, 0, 0, 0).Children(func() {
					if components.GhostButton(c, pal, a.t(c, "update.skipVersion"), nil, pal.TextMuted, false) {
						if rel != nil {
							a.SkippedVersion = rel.Version
							a.savePreferences()
						}
						a.Update.ModalOpen = false
					}
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						if components.SecondaryButton(c, pal, a.t(c, "update.later"), nil) {
							a.Update.ModalOpen = false
						}
						if hasAsset {
							if components.PrimaryButton(c, pal, a.t(c, "update.downloadAndInstall"), icons.arrowDown) {
								a.StartUpdateDownload()
							}
						} else {
							if components.PrimaryButton(c, pal, a.t(c, "update.openReleases"), icons.external) {
								a.openExternalURL(releasesURL)
							}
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
			ui.Row(c).FillWidth().Padding(8, 2).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(36, 36).Radius(10).Background(pal.SuccessBg).Center().Shrink(0).Children(func() {
					ui.Icon(c, icons.check).FontSize(16).TextColor(pal.Success)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Text(c, a.tf(c, "update.readyTitle", map[string]any{"version": latestVer})).FontSize(14).FontWeight(600).TextColor(pal.Text)
					ui.Text(c, a.t(c, "update.readyBody")).FontSize(12).TextColor(pal.TextMuted)
				})
			})
			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Padding(4, 0, 0, 0).Children(func() {
				if components.SecondaryButton(c, pal, a.t(c, "update.later"), nil) {
					a.Update.ModalOpen = false
				}
				if components.PrimaryButton(c, pal, a.t(c, "update.restartAndUpdate"), icons.refresh) {
					a.ApplyStagedUpdate()
				}
			})

		case UpdateError:
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, a.t(c, "update.errorTitle")).FontSize(13).FontWeight(600).TextColor(pal.Danger)
				if a.Update.ErrorMsg != "" {
					components.Inset(c, pal).FillWidth().Padding(8, 10).Children(func() {
						ui.Text(c, a.Update.ErrorMsg).Font(pal.EffectiveMonoFont()).FontSize(11).TextColor(pal.TextSecondary)
					})
				}
			})
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Padding(4, 0, 0, 0).Children(func() {
				if components.GhostButton(c, pal, a.t(c, "update.openReleases"), icons.external, pal.TextMuted, false) {
					a.openExternalURL(releasesURL)
				}
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if components.SecondaryButton(c, pal, a.t(c, "update.later"), nil) {
						a.Update.ModalOpen = false
					}
					if components.PrimaryButton(c, pal, a.t(c, "update.retry"), icons.refresh) {
						a.CheckForUpdates(true)
					}
				})
			})
		}
	})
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
