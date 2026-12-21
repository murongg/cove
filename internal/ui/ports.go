package coveui

import (
	"context"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type worktreePort struct {
	number   int
	conflict bool
	owner    string
	https    bool
}

var (
	portInUse = regexp.MustCompile(`(?i)eaddrinuse|address already in use|port\s+\d+\s+(?:is\s+)?(?:already\s+)?in use`)
	bindPort  = regexp.MustCompile(`(?i)(?:port\s+|:)(\d{1,5})\b`)
	localURL  = regexp.MustCompile(`(?i)\b(https?)://(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1\]):(\d{1,5})\b`)
)

func worktreePorts(root string, roots []string, listeners map[int]string, output string) []worktreePort {
	if len(listeners) == 0 || !slices.Contains(roots, root) {
		return nil
	}
	conflicts := make(map[int]bool)
	urls := make(map[int]string)
	for line := range strings.SplitSeq(output, "\n") {
		if portInUse.MatchString(line) {
			// The bind address can precede the error; ignore leading timestamps.
			if matches := bindPort.FindAllStringSubmatch(line, -1); len(matches) > 0 {
				n, _ := strconv.Atoi(matches[len(matches)-1][1])
				conflicts[n] = true
			}
		}
		for _, match := range localURL.FindAllStringSubmatch(line, -1) {
			n, _ := strconv.Atoi(match[2])
			urls[n] = strings.ToLower(match[1])
		}
	}
	// lsof reports physical paths even when a checkout uses a symlink.
	physical := make(map[string]string)
	for _, path := range roots {
		if _, seen := physical[path]; seen {
			continue
		}
		physical[path] = path
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			physical[path] = resolved
		}
	}
	var ports []worktreePort
	for _, number := range slices.Sorted(maps.Keys(listeners)) {
		dir := listeners[number]
		owner := ""
		// Worktrees can live under the main checkout. Prefer the closest root.
		for path, resolved := range physical {
			if len(resolved) <= len(physical[owner]) {
				continue
			}
			if rel, err := filepath.Rel(resolved, dir); err == nil && filepath.IsLocal(rel) {
				owner = path
			}
		}
		// Windows netstat lacks cwd. Require a matching local URL in this tray.
		if !conflicts[number] && physical[owner] != physical[root] && !(dir == "" && urls[number] != "") {
			continue
		}
		ports = append(ports, worktreePort{number: number, owner: owner, conflict: conflicts[number], https: urls[number] == "https"})
	}
	return ports
}

func (a *App) renderTerminalPorts(pal components.Palette, tab *ChatTab, th *Thread) {
	probe := a.portListeners
	if probe == nil || !th.hasWorkspaceDir() {
		return
	}
	root := filepath.Clean(expandHome(th.WorktreePath))
	ports := ui.NewSignalFunc([]worktreePort(nil), slices.Equal[[]worktreePort])
	unavailable := ui.NewSignal(false)
	ctx, cancel := context.WithCancel(a.lifecycleContext())
	c := ui.Current()
	var stop func()
	var poll func()
	poll = func() {
		term := th.Term
		logs := slices.Clone(th.TerminalLogs[max(0, len(th.TerminalLogs)-40):])
		var roots []string
		for _, other := range a.Threads {
			if other.hasWorkspaceDir() {
				roots = append(roots, filepath.Clean(expandHome(other.WorktreePath)))
			}
		}
		go func() {
			scan, done := context.WithTimeout(ctx, 3*time.Second)
			defer done()
			listeners, err := probe(scan)
			if ctx.Err() != nil {
				return
			}
			if term != nil {
				logs = append(logs, term.Text())
			}
			for i, line := range logs {
				logs[i] = line[max(0, len(line)-8192):]
			}
			items := worktreePorts(root, roots, listeners, strings.Join(logs, "\n"))
			a.postOnUI(func() {
				if ctx.Err() != nil {
					return
				}
				ports.Set(items)
				unavailable.Set(err != nil)
				stop = c.After(5*time.Second, poll)
			})
		}()
	}
	poll()
	ui.OnCleanup(func() {
		cancel()
		if stop != nil {
			stop()
		}
	})

	ui.Dynamic(func() {
		a.sig.locale.Get()
		if unavailable.Get() {
			ui.Text(a.t("ports.unavailable")).Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.Padding(4, 14))
			return
		}
		items := ports.Get()
		if len(items) == 0 {
			return
		}
		ui.ScrollView().Key("ports-"+tab.ID).Scrollbars(false).Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill), s.Height(30), s.NoShrink(true), s.Padding(0, 6), s.Align(s.Center)).Children(func() {
			for _, p := range items {
				number := strconv.Itoa(p.number)
				label, icon, color := ":"+number, icons.external, pal.Link
				if p.conflict {
					label = a.tf("ports.conflict", map[string]any{"port": number})
					if p.owner != "" {
						label += " · " + filepath.Base(p.owner)
					}
					icon, color = icons.alertCircle, pal.Warning
				}
				// Never pass arbitrary terminal text to the OS URL handler.
				url := "http://localhost:" + number
				if p.https {
					url = "https://localhost:" + number
				}
				components.GhostButton(pal, label, icon, color, false).Key("port-" + tab.ID + "-" + number).Tooltip(url).Style(s.NoShrink(true)).OnClick(func() { a.openExternalURL(url) })
			}
		})
	})
}
