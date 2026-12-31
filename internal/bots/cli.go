package bots

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// RunCLI executes `cove automations ...` or `cove bot ...` subcommands.
// When COVE_BOT_API and COVE_BOT_TOKEN are set (injected by Cove into Bot runs),
// mutations hit the live loopback ControlServer so the running UI updates immediately.
// Otherwise it falls back to direct local store persistence under COVE_BOTS_DIR.
func RunCLI(args []string, stdout, stderr io.Writer) error {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	if len(args) == 0 {
		return errors.New("usage: cove <automations|bot> <subcommand> [options]")
	}
	cli := newBotCLIClient()
	switch args[0] {
	case "automations", "automation":
		return cli.runAutomations(args[1:], stdout, stderr)
	case "bot":
		return cli.runBot(args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown command %q (expected automations or bot)", args[0])
	}
}

type botCLIClient struct {
	apiURL  string
	token   string
	botID   string
	chatID  string
	botsDir string
	http    *http.Client
}

func newBotCLIClient() *botCLIClient {
	dir := strings.TrimSpace(os.Getenv("COVE_BOTS_DIR"))
	botID := strings.TrimSpace(os.Getenv("COVE_BOT_ID"))
	if dir == "" {
		// If invoked from inside a bot folder (<botsDir>/<slug>) with scrubbed env vars,
		// infer both botsDir and botID from cwd automatically.
		if wd, err := os.Getwd(); err == nil {
			if _, statErr := os.Stat(filepath.Join(wd, botMetaFileName)); statErr == nil {
				dir = filepath.Dir(wd)
				if botID == "" {
					botID = filepath.Base(wd)
				}
			}
		}
	}
	if dir == "" {
		dir = DefaultBotsDir()
	}
	tok := strings.TrimSpace(os.Getenv("COVE_BOT_AUTH"))
	if tok == "" {
		tok = strings.TrimSpace(os.Getenv("COVE_BOT_TOKEN"))
	}
	return &botCLIClient{
		apiURL:  strings.TrimRight(strings.TrimSpace(os.Getenv("COVE_BOT_API")), "/"),
		token:   tok,
		botID:   botID,
		chatID:  strings.TrimSpace(os.Getenv("COVE_BOT_CHAT_ID")),
		botsDir: dir,
		// COVE_BOT_API is always a 127.0.0.1 loopback server; bypass http_proxy/ALL_PROXY
		// (commonly exported by user ~/.zshrc inside agent shells) so local CLI calls never hang.
		http: &http.Client{
			Timeout:   30 * time.Second,
			Transport: &http.Transport{Proxy: nil},
		},
	}
}

func (c *botCLIClient) resolveBot(flagBot string) (string, error) {
	id := strings.TrimSpace(flagBot)
	if id == "" {
		id = c.botID
	}
	if id == "" {
		return "", errors.New("bot id/slug is required (pass --bot <slug> or set COVE_BOT_ID)")
	}
	return id, nil
}

func (c *botCLIClient) useAPI() bool {
	return c.apiURL != "" && c.token != ""
}

func (c *botCLIClient) doAPI(method, path string, body any, out any) error {
	if !c.useAPI() {
		return errControlUnavailable
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.apiURL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var errObj struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(rawResp, &errObj) == nil && errObj.Error != "" {
			return errors.New(errObj.Error)
		}
		return fmt.Errorf("bot control api returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(rawResp)))
	}
	if out != nil && len(bytes.TrimSpace(rawResp)) > 0 {
		return json.Unmarshal(rawResp, out)
	}
	return nil
}

func (c *botCLIClient) openLocalManager() (*Manager, error) {
	mgr, err := NewManager(c.botsDir, nil)
	if errors.Is(err, os.ErrPermission) {
		// A sandbox may only write sidecars inside one bot directory.
		return newManager(c.botsDir, nil, true)
	}
	return mgr, err
}

func isSandboxOrConnectError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errControlUnavailable) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "operation not permitted") ||
		strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "permission denied")
}

// withAPIOrLocal tries the live loopback ControlServer first; when an agent sandbox
// (such as Codex workspace-write on macOS) blocks loopback sockets, it automatically
// falls back to direct local file persistence inside the bot folder.
func (c *botCLIClient) withAPIOrLocal(apiFn func() error, localFn func(*Manager) error) error {
	if c.useAPI() {
		err := apiFn()
		if err == nil || !isSandboxOrConnectError(err) {
			return err
		}
	}
	mgr, err := c.openLocalManager()
	if err != nil {
		return err
	}
	return localFn(mgr)
}

func (c *botCLIClient) runAutomations(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(stdout, "Usage: cove automations <create|list|edit|toggle|remove|run> [options]")
		return nil
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "list", "ls":
		fs := flag.NewFlagSet("automations list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		var list []Automation
		err = c.withAPIOrLocal(func() error {
			return c.doAPI(http.MethodGet, "/v1/bots/"+url.PathEscape(botKey)+"/automations", nil, &list)
		}, func(mgr *Manager) error {
			b := mgr.BotByID(botKey)
			if b == nil {
				return errors.New("bot not found")
			}
			list = b.Automations
			return nil
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, list)
		}
		if len(list) == 0 {
			fmt.Fprintln(stdout, "No automations configured.")
			return nil
		}
		for _, a := range list {
			state := "paused"
			if a.Enabled {
				state = "enabled"
			}
			extra := a.Schedule
			if a.Once && !a.RunAt.IsZero() {
				extra = "once @ " + a.RunAt.Local().Format("2006-01-02 15:04")
			} else if a.CronExpr != "" && extra == "" {
				extra = a.CronExpr
			}
			flags := ""
			if a.SilentWhenOK {
				flags = " [silent]"
			}
			fmt.Fprintf(stdout, "%s\t[%s]%s\t%s\t(%s)\n", a.ID, state, flags, a.Title, extra)
		}
		return nil

	case "create", "add":
		fs := flag.NewFlagSet("automations create", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		nameFlag := fs.String("name", "", "Automation name/title")
		titleFlag := fs.String("title", "", "Alias for --name")
		triggerFlag := fs.String("trigger", "", "Preset (hourly|daily|weekdays|weekly) or 5-field cron")
		schedFlag := fs.String("schedule", "", "Alias for --trigger")
		timeFlag := fs.String("time", "", "Time HH:MM for daily/weekdays/weekly presets")
		dayFlag := fs.Int("day", 1, "Day of week (0=Sun..6=Sat) for weekly preset")
		onceFlag := fs.Bool("once", false, "One-shot reminder (fires once then deletes)")
		byFlag := fs.String("by", "", "Fire time for --once (RFC3339, YYYY-MM-DD HH:MM, HH:MM, or +10m)")
		onFlag := fs.String("on", "", "Local polling event trigger (github.review_requested|github.ci_failed|linear.assigned)")
		filterFlag := fs.String("filter", "", "Optional owner/repo or Linear team filter for --on")
		precheckFlag := fs.String("precheck", "", "Optional shell command; exit 0 proceeds, non-zero skips run")
		silentFlag := fs.Bool("silent", false, "Stay silent when nothing requires attention (skip chat message and notifications)")
		promptFlag := fs.String("prompt", "", "Task prompt executed when triggered")
		disabledFlag := fs.Bool("disabled", false, "Create paused")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		title := strings.TrimSpace(*nameFlag)
		if title == "" {
			title = strings.TrimSpace(*titleFlag)
		}
		prompt := strings.TrimSpace(*promptFlag)
		if title == "" && prompt != "" {
			title = prompt
			if len([]rune(title)) > 48 {
				title = string([]rune(title)[:48])
			}
		}
		if title == "" {
			return errors.New("--name (or --prompt) is required")
		}
		if prompt == "" {
			prompt = title
		}
		au := Automation{
			Title:        title,
			Prompt:       prompt,
			Precheck:     strings.TrimSpace(*precheckFlag),
			SilentWhenOK: *silentFlag,
			Enabled:      !*disabledFlag,
		}
		trig := strings.TrimSpace(*triggerFlag)
		if trig == "" {
			trig = strings.TrimSpace(*schedFlag)
		}
		if strings.TrimSpace(*onFlag) != "" {
			src, label, ok := NormalizeEventSource(*onFlag)
			if !ok {
				return fmt.Errorf("unsupported --on event %q (use github.review_requested, github.ci_failed, or linear.assigned)", *onFlag)
			}
			au.Trigger = "Event"
			au.EventSource = src
			au.EventFilter = strings.TrimSpace(*filterFlag)
			au.Schedule = label
			if au.EventFilter != "" {
				au.Schedule += " (" + au.EventFilter + ")"
			}
		} else if *onceFlag || strings.TrimSpace(*byFlag) != "" {
			runAt, pErr := ParseOneShotTime(*byFlag, time.Now())
			if pErr != nil {
				return pErr
			}
			au.Trigger = "Once"
			au.Once = true
			au.RunAt = runAt
			au.Schedule = "Once · " + runAt.Local().Format("2006-01-02 15:04")
		} else {
			cronExpr, label, pErr := ParseSchedulePreset(trig, *timeFlag, *dayFlag)
			if pErr != nil {
				return pErr
			}
			au.Trigger = "Schedule"
			au.CronExpr = cronExpr
			au.Schedule = label
		}
		var created Automation
		err = c.withAPIOrLocal(func() error {
			return c.doAPI(http.MethodPost, "/v1/bots/"+url.PathEscape(botKey)+"/automations", au, &created)
		}, func(mgr *Manager) error {
			var aErr error
			created, aErr = mgr.AddAutomation(botKey, au)
			return aErr
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, created)
		}
		fmt.Fprintf(stdout, "Created automation %s: %s (%s)\n", created.ID, created.Title, created.Schedule)
		return nil

	case "edit", "update":
		fs := flag.NewFlagSet("automations edit", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		idFlag := fs.String("id", "", "Automation ID")
		nameFlag := fs.String("name", "", "Updated title")
		triggerFlag := fs.String("trigger", "", "Updated preset or 5-field cron")
		timeFlag := fs.String("time", "", "Time HH:MM for presets")
		dayFlag := fs.Int("day", 1, "Day 0..6 for weekly")
		onceFlag := fs.Bool("once", false, "Convert to one-shot reminder")
		byFlag := fs.String("by", "", "One-shot fire time")
		onFlag := fs.String("on", "", "Convert to event trigger (github.review_requested, github.ci_failed, linear.assigned)")
		filterFlag := fs.String("filter", "", "Event filter (e.g. owner/repo)")
		precheckFlag := fs.String("precheck", "", "Updated precheck command")
		silentFlag := fs.Bool("silent", false, "Stay silent when nothing requires attention")
		noSilentFlag := fs.Bool("no-silent", false, "Always post result to Home Chat")
		promptFlag := fs.String("prompt", "", "Updated prompt")
		enabledFlag := fs.Bool("enabled", false, "Enable rule")
		disabledFlag := fs.Bool("disabled", false, "Disable rule")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		if strings.TrimSpace(*idFlag) == "" {
			return errors.New("--id is required")
		}
		patch := map[string]any{}
		if strings.TrimSpace(*nameFlag) != "" {
			patch["title"] = strings.TrimSpace(*nameFlag)
		}
		if strings.TrimSpace(*promptFlag) != "" {
			patch["prompt"] = strings.TrimSpace(*promptFlag)
		}
		if *precheckFlag != "" {
			patch["precheck"] = strings.TrimSpace(*precheckFlag)
		}
		if strings.TrimSpace(*onFlag) != "" {
			src, label, ok := NormalizeEventSource(*onFlag)
			if !ok {
				return fmt.Errorf("unsupported --on event %q (use github.review_requested, github.ci_failed, or linear.assigned)", *onFlag)
			}
			sched := label
			if strings.TrimSpace(*filterFlag) != "" {
				sched += " (" + strings.TrimSpace(*filterFlag) + ")"
			}
			patch["trigger"] = "Event"
			patch["once"] = false
			patch["cron"] = ""
			patch["event_source"] = src
			patch["event_filter"] = strings.TrimSpace(*filterFlag)
			patch["schedule"] = sched
		} else if *onceFlag || strings.TrimSpace(*byFlag) != "" {
			runAt, pErr := ParseOneShotTime(*byFlag, time.Now())
			if pErr != nil {
				return pErr
			}
			patch["trigger"] = "Once"
			patch["once"] = true
			patch["run_at"] = runAt
			patch["cron"] = ""
			patch["event_source"] = ""
			patch["event_filter"] = ""
			patch["schedule"] = "Once · " + runAt.Local().Format("2006-01-02 15:04")
		} else if strings.TrimSpace(*triggerFlag) != "" {
			cronExpr, label, pErr := ParseSchedulePreset(*triggerFlag, *timeFlag, *dayFlag)
			if pErr != nil {
				return pErr
			}
			patch["trigger"] = "Schedule"
			patch["once"] = false
			patch["cron"] = cronExpr
			patch["event_source"] = ""
			patch["event_filter"] = ""
			patch["schedule"] = label
		}
		if *enabledFlag {
			patch["enabled"] = true
		} else if *disabledFlag {
			patch["enabled"] = false
		}
		silentSet := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "silent" {
				silentSet = true
			}
		})
		if *noSilentFlag {
			patch["silent_when_ok"] = false
		} else if silentSet {
			patch["silent_when_ok"] = *silentFlag
		}
		var updated Automation
		err = c.withAPIOrLocal(func() error {
			return c.doAPI(http.MethodPatch, "/v1/bots/"+url.PathEscape(botKey)+"/automations/"+url.PathEscape(*idFlag), patch, &updated)
		}, func(mgr *Manager) error {
			var uErr error
			updated, uErr = mgr.UpdateAutomation(botKey, *idFlag, func(au *Automation) {
				if v, ok := patch["title"].(string); ok {
					au.Title = v
				}
				if v, ok := patch["prompt"].(string); ok {
					au.Prompt = v
				}
				if v, ok := patch["precheck"].(string); ok {
					au.Precheck = v
				}
				if v, ok := patch["trigger"].(string); ok {
					au.Trigger = v
				}
				if v, ok := patch["once"].(bool); ok {
					au.Once = v
				}
				if v, ok := patch["run_at"].(time.Time); ok {
					au.RunAt = v
				}
				if v, ok := patch["cron"].(string); ok {
					au.CronExpr = v
				}
				if v, ok := patch["event_source"].(string); ok {
					au.EventSource = v
				}
				if v, ok := patch["event_filter"].(string); ok {
					au.EventFilter = v
				}
				if v, ok := patch["schedule"].(string); ok {
					au.Schedule = v
				}
				if v, ok := patch["enabled"].(bool); ok {
					au.Enabled = v
				}
				if v, ok := patch["silent_when_ok"].(bool); ok {
					au.SilentWhenOK = v
				}
			})
			return uErr
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, updated)
		}
		fmt.Fprintf(stdout, "Updated automation %s: %s (%s)\n", updated.ID, updated.Title, updated.Schedule)
		return nil

	case "toggle":
		fs := flag.NewFlagSet("automations toggle", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		idFlag := fs.String("id", "", "Automation ID")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		if strings.TrimSpace(*idFlag) == "" {
			return errors.New("--id is required")
		}
		var res struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		}
		err = c.withAPIOrLocal(func() error {
			return c.doAPI(http.MethodPost, "/v1/bots/"+url.PathEscape(botKey)+"/automations/"+url.PathEscape(*idFlag)+"/toggle", nil, &res)
		}, func(mgr *Manager) error {
			en, tErr := mgr.ToggleAutomation(botKey, *idFlag)
			res.ID = *idFlag
			res.Enabled = en
			return tErr
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, res)
		}
		fmt.Fprintf(stdout, "Automation %s enabled=%v\n", res.ID, res.Enabled)
		return nil

	case "remove", "rm", "delete":
		fs := flag.NewFlagSet("automations remove", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		idFlag := fs.String("id", "", "Automation ID")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		if strings.TrimSpace(*idFlag) == "" {
			return errors.New("--id is required")
		}
		err = c.withAPIOrLocal(func() error {
			return c.doAPI(http.MethodDelete, "/v1/bots/"+url.PathEscape(botKey)+"/automations/"+url.PathEscape(*idFlag), nil, nil)
		}, func(mgr *Manager) error {
			return mgr.DeleteAutomation(botKey, *idFlag)
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, map[string]any{"deleted": *idFlag})
		}
		fmt.Fprintf(stdout, "Removed automation %s\n", *idFlag)
		return nil

	case "run":
		fs := flag.NewFlagSet("automations run", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		idFlag := fs.String("id", "", "Automation ID")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		if strings.TrimSpace(*idFlag) == "" {
			return errors.New("--id is required")
		}
		var entry ActivityEntry
		if c.useAPI() {
			err = c.doAPI(http.MethodPost, "/v1/bots/"+url.PathEscape(botKey)+"/automations/"+url.PathEscape(*idFlag)+"/run", nil, &entry)
		} else {
			mgr, mErr := c.openLocalManager()
			if mErr != nil {
				return mErr
			}
			entry, err = mgr.RunAutomation(botKey, *idFlag, true)
		}
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, entry)
		}
		fmt.Fprintf(stdout, "Triggered automation %s: %s\n", *idFlag, entry.Summary)
		return nil

	default:
		return fmt.Errorf("unknown automations subcommand %q", sub)
	}
}

func (c *botCLIClient) runBot(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(stdout, "Usage: cove bot <memory|item|worker|connectors|tools> [subcommand] [options]")
		return nil
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "memory":
		return c.runBotMemory(rest, stdout, stderr)
	case "item", "items":
		return c.runBotItem(rest, stdout, stderr)
	case "worker", "workers":
		return c.runBotWorker(rest, stdout, stderr)
	case "connectors":
		return c.runBotConnectors(rest, stdout, stderr)
	case "tools", "tool":
		return c.runBotTools(rest, stdout, stderr)
	case "list", "ls":
		return c.runBotList(rest, stdout, stderr)
	case "ask":
		return c.runBotAsk(rest, stdout, stderr)
	case "create":
		return c.runBotCreateOffer(rest, stdout, stderr)
	default:
		return fmt.Errorf("unknown bot subcommand %q", sub)
	}
}

func (c *botCLIClient) runBotList(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("bot list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	type botRow struct {
		ID           string   `json:"id"`
		Slug         string   `json:"slug"`
		Name         string   `json:"name"`
		Provider     string   `json:"provider"`
		Purpose      string   `json:"purpose"`
		Paused       bool     `json:"paused"`
		AllowedRepos []string `json:"allowed_repos,omitempty"`
	}
	var list []botRow
	err := c.withAPIOrLocal(func() error {
		return c.doAPI(http.MethodGet, "/v1/bots", nil, &list)
	}, func(mgr *Manager) error {
		for _, b := range mgr.Bots() {
			list = append(list, botRow{
				ID:           b.ID,
				Slug:         b.Slug,
				Name:         b.Name,
				Provider:     b.Provider,
				Purpose:      b.Purpose,
				Paused:       b.Paused,
				AllowedRepos: b.AllowedRepos,
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writePrettyJSON(stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, "No bots configured.")
		return nil
	}
	for _, b := range list {
		fmt.Fprintf(stdout, "%s\t%s\t(%s)\t%s\n", b.Slug, b.Name, b.Provider, b.Purpose)
	}
	return nil
}

func (c *botCLIClient) runBotAsk(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("bot ask", flag.ContinueOnError)
	fs.SetOutput(stderr)
	botFlag := fs.String("bot", "", "Caller bot ID or slug")
	toFlag := fs.String("to", "", "Target bot slug or name")
	promptFlag := fs.String("prompt", "", "Question or task for the target bot")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	fromKey, err := c.resolveBot(*botFlag)
	if err != nil {
		return err
	}
	target := strings.TrimSpace(*toFlag)
	if target == "" {
		return errors.New("--to <bot-slug> is required")
	}
	prompt := strings.TrimSpace(*promptFlag)
	if prompt == "" && fs.NArg() > 0 {
		prompt = strings.TrimSpace(strings.Join(fs.Args(), " "))
	}
	if prompt == "" {
		return errors.New("--prompt is required")
	}
	var res struct {
		To    string `json:"to"`
		Reply string `json:"reply"`
	}
	if err := c.doAPI(http.MethodPost, "/v1/bots/"+url.PathEscape(fromKey)+"/ask", map[string]string{
		"to":     target,
		"prompt": prompt,
	}, &res); err != nil {
		return err
	}
	if *asJSON {
		return writePrettyJSON(stdout, res)
	}
	fmt.Fprintln(stdout, res.Reply)
	return nil
}

func (c *botCLIClient) runBotCreateOffer(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("bot create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	botFlag := fs.String("bot", "", "Current bot ID or slug")
	offerFlag := fs.Bool("offer", true, "Propose creating a new bot via an inline card in chat")
	nameFlag := fs.String("name", "", "Proposed bot name")
	purposeFlag := fs.String("purpose", "", "One-sentence purpose / SOUL.md starter")
	tplFlag := fs.String("template", "", "Optional built-in template id")
	provFlag := fs.String("provider", "", "Optional agent provider (claude, codex, antigravity, ...)")
	modelFlag := fs.String("model", "", "Optional model override")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	_ = *offerFlag
	botKey, err := c.resolveBot(*botFlag)
	if err != nil {
		return err
	}
	offer := CreateBotOffer{
		Name:       strings.TrimSpace(*nameFlag),
		Purpose:    strings.TrimSpace(*purposeFlag),
		TemplateID: strings.TrimSpace(*tplFlag),
		Provider:   strings.TrimSpace(*provFlag),
		Model:      strings.TrimSpace(*modelFlag),
	}
	if offer.Name == "" || offer.Purpose == "" {
		return errors.New("--name and --purpose are required")
	}
	var msg BotMessage
	err = c.withAPIOrLocal(func() error {
		return c.doAPI(http.MethodPost, "/v1/bots/"+url.PathEscape(botKey)+"/offer-create", map[string]any{
			"chat_id": c.chatID,
			"offer":   offer,
		}, &msg)
	}, func(mgr *Manager) error {
		var oErr error
		msg, oErr = mgr.OfferCreateBot(botKey, c.chatID, offer)
		return oErr
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writePrettyJSON(stdout, msg)
	}
	fmt.Fprintf(stdout, "Proposed new bot %q in chat (%s).\n", offer.Name, msg.ID)
	return nil
}

func (c *botCLIClient) runBotMemory(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: cove bot memory <add|list|forget> [options]")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list", "ls":
		fs := flag.NewFlagSet("bot memory list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		var list []MemoryEntry
		if c.useAPI() {
			err = c.doAPI(http.MethodGet, "/v1/bots/"+url.PathEscape(botKey)+"/memory", nil, &list)
		} else {
			mgr, mErr := c.openLocalManager()
			if mErr != nil {
				return mErr
			}
			b := mgr.BotByID(botKey)
			if b == nil {
				return errors.New("bot not found")
			}
			list = b.Memories
		}
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, list)
		}
		for _, m := range list {
			fmt.Fprintf(stdout, "%s\t[%s]\t%s\n", m.ID, m.Date, m.Fact)
		}
		return nil

	case "add":
		fs := flag.NewFlagSet("bot memory add", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		factFlag := fs.String("fact", "", "Durable fact to remember")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		fact := strings.TrimSpace(*factFlag)
		if fact == "" && fs.NArg() > 0 {
			fact = strings.TrimSpace(strings.Join(fs.Args(), " "))
		}
		if fact == "" {
			return errors.New("--fact is required")
		}
		var entry MemoryEntry
		if c.useAPI() {
			err = c.doAPI(http.MethodPost, "/v1/bots/"+url.PathEscape(botKey)+"/memory", map[string]string{"fact": fact}, &entry)
		} else {
			mgr, mErr := c.openLocalManager()
			if mErr != nil {
				return mErr
			}
			entry, err = mgr.AddMemory(botKey, fact)
		}
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, entry)
		}
		fmt.Fprintf(stdout, "Remembered (%s): %s\n", entry.ID, entry.Fact)
		return nil

	case "forget", "rm", "remove":
		fs := flag.NewFlagSet("bot memory forget", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		factFlag := fs.String("fact", "", "Fact text or substring to remove")
		idFlag := fs.String("id", "", "Memory ID to remove")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		needle := strings.TrimSpace(*factFlag)
		if needle == "" {
			needle = strings.TrimSpace(*idFlag)
		}
		if needle == "" {
			return errors.New("--fact or --id is required")
		}
		var res struct {
			Removed int `json:"removed"`
		}
		if c.useAPI() {
			err = c.doAPI(http.MethodPost, "/v1/bots/"+url.PathEscape(botKey)+"/memory/forget", map[string]string{"fact": needle}, &res)
		} else {
			mgr, mErr := c.openLocalManager()
			if mErr != nil {
				return mErr
			}
			res.Removed, err = mgr.ForgetMemoryByFact(botKey, needle)
		}
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, res)
		}
		fmt.Fprintf(stdout, "Removed %d memory entries\n", res.Removed)
		return nil

	default:
		return fmt.Errorf("unknown memory subcommand %q", sub)
	}
}

func (c *botCLIClient) runBotItem(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: cove bot item <create|list|reassign> [options]")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list", "ls":
		fs := flag.NewFlagSet("bot item list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		var list []BotItem
		if c.useAPI() {
			err = c.doAPI(http.MethodGet, "/v1/bots/"+url.PathEscape(botKey)+"/items", nil, &list)
		} else {
			mgr, mErr := c.openLocalManager()
			if mErr != nil {
				return mErr
			}
			b := mgr.BotByID(botKey)
			if b == nil {
				return errors.New("bot not found")
			}
			list = b.Items
		}
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, list)
		}
		for _, it := range list {
			fmt.Fprintf(stdout, "%s\t#%d\t[%s]\t%s\n", it.ID, it.Num, it.Status, it.Title)
		}
		return nil

	case "create", "add":
		fs := flag.NewFlagSet("bot item create", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		titleFlag := fs.String("title", "", "Decision title")
		detailFlag := fs.String("detail", "", "Supporting context/details")
		optionsFlag := fs.String("options", "Approve,Deny", "Comma-separated quick choice buttons")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		if strings.TrimSpace(*titleFlag) == "" {
			return errors.New("--title is required")
		}
		var opts []string
		for _, part := range strings.Split(*optionsFlag, ",") {
			if p := strings.TrimSpace(part); p != "" {
				opts = append(opts, p)
			}
		}
		item := BotItem{
			Title:       strings.TrimSpace(*titleFlag),
			Detail:      strings.TrimSpace(*detailFlag),
			Status:      ItemNeedsYou,
			Suggestions: opts,
			ChatID:      c.chatID,
		}
		var created BotItem
		if c.useAPI() {
			err = c.doAPI(http.MethodPost, "/v1/bots/"+url.PathEscape(botKey)+"/items", item, &created)
		} else {
			mgr, mErr := c.openLocalManager()
			if mErr != nil {
				return mErr
			}
			created, err = mgr.CreateItem(botKey, item)
		}
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, created)
		}
		fmt.Fprintf(stdout, "Created item #%d (%s): %s\n", created.Num, created.ID, created.Title)
		return nil

	case "reassign":
		fs := flag.NewFlagSet("bot item reassign", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Source Bot ID or slug")
		idFlag := fs.String("id", "", "Item ID")
		toFlag := fs.String("to", "", "Target bot slug/ID or 'me'")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		if strings.TrimSpace(*idFlag) == "" || strings.TrimSpace(*toFlag) == "" {
			return errors.New("--id and --to are required")
		}
		var res map[string]any
		if c.useAPI() {
			err = c.doAPI(http.MethodPost, "/v1/bots/"+url.PathEscape(botKey)+"/items/"+url.PathEscape(*idFlag)+"/reassign", map[string]string{"to": strings.TrimSpace(*toFlag)}, &res)
		} else {
			mgr, mErr := c.openLocalManager()
			if mErr != nil {
				return mErr
			}
			woke, rErr := mgr.ReassignItem(botKey, *idFlag, strings.TrimSpace(*toFlag))
			err = rErr
			res = map[string]any{"id": *idFlag, "to": strings.TrimSpace(*toFlag), "woke_target": woke}
		}
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, res)
		}
		fmt.Fprintf(stdout, "Reassigned item %s to %s\n", *idFlag, *toFlag)
		return nil

	default:
		return fmt.Errorf("unknown item subcommand %q", sub)
	}
}

func (c *botCLIClient) runBotWorker(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: cove bot worker <create|list|rm> [options]")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list", "ls":
		fs := flag.NewFlagSet("bot worker list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		var list []BotWorker
		err = c.withAPIOrLocal(func() error {
			return c.doAPI(http.MethodGet, "/v1/bots/"+url.PathEscape(botKey)+"/workers", nil, &list)
		}, func(mgr *Manager) error {
			mgr.ReconcileWorkers()
			b := mgr.BotByID(botKey)
			if b == nil {
				return errors.New("bot not found")
			}
			list = b.Workers
			return nil
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, list)
		}
		for _, w := range list {
			fmt.Fprintf(stdout, "%s\t[%s]\t%s\t%s\t%s\n", w.ID, w.Status, w.RepoName, w.Branch, w.Title)
		}
		return nil

	case "create", "dispatch":
		fs := flag.NewFlagSet("bot worker create", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		repoFlag := fs.String("repo", "", "Repository name (defaults to first authorized repo)")
		promptFlag := fs.String("prompt", "", "Coding task description")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		prompt := strings.TrimSpace(*promptFlag)
		if prompt == "" && fs.NArg() > 0 {
			prompt = strings.TrimSpace(strings.Join(fs.Args(), " "))
		}
		if prompt == "" {
			return errors.New("--prompt is required")
		}
		var wk BotWorker
		if c.useAPI() {
			err = c.doAPI(http.MethodPost, "/v1/bots/"+url.PathEscape(botKey)+"/workers", map[string]string{
				"chat_id": c.chatID,
				"repo":    strings.TrimSpace(*repoFlag),
				"prompt":  prompt,
			}, &wk)
		} else {
			mgr, mErr := c.openLocalManager()
			if mErr != nil {
				return mErr
			}
			wk, err = mgr.DispatchWorker(botKey, c.chatID, strings.TrimSpace(*repoFlag), prompt)
		}
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, wk)
		}
		fmt.Fprintf(stdout, "Dispatched worker %s (%s · %s): %s\n", wk.ID, wk.RepoName, wk.Branch, wk.Title)
		return nil

	case "rm", "remove", "delete", "del":
		fs := flag.NewFlagSet("bot worker rm", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		idFlag := fs.String("id", "", "Worker ID")
		asJSON := fs.Bool("json", false, "Output JSON")
		// Allow a leading positional worker ID before flags (e.g. `cove bot worker rm wk-123 --json`).
		var positionalID string
		parseArgs := rest
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			positionalID = strings.TrimSpace(rest[0])
			parseArgs = rest[1:]
		}
		if err := fs.Parse(parseArgs); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		workerID := strings.TrimSpace(*idFlag)
		if workerID == "" {
			workerID = positionalID
		}
		if workerID == "" && fs.NArg() > 0 {
			workerID = strings.TrimSpace(fs.Arg(0))
		}
		if workerID == "" {
			return errors.New("--id or worker ID argument is required")
		}
		err = c.withAPIOrLocal(func() error {
			return c.doAPI(http.MethodDelete, "/v1/bots/"+url.PathEscape(botKey)+"/workers/"+url.PathEscape(workerID), nil, nil)
		}, func(mgr *Manager) error {
			return mgr.RemoveWorker(botKey, workerID)
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, map[string]any{"deleted": workerID})
		}
		fmt.Fprintf(stdout, "Removed worker %s\n", workerID)
		return nil

	default:
		return fmt.Errorf("unknown worker subcommand %q", sub)
	}
}

type connectorView struct {
	ID        string        `json:"id,omitempty"`
	Status    string        `json:"status,omitempty"`
	Kind      ConnectorKind `json:"kind"`
	Enabled   bool          `json:"enabled"`
	HasSecret bool          `json:"has_secret"`
	URL       string        `json:"url,omitempty"`
	Name      string        `json:"name,omitempty"`
}

func (m *Manager) connectorView(b *Bot, c ConnectorConfig) connectorView {
	v := connectorView{ID: c.ID, Kind: c.Kind, Enabled: c.Enabled, URL: c.Settings["url"], Name: c.Settings["name"], Status: m.connectors.State(b, c)}
	if c.SecretRef != "" {
		raw, err := m.secrets.Get(c.SecretRef)
		v.HasSecret = err == nil && strings.TrimSpace(raw) != ""
	}
	// A standalone CLI can diagnose configuration but cannot confirm a connection.
	if v.Status == "offline" {
		if !v.HasSecret {
			v.Status = "missingSecret"
		} else if c.Kind == ConnectorFeishu && strings.TrimSpace(c.Settings["app_id"]) == "" {
			v.Status = "missingAppID"
		}
	}
	return v
}

func (c *botCLIClient) runBotConnectors(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("bot connectors", flag.ContinueOnError)
	fs.SetOutput(stderr)
	botFlag := fs.String("bot", "", "Bot ID or slug")
	offerFlag := fs.String("offer", "", "Show an inline Connect Service card in chat (e.g. github, vercel, linear, notion, slack)")
	reasonFlag := fs.String("reason", "", "Optional short explanation shown on the inline connect card")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	botKey, err := c.resolveBot(*botFlag)
	if err != nil {
		return err
	}
	if offerRaw := strings.TrimSpace(*offerFlag); offerRaw != "" {
		kind, ok := NormalizeConnectorKind(offerRaw)
		if !ok {
			var names []string
			for _, m := range ConnectorCatalog() {
				names = append(names, string(m.Kind))
			}
			return fmt.Errorf("unknown connector %q (supported: %s)", offerRaw, strings.Join(names, ", "))
		}
		var res struct {
			Kind             ConnectorKind `json:"kind"`
			AlreadyConnected bool          `json:"already_connected"`
			Message          BotMessage    `json:"message"`
		}
		err = c.withAPIOrLocal(func() error {
			return c.doAPI(http.MethodPost, "/v1/bots/"+url.PathEscape(botKey)+"/connectors/offer", map[string]string{
				"chat_id": c.chatID,
				"kind":    string(kind),
				"reason":  strings.TrimSpace(*reasonFlag),
			}, &res)
		}, func(mgr *Manager) error {
			b := mgr.BotByID(botKey)
			if b == nil {
				return errors.New("bot not found")
			}
			if mgr.Connectors().Connected(b, kind) {
				res.Kind = kind
				res.AlreadyConnected = true
				return nil
			}
			// Queue into .pending-offers.json inside the bot folder so sandboxed runs
			// never race with the desktop's streaming chats.json persistence.
			if qErr := mgr.Store().QueuePendingOffer(b.Slug, PendingConnectorOffer{
				ChatID: c.chatID,
				Kind:   kind,
				Reason: strings.TrimSpace(*reasonFlag),
			}); qErr != nil {
				return qErr
			}
			res.Kind = kind
			res.AlreadyConnected = false
			return nil
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, res)
		}
		if res.AlreadyConnected {
			fmt.Fprintf(stdout, "%s is already connected on %s (no card shown).\n", kind, botKey)
			return nil
		}
		fmt.Fprintf(stdout, "Offered %s connection card in chat for %s.\n", kind, botKey)
		return nil
	}

	var list []connectorView
	err = c.withAPIOrLocal(func() error {
		return c.doAPI(http.MethodGet, "/v1/bots/"+url.PathEscape(botKey)+"/connectors", nil, &list)
	}, func(mgr *Manager) error {
		b := mgr.BotByID(botKey)
		if b == nil {
			return errors.New("bot not found")
		}
		for _, cn := range b.Connectors {
			list = append(list, mgr.connectorView(b, cn))
		}
		return nil
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writePrettyJSON(stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, "No connectors configured.")
		return nil
	}
	for _, cn := range list {
		auth := "no-auth"
		if cn.HasSecret {
			auth = "signed-in"
		}
		if cn.Status != "" {
			auth = cn.Status
		}
		fmt.Fprintf(stdout, "%s\tenabled=%v\t%s\t%s\n", cn.Kind, cn.Enabled, auth, cn.URL)
	}
	return nil
}

func (c *botCLIClient) runBotTools(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list", "ls":
		fs := flag.NewFlagSet("bot tools list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		type toolView struct {
			ID      string        `json:"id,omitempty"`
			Kind    ConnectorKind `json:"kind"`
			Name    string        `json:"name"`
			URL     string        `json:"url"`
			Command string        `json:"command,omitempty"`
			Enabled bool          `json:"enabled"`
			HasAuth bool          `json:"has_auth"`
		}
		var list []toolView
		err = c.withAPIOrLocal(func() error {
			return c.doAPI(http.MethodGet, "/v1/bots/"+url.PathEscape(botKey)+"/tools", nil, &list)
		}, func(mgr *Manager) error {
			b := mgr.BotByID(botKey)
			if b == nil {
				return errors.New("bot not found")
			}
			for _, cn := range b.Connectors {
				if !cn.Enabled || cn.Kind == ConnectorFeishu || cn.Kind == ConnectorTelegram || cn.Kind == ConnectorWebhook {
					continue
				}
				u := cn.Settings["url"]
				if u == "" && strings.TrimSpace(cn.Settings["command"]) == "" {
					for _, m := range ConnectorCatalog() {
						if m.Kind == cn.Kind {
							u = m.DefaultMCPURL
							break
						}
					}
				}
				hasAuth := false
				if cn.SecretRef != "" {
					if raw, err := mgr.Secrets().Get(cn.SecretRef); err == nil && strings.TrimSpace(raw) != "" {
						hasAuth = true
					}
				}
				list = append(list, toolView{ID: cn.ID, Kind: cn.Kind, Name: cn.Settings["name"], URL: u, Command: cn.Settings["command"], Enabled: cn.Enabled, HasAuth: hasAuth})
			}
			return nil
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, list)
		}
		if len(list) == 0 {
			fmt.Fprintln(stdout, "No MCP tools attached.")
			return nil
		}
		for _, t := range list {
			ref := string(t.Kind)
			if t.ID != "" {
				ref = t.ID
			}
			target := t.URL
			if target == "" {
				target = t.Command
			}
			fmt.Fprintf(stdout, "%s\t%s\tauth=%v\n", ref, target, t.HasAuth)
		}
		return nil

	case "add":
		fs := flag.NewFlagSet("bot tools add", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		idFlag := fs.String("id", "", "Existing custom MCP ID to update (omit to add a new custom MCP)")
		kindFlag := fs.String("kind", string(ConnectorMCP), "Connector kind (default: mcp)")
		nameFlag := fs.String("name", "", "Display name")
		urlFlag := fs.String("url", "", "MCP server HTTP/SSE URL")
		cmdFlag := fs.String("command", "", "Local stdio MCP executable command (e.g. npx)")
		argsFlag := fs.String("args", "", "Space-separated arguments for stdio MCP command")
		tokenFlag := fs.String("token", "", "Optional bearer token or KEY=VAL env lines (stored in Keychain)")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		if strings.TrimSpace(*urlFlag) == "" && strings.TrimSpace(*cmdFlag) == "" {
			return errors.New("--url or --command is required")
		}
		var cfg ConnectorConfig
		err = c.withAPIOrLocal(func() error {
			return c.doAPI(http.MethodPost, "/v1/bots/"+url.PathEscape(botKey)+"/tools", map[string]string{
				"id":   strings.TrimSpace(*idFlag),
				"kind": strings.TrimSpace(*kindFlag),
				"name": strings.TrimSpace(*nameFlag),
				"transport": func() string {
					if strings.TrimSpace(*cmdFlag) != "" {
						return "stdio"
					}
					return "http"
				}(),
				"url":     strings.TrimSpace(*urlFlag),
				"command": strings.TrimSpace(*cmdFlag),
				"args":    strings.TrimSpace(*argsFlag),
				"token":   strings.TrimSpace(*tokenFlag),
			}, &cfg)
		}, func(mgr *Manager) error {
			settings := map[string]string{}
			if strings.TrimSpace(*nameFlag) != "" {
				settings["name"] = strings.TrimSpace(*nameFlag)
			}
			var target string
			if strings.TrimSpace(*cmdFlag) != "" {
				settings["transport"] = "stdio"
				settings["command"] = strings.TrimSpace(*cmdFlag)
				target = settings["command"]
				if strings.TrimSpace(*argsFlag) != "" {
					settings["args"] = strings.TrimSpace(*argsFlag)
				}
			} else {
				settings["url"] = strings.TrimSpace(*urlFlag)
				target = settings["url"]
			}
			var cErr error
			cfg, cErr = mgr.ConfigureConnector(botKey, ConnectorConfig{
				ID:       strings.TrimSpace(*idFlag),
				Kind:     ConnectorKind(strings.TrimSpace(*kindFlag)),
				Enabled:  true,
				Target:   target,
				Settings: settings,
			}, strings.TrimSpace(*tokenFlag))
			return cErr
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, cfg)
		}
		target := cfg.Settings["url"]
		if target == "" {
			target = cfg.Settings["command"]
		}
		fmt.Fprintf(stdout, "Added MCP tool %s (%s)\n", cfg.Key(), target)
		return nil

	case "rm", "remove":
		fs := flag.NewFlagSet("bot tools rm", flag.ContinueOnError)
		fs.SetOutput(stderr)
		botFlag := fs.String("bot", "", "Bot ID or slug")
		idFlag := fs.String("id", "", "Specific custom MCP ID to remove")
		kindFlag := fs.String("kind", "", "Connector kind to remove")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		botKey, err := c.resolveBot(*botFlag)
		if err != nil {
			return err
		}
		idVal := strings.TrimSpace(*idFlag)
		kindVal := strings.TrimSpace(*kindFlag)
		if idVal == "" && kindVal == "" {
			return errors.New("--id or --kind is required")
		}
		ref := kindVal
		if ref == "" {
			ref = idVal
		}
		err = c.withAPIOrLocal(func() error {
			path := "/v1/bots/" + url.PathEscape(botKey) + "/tools/" + url.PathEscape(ref)
			if idVal != "" && kindVal != "" {
				path += "?id=" + url.QueryEscape(idVal)
			}
			return c.doAPI(http.MethodDelete, path, nil, nil)
		}, func(mgr *Manager) error {
			if idVal == "" {
				if b := mgr.BotByID(botKey); b != nil {
					for _, cn := range b.Connectors {
						if cn.ID != "" && cn.ID == kindVal {
							return mgr.RemoveConnectorByID(botKey, "", kindVal)
						}
					}
				}
			}
			return mgr.RemoveConnectorByID(botKey, ConnectorKind(kindVal), idVal)
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, map[string]any{"removed": ref, "id": idVal})
		}
		fmt.Fprintf(stdout, "Removed MCP tool %s\n", ref)
		return nil

	default:
		return fmt.Errorf("unknown tools subcommand %q", sub)
	}
}

func writePrettyJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
