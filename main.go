package main

import (
	"context"
	_ "embed"
	"fmt"
	"log"
	"os"
	"time"

	"cove/internal/bots"
	"cove/internal/config"
	"cove/internal/i18n"
	"cove/internal/remote"
	coveui "cove/internal/ui"
	"cove/internal/updater"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// version is overridden at release build time via -ldflags "-X main.version=vX.Y.Z".
var version = "dev"

//go:embed assets/icon.png
var appIconPNG []byte

func windowActivationHandler(show func()) func(bool) {
	return func(bool) { show() }
}

func buildMenu(app *coveui.App, locale string, remoteMode bool) *mygo.Menu {
	t := func(k string) string { return i18n.T(locale, k) }
	langItems := []*mygo.MenuItem{
		{
			Label: t("app.menu.langSystem"),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if app.Win != nil {
					app.Win.Update(func() {
						app.SetLocale("")
						app.SavePreferences()
						app.Sync()
					})
				} else {
					app.SetLocale("")
				}
			},
		},
		mygo.Separator(),
	}
	for _, loc := range i18n.AllLocales() {
		tag := loc.Tag
		langItems = append(langItems, &mygo.MenuItem{
			Label: loc.NativeName,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if app.Win != nil {
					app.Win.Update(func() {
						app.SetLocale(tag)
						app.SavePreferences()
						app.Sync()
					})
				} else {
					app.SetLocale(tag)
				}
			},
		})
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu},
		{Role: mygo.RoleEditMenu},
		{Label: t("app.menu.workspace"), Submenu: []*mygo.MenuItem{
			{
				Label:       t("app.menu.newTab"),
				Accelerator: "CmdOrCtrl+T",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if app.Win != nil {
						app.Win.Update(app.NewTab)
					}
				},
			},
			{
				Label:       t("menu.close"),
				Accelerator: "CmdOrCtrl+W",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if app.Win != nil {
						app.Win.Update(app.CloseActiveTab)
					}
				},
			},
			{
				ID:          "renameTab",
				Disabled:    remoteMode,
				Label:       t("menu.renameTab"),
				Accelerator: "CmdOrCtrl+R",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if app.Win != nil {
						app.Win.Update(app.RenameActiveTab)
					}
				},
			},
			{
				Label:       t("app.menu.toggleSplit"),
				Accelerator: "CmdOrCtrl+\\",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if app.Win != nil {
						app.Win.Update(app.ToggleSplit)
					}
				},
			},
			{
				Label:       t("app.menu.toggleSidebar"),
				Accelerator: "CmdOrCtrl+B",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if app.Win != nil {
						app.Win.Update(app.ToggleSidebar)
					}
				},
			},
			{
				Label:       t("app.menu.toggleDiff"),
				Accelerator: "CmdOrCtrl+D",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if app.Win != nil {
						app.Win.Update(app.ToggleDiffPanel)
					}
				},
			},
			{
				ID:          "terminal",
				Disabled:    remoteMode,
				Label:       t("cmdPalette.toggleTerminal"),
				Accelerator: "Ctrl+`",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if app.Win != nil {
						app.Win.Update(app.ToggleTerminalTray)
					}
				},
			},
			{
				ID:          "commandPalette",
				Disabled:    remoteMode,
				Label:       t("chat.shortcutCommandPalette"),
				Accelerator: "CmdOrCtrl+K",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if app.Win != nil {
						app.Win.Update(app.ToggleCommandPalette)
					}
				},
			},
			mygo.Separator(),
			{
				Label:       t("app.menu.fontSizeIncrease"),
				Accelerator: "CmdOrCtrl+=",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if app.Win != nil {
						app.Win.Update(func() {
							if app.ShowOnboarding || app.LightboxImagePath != "" {
								return
							}
							app.AdjustFontSize(1)
							app.Sync()
						})
					}
				},
			},
			{
				Label:       t("app.menu.fontSizeDecrease"),
				Accelerator: "CmdOrCtrl+-",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if app.Win != nil {
						app.Win.Update(func() {
							if app.ShowOnboarding || app.LightboxImagePath != "" {
								return
							}
							app.AdjustFontSize(-1)
							app.Sync()
						})
					}
				},
			},
			{
				Label:       t("app.menu.fontSizeReset"),
				Accelerator: "CmdOrCtrl+0",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if app.Win != nil {
						app.Win.Update(func() {
							if app.ShowOnboarding || app.LightboxImagePath != "" {
								return
							}
							app.ResetFontSize()
							app.Sync()
						})
					}
				},
			},
			mygo.Separator(),
			{Label: t("app.menu.language"), Submenu: langItems},
			{
				Label: t("app.menu.checkUpdates"),
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if app.Win != nil {
						app.Win.Update(func() {
							app.CheckForUpdates(true)
							app.Sync()
						})
					}
				},
			},
			{
				ID:       "checkAgentUpdates",
				Disabled: remoteMode,
				Label:    t("app.menu.checkAgentUpdates"),
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if app.Win != nil {
						app.Win.Update(func() {
							if app.ShowOnboarding {
								return
							}
							app.OpenAgentSettingsAndCheckUpdates()
							app.Sync()
						})
					}
				},
			},
			{
				ID:          "settings",
				Label:       t("app.menu.settings"),
				Accelerator: "CmdOrCtrl+,",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if app.Win != nil {
						app.Win.Update(app.ToggleSettings)
					}
				},
			},
			{
				ID:       "setupGuide",
				Disabled: remoteMode,
				Label:    t("app.menu.setupGuide"),
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if app.Win != nil {
						app.Win.Update(func() {
							app.OpenOnboarding()
							app.Sync()
						})
					}
				},
			},
		}},
		{Role: mygo.RoleWindowMenu},
	})
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--version", "-version", "-v":
			fmt.Printf("cove %s\n", version)
			return
		case "serve":
			if err := remote.RunServeCLI(os.Args[2:], version); err != nil {
				log.Fatal(err)
			}
			return
		case "relay":
			if err := remote.RunRelayCLI(os.Args[2:], version); err != nil {
				log.Fatal(err)
			}
			return
		case "automations", "automation", "bot":
			if err := bots.RunCLI(os.Args[1:], os.Stdout, os.Stderr); err != nil {
				fmt.Fprintf(os.Stderr, "cove %s: %v\n", os.Args[1], err)
				os.Exit(1)
			}
			return
		}
	}

	app := coveui.NewApp()
	app.AppVersion = version
	app.Updater = updater.NewClient()
	prefsPath, err := config.DefaultPath()
	if err != nil {
		log.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	err = app.ConnectResident(ctx, prefsPath, executable)
	cancel()
	if err != nil {
		log.Fatalf("connect to Cove service: %v", err)
	}
	// Strip seeded demo fixtures before window creation so frame 1 never
	// flashes mock repos, while deferring shell PATH hydration, DLL hashing,
	// and CLI detection until after the window is visible.
	app.PrepareLiveWorkspace()

	// Register before mygo.App.Run so clicking a notification (including one
	// that launches or reactivates Cove on macOS) routes directly to its thread.
	mygo.App.OnNotificationClick(func(id string) {
		app.HandleNotificationClick(id)
	})
	// mygo handles Dock reopen events itself, so Cove must explicitly focus its
	// existing window when the app is reactivated.
	mygo.App.OnActivate(windowActivationHandler(func() {
		if app.Win != nil {
			app.Win.Show()
		}
	}))

	mygo.App.WhenReady(func() {
		if app.LocaleOverride != "" {
			mygo.App.SetLocale(app.LocaleOverride)
		}
		remoteMode := false
		app.OnRemoteModeChanged = func(active bool) {
			remoteMode = active
			mygo.App.SetMenu(buildMenu(app, mygo.App.Locale(), remoteMode))
		}
		app.OnLocaleChanged = func(locale string) {
			mygo.App.SetMenu(buildMenu(app, locale, remoteMode))
		}
		mygo.App.SetMenu(buildMenu(app, mygo.App.Locale(), remoteMode))
		_ = mygo.App.Dock.SetIcon(appIconPNG)
		app.OnRunningCountChanged = mygo.App.SetBadgeCount

		app.Win = mygo.NewWindow(mygo.WindowOptions{
			Title:                "Cove",
			Width:                1320,
			Height:               840,
			MinWidth:             880,
			MinHeight:            580,
			TitleBarStyle:        mygo.TitleBarHiddenInset,
			TrafficLightPosition: &mygo.Point{X: 16, Y: 14},
			TitleBarHeight:       40,
			StateKey:             "cove-main",
			Content:              ui.View(app.View),
		})
		_ = app.Win.SetIcon(appIconPNG)
		app.Win.OnClosed(func() {
			app.Close()
		})
		// Run heavy startup I/O (embedded terminal extraction, login-shell PATH
		// hydration, CLI detection, model catalogs) off the pre-window critical path.
		go func() {
			if err := cacheBundledTerminal(); err != nil {
				log.Printf("prepare bundled terminal library: %v", err)
			}
		}()
		app.EnableLiveRuntime()
		app.StartAnalytics("https://analytics.trackdock.dev/track", "td_pub_d2527f95d36743a6")
		app.ResumeBackgroundRuns()
		app.StartResidentWorkspace()
		app.StartAutoUpdateCheck()
		app.StartAutoAgentUpdateCheck()
		app.StartQuotaPolling()
		app.StartPRPolling()
		app.StartOverlapPolling()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
