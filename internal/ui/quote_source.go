package coveui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// extractSelectedText returns the plain selected text from MyGo's Selectable
// parts, stripping inline object placeholders (U+FFFC) and link-icon word
// joiners (U+2060) that MyGo inserts for rendered inline icons.
func extractSelectedText(parts []ui.SelectedText) string {
	var spans []string
	for _, part := range parts {
		if sub := cleanSelectedSlice(part); sub != "" {
			spans = append(spans, sub)
		}
	}
	return strings.Join(spans, "\n")
}

func runeSliceBounds(s string, start, end int) (int, int) {
	if start < 0 {
		start = 0
	}
	if end <= start {
		return 0, 0
	}
	byteStart, byteEnd := len(s), len(s)
	rIdx := 0
	for i := range s {
		if rIdx == start {
			byteStart = i
		}
		if rIdx == end {
			byteEnd = i
			return byteStart, byteEnd
		}
		rIdx++
	}
	if start >= rIdx {
		return len(s), len(s)
	}
	return byteStart, len(s)
}

func cleanSelectedSlice(part ui.SelectedText) string {
	if !strings.ContainsAny(part.Text, "\uFFFC\u2060") {
		bs, be := runeSliceBounds(part.Text, part.Start, part.End)
		if bs >= be {
			return ""
		}
		return part.Text[bs:be]
	}
	text, start, end := cleanSelectedPart(part)
	if start >= end {
		return ""
	}
	bs, be := runeSliceBounds(text, start, end)
	return text[bs:be]
}

func cleanSelectedPart(part ui.SelectedText) (string, int, int) {
	if !strings.ContainsAny(part.Text, "\uFFFC\u2060") {
		n := utf8.RuneCountInString(part.Text)
		start := max(0, min(part.Start, n))
		end := max(start, min(part.End, n))
		return part.Text, start, end
	}
	runes := []rune(part.Text)
	start := max(0, min(part.Start, len(runes)))
	end := max(start, min(part.End, len(runes)))
	var b strings.Builder
	b.Grow(len(part.Text))
	cleanStart, cleanEnd := 0, 0
	cleanIdx := 0
	for i, r := range runes {
		if i == start {
			cleanStart = cleanIdx
		}
		if i == end {
			cleanEnd = cleanIdx
		}
		if r == '\uFFFC' || r == '\u2060' {
			continue
		}
		b.WriteRune(r)
		cleanIdx++
	}
	if start == len(runes) {
		cleanStart = cleanIdx
	}
	if end == len(runes) {
		cleanEnd = cleanIdx
	}
	return b.String(), cleanStart, cleanEnd
}

func encodeFileQuoteTarget(path string, startLine, endLine int, old bool) string {
	p := cleanRelPath(path)
	if p == "" {
		p = strings.TrimSpace(path)
	}
	if p == "" {
		return ""
	}
	if startLine <= 0 {
		if old {
			return p + "#old"
		}
		return p
	}
	if endLine < startLine {
		endLine = startLine
	}
	var suffix string
	if startLine == endLine {
		suffix = fmt.Sprintf("#L%d", startLine)
	} else {
		suffix = fmt.Sprintf("#L%d-L%d", startLine, endLine)
	}
	if old {
		suffix += ":old"
	}
	return p + suffix
}

func decodeFileQuoteTarget(target string) (path string, startLine, endLine int, old bool) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", 0, 0, false
	}
	if base, ok := strings.CutSuffix(target, "#old"); ok {
		return base, 0, 0, true
	}
	idx := strings.LastIndex(target, "#L")
	if idx <= 0 {
		return target, 0, 0, false
	}
	frag := target[idx+2:]
	isOld := false
	if trimmed, ok := strings.CutSuffix(frag, ":old"); ok {
		frag = trimmed
		isOld = true
	}
	sPart, ePart, hasRange := strings.Cut(frag, "-")
	s, err := strconv.Atoi(sPart)
	if err != nil || s <= 0 {
		return target, 0, 0, false
	}
	e := s
	if hasRange {
		ePart = strings.TrimPrefix(ePart, "L")
		parsedEnd, err := strconv.Atoi(ePart)
		if err != nil || parsedEnd < s {
			return target, 0, 0, false
		}
		e = parsedEnd
	}
	return target[:idx], s, e, isOld
}

func formatFileQuoteSource(path string, startLine, endLine int, old bool) string {
	p := cleanRelPath(path)
	if p == "" {
		p = strings.TrimSpace(path)
	}
	if p == "" {
		return ""
	}
	label := p
	if startLine > 0 {
		if endLine <= startLine {
			label = fmt.Sprintf("%s:%d", p, startLine)
		} else {
			label = fmt.Sprintf("%s:%d–%d", p, startLine, endLine)
		}
	}
	if old {
		label += " (old)"
	}
	return label
}

func extractDiffLines(file *DiffFile, r editor.DiffLineRange) (text string, startLine, endLine int, old bool, ok bool) {
	isOld := r.Side == editor.DiffOld
	buf := reviewSide(file, isOld)
	if buf == nil {
		return "", 0, 0, isOld, false
	}
	snap := buf.Snapshot()
	if r.Start < 0 || r.End < r.Start || r.End >= snap.LineCount() {
		return "", 0, 0, isOld, false
	}
	lines := make([]string, 0, r.End-r.Start+1)
	for i := r.Start; i <= r.End; i++ {
		lines = append(lines, snap.Line(i))
	}
	joined := strings.Join(lines, "\n")
	if strings.TrimSpace(joined) == "" {
		return "", 0, 0, isOld, false
	}
	return joined, r.Start + 1, r.End + 1, isOld, true
}

type mdRenderedBlock struct {
	text       string
	runeStarts []int // byte offset in rawMD for each rune start
	runeEnds   []int // byte offset in rawMD for each rune end
	isLines    bool
	lines      []mdSourceLine
}

type mdSourceLine struct {
	text  string
	start int
	end   int
}

func buildRenderedBlocks(rawMD string) []mdRenderedBlock {
	d := parser.New(parser.Default | parser.ExtFrontmatter)
	d.Set(rawMD)
	var out []mdRenderedBlock
	for i := 1; i < d.Len(); i++ {
		b := d.Block(i)
		switch b.Kind {
		case parser.Paragraph, parser.Heading, parser.TableCell:
			inlines := d.Inlines(i)
			if len(inlines) == 0 {
				continue
			}
			var sb strings.Builder
			var starts, ends []int
			walkInlineRange(rawMD, inlines, 0, len(inlines), &sb, &starts, &ends)
			if sb.Len() > 0 {
				out = append(out, mdRenderedBlock{text: sb.String(), runeStarts: starts, runeEnds: ends})
			}
		case parser.CodeBlock, parser.HTMLBlock, parser.MathBlock, parser.Frontmatter:
			n := d.LineCount(i)
			if n == 0 {
				continue
			}
			lines := make([]mdSourceLine, 0, n)
			for k := range n {
				line, off := d.Line(i, k)
				end := min(off+len(line), len(rawMD))
				lines = append(lines, mdSourceLine{text: line, start: off, end: end})
			}
			out = append(out, mdRenderedBlock{isLines: true, lines: lines})
		}
	}
	return out
}

func walkInlineRange(rawMD string, inlines []parser.Inline, from, to int, sb *strings.Builder, starts, ends *[]int) {
	for j := from; j < to; {
		in := inlines[j]
		switch in.Kind {
		case parser.Text, parser.Code, parser.Math, parser.Mention, parser.Reference, parser.FootnoteRef:
			appendMappedText(rawMD, in.Text, in.Start, in.End, sb, starts, ends)
		case parser.SoftBreak:
			sb.WriteByte(' ')
			*starts = append(*starts, in.Start)
			*ends = append(*ends, in.End)
		case parser.LineBreak:
			sb.WriteByte('\n')
			*starts = append(*starts, in.Start)
			*ends = append(*ends, in.End)
		case parser.HTML:
			lower := strings.ToLower(strings.TrimSpace(in.Text))
			if lower == "<br>" || lower == "<br/>" || lower == "<br />" {
				sb.WriteByte('\n')
				*starts = append(*starts, in.Start)
				*ends = append(*ends, in.End)
			}
		case parser.Emphasis, parser.Strong, parser.Strikethrough, parser.Link, parser.Image:
			next := min(in.Next, to)
			if next > j+1 {
				walkInlineRange(rawMD, inlines, j+1, next, sb, starts, ends)
			}
		}
		if in.Next > j {
			j = in.Next
		} else {
			j++
		}
	}
}

func appendMappedText(rawMD, text string, srcStart, srcEnd int, sb *strings.Builder, starts, ends *[]int) {
	if text == "" {
		return
	}
	srcStart = max(0, min(srcStart, len(rawMD)))
	srcEnd = max(srcStart, min(srcEnd, len(rawMD)))
	slice := rawMD[srcStart:srcEnd]
	innerOff := strings.Index(slice, text)
	if innerOff >= 0 {
		base := srcStart + innerOff
		for i, r := range text {
			w := utf8.RuneLen(r)
			sb.WriteRune(r)
			*starts = append(*starts, base+i)
			*ends = append(*ends, min(base+i+w, len(rawMD)))
		}
		return
	}
	// Fallback for entity-decoded or escaped text whose byte length differs from raw source.
	runes := []rune(text)
	span := srcEnd - srcStart
	for i, r := range runes {
		sb.WriteRune(r)
		s := srcStart
		e := srcEnd
		if len(runes) > 0 && span > 0 {
			s = srcStart + (i*span)/len(runes)
			e = max(s, srcStart+((i+1)*span)/len(runes))
		}
		*starts = append(*starts, s)
		*ends = append(*ends, e)
	}
}

type mdPartSpan struct {
	blockIdx int
	startOff int
	endOff   int
}

func matchPartInBlock(blk mdRenderedBlock, blockIdx int, partText string, start, end int) []mdPartSpan {
	if !blk.isLines {
		if blk.text != partText {
			return nil
		}
		if start < 0 || end <= start || end > len(blk.runeStarts) {
			return nil
		}
		return []mdPartSpan{{
			blockIdx: blockIdx,
			startOff: blk.runeStarts[start],
			endOff:   blk.runeEnds[end-1],
		}}
	}
	partLines := strings.Split(partText, "\n")
	if len(partLines) == 0 || len(partLines) > len(blk.lines) {
		return nil
	}
	var matches []mdPartSpan
	for base := 0; base <= len(blk.lines)-len(partLines); base++ {
		eq := true
		for k, pl := range partLines {
			if blk.lines[base+k].text != pl {
				eq = false
				break
			}
		}
		if !eq {
			continue
		}
		sOff, okS := lineChunkRuneOffset(blk.lines[base:base+len(partLines)], start, false)
		eOff, okE := lineChunkRuneOffset(blk.lines[base:base+len(partLines)], end, true)
		if okS && okE && sOff <= eOff {
			matches = append(matches, mdPartSpan{blockIdx: blockIdx, startOff: sOff, endOff: eOff})
		}
	}
	return matches
}

func lineChunkRuneOffset(lines []mdSourceLine, runeIdx int, isEnd bool) (int, bool) {
	rem := runeIdx
	for i, l := range lines {
		n := utf8.RuneCountInString(l.text)
		if rem <= n {
			off := l.start
			for r := 0; r < rem && off < l.end; r++ {
				_, w := utf8.DecodeRuneInString(l.text[off-l.start:])
				off += w
			}
			return off, true
		}
		// Account for the "\n" joining lines in the rendered chunk.
		if i == len(lines)-1 {
			if isEnd {
				return l.end, true
			}
			return 0, false
		}
		rem -= n + 1
	}
	return 0, false
}

type mdBlockIndex struct {
	blocks     []mdRenderedBlock
	byText     map[string][]int
	lineBlocks []int
}

func buildMarkdownBlockIndex(rawMD string) *mdBlockIndex {
	blocks := buildRenderedBlocks(rawMD)
	idx := &mdBlockIndex{
		blocks: blocks,
		byText: make(map[string][]int, len(blocks)),
	}
	for bIdx, blk := range blocks {
		if blk.isLines {
			idx.lineBlocks = append(idx.lineBlocks, bIdx)
		} else {
			idx.byText[blk.text] = append(idx.byText[blk.text], bIdx)
		}
	}
	return idx
}

type mdDPState struct {
	count uint8 // 0 = unreachable, 1 = unique firstOff (off1), 2 = >=2 distinct firstOffs (off1 < off2)
	off1  int
	off2  int
}

func addFirstOff(st mdDPState, off int) mdDPState {
	switch st.count {
	case 0:
		return mdDPState{count: 1, off1: off}
	case 1:
		if off == st.off1 {
			return st
		}
		if off < st.off1 {
			return mdDPState{count: 2, off1: off, off2: st.off1}
		}
		return mdDPState{count: 2, off1: st.off1, off2: off}
	default:
		if off < st.off1 {
			return mdDPState{count: 2, off1: off, off2: st.off1}
		}
		if off > st.off1 && off < st.off2 {
			return mdDPState{count: 2, off1: st.off1, off2: off}
		}
		return st
	}
}

func mergeDPState(a, b mdDPState) mdDPState {
	if b.count >= 1 {
		a = addFirstOff(a, b.off1)
	}
	if b.count >= 2 {
		a = addFirstOff(a, b.off2)
	}
	return a
}

// locateMarkdownSelection resolves a rendered Markdown selection back to
// 1-based source line numbers and byte offsets in rawMD. Returns ok=false
// whenever the selection is ambiguous so Cove never reports an inaccurate line.
func locateMarkdownSelection(rawMD string, parts []ui.SelectedText) (startLine, endLine, startOff, endOff int, ok bool) {
	if rawMD == "" || len(parts) == 0 {
		return 0, 0, 0, 0, false
	}
	return locateMarkdownSelectionWithIndex(rawMD, buildMarkdownBlockIndex(rawMD), parts)
}

func locateMarkdownSelectionWithIndex(rawMD string, idx *mdBlockIndex, parts []ui.SelectedText) (startLine, endLine, startOff, endOff int, ok bool) {
	if rawMD == "" || len(parts) == 0 || idx == nil {
		return 0, 0, 0, 0, false
	}
	type cleaned struct {
		text       string
		start, end int
	}
	nonEmpty := make([]cleaned, 0, len(parts))
	for _, p := range parts {
		text, start, end := cleanSelectedPart(p)
		if start < end {
			nonEmpty = append(nonEmpty, cleaned{text: text, start: start, end: end})
		}
	}
	if len(nonEmpty) == 0 {
		return 0, 0, 0, 0, false
	}

	cands := make([][]mdPartSpan, len(nonEmpty))
	allMatched := true
	for i, p := range nonEmpty {
		var matches []mdPartSpan
		if textBlocks := idx.byText[p.text]; len(textBlocks) > 0 {
			for _, bIdx := range textBlocks {
				if m := matchPartInBlock(idx.blocks[bIdx], bIdx, p.text, p.start, p.end); len(m) > 0 {
					matches = append(matches, m...)
				}
			}
		}
		matchedLine := false
		for _, bIdx := range idx.lineBlocks {
			if m := matchPartInBlock(idx.blocks[bIdx], bIdx, p.text, p.start, p.end); len(m) > 0 {
				matches = append(matches, m...)
				matchedLine = true
			}
		}
		if len(matches) == 0 {
			allMatched = false
			break
		}
		// Keep candidates sorted by blockIdx so the linear two-pointer DP below
		// can merge all predecessors with prev.blockIdx <= cur.blockIdx in O(N).
		if matchedLine && len(matches) > 1 {
			slices.SortFunc(matches, func(a, b mdPartSpan) int {
				if a.blockIdx != b.blockIdx {
					return a.blockIdx - b.blockIdx
				}
				if a.startOff != b.startOff {
					return a.startOff - b.startOff
				}
				return a.endOff - b.endOff
			})
		}
		cands[i] = matches
	}

	if allMatched {
		// Propagate the two smallest distinct reachable start offsets per candidate
		// in O(sum |cands[d]|) instead of backtracking across repeated blocks.
		prev := make([]mdDPState, len(cands[0]))
		for j, c := range cands[0] {
			prev[j] = mdDPState{count: 1, off1: c.startOff}
		}
		for d := 1; d < len(cands); d++ {
			cur := make([]mdDPState, len(cands[d]))
			var acc mdDPState
			p := 0
			for j, c := range cands[d] {
				for p < len(cands[d-1]) && cands[d-1][p].blockIdx <= c.blockIdx {
					acc = mergeDPState(acc, prev[p])
					p++
				}
				cur[j] = acc
			}
			prev = cur
		}
		var found bool
		var uniqueSpan [2]int
		ambiguous := false
		lastCands := cands[len(cands)-1]
		for j, c := range lastCands {
			st := prev[j]
			if st.count == 0 || st.off1 > c.endOff {
				continue
			}
			if st.count >= 2 && st.off2 <= c.endOff {
				ambiguous = true
				break
			}
			span := [2]int{st.off1, c.endOff}
			if !found {
				found = true
				uniqueSpan = span
			} else if span != uniqueSpan {
				ambiguous = true
				break
			}
		}
		if ambiguous {
			// Selection matches multiple distinct places in the document; avoid guessing.
			return 0, 0, 0, 0, false
		}
		if found {
			sLine, eLine := byteSpanToLines(rawMD, uniqueSpan[0], uniqueSpan[1])
			return sLine, eLine, uniqueSpan[0], uniqueSpan[1], true
		}
	}

	// Fallback when link formatting or custom block rendering alters rendered text:
	// accept a unique exact raw substring or unique first/last line match.
	sel := strings.TrimSpace(extractSelectedText(parts))
	if sel == "" {
		return 0, 0, 0, 0, false
	}
	if strings.Count(rawMD, sel) == 1 {
		idx := strings.Index(rawMD, sel)
		sLine, eLine := byteSpanToLines(rawMD, idx, idx+len(sel))
		return sLine, eLine, idx, idx + len(sel), true
	}
	lines := strings.Split(sel, "\n")
	if len(lines) > 1 {
		first := strings.TrimSpace(lines[0])
		last := strings.TrimSpace(lines[len(lines)-1])
		if first != "" && last != "" && strings.Count(rawMD, first) == 1 && strings.Count(rawMD, last) == 1 {
			fi := strings.Index(rawMD, first)
			li := strings.Index(rawMD, last)
			if fi >= 0 && li > fi {
				sLine, eLine := byteSpanToLines(rawMD, fi, li+len(last))
				return sLine, eLine, fi, li + len(last), true
			}
		}
	}
	return 0, 0, 0, 0, false
}

func byteSpanToLines(src string, startOff, endOff int) (startLine, endLine int) {
	startOff = max(0, min(startOff, len(src)))
	endOff = max(startOff, min(endOff, len(src)))
	if endOff > startOff && src[endOff-1] == '\n' {
		endOff--
	}
	startLine = 1 + strings.Count(src[:startOff], "\n")
	endLine = 1 + strings.Count(src[:endOff], "\n")
	return startLine, max(startLine, endLine)
}

func copyMarkdownSelection(rawMD string, parts []ui.SelectedText) string {
	return copyMarkdownSelectionWithIndex(rawMD, nil, parts)
}

func copyMarkdownSelectionWithIndex(rawMD string, idx *mdBlockIndex, parts []ui.SelectedText) string {
	if len(parts) == 0 {
		return rawMD
	}
	if idx == nil {
		idx = buildMarkdownBlockIndex(rawMD)
	}
	if _, _, sOff, eOff, ok := locateMarkdownSelectionWithIndex(rawMD, idx, parts); ok && sOff < eOff && eOff <= len(rawMD) {
		return rawMD[sOff:eOff]
	}
	return extractSelectedText(parts)
}
