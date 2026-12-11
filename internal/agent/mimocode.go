package agent

import (
	"context"
	"time"
)

const (
	miMoCodeQuietPeriod = 150 * time.Millisecond
	miMoCodeDrainLimit  = time.Second
)

func miMoCodeACPConfig(req RunRequest) acpConfig {
	return acpConfig{
		Label:          "mimo acp",
		ProviderName:   "MiMo Code",
		Args:           []string{"acp"},
		ModeID:         string(NormalizePermissionMode(ProviderMiMoCode, req.Mode)),
		FormatToolCall: formatToolCall,
	}
}

// FetchMiMoCodeModels lists the models configured in the local MiMo Code CLI.
func FetchMiMoCodeModels(ctx context.Context) ([]ModelChoice, error) {
	// MiMo Code's ACP server accepts variants as model IDs and only advertises
	// model and mode config options. The plain models command lists base IDs.
	return fetchCLIModels(ctx, ProviderMiMoCode, nil)
}

type miMoCodeDrain chan struct{}

func newMiMoCodeDrain(provider Provider) miMoCodeDrain {
	if provider != ProviderMiMoCode {
		return nil
	}
	return make(miMoCodeDrain, 1)
}

func (d miMoCodeDrain) received() {
	select {
	case d <- struct{}{}:
	default:
	}
}

func (d miMoCodeDrain) wait(ctx context.Context, outputClosed <-chan struct{}) error {
	if d == nil {
		return nil
	}
	// shortcut: MiMo Code can send updates after end_turn (upstream #2709).
	// Bound the wait because this CLI sends no separate stream-completion event.
	// Remove this once supported MiMo Code versions order updates before end_turn.
	quiet := time.NewTimer(miMoCodeQuietPeriod)
	defer quiet.Stop()
	limit := time.NewTimer(miMoCodeDrainLimit)
	defer limit.Stop()
	for {
		select {
		case <-d:
			quiet.Reset(miMoCodeQuietPeriod)
			continue
		case <-quiet.C:
		case <-limit.C:
		case <-ctx.Done():
		case <-outputClosed:
		}
		return ctx.Err()
	}
}
