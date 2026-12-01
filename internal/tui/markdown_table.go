package tui

import "strings"

type tableAlign int

const (
	alignLeft tableAlign = iota
	alignCenter
	alignRight
)

type parsedTable struct {
	headers []string
	aligns  []tableAlign
	rows    [][]string
}

func isTableCandidateLine(line string) bool {
	t := strings.TrimSpace(line)
	return strings.Contains(t, "|")
}

func splitTableRow(line string) []string {
	t := strings.TrimSpace(line)
	t = strings.TrimPrefix(t, "|")
	t = strings.TrimSuffix(t, "|")
	var cells []string
	var cur strings.Builder
	inCode := false
	for i := 0; i < len(t); i++ {
		ch := t[i]
		if ch == '\\' && i+1 < len(t) && t[i+1] == '|' {
			cur.WriteByte('|')
			i++
			continue
		}
		if ch == '`' {
			inCode = !inCode
			cur.WriteByte(ch)
			continue
		}
		if ch == '|' && !inCode {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	cells = append(cells, strings.TrimSpace(cur.String()))
	return cells
}

func parseTableSeparator(line string) ([]tableAlign, bool) {
	if !isTableCandidateLine(line) {
		return nil, false
	}
	parts := splitTableRow(line)
	if len(parts) == 0 {
		return nil, false
	}
	aligns := make([]tableAlign, len(parts))
	for i, p := range parts {
		cell := strings.TrimSpace(p)
		if cell == "" {
			return nil, false
		}
		leftColon := strings.HasPrefix(cell, ":")
		rightColon := strings.HasSuffix(cell, ":")
		core := strings.Trim(cell, ":")
		if len(core) < 1 || strings.Trim(core, "-") != "" {
			return nil, false
		}
		switch {
		case leftColon && rightColon:
			aligns[i] = alignCenter
		case rightColon:
			aligns[i] = alignRight
		default:
			aligns[i] = alignLeft
		}
	}
	return aligns, true
}

func parseMarkdownTable(lines []string, startIdx int) (parsedTable, int, bool) {
	if startIdx+1 >= len(lines) {
		return parsedTable{}, startIdx, false
	}
	if !isTableCandidateLine(lines[startIdx]) {
		return parsedTable{}, startIdx, false
	}
	aligns, ok := parseTableSeparator(lines[startIdx+1])
	if !ok {
		return parsedTable{}, startIdx, false
	}
	headers := splitTableRow(lines[startIdx])
	cols := max(len(headers), len(aligns))
	for len(headers) < cols {
		headers = append(headers, "")
	}
	for len(aligns) < cols {
		aligns = append(aligns, alignLeft)
	}

	var rows [][]string
	idx := startIdx + 2
	for idx < len(lines) {
		trimmed := strings.TrimSpace(lines[idx])
		if trimmed == "" || !isTableCandidateLine(trimmed) {
			break
		}
		// 若紧接着下一行是分隔线，则当前行其实是下一个表格的表头
		if idx+1 < len(lines) {
			if _, nextSep := parseTableSeparator(lines[idx+1]); nextSep {
				break
			}
		}
		row := splitTableRow(trimmed)
		for len(row) < cols {
			row = append(row, "")
		}
		if len(row) > cols {
			row = row[:cols]
		}
		rows = append(rows, row)
		idx++
	}
	return parsedTable{headers: headers[:cols], aligns: aligns, rows: rows}, idx, true
}

func renderMarkdownTable(tbl parsedTable, width int, t Theme, cfg UIConfig) []string {
	cols := len(tbl.headers)
	if cols == 0 {
		return nil
	}
	// 每个单元格左右各留 1 空格内边距，边框占 cols + 1 列，内边距占 2*cols 列
	overhead := (cols + 1) + 2*cols
	if width < overhead+cols {
		// 极端窄屏：退化为紧凑行输出，不撑破容器
		var out []string
		out = append(out, ClipToWidth(t.BoldFg(t.Accent, strings.Join(tbl.headers, " | ")), width, "…"))
		for _, r := range tbl.rows {
			out = append(out, ClipToWidth(t.Fg(t.Text, strings.Join(r, " | ")), width, "…"))
		}
		return out
	}

	colWidths := make([]int, cols)
	for c := 0; c < cols; c++ {
		colWidths[c] = max(VisibleWidth(tbl.headers[c]), 3)
	}

	styledRows := make([][]string, len(tbl.rows))
	for rIdx, row := range tbl.rows {
		styledRows[rIdx] = make([]string, cols)
		for c := 0; c < cols; c++ {
			cell := renderInlineMarkdown(row[c], t, cfg)
			styledRows[rIdx][c] = cell
			if w := VisibleWidth(cell); w > colWidths[c] {
				colWidths[c] = w
			}
		}
	}

	availContentW := width - overhead
	totalWant := 0
	for _, w := range colWidths {
		totalWant += w
	}
	for totalWant > availContentW {
		widest := 0
		for c := 1; c < cols; c++ {
			if colWidths[c] > colWidths[widest] {
				widest = c
			}
		}
		if colWidths[widest] <= 4 {
			break
		}
		colWidths[widest]--
		totalWant--
	}

	border := func(left, mid, right string) string {
		segs := make([]string, cols)
		for c := 0; c < cols; c++ {
			segs[c] = strings.Repeat("─", colWidths[c]+2)
		}
		return t.Fg(t.BorderMuted, left+strings.Join(segs, mid)+right)
	}

	renderRow := func(cells []string, aligns []tableAlign, boldHeader bool) []string {
		wrappedCols := make([][]string, cols)
		maxH := 1
		for c := 0; c < cols; c++ {
			lines := wrapStyledLine(cells[c], colWidths[c])
			if boldHeader {
				for li := range lines {
					lines[li] = t.BoldFg(t.Accent, lines[li])
				}
			}
			wrappedCols[c] = lines
			if len(lines) > maxH {
				maxH = len(lines)
			}
		}
		vbar := t.Fg(t.BorderMuted, "│")
		var out []string
		for lineIdx := 0; lineIdx < maxH; lineIdx++ {
			var sb strings.Builder
			sb.WriteString(vbar)
			for c := 0; c < cols; c++ {
				cellText := ""
				if lineIdx < len(wrappedCols[c]) {
					cellText = wrappedCols[c][lineIdx]
				}
				sb.WriteByte(' ')
				sb.WriteString(alignCell(cellText, colWidths[c], aligns[c]))
				sb.WriteByte(' ')
				sb.WriteString(vbar)
			}
			out = append(out, sb.String())
		}
		return out
	}

	var out []string
	out = append(out, border("┌", "┬", "┐"))
	out = append(out, renderRow(tbl.headers, tbl.aligns, true)...)
	if len(styledRows) > 0 {
		out = append(out, border("├", "┼", "┤"))
		for _, row := range styledRows {
			out = append(out, renderRow(row, tbl.aligns, false)...)
		}
	}
	out = append(out, border("└", "┴", "┘"))
	return out
}

func alignCell(s string, width int, align tableAlign) string {
	w := VisibleWidth(s)
	if w > width {
		s = ClipToWidth(s, width, "…")
		w = VisibleWidth(s)
	}
	pad := width - w
	if pad <= 0 {
		return s
	}
	switch align {
	case alignRight:
		return strings.Repeat(" ", pad) + s
	case alignCenter:
		left := pad / 2
		right := pad - left
		return strings.Repeat(" ", left) + s + strings.Repeat(" ", right)
	default:
		return s + strings.Repeat(" ", pad)
	}
}
