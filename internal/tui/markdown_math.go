package tui

import (
	"strings"
	"unicode/utf8"
)

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// mathBox 表示一个带基线行号的二维字符排版块，便于分式、矩阵、积分与上下限对齐
type mathBox struct {
	lines    []string
	width    int
	baseline int
}

func makeTextBox(s string) mathBox {
	return mathBox{
		lines:    []string{s},
		width:    VisibleWidth(s),
		baseline: 0,
	}
}

func concatMathBoxes(boxes []mathBox) mathBox {
	if len(boxes) == 0 {
		return makeTextBox("")
	}
	if len(boxes) == 1 {
		return boxes[0]
	}

	maxAbove := 0
	maxBelow := 0
	for _, b := range boxes {
		if len(b.lines) == 0 {
			continue
		}
		if b.baseline > maxAbove {
			maxAbove = b.baseline
		}
		below := len(b.lines) - 1 - b.baseline
		if below > maxBelow {
			maxBelow = below
		}
	}

	totalH := maxAbove + 1 + maxBelow
	outLines := make([]strings.Builder, totalH)
	totalW := 0
	for _, b := range boxes {
		topPad := maxAbove - b.baseline
		for row := 0; row < totalH; row++ {
			srcIdx := row - topPad
			if srcIdx >= 0 && srcIdx < len(b.lines) {
				line := b.lines[srcIdx]
				outLines[row].WriteString(line)
				if pad := b.width - VisibleWidth(line); pad > 0 {
					outLines[row].WriteString(strings.Repeat(" ", pad))
				}
			} else if b.width > 0 {
				outLines[row].WriteString(strings.Repeat(" ", b.width))
			}
		}
		totalW += b.width
	}

	res := make([]string, totalH)
	for i := range outLines {
		res[i] = outLines[i].String()
	}
	return mathBox{lines: res, width: totalW, baseline: maxAbove}
}

func stackVerticalCenter(parts []mathBox, baselineIdx int) mathBox {
	maxW := 0
	for _, p := range parts {
		if p.width > maxW {
			maxW = p.width
		}
	}
	var out []string
	base := 0
	for idx, p := range parts {
		if idx == baselineIdx {
			base = len(out) + p.baseline
		}
		leftPad := (maxW - p.width) / 2
		rightPad := maxW - p.width - leftPad
		for _, l := range p.lines {
			lw := VisibleWidth(l)
			extraRight := max(p.width-lw, 0) + rightPad
			out = append(out, strings.Repeat(" ", leftPad)+l+strings.Repeat(" ", extraRight))
		}
	}
	return mathBox{lines: out, width: maxW, baseline: base}
}

func wrapBracketsBox(inner mathBox, openCh, closeCh string) mathBox {
	if len(inner.lines) <= 1 {
		return concatMathBoxes([]mathBox{makeTextBox(openCh), inner, makeTextBox(closeCh)})
	}
	h := len(inner.lines)
	leftCol := make([]string, h)
	rightCol := make([]string, h)
	for i := 0; i < h; i++ {
		leftCol[i] = tallDelimiterGlyph(openCh, i, h)
		rightCol[i] = tallDelimiterGlyph(closeCh, i, h)
	}
	lb := mathBox{lines: leftCol, width: VisibleWidth(leftCol[0]), baseline: inner.baseline}
	rb := mathBox{lines: rightCol, width: VisibleWidth(rightCol[0]), baseline: inner.baseline}
	return concatMathBoxes([]mathBox{lb, inner, rb})
}

func tallDelimiterGlyph(delim string, row, total int) string {
	if total <= 1 {
		return delim
	}
	switch delim {
	case "(":
		if row == 0 {
			return "⎛"
		}
		if row == total-1 {
			return "⎝"
		}
		return "⎜"
	case ")":
		if row == 0 {
			return "⎞"
		}
		if row == total-1 {
			return "⎠"
		}
		return "⎟"
	case "[":
		if row == 0 {
			return "⎡"
		}
		if row == total-1 {
			return "⎣"
		}
		return "⎢"
	case "]":
		if row == 0 {
			return "⎤"
		}
		if row == total-1 {
			return "⎦"
		}
		return "⎥"
	case "{":
		if total == 2 {
			if row == 0 {
				return "⎧"
			}
			return "⎩"
		}
		if total >= 3 {
			if row == 0 {
				return "⎧"
			}
			if row == total-1 {
				return "⎩"
			}
			if row == total/2 {
				return "⎨"
			}
			return "⎪"
		}
		return "│"
	case "}":
		if total == 2 {
			if row == 0 {
				return "⎫"
			}
			return "⎭"
		}
		if total >= 3 {
			if row == 0 {
				return "⎫"
			}
			if row == total-1 {
				return "⎭"
			}
			if row == total/2 {
				return "⎬"
			}
			return "⎪"
		}
		return "│"
	case "|", "\\|":
		return "│"
	case "||":
		return "‖"
	case ".":
		return ""
	default:
		if row == total/2 {
			return delim
		}
		return strings.Repeat(" ", VisibleWidth(delim))
	}
}

// renderInlineMath 将行内 LaTeX 转为单行 Unicode 表达式
func renderInlineMath(expr string) string {
	p := &mathParser{src: strings.TrimSpace(expr), inline: true}
	box := p.parseExprUntil("")
	return strings.TrimSpace(strings.Join(box.lines, " "))
}

// renderDisplayMath 将块级 LaTeX 转为多行二维 Unicode 排版结果
func renderDisplayMath(expr string) []string {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil
	}
	p := &mathParser{src: trimmed, inline: false}
	box := p.parseAlignedRows()
	out := make([]string, 0, len(box.lines))
	for _, l := range box.lines {
		out = append(out, strings.TrimRight(l, " "))
	}
	return out
}

type mathParser struct {
	src    string
	pos    int
	inline bool
}

func (p *mathParser) eof() bool {
	return p.pos >= len(p.src)
}

func (p *mathParser) skipSpaces() {
	for p.pos < len(p.src) && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t' || p.src[p.pos] == '\n' || p.src[p.pos] == '\r') {
		p.pos++
	}
}

func (p *mathParser) peek() byte {
	if p.pos >= len(p.src) {
		return 0
	}
	return p.src[p.pos]
}

func (p *mathParser) hasPrefix(s string) bool {
	return strings.HasPrefix(p.src[p.pos:], s)
}

func (p *mathParser) parseAlignedRows() mathBox {
	var rows []mathBox
	for !p.eof() {
		row := p.parseExprUntil(`\\`)
		rows = append(rows, row)
		if p.hasPrefix(`\\`) {
			p.pos += 2
			continue
		}
		break
	}
	if len(rows) == 1 {
		return rows[0]
	}
	var out []string
	maxW := 0
	for _, r := range rows {
		if r.width > maxW {
			maxW = r.width
		}
		out = append(out, r.lines...)
	}
	return mathBox{lines: out, width: maxW, baseline: len(out) / 2}
}

func (p *mathParser) parseExprUntil(stop string) mathBox {
	var items []mathBox
	for !p.eof() {
		p.skipSpaces()
		if p.eof() {
			break
		}
		if stop != "" && p.hasPrefix(stop) {
			break
		}
		ch := p.peek()
		if ch == '}' || ch == '&' {
			break
		}
		if p.hasPrefix(`\end{`) || p.hasPrefix(`\right`) {
			break
		}

		atom := p.parseAtomWithScripts(isUnaryPosition(items))
		if len(atom.lines) > 0 {
			items = append(items, atom)
		}
	}
	return concatMathBoxes(items)
}

func isUnaryPosition(items []mathBox) bool {
	if len(items) == 0 {
		return true
	}
	last := items[len(items)-1]
	if last.baseline < 0 || last.baseline >= len(last.lines) {
		return false
	}
	s := last.lines[last.baseline]
	if s == "" {
		return true
	}
	r := []rune(s)[len([]rune(s))-1]
	return r == ' ' || r == '(' || r == '[' || r == '{' || r == ',' || r == '=' || r == '+' || r == '-' || r == '±' || r == '∓'
}

func (p *mathParser) parseAtomWithScripts(unary bool) mathBox {
	base := p.parsePrimary(unary)

	// 处理随后的上下标 _ 和 ^
	var subRaw, supRaw string
	hasSub, hasSup := false, false
	for {
		p.skipSpaces()
		ch := p.peek()
		if ch == '_' && !hasSub {
			p.pos++
			subRaw = p.parseRawGroupOrToken()
			hasSub = true
			continue
		}
		if ch == '^' && !hasSup {
			p.pos++
			supRaw = p.parseRawGroupOrToken()
			hasSup = true
			continue
		}
		break
	}

	if !hasSub && !hasSup {
		return base
	}

	// 大型算子 (∑, ∏, ∫) 在块级模式下把上下限放在正上方与正下方
	basePlain := ""
	if len(base.lines) == 1 {
		basePlain = strings.TrimSpace(base.lines[0])
	}
	if !p.inline && (basePlain == "∑" || basePlain == "∏" || basePlain == "∫" || basePlain == "∬" || basePlain == "∮" || basePlain == "lim") {
		var parts []mathBox
		baseIdx := 0
		if hasSup {
			parts = append(parts, makeTextBox(renderInlineMath(supRaw)))
			baseIdx = 1
		}
		parts = append(parts, makeTextBox(basePlain))
		if hasSub {
			parts = append(parts, makeTextBox(renderInlineMath(subRaw)))
		}
		stacked := stackVerticalCenter(parts, baseIdx)
		return concatMathBoxes([]mathBox{stacked, makeTextBox(" ")})
	}

	if len(base.lines) == 1 {
		var sb strings.Builder
		sb.WriteString(base.lines[0])
		if hasSub {
			sb.WriteString(formatSubscript(renderInlineMath(subRaw)))
		}
		if hasSup {
			sb.WriteString(formatSuperscript(renderInlineMath(supRaw)))
		}
		return makeTextBox(sb.String())
	}

	// 多行块（如分式或括号）上的角标放在右上/右下角
	var suffix []mathBox
	if hasSup {
		suffix = append(suffix, makeTextBox(formatSuperscript(renderInlineMath(supRaw))))
	}
	if hasSub {
		suffix = append(suffix, makeTextBox(formatSubscript(renderInlineMath(subRaw))))
	}
	if len(suffix) == 0 {
		return base
	}
	supStr := ""
	if hasSup {
		supStr = formatSuperscript(renderInlineMath(supRaw))
	}
	subStr := ""
	if hasSub {
		subStr = formatSubscript(renderInlineMath(subRaw))
	}
	h := len(base.lines)
	col := make([]string, h)
	maxColW := max(VisibleWidth(supStr), VisibleWidth(subStr))
	if supStr != "" {
		col[0] = supStr
	}
	if subStr != "" {
		col[h-1] = subStr
	}
	return concatMathBoxes([]mathBox{base, {lines: col, width: maxColW, baseline: base.baseline}})
}

func (p *mathParser) parseRawGroupOrToken() string {
	p.skipSpaces()
	if p.eof() {
		return ""
	}
	if p.peek() == '{' {
		p.pos++
		start := p.pos
		depth := 1
		for !p.eof() && depth > 0 {
			if p.src[p.pos] == '\\' && p.pos+1 < len(p.src) {
				p.pos += 2
				continue
			}
			switch p.src[p.pos] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					res := p.src[start:p.pos]
					p.pos++
					return res
				}
			}
			p.pos++
		}
		return p.src[start:p.pos]
	}
	if p.peek() == '\\' {
		start := p.pos
		p.pos++
		for !p.eof() && isASCIILetter(p.src[p.pos]) {
			p.pos++
		}
		if p.pos == start+1 && !p.eof() {
			p.pos++
		}
		return p.src[start:p.pos]
	}
	r, sz := utf8.DecodeRuneInString(p.src[p.pos:])
	if sz <= 0 {
		sz = 1
	}
	p.pos += sz
	return string(r)
}

func (p *mathParser) parseGroupBox() mathBox {
	p.skipSpaces()
	if p.eof() {
		return makeTextBox("")
	}
	if p.peek() == '{' {
		p.pos++
		inner := p.parseExprUntil("")
		if p.peek() == '}' {
			p.pos++
		}
		return inner
	}
	return p.parsePrimary(true)
}

func (p *mathParser) parsePrimary(unary bool) mathBox {
	p.skipSpaces()
	if p.eof() {
		return makeTextBox("")
	}
	ch := p.peek()
	if ch == '{' {
		return p.parseGroupBox()
	}
	if ch == '\\' {
		return p.parseCommand()
	}

	// 一元与二元运算符区分：一元 +/- 不额外插入空格（如 -b、-x）
	if ch == '=' || ch == '+' || ch == '<' || ch == '>' || ch == '-' {
		p.pos++
		if unary && (ch == '-' || ch == '+') {
			return makeTextBox(string(ch))
		}
		return makeTextBox(" " + string(ch) + " ")
	}
	if ch == ',' || ch == ';' {
		p.pos++
		return makeTextBox(string(ch) + " ")
	}

	r, sz := utf8.DecodeRuneInString(p.src[p.pos:])
	if sz <= 0 {
		sz = 1
	}
	p.pos += sz
	return makeTextBox(string(r))
}

func (p *mathParser) parseCommand() mathBox {
	p.pos++ // skip '\'
	if p.eof() {
		return makeTextBox("\\")
	}
	// 单符号转义: \{ \} \| \, \; \: \! \\
	if !isASCIILetter(p.peek()) {
		sym := p.peek()
		p.pos++
		switch sym {
		case ',', ';', ':', ' ':
			return makeTextBox(" ")
		case '!':
			return makeTextBox("")
		case '|':
			return makeTextBox("‖")
		default:
			return makeTextBox(string(sym))
		}
	}

	start := p.pos
	for !p.eof() && isASCIILetter(p.src[p.pos]) {
		p.pos++
	}
	cmd := p.src[start:p.pos]

	switch cmd {
	case "frac", "dfrac", "tfrac":
		num := p.parseGroupBox()
		den := p.parseGroupBox()
		if p.inline {
			numStr := strings.TrimSpace(strings.Join(num.lines, " "))
			denStr := strings.TrimSpace(strings.Join(den.lines, " "))
			if len([]rune(numStr)) > 1 && !strings.HasPrefix(numStr, "(") {
				numStr = "(" + numStr + ")"
			}
			if len([]rune(denStr)) > 1 && !strings.HasPrefix(denStr, "(") {
				denStr = "(" + denStr + ")"
			}
			return makeTextBox(numStr + "/" + denStr)
		}
		barW := max(max(num.width, den.width)+2, 3)
		bar := makeTextBox(strings.Repeat("─", barW))
		return stackVerticalCenter([]mathBox{num, bar, den}, 1)

	case "sqrt":
		rootPrefix := ""
		p.skipSpaces()
		if p.peek() == '[' {
			p.pos++
			nStr := strings.TrimSpace(p.parseRawUntil(']'))
			rootPrefix = formatSuperscript(renderInlineMath(nStr))
		}
		inner := p.parseGroupBox()
		if p.inline || len(inner.lines) <= 1 {
			body := strings.TrimSpace(strings.Join(inner.lines, " "))
			if len([]rune(body)) > 1 {
				body = "(" + body + ")"
			}
			return makeTextBox(rootPrefix + "√" + body)
		}
		h := len(inner.lines)
		bar := " ┌" + strings.Repeat("─", inner.width+1)
		outLines := make([]string, h+1)
		outLines[0] = bar
		for i, l := range inner.lines {
			prefix := " │ "
			if i == h-1 {
				prefix = rootPrefix + "╲│ "
				if rootPrefix == "" {
					prefix = "╲│ "
				}
			}
			pad := strings.Repeat(" ", max(inner.width-VisibleWidth(l), 0))
			outLines[i+1] = prefix + l + pad
		}
		return mathBox{lines: outLines, width: VisibleWidth(outLines[0]), baseline: inner.baseline + 1}

	case "binom":
		nBox := p.parseGroupBox()
		kBox := p.parseGroupBox()
		if p.inline {
			return makeTextBox("C(" + strings.TrimSpace(strings.Join(nBox.lines, " ")) + ", " + strings.TrimSpace(strings.Join(kBox.lines, " ")) + ")")
		}
		return wrapBracketsBox(stackVerticalCenter([]mathBox{nBox, kBox}, 0), "(", ")")

	case "left":
		openD := p.readDelimiterToken()
		inner := p.parseExprUntil("")
		closeD := ")"
		if p.hasPrefix(`\right`) {
			p.pos += len(`\right`)
			closeD = p.readDelimiterToken()
		}
		return wrapBracketsBox(inner, openD, closeD)

	case "begin":
		env := strings.TrimSpace(p.parseRawGroupOrToken())
		return p.parseEnvironment(env)

	case "text", "mathrm", "mathbf", "mathit", "mathsf", "mathtt", "operatorname":
		raw := p.parseRawGroupOrToken()
		return makeTextBox(raw)

	case "mathbb":
		raw := p.parseRawGroupOrToken()
		return makeTextBox(mapBlackboardBold(raw))

	case "mathcal":
		raw := p.parseRawGroupOrToken()
		return makeTextBox(raw)

	case "bar", "overline":
		return applyCombiningAccent(p.parseGroupBox(), "\u0304")
	case "hat", "widehat":
		return applyCombiningAccent(p.parseGroupBox(), "\u0302")
	case "vec":
		return applyCombiningAccent(p.parseGroupBox(), "\u20d7")
	case "tilde", "widetilde":
		return applyCombiningAccent(p.parseGroupBox(), "\u0303")
	case "dot":
		return applyCombiningAccent(p.parseGroupBox(), "\u0307")

	case "quad":
		return makeTextBox("  ")
	case "qquad":
		return makeTextBox("    ")
	}

	if sym, ok := latexSymbols[cmd]; ok {
		return makeTextBox(sym)
	}
	return makeTextBox(cmd)
}

func (p *mathParser) parseRawUntil(stop byte) string {
	start := p.pos
	for !p.eof() && p.src[p.pos] != stop {
		p.pos++
	}
	res := p.src[start:p.pos]
	if p.peek() == stop {
		p.pos++
	}
	return res
}

func (p *mathParser) readDelimiterToken() string {
	p.skipSpaces()
	if p.eof() {
		return ""
	}
	if p.peek() == '\\' {
		p.pos++
		if p.eof() {
			return ""
		}
		if !isASCIILetter(p.peek()) {
			ch := string(p.peek())
			p.pos++
			if ch == "|" {
				return "||"
			}
			return ch
		}
		start := p.pos
		for !p.eof() && isASCIILetter(p.src[p.pos]) {
			p.pos++
		}
		name := p.src[start:p.pos]
		if sym, ok := latexSymbols[name]; ok {
			return sym
		}
		return name
	}
	ch := string(p.peek())
	p.pos++
	return ch
}

func (p *mathParser) parseEnvironment(env string) mathBox {
	endTag := `\end{` + env + `}`
	var rows [][]mathBox

	for !p.eof() && !p.hasPrefix(endTag) {
		prevPos := p.pos
		var rowCells []mathBox
		for !p.eof() && !p.hasPrefix(endTag) && !p.hasPrefix(`\\`) {
			cellPos := p.pos
			cell := p.parseExprUntil(`\\`)
			rowCells = append(rowCells, cell)
			p.skipSpaces()
			if p.peek() == '&' {
				p.pos++
				continue
			}
			if p.pos == cellPos {
				break
			}
			break
		}
		if len(rowCells) > 0 {
			rows = append(rows, rowCells)
		}
		if p.hasPrefix(`\\`) {
			p.pos += 2
			continue
		}
		p.skipSpaces()
		if p.hasPrefix(endTag) {
			break
		}
		if p.pos == prevPos {
			p.pos++
		}
	}
	if p.hasPrefix(endTag) {
		p.pos += len(endTag)
	}
	if len(rows) == 0 {
		return makeTextBox("")
	}

	// 对齐多列矩阵 / cases
	cols := 0
	for _, r := range rows {
		if len(r) > cols {
			cols = len(r)
		}
	}
	colW := make([]int, cols)
	for _, r := range rows {
		for c, cell := range r {
			if cell.width > colW[c] {
				colW[c] = cell.width
			}
		}
	}

	var gridLines []string
	for _, r := range rows {
		var rowBoxes []mathBox
		for c := 0; c < cols; c++ {
			var cell mathBox
			if c < len(r) {
				cell = r[c]
			} else {
				cell = makeTextBox("")
			}
			pad := colW[c] - cell.width
			if pad > 0 {
				cell = concatMathBoxes([]mathBox{cell, makeTextBox(strings.Repeat(" ", pad))})
			}
			if c > 0 {
				rowBoxes = append(rowBoxes, makeTextBox("  "))
			}
			rowBoxes = append(rowBoxes, cell)
		}
		joined := concatMathBoxes(rowBoxes)
		gridLines = append(gridLines, joined.lines...)
	}

	inner := mathBox{lines: gridLines, width: VisibleWidth(gridLines[0]), baseline: len(gridLines) / 2}
	switch env {
	case "pmatrix":
		return wrapBracketsBox(inner, "(", ")")
	case "bmatrix":
		return wrapBracketsBox(inner, "[", "]")
	case "Bmatrix":
		return wrapBracketsBox(inner, "{", "}")
	case "vmatrix":
		return wrapBracketsBox(inner, "|", "|")
	case "Vmatrix":
		return wrapBracketsBox(inner, "||", "||")
	case "cases":
		return wrapBracketsBox(inner, "{", ".")
	default:
		return inner
	}
}

func applyCombiningAccent(b mathBox, comb string) mathBox {
	if len(b.lines) != 1 || b.lines[0] == "" {
		return b
	}
	runes := []rune(strings.TrimSpace(b.lines[0]))
	if len(runes) == 1 {
		return makeTextBox(string(runes[0]) + comb)
	}
	return b
}

var superscriptMap = map[rune]rune{
	'0': '⁰', '1': '¹', '2': '²', '3': '³', '4': '⁴', '5': '⁵', '6': '⁶', '7': '⁷', '8': '⁸', '9': '⁹',
	'+': '⁺', '-': '⁻', '=': '⁼', '(': '⁽', ')': '⁾',
	'a': 'ᵃ', 'b': 'ᵇ', 'c': 'ᶜ', 'd': 'ᵈ', 'e': 'ᵉ', 'f': 'ᶠ', 'g': 'ᵍ', 'h': 'ʰ', 'i': 'ⁱ', 'j': 'ʲ',
	'k': 'ᵏ', 'l': 'ˡ', 'm': 'ᵐ', 'n': 'ⁿ', 'o': 'ᵒ', 'p': 'ᵖ', 'r': 'ʳ', 's': 'ˢ', 't': 'ᵗ', 'u': 'ᵘ',
	'v': 'ᵛ', 'w': 'ʷ', 'x': 'ˣ', 'y': 'ʸ', 'z': 'ᶻ',
	'A': 'ᴬ', 'B': 'ᴮ', 'D': 'ᴰ', 'E': 'ᴱ', 'G': 'ᴳ', 'H': 'ᴴ', 'I': 'ᴵ', 'J': 'ᴶ', 'K': 'ᴷ', 'L': 'ᴸ',
	'M': 'ᴹ', 'N': 'ᴺ', 'O': 'ᴼ', 'P': 'ᴾ', 'R': 'ᴿ', 'T': 'ᵀ', 'U': 'ᵁ', 'V': 'ⱽ', 'W': 'ᵂ',
}

var subscriptMap = map[rune]rune{
	'0': '₀', '1': '₁', '2': '₂', '3': '₃', '4': '₄', '5': '₅', '6': '₆', '7': '₇', '8': '₈', '9': '₉',
	'+': '₊', '-': '₋', '=': '₌', '(': '₍', ')': '₎',
	'a': 'ₐ', 'e': 'ₑ', 'h': 'ₕ', 'i': 'ᵢ', 'j': 'ⱼ', 'k': 'ₖ', 'l': 'ₗ', 'm': 'ₘ', 'n': 'ₙ',
	'o': 'ₒ', 'p': 'ₚ', 'r': 'ᵣ', 's': 'ₛ', 't': 'ₜ', 'u': 'ᵤ', 'v': 'ᵥ', 'x': 'ₓ',
}

func formatSuperscript(s string) string {
	return formatScript(s, superscriptMap, "^")
}

func formatSubscript(s string) string {
	return formatScript(s, subscriptMap, "_")
}

func formatScript(s string, table map[rune]rune, fallbackPrefix string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var sb strings.Builder
	for _, r := range s {
		if r == ' ' {
			continue
		}
		mapped, ok := table[r]
		if !ok {
			if len([]rune(s)) > 1 {
				return fallbackPrefix + "(" + s + ")"
			}
			return fallbackPrefix + s
		}
		sb.WriteRune(mapped)
	}
	return sb.String()
}

func mapBlackboardBold(s string) string {
	m := map[rune]rune{
		'R': 'ℝ', 'N': 'ℕ', 'Z': 'ℤ', 'Q': 'ℚ', 'C': 'ℂ', 'E': '𝔼', 'P': 'ℙ', 'H': 'ℍ',
	}
	var sb strings.Builder
	for _, r := range s {
		if b, ok := m[r]; ok {
			sb.WriteRune(b)
		} else {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

var latexSymbols = map[string]string{
	// 希腊字母（小写 & 大写）
	"alpha": "α", "beta": "β", "gamma": "γ", "delta": "δ", "epsilon": "ε", "varepsilon": "ε",
	"zeta": "ζ", "eta": "η", "theta": "θ", "vartheta": "ϑ", "iota": "ι", "kappa": "κ",
	"lambda": "λ", "mu": "μ", "nu": "ν", "xi": "ξ", "pi": "π", "varpi": "ϖ",
	"rho": "ρ", "varrho": "ϱ", "sigma": "σ", "varsigma": "ς", "tau": "τ", "upsilon": "υ",
	"phi": "φ", "varphi": "φ", "chi": "χ", "psi": "ψ", "omega": "ω",
	"Gamma": "Γ", "Delta": "Δ", "Theta": "Θ", "Lambda": "Λ", "Xi": "Ξ", "Pi": "Π",
	"Sigma": "Σ", "Upsilon": "Υ", "Phi": "Φ", "Psi": "Ψ", "Omega": "Ω",

	// 算子、微积分与集合逻辑
	"sum": "∑", "prod": "∏", "coprod": "∐", "int": "∫", "iint": "∬", "iiint": "∭", "oint": "∮",
	"partial": "∂", "nabla": "∇", "infty": "∞", "aleph": "ℵ",
	"times": " × ", "div": " ÷ ", "cdot": "·", "pm": " ± ", "mp": " ∓ ", "ast": "*", "star": "★", "circ": "∘", "bullet": "•",
	"Vert": "‖", "lVert": "‖", "rVert": "‖", "vert": "|", "lvert": "|", "rvert": "|",
	"leq": " ≤ ", "le": " ≤ ", "geq": " ≥ ", "ge": " ≥ ", "neq": " ≠ ", "ne": " ≠ ",
	"approx": " ≈ ", "equiv": " ≡ ", "sim": " ∼ ", "simeq": " ≃ ", "cong": " ≅ ", "propto": " ∝ ",
	"ll": " ≪ ", "gg": " ≫ ", "prec": " ≺ ", "succ": " ≻ ",
	"forall": "∀", "exists": "∃", "nexists": "∄", "neg": "¬", "lnot": "¬",
	"land": " ∧ ", "wedge": " ∧ ", "lor": " ∨ ", "vee": " ∨ ",
	"in": " ∈ ", "notin": " ∉ ", "ni": " ∋ ", "subset": " ⊂ ", "subseteq": " ⊆ ",
	"supset": " ⊃ ", "supseteq": " ⊇ ", "cup": " ∪ ", "cap": " ∩ ",
	"bigcup": "⋃", "bigcap": "⋂", "emptyset": "∅", "varnothing": "∅",
	"to": " → ", "rightarrow": " → ", "leftarrow": " ← ", "leftrightarrow": " ↔ ",
	"Rightarrow": " ⇒ ", "Leftarrow": " ⇐ ", "Leftrightarrow": " ⇔ ",
	"implies": " ⟹ ", "iff": " ⟺ ", "mapsto": " ↦ ", "uparrow": "↑", "downarrow": "↓",
	"cdots": "⋯", "ldots": "…", "dots": "…", "vdots": "⋮", "ddots": "⋱",
	"langle": "⟨", "rangle": "⟩", "lfloor": "⌊", "rfloor": "⌋", "lceil": "⌈", "rceil": "⌉",
	"mid": " ∣ ", "parallel": " ∥ ", "perp": " ⊥ ", "angle": "∠", "triangle": "△", "degree": "°",
	"therefore": "∴", "because": "∵", "oplus": " ⊕ ", "otimes": " ⊗ ",
	"sin": "sin", "cos": "cos", "tan": "tan", "cot": "cot", "sec": "sec", "csc": "csc",
	"arcsin": "arcsin", "arccos": "arccos", "arctan": "arctan",
	"sinh": "sinh", "cosh": "cosh", "tanh": "tanh",
	"log": "log", "ln": "ln", "exp": "exp", "lim": "lim", "sup": "sup", "inf": "inf",
	"max": "max", "min": "min", "arg": "arg", "det": "det", "dim": "dim", "ker": "ker", "gcd": "gcd",
	"Pr": "Pr", "mod": " mod ", "bmod": " mod ", "pmod": " mod ",
}
