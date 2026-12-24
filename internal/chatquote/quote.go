package chatquote

import (
	"net/url"
	"strings"
)

type Quote struct {
	ID, Source, Text string
	File             bool
}

// List keeps quotes in the order they were selected.
type List []*Quote

// Keep the reference readable through the existing plain-text queue, history and agent APIs.
const (
	quoteLink     = "](#cove-message-"
	fileQuoteLink = "](#cove-file-"
)

func (quotes List) Prompt(reply string) string {
	if len(quotes) == 0 {
		return reply
	}
	var prompt strings.Builder
	for _, q := range quotes {
		link := quoteLink
		if q.File {
			link = fileQuoteLink
		}
		prompt.WriteString("> [" + q.Source + link + url.QueryEscape(q.ID) + ")\n> ")
		prompt.WriteString(strings.ReplaceAll(q.Text, "\n", "\n> "))
		prompt.WriteString("\n\n")
	}
	prompt.WriteString(reply)
	return prompt.String()
}

func Split(text string) (List, string) {
	var quotes List
	for {
		q, rest := splitOne(text)
		if q == nil {
			return quotes, text
		}
		quotes = append(quotes, q)
		text = rest
	}
}

func splitOne(text string) (*Quote, string) {
	if !strings.HasPrefix(text, "> [") {
		return nil, text
	}
	header, rest, ok := strings.Cut(text[3:], ")\n> ")
	msgIdx := strings.LastIndex(header, quoteLink)
	fileIdx := strings.LastIndex(header, fileQuoteLink)
	link, isFile, linkLen := msgIdx, false, len(quoteLink)
	if fileIdx > msgIdx {
		link, isFile, linkLen = fileIdx, true, len(fileQuoteLink)
	}
	if !ok || link <= 0 || strings.Contains(header, "\n") {
		return nil, text
	}
	id, err := url.QueryUnescape(header[link+linkLen:])
	block, reply, _ := strings.Cut(rest, "\n\n")
	if err != nil || id == "" || strings.TrimSpace(block) == "" {
		return nil, text
	}
	lines := strings.Split(block, "\n")
	for i := 1; i < len(lines); i++ {
		line, quoted := strings.CutPrefix(lines[i], "> ")
		if !quoted {
			return nil, text
		}
		lines[i] = line
	}
	return &Quote{ID: id, Source: header[:link], Text: strings.Join(lines, "\n"), File: isFile}, reply
}
