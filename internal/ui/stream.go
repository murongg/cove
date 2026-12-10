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
	end  int
}

func (m *Message) applyTextBlock(ev agent.Event) {
	index := slices.IndexFunc(m.textBlocks, func(block streamTextBlock) bool { return block.id == ev.BlockID })
	if !ev.ReplaceBlock && index >= 0 && index == len(m.textBlocks)-1 && m.textBlocks[index].text != "" {
		m.textBlocks[index].text += ev.Text
		m.Text += ev.Text
		m.textBlocks[index].end = len(m.Text)
		if m.Tools != nil {
			for _, item := range m.Tools.Items {
				if item.afterBlock >= ev.BlockID {
					item.textOffset = len(m.Text)
				}
			}
		}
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
	for i := range m.textBlocks {
		block := &m.textBlocks[i]
		if block.text != "" {
			if text.Len() > 0 && !endsInNewline && !strings.HasPrefix(block.text, "\n") {
				text.WriteString("\n\n")
			}
			text.WriteString(block.text)
			endsInNewline = strings.HasSuffix(block.text, "\n")
		}
		block.end = text.Len()
	}
	// Pi can replace an earlier block in its final snapshot. Keep existing
	// activity anchored to that block even when the replacement changes its length.
	if m.Tools != nil {
		for _, item := range m.Tools.Items {
			if item.afterBlock != "" {
				item.textOffset = m.textEndAt(item.afterBlock)
			}
		}
	}
	m.Text = text.String()
}

// Pi snapshot blocks can arrive after newer ones. Their IDs still sort by
// message and content position, even if the immediately preceding block is missing.
func (m *Message) textEndAt(blockID string) int {
	i, found := slices.BinarySearchFunc(m.textBlocks, blockID, func(block streamTextBlock, id string) int {
		return strings.Compare(block.id, id)
	})
	if found {
		return m.textBlocks[i].end
	}
	if i > 0 {
		return m.textBlocks[i-1].end
	}
	return 0
}

func (m *Message) appendActivity(item *ToolCallItem) {
	if item.blockID != "" {
		item.afterBlock = item.blockID
		item.textOffset = m.textEndAt(item.blockID)
	} else {
		item.textOffset = len(m.Text)
		if n := len(m.textBlocks); n > 0 {
			item.afterBlock = m.textBlocks[n-1].id
		}
	}
	m.textNeedsBreak = strings.TrimSpace(m.Text) != ""
	if item.blockID != "" {
		// A Pi snapshot can fill in a block after a later tool preview. Insert
		// it in content order so equal text offsets also survive a reload.
		if i := slices.IndexFunc(m.Tools.Items, func(existing *ToolCallItem) bool {
			return existing.blockID > item.blockID
		}); i >= 0 {
			m.Tools.Items = slices.Insert(m.Tools.Items, i, item)
			return
		}
	}
	m.Tools.Items = append(m.Tools.Items, item)
}

func (a *App) applyThinkingBlock(th *Thread, msg *Message, ev agent.Event) {
	if msg.Tools == nil {
		msg.Tools = &ToolCallGroup{ID: a.nextID("tg"), Open: msg.ThinkingLive}
	}
	items := msg.Tools.Items
	index := slices.IndexFunc(items, func(item *ToolCallItem) bool { return item.ID == ev.BlockID })
	if index < 0 {
		msg.appendActivity(&ToolCallItem{ID: ev.BlockID, Kind: "reasoning", Detail: ev.Text, blockID: ev.BlockID})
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
	msg.appendActivity(&ToolCallItem{ID: a.nextID("st"), Kind: "status", Label: label, Detail: detail})
	updateToolGroupLabel(msg.Tools)
}
