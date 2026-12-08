package coveui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"cove/internal/agent"
)

type streamTextBlock struct {
	id   string
	text string
}

func (m *Message) applyTextBlock(ev agent.Event) {
	index := slices.IndexFunc(m.textBlocks, func(block streamTextBlock) bool { return block.id == ev.BlockID })
	if !ev.ReplaceBlock && index >= 0 && index == len(m.textBlocks)-1 && m.textBlocks[index].text != "" {
		m.textBlocks[index].text += ev.Text
		m.Text += ev.Text
		return
	}
	if index < 0 {
		m.textBlocks = append(m.textBlocks, streamTextBlock{id: ev.BlockID, text: ev.Text})
		// A final snapshot can recover a block that Pi never streamed.
		slices.SortFunc(m.textBlocks, func(a, b streamTextBlock) int { return strings.Compare(a.id, b.id) })
	} else if ev.ReplaceBlock {
		m.textBlocks[index].text = ev.Text
	} else {
		m.textBlocks[index].text += ev.Text
	}
	var text strings.Builder
	endsInNewline := false
	for _, block := range m.textBlocks {
		if block.text == "" {
			continue
		}
		if text.Len() > 0 && !endsInNewline && !strings.HasPrefix(block.text, "\n") {
			text.WriteString("\n\n")
		}
		text.WriteString(block.text)
		endsInNewline = strings.HasSuffix(block.text, "\n")
	}
	m.Text = text.String()
}

func (a *App) applyThinkingBlock(th *Thread, msg *Message, ev agent.Event) {
	if msg.Tools == nil {
		msg.Tools = &ToolCallGroup{ID: a.nextID("tg"), Open: msg.ThinkingLive}
	}
	items := msg.Tools.Items
	index := slices.IndexFunc(items, func(item *ToolCallItem) bool { return item.ID == ev.BlockID })
	if index < 0 {
		msg.Tools.Items = append(items, &ToolCallItem{ID: ev.BlockID, Kind: "reasoning", Detail: ev.Text})
	} else if ev.ReplaceBlock && ev.Text == "" {
		msg.Tools.Items = slices.Delete(items, index, index+1)
	} else if ev.ReplaceBlock {
		items[index].Detail = ev.Text
	} else {
		items[index].Detail += ev.Text
	}
	if msg.Reasoning == nil {
		msg.Reasoning = &ReasoningBlock{ID: a.nextID("rs"), Duration: "1s"}
	}
	msg.Reasoning.Steps = msg.Reasoning.Steps[:0]
	for _, item := range msg.Tools.Items {
		if item.Kind == "reasoning" {
			msg.Reasoning.Steps = append(msg.Reasoning.Steps, item.Detail)
		}
	}
	if len(msg.Reasoning.Steps) == 0 {
		msg.Reasoning = nil
	} else if !th.StartedAt.IsZero() {
		msg.Reasoning.Duration = fmt.Sprintf("%ds", max(1, int(time.Since(th.StartedAt).Seconds())))
	}
}

func (a *App) addStatusItem(msg *Message, label, detail string) {
	if msg.Tools == nil {
		msg.Tools = &ToolCallGroup{ID: a.nextID("tg"), Open: msg.ThinkingLive}
	}
	msg.Tools.Items = append(msg.Tools.Items, &ToolCallItem{ID: a.nextID("st"), Kind: "status", Label: label, Detail: detail})
	updateToolGroupLabel(msg.Tools)
}
