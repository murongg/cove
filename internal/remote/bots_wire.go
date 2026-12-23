package remote

import (
	"encoding/json"
	"strings"

	"cove/internal/agent"
	"cove/internal/bots"
	"cove/internal/core"
)

// bots.Bot intentionally marks sidecar-backed slices/files (Chats, Workers,
// Items, Automations, Connectors, Memories, Activity, Soul, Heartbeat) and
// BotMessage.Streaming as json:"-" so bot.json stays lightweight on disk.
// These wire types carry the complete runtime state over /api/v1/bots/*.

type wireBotMessage struct {
	bots.BotMessage
	Streaming bool `json:"streaming,omitempty"`
}

type wireBotChat struct {
	bots.BotChat
	Messages []wireBotMessage `json:"messages,omitempty"`
}

type wireBotWorker struct {
	bots.BotWorker
	Messages []wireBotMessage `json:"messages,omitempty"`
}

type wireBotGroup struct {
	bots.BotGroup
	Messages []wireBotMessage `json:"messages,omitempty"`
}

type wireBot struct {
	bots.Bot
	Connectors  []bots.ConnectorConfig `json:"connectors,omitempty"`
	Automations []bots.Automation      `json:"automations,omitempty"`
	Items       []bots.BotItem         `json:"items,omitempty"`
	Chats       []wireBotChat          `json:"chats,omitempty"`
	Workers     []wireBotWorker        `json:"workers,omitempty"`
	Memories    []bots.MemoryEntry     `json:"memories,omitempty"`
	Activity    []bots.ActivityEntry   `json:"activity,omitempty"`
	Soul        string                 `json:"soul,omitempty"`
	Heartbeat   string                 `json:"heartbeat,omitempty"`
}

type wireBotsSnapshot struct {
	Modes           map[string][]agent.PermissionOption `json:"modes,omitempty"`
	Goals           map[string]bots.GoalBoard           `json:"goals,omitempty"`
	ConnectorStatus map[string]string                   `json:"connector_status,omitempty"`
	DistillStatus   map[string]bots.DistillStatus       `json:"distill_status,omitempty"`
	Bots            []*wireBot                          `json:"bots"`
	Groups          []wireBotGroup                      `json:"groups"`
	ActiveRuns      []string                            `json:"active_runs,omitempty"`
	Queues          map[string][]BotQueuedMessage       `json:"queues,omitempty"`
	HostName        string                              `json:"host_name,omitempty"`
	Version         string                              `json:"version,omitempty"`
	Repos           []string                            `json:"repos,omitempty"`
	Agents          []core.AgentInfo                    `json:"agents,omitempty"`
}

func toWireMessages(msgs []bots.BotMessage) []wireBotMessage {
	if len(msgs) == 0 {
		return nil
	}
	out := make([]wireBotMessage, len(msgs))
	for i, m := range msgs {
		out[i] = wireBotMessage{BotMessage: m, Streaming: m.Streaming}
	}
	return out
}

func fromWireMessages(msgs []wireBotMessage) []bots.BotMessage {
	if len(msgs) == 0 {
		return nil
	}
	out := make([]bots.BotMessage, len(msgs))
	for i, m := range msgs {
		bm := m.BotMessage
		bm.Streaming = m.Streaming
		out[i] = bm
	}
	return out
}

func toWireBot(b *bots.Bot) *wireBot {
	if b == nil {
		return nil
	}
	chats := make([]wireBotChat, len(b.Chats))
	for i, ch := range b.Chats {
		chats[i] = wireBotChat{BotChat: ch, Messages: toWireMessages(ch.Messages)}
	}
	workers := make([]wireBotWorker, len(b.Workers))
	for i, wk := range b.Workers {
		workers[i] = wireBotWorker{BotWorker: wk, Messages: toWireMessages(wk.Messages)}
	}
	return &wireBot{
		Bot:         *b,
		Connectors:  b.Connectors,
		Automations: b.Automations,
		Items:       b.Items,
		Chats:       chats,
		Workers:     workers,
		Memories:    b.Memories,
		Activity:    b.Activity,
		Soul:        b.Soul,
		Heartbeat:   b.Heartbeat,
	}
}

func (wb *wireBot) toBot() *bots.Bot {
	if wb == nil {
		return nil
	}
	b := wb.Bot
	b.Connectors = wb.Connectors
	bots.NormalizeConnectorIDs(b.Connectors)
	b.Automations = wb.Automations
	b.Items = wb.Items
	if len(wb.Chats) > 0 {
		b.Chats = make([]bots.BotChat, len(wb.Chats))
		for i, ch := range wb.Chats {
			bc := ch.BotChat
			bc.Messages = fromWireMessages(ch.Messages)
			b.Chats[i] = bc
		}
	}
	if len(wb.Workers) > 0 {
		b.Workers = make([]bots.BotWorker, len(wb.Workers))
		for i, wk := range wb.Workers {
			bw := wk.BotWorker
			bw.Messages = fromWireMessages(wk.Messages)
			b.Workers[i] = bw
		}
	}
	b.Memories = wb.Memories
	b.Activity = wb.Activity
	b.Soul = wb.Soul
	b.Heartbeat = wb.Heartbeat
	return &b
}

func markLatestAssistantStreaming(msgs []wireBotMessage, botID string) {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := &msgs[i]
		if m.Kind == "user" {
			return
		}
		if m.Kind == "assistant" && !m.Failed && (botID == "" || m.BotID == botID) {
			m.Streaming = true
			return
		}
	}
}

func (s BotsSnapshot) MarshalJSON() ([]byte, error) {
	ws := wireBotsSnapshot{
		Modes:           s.Modes,
		Goals:           s.Goals,
		ConnectorStatus: s.ConnectorStatus,
		DistillStatus:   s.DistillStatus,
		ActiveRuns:      s.ActiveRuns,
		Queues:          s.Queues,
		HostName:        s.HostName,
		Version:         s.Version,
		Repos:           s.Repos,
		Agents:          s.Agents,
	}
	activeSet := make(map[string]struct{}, len(s.ActiveRuns))
	for _, rk := range s.ActiveRuns {
		activeSet[rk] = struct{}{}
	}
	if len(s.Bots) > 0 {
		ws.Bots = make([]*wireBot, len(s.Bots))
		for i, b := range s.Bots {
			wb := toWireBot(b)
			if wb != nil && len(activeSet) > 0 {
				for ci := range wb.Chats {
					if _, ok := activeSet["chat:"+wb.ID+":"+wb.Chats[ci].ID]; ok {
						markLatestAssistantStreaming(wb.Chats[ci].Messages, "")
					}
				}
				for wi := range wb.Workers {
					if _, ok := activeSet["wk:"+wb.Workers[wi].ID]; ok {
						markLatestAssistantStreaming(wb.Workers[wi].Messages, "")
					}
				}
			}
			ws.Bots[i] = wb
		}
	}
	if len(s.Groups) > 0 {
		ws.Groups = make([]wireBotGroup, len(s.Groups))
		for i, g := range s.Groups {
			wg := wireBotGroup{BotGroup: g, Messages: toWireMessages(g.Messages)}
			if len(activeSet) > 0 {
				prefix := "grp:" + g.ID + ":"
				for rk := range activeSet {
					if botID, ok := strings.CutPrefix(rk, prefix); ok && botID != "" {
						markLatestAssistantStreaming(wg.Messages, botID)
					}
				}
			}
			ws.Groups[i] = wg
		}
	}
	return json.Marshal(ws)
}

func (s *BotsSnapshot) UnmarshalJSON(data []byte) error {
	var ws wireBotsSnapshot
	if err := json.Unmarshal(data, &ws); err != nil {
		return err
	}
	out := BotsSnapshot{
		Modes:           ws.Modes,
		Goals:           ws.Goals,
		ConnectorStatus: ws.ConnectorStatus,
		DistillStatus:   ws.DistillStatus,
		ActiveRuns:      ws.ActiveRuns,
		Queues:          ws.Queues,
		HostName:        ws.HostName,
		Version:         ws.Version,
		Agents:          ws.Agents,
	}
	// Older servers only send names, so two identical entries cannot be distinguished.
	counts := make(map[string]int)
	for _, ref := range ws.Repos {
		counts[ref]++
	}
	for _, ref := range ws.Repos {
		if counts[ref] == 1 {
			out.Repos = append(out.Repos, ref)
		}
	}
	if len(ws.Bots) > 0 {
		out.Bots = make([]*bots.Bot, len(ws.Bots))
		for i, wb := range ws.Bots {
			out.Bots[i] = wb.toBot()
		}
	}
	if len(ws.Groups) > 0 {
		out.Groups = make([]bots.BotGroup, len(ws.Groups))
		for i, wg := range ws.Groups {
			g := wg.BotGroup
			g.Messages = fromWireMessages(wg.Messages)
			out.Groups[i] = g
		}
	}
	*s = out
	return nil
}
