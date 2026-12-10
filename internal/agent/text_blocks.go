package agent

import (
	"slices"
	"strings"
)

type textBlock struct {
	id   string
	text string
	end  int
}

// TextBlocks assembles provider text blocks that can be corrected by a final snapshot.
type TextBlocks []textBlock

func (b *TextBlocks) Apply(current string, ev Event) string {
	index, found := slices.BinarySearchFunc(*b, ev.BlockID, compareTextBlockID)
	if !ev.ReplaceBlock && found && index == len(*b)-1 && (*b)[index].text != "" {
		(*b)[index].text += ev.Text
		current += ev.Text
		(*b)[index].end = len(current)
		return current
	}
	if !found {
		*b = slices.Insert(*b, index, textBlock{id: ev.BlockID, text: ev.Text})
	} else if ev.ReplaceBlock {
		(*b)[index].text = ev.Text
	} else {
		(*b)[index].text += ev.Text
	}

	var text strings.Builder
	endsInNewline := false
	for i := range *b {
		block := &(*b)[i]
		if block.text != "" {
			if text.Len() > 0 && !endsInNewline && !strings.HasPrefix(block.text, "\n") {
				text.WriteString("\n\n")
			}
			text.WriteString(block.text)
			endsInNewline = strings.HasSuffix(block.text, "\n")
		}
		block.end = text.Len()
	}
	return text.String()
}

func (b TextBlocks) LastID() string {
	if len(b) == 0 {
		return ""
	}
	return b[len(b)-1].id
}

// EndAt finds the latest text boundary at a content position. A Pi snapshot
// may supply a block after later ones arrived, so use provider position here.
func (b TextBlocks) EndAt(id string) int {
	i, found := slices.BinarySearchFunc(b, id, compareTextBlockID)
	if found {
		return b[i].end
	}
	if i > 0 {
		return b[i-1].end
	}
	return 0
}

func compareTextBlockID(block textBlock, id string) int {
	return strings.Compare(block.id, id)
}
