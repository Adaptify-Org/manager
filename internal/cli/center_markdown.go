// Render only assistant messages. Neither terminal escape sequences nor tview
// tags are interpreted; every span still passes through the plain cell painter.
package cli

import (
	"fmt"
	"html"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	ext "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var chatMarkdown = goldmark.New(goldmark.WithExtensions(extension.Table, extension.Strikethrough, extension.TaskList))

type chatSpan struct {
	text  string
	style tcell.Style
}
type replyRenderer struct {
	src    []byte
	width  int
	accent tcell.Style
	lines  []chatLine
}

func markdownReply(reply string, width int, accent tcell.Style) []chatLine {
	r := &replyRenderer{src: []byte(strings.ReplaceAll(reply, "\r\n", "\n")), width: width, accent: accent}
	root := chatMarkdown.Parser().Parse(text.NewReader(r.src))
	r.block(root, "", "")
	return r.lines
}

// Limit the distance the eye travels back to the next line, not the pane.
// Code, rules and tables continue to use all available columns.
const proseColumns = 68

// Wrap styled text at word boundaries without splitting wide graphemes.
// A hanging indent keeps continuation lines aligned with the list item.
func (r *replyRenderer) paragraph(spans []chatSpan, first, rest string, code bool) {
	r.wrap(spans, first, rest, code, r.width, false)
}

// Avoid leaving a single short word on its own line before a prose gap.
// Move a few whole words down, without crossing an inline literal.
func proseBreak(row []chatSpan, space, width, remaining int) int {
	target := width / 3
	if remaining >= target {
		return space
	}
	tail := remaining
	best := space
	for i := len(row) - 1; i >= width/3; i-- {
		_, _, attrs := row[i].style.Decompose()
		if attrs&tcell.AttrReverse != 0 {
			break
		}
		if row[i].text == " " {
			if tail > width*2/3 {
				break
			}
			best = i
			if tail >= target {
				break
			}
		}
		tail += uniseg.StringWidth(row[i].text)
	}
	return best
}

func (r *replyRenderer) wrap(spans []chatSpan, first, rest string, code bool, width int, group bool) {
	start := len(r.lines)
	// Compute sentence boundaries across style changes. A span ending at
	// bold text or inline code is not necessarily the end of a sentence.
	var prose string
	var offset, boundary int
	state := -1
	nextSentence := func() {
		sentence, tail, next := uniseg.FirstSentenceInString(prose, state)
		boundary += len(sentence)
		prose, state = tail, next
	}
	if group {
		var plain strings.Builder
		for _, s := range spans {
			plain.WriteString(strings.ReplaceAll(s.text, "\t", "    "))
		}
		prose = plain.String()
		nextSentence()
	}
	gap := func() { r.lines = append(r.lines, chatLine{}); start = len(r.lines) }
	var row []chatSpan
	used, space := 0, -1
	flush := func(n int) {
		var runs []chatSpan
		if first != "" {
			runs = append(runs, chatSpan{first, r.accent})
		}
		for i := 0; i < n; {
			j := i + 1
			for j < n && row[i].style == row[j].style {
				j++
			}
			var b strings.Builder
			for _, s := range row[i:j] {
				b.WriteString(s.text)
			}
			runs = append(runs, chatSpan{b.String(), row[i].style})
			i = j
		}
		r.lines = append(r.lines, chatLine{runs: runs})
		row = row[n:]
		used = 0
		space = -1
		first = rest
		for _, s := range row {
			used += uniseg.StringWidth(s.text)
		}
	}
	for _, s := range spans {
		s.text = strings.ReplaceAll(s.text, "\t", "    ")
		g := uniseg.NewGraphemes(s.text)
		for g.Next() {
			v := g.Str()
			offset += len(v)
			sentence := group && offset == boundary && len(prose) > 0
			if sentence {
				nextSentence()
			}
			if v == "\n" {
				flush(len(row))
				// Author-supplied line breaks already separate the text.
				start = len(r.lines)
				continue
			}
			if used+g.Width() > width-uniseg.StringWidth(first) && len(row) > 0 {
				atWord := space > 0 && !code && v != " "
				cut := len(row)
				if atWord {
					cut = space + 1
				}
				if group && !sentence && boundary > offset && (atWord || v == " ") {
					cut = proseBreak(row, cut-1, width-uniseg.StringWidth(first), boundary-offset+g.Width()) + 1
				}
				flush(cut)
				// Give unusually long sentences a rest at a wrapped word,
				// never in a path, an inline literal or a grapheme cluster.
				if group && (len(r.lines)-start >= 5 || sentence && len(r.lines)-start >= 2) && (atWord || v == " ") {
					_, _, attrs := s.style.Decompose()
					if attrs&tcell.AttrReverse == 0 {
						gap()
					}
				}
				if v == " " && !code && len(row) == 0 {
					continue
				}
			}
			if v == " " {
				space = len(row)
			}
			row = append(row, chatSpan{v, s.style})
			used += g.Width()
			if group && len(r.lines)-start >= 1 {
				_, _, attrs := s.style.Decompose()
				clause := len(r.lines)-start >= 3 && v == " " && len(row) > 1 && strings.ContainsAny(row[len(row)-2].text, ",;:，；：")
				if attrs&tcell.AttrReverse == 0 && (sentence || clause) {
					flush(len(row))
					gap()
				}
			}
		}
	}
	if len(row) > 0 || len(spans) == 0 {
		flush(len(row))
	}
}

func (r *replyRenderer) inline(n ast.Node, style tcell.Style, out *[]chatSpan) {
	add := func(v string, s tcell.Style) { *out = append(*out, chatSpan{v, s}) }
	var dest string
	switch v := n.(type) {
	case *ast.Text:
		add(html.UnescapeString(string(util.UnescapePunctuations(v.Value(r.src)))), style)
		if v.SoftLineBreak() || v.HardLineBreak() {
			add("\n", style)
		}
	case *ast.Emphasis:
		if v.Level == 2 {
			style = style.Bold(true)
		} else {
			style = style.Italic(true)
		}
	case *ext.Strikethrough:
		style = style.StrikeThrough(true)
	case *ext.TaskCheckBox:
		if v.IsChecked {
			add("☑ ", r.accent)
		} else {
			add("☐ ", style)
		}
	case *ast.CodeSpan:
		add(strings.ReplaceAll(string(v.Text(r.src)), "\n", " "), r.accent.Reverse(true))
		return
	case *ast.Link:
		dest = string(v.Destination)
		style = style.Underline(true)
	case *ast.Image:
		dest = string(v.Destination)
	case *ast.AutoLink:
		add(string(v.Label(r.src)), style.Underline(true))
	case *ast.String:
		add(string(v.Value), style)
	case *ast.RawHTML:
		add(string(v.Text(r.src)), style)
	}
	for child := n.FirstChild(); child != nil; child = child.NextSibling() {
		r.inline(child, style, out)
	}
	if dest != "" && dest != string(n.Text(r.src)) {
		add(" ("+dest+")", tcell.StyleDefault)
	}
}

func (r *replyRenderer) block(n ast.Node, first, rest string) {
	normal := tcell.StyleDefault
	if uniseg.StringWidth(rest) > min(r.width, proseColumns)/2 {
		first = ""
		rest = ""
	}
	switch v := n.(type) {
	case *ast.Paragraph, *ast.TextBlock, *ast.Heading:
		var spans []chatSpan
		if n.Kind() == ast.KindHeading {
			normal = normal.Bold(true).Underline(true)
		}
		r.inline(n, normal, &spans)
		r.wrap(spans, first, rest, false, min(r.width, proseColumns), n.Kind() != ast.KindHeading)
		return
	case *ast.ThematicBreak:
		r.paragraph([]chatSpan{{strings.Repeat("─", max(1, r.width-uniseg.StringWidth(first))), normal.Dim(true)}}, first, rest, false)
		return
	case *ast.CodeBlock, *ast.FencedCodeBlock, *ast.HTMLBlock:
		if f, ok := n.(*ast.FencedCodeBlock); ok && len(f.Language(r.src)) > 0 {
			r.paragraph([]chatSpan{{string(f.Language(r.src)), normal}}, first+"╭ ", rest, true)
			first = rest
		}
		r.paragraph([]chatSpan{{strings.TrimSuffix(string(n.Text(r.src)), "\n"), normal}}, first+"│ ", rest+"│ ", true)
		return
	case *ast.Blockquote:
		first += "│ "
		rest += "│ "
	case *ast.List:
		i := v.Start
		previousLong := false
		for item := v.FirstChild(); item != nil; item = item.NextSibling() {
			if item != v.FirstChild() && (!v.IsTight || previousLong) {
				r.lines = append(r.lines, chatLine{})
			}
			start := len(r.lines)
			bullet := "• "
			if v.IsOrdered() {
				bullet = fmt.Sprintf("%d. ", i)
				i++
			}
			r.block(item, first+bullet, rest+strings.Repeat(" ", len([]rune(bullet))))
			previousLong = len(r.lines)-start >= 3
			first = rest
		}
		return
	case *ext.Table:
		r.table(v, first, rest)
		return
	}
	for child := n.FirstChild(); child != nil; child = child.NextSibling() {
		if child != n.FirstChild() && (n.Kind() == ast.KindDocument || child.HasBlankPreviousLines()) {
			r.lines = append(r.lines, chatLine{})
		}
		r.block(child, first, rest)
		first = rest
	}
}

// Wide tables become compact label/value records rather than losing columns.
func (r *replyRenderer) table(t *ext.Table, first, rest string) {
	var rows [][]string
	widths := make([]int, len(t.Alignments))
	for row := t.FirstChild(); row != nil; row = row.NextSibling() {
		var cells []string
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			var spans []chatSpan
			r.inline(cell, tcell.StyleDefault, &spans)
			var b strings.Builder
			for _, s := range spans {
				b.WriteString(s.text)
			}
			value := b.String()
			idx := len(cells)
			widths[idx] = max(widths[idx], uniseg.StringWidth(value))
			cells = append(cells, value)
		}
		rows = append(rows, cells)
	}
	total := uniseg.StringWidth(first) + 3*(len(widths)-1)
	for _, w := range widths {
		total += w
	}
	for i, row := range rows {
		if total > r.width && len(rows) > 1 {
			if i == 0 {
				continue
			}
			if i > 1 {
				r.lines = append(r.lines, chatLine{})
			}
			for j, v := range row {
				r.paragraph([]chatSpan{{rows[0][j] + ": ", r.accent}, {v, tcell.StyleDefault}}, first, rest, false)
				first = rest
			}
			continue
		}
		style := tcell.StyleDefault
		if i == 0 {
			style = r.accent
		}
		for j, v := range row {
			if j < len(row)-1 {
				row[j] += strings.Repeat(" ", widths[j]-uniseg.StringWidth(v))
			}
		}
		r.paragraph([]chatSpan{{strings.Join(row, " │ "), style}}, first, rest, false)
		first = rest
	}
}
