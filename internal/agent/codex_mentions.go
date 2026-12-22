package agent

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
)

type CodexMention struct {
	Name, Description, Insert string
}

func FetchCodexMentions(ctx context.Context, cli CLIStatus, dir string) ([]CodexMention, error) {
	req := RunRequest{Provider: ProviderCodex, WorktreePath: dir}
	if cli.InWSL() {
		var err error
		req, err = cli.wsl.linuxRequest(ctx, req)
		if err != nil {
			return nil, err
		}
	}
	// Older servers return the whole marketplace in one frame for plugin/list.
	const catalogLimit = 64 << 20
	return withCodexProbe(ctx, cli.Path, req, catalogLimit, func(rpc modelProbeRPC) ([]CodexMention, error) {
		return codexMentions(rpc, req.WorktreePath), nil
	})
}

var codexSlugSeparator = regexp.MustCompile(`[^a-z0-9_-]+`)
var codexMentionID = regexp.MustCompile(`^[A-Za-z0-9_@.~-]+$`)

// Codex parses linked @ plugins and $ apps in text, including queued and steered turns.
func codexMentions(rpc modelProbeRPC, dir string) []CodexMention {
	var items []CodexMention
	params := map[string]any{}
	if dir != "" {
		params["cwds"] = []string{dir}
	}
	// Older servers may expose just skills. Keep each discovery call independent.
	if raw, err := rpc.call("skills/list", params); err == nil {
		commands, _, _ := codexSkillCommands(raw)
		for _, c := range commands {
			items = append(items, CodexMention{strings.TrimPrefix(c.Name, codexSkillCommandPrefix), c.Description, "/" + c.Name})
		}
	}
	var plugins struct {
		Marketplaces []struct {
			Plugins []struct {
				ID, Name           string
				Installed, Enabled bool
				Interface          struct{ DisplayName, ShortDescription string }
			}
		}
	}
	// The full marketplace can exceed the frame limit even with few installed plugins.
	raw, err := rpc.call("plugin/installed", params)
	if err != nil {
		raw, err = rpc.call("plugin/list", params)
	}
	if err == nil && json.Unmarshal(raw, &plugins) == nil {
		for _, market := range plugins.Marketplaces {
			for _, p := range market.Plugins {
				if !p.Installed || !p.Enabled || !codexMentionID.MatchString(p.ID) {
					continue
				}
				slug := strings.Trim(codexSlugSeparator.ReplaceAllString(strings.ToLower(p.Name), "-"), "-")
				if slug != "" {
					items = append(items, CodexMention{firstNonEmpty(p.Interface.DisplayName, p.Name), p.Interface.ShortDescription, "[@" + slug + "](plugin://" + p.ID + ")"})
				}
			}
		}
	}
	cursors := map[string]bool{"": true}
	args := map[string]any{"limit": 100, "forceRefetch": false}
	for {
		var page struct {
			NextCursor string
			Data       []struct {
				ID, Name, Description   string
				IsAccessible, IsEnabled bool
			}
		}
		raw, err := rpc.call("app/list", args)
		if err != nil || json.Unmarshal(raw, &page) != nil {
			break
		}
		for _, app := range page.Data {
			if !app.IsAccessible || !app.IsEnabled || !codexMentionID.MatchString(app.ID) {
				continue
			}
			slug := strings.Trim(codexSlugSeparator.ReplaceAllString(strings.ToLower(app.Name), "-"), "-")
			if slug != "" {
				items = append(items, CodexMention{app.Name, app.Description, "[$" + slug + "](app://" + app.ID + ")"})
			}
		}
		if cursors[page.NextCursor] {
			break
		}
		cursors[page.NextCursor] = true
		args["cursor"] = page.NextCursor
	}
	return items
}
