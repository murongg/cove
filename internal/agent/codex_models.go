package agent

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
)

func fetchCodexAppServerModels(ctx context.Context, bin, workDir string) ([]ModelChoice, error) {
	req := RunRequest{Provider: ProviderCodex, WorktreePath: workDir}
	cmd, err := newCLIProcess(req, bin, buildCodexAppServerArgs(req), nil)
	if err != nil {
		return nil, err
	}
	return withModelProbe(ctx, cmd, func(rpc modelProbeRPC) ([]ModelChoice, error) {
		if _, err := rpc.call("initialize", map[string]any{
			"clientInfo": map[string]any{"name": "cove", "version": "1.0.0"},
		}); err != nil {
			return nil, err
		}
		if err := rpc.notify("initialized"); err != nil {
			return nil, err
		}

		models := []ModelChoice{{Label: "Default (CLI)", IconKind: "codex"}}
		seen := map[string]bool{"": true}
		cursors := map[string]bool{"": true}
		params := map[string]any{"limit": 100, "includeHidden": false}
		for {
			raw, err := rpc.call("model/list", params)
			if err != nil {
				return nil, err
			}
			var page codexModelPage
			if err := json.Unmarshal(raw, &page); err != nil {
				return nil, err
			}
			for _, row := range page.Data {
				id := strings.TrimSpace(firstNonEmpty(row.Model, row.ID))
				if row.Hidden || seen[id] {
					continue
				}
				seen[id] = true
				model := ModelChoice{ID: id, Label: firstNonEmpty(row.DisplayName, id), IconKind: "codex", DefaultEffort: row.DefaultReasoningEffort}
				for _, choice := range row.SupportedReasoningEfforts {
					if level := strings.TrimSpace(choice.ReasoningEffort); level != "" {
						model.Efforts = append(model.Efforts, EffortOption{Level: level, Label: EffortDisplayLabel(level)})
					}
				}
				slices.SortStableFunc(model.Efforts, func(a, b EffortOption) int { return effortRank(a.Level) - effortRank(b.Level) })
				models = append(models, model)
			}
			if cursors[page.NextCursor] {
				break
			}
			cursors[page.NextCursor] = true
			params["cursor"] = page.NextCursor
		}
		if len(models) == 1 {
			return nil, nil
		}
		return models, nil
	})
}

type codexModelPage struct {
	NextCursor string `json:"nextCursor"`
	Data       []struct {
		ID                        string `json:"id"`
		Model                     string `json:"model"`
		DisplayName               string `json:"displayName"`
		Hidden                    bool   `json:"hidden"`
		DefaultReasoningEffort    string `json:"defaultReasoningEffort"`
		SupportedReasoningEfforts []struct {
			ReasoningEffort string `json:"reasoningEffort"`
		} `json:"supportedReasoningEfforts"`
	} `json:"data"`
}
