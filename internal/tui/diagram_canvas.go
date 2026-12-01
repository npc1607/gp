package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type diagramRole uint8

const (
	roleNone diagramRole = iota
	roleText
	roleAccent
	roleOperator
	roleKeyword
	roleSuccess
	roleWarning
	roleError
	roleMuted
	roleBorder
	roleDim
)

const (
	maskUp    uint8 = 1 << 0
	maskRight uint8 = 1 << 1
	maskDown  uint8 = 1 << 2
	maskLeft  uint8 = 1 << 3
)

type diagramCell struct {
	ch       rune
	wideCont bool
	lineMask uint8
	role     diagramRole
	bold     bool
}

// diagramCanvas 是支持 4-bit 框线自动融合与 CJK 双宽对齐的二维字符画布
type diagramCanvas struct {
	width  int
	height int
	cells  [][]diagramCell
}

func newDiagramCanvas(width, height int) *diagramCanvas {
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	cells := make([][]diagramCell, height)
	for y := 0; y < height; y++ {
		cells[y] = make([]diagramCell, width)
	}
	return &diagramCanvas{width: width, height: height, cells: cells}
}

func (c *diagramCanvas) inBounds(x, y int) bool {
	return x >= 0 && x < c.width && y >= 0 && y < c.height
}

func (c *diagramCanvas) clearWideAt(x, y int) {
	if !c.inBounds(x, y) {
		return
	}
	cell := c.cells[y][x]
	if cell.wideCont {
		c.cells[y][x] = diagramCell{}
		if x-1 >= 0 && !c.cells[y][x-1].wideCont {
			c.cells[y][x-1] = diagramCell{}
		}
		return
	}
	if cell.ch != 0 && ansi.StringWidth(string(cell.ch)) == 2 && x+1 < c.width && c.cells[y][x+1].wideCont {
		c.cells[y][x+1] = diagramCell{}
	}
}

func (c *diagramCanvas) setRune(x, y int, r rune, role diagramRole, bold bool) {
	if !c.inBounds(x, y) {
		return
	}
	rw := ansi.StringWidth(string(r))
	if rw <= 0 {
		return
	}
	c.clearWideAt(x, y)
	if rw == 2 {
		if x+1 >= c.width {
			return
		}
		c.clearWideAt(x+1, y)
		c.cells[y][x] = diagramCell{ch: r, role: role, bold: bold}
		c.cells[y][x+1] = diagramCell{wideCont: true, role: role, bold: bold}
		return
	}
	c.cells[y][x] = diagramCell{ch: r, role: role, bold: bold}
}

func (c *diagramCanvas) addMask(x, y int, mask uint8, role diagramRole) {
	if !c.inBounds(x, y) {
		return
	}
	c.clearWideAt(x, y)
	cell := c.cells[y][x]
	cell.lineMask |= mask
	cell.ch = maskToBoxRune(cell.lineMask)
	cell.role = role
	cell.bold = false
	cell.wideCont = false
	c.cells[y][x] = cell
}

func maskToBoxRune(mask uint8) rune {
	switch mask {
	case maskUp, maskDown, maskUp | maskDown:
		return '│'
	case maskLeft, maskRight, maskLeft | maskRight:
		return '─'
	case maskDown | maskRight:
		return '┌'
	case maskDown | maskLeft:
		return '┐'
	case maskUp | maskRight:
		return '└'
	case maskUp | maskLeft:
		return '┘'
	case maskUp | maskRight | maskDown:
		return '├'
	case maskUp | maskDown | maskLeft:
		return '┤'
	case maskRight | maskDown | maskLeft:
		return '┬'
	case maskUp | maskRight | maskLeft:
		return '┴'
	case maskUp | maskRight | maskDown | maskLeft:
		return '┼'
	default:
		return '─'
	}
}

func (c *diagramCanvas) drawHLine(x1, x2, y int, role diagramRole) {
	if x1 > x2 {
		x1, x2 = x2, x1
	}
	if x1 == x2 {
		c.addMask(x1, y, maskLeft|maskRight, role)
		return
	}
	c.addMask(x1, y, maskRight, role)
	for x := x1 + 1; x < x2; x++ {
		c.addMask(x, y, maskLeft|maskRight, role)
	}
	c.addMask(x2, y, maskLeft, role)
}

func (c *diagramCanvas) drawVLine(x, y1, y2 int, role diagramRole) {
	if y1 > y2 {
		y1, y2 = y2, y1
	}
	if y1 == y2 {
		c.addMask(x, y1, maskUp|maskDown, role)
		return
	}
	c.addMask(x, y1, maskDown, role)
	for y := y1 + 1; y < y2; y++ {
		c.addMask(x, y, maskUp|maskDown, role)
	}
	c.addMask(x, y2, maskUp, role)
}

func (c *diagramCanvas) drawDashedHLine(x1, x2, y int, role diagramRole) {
	if x1 > x2 {
		x1, x2 = x2, x1
	}
	for x := x1; x <= x2; x++ {
		if c.inBounds(x, y) && c.cells[y][x].lineMask != 0 {
			continue
		}
		c.setRune(x, y, '┄', role, false)
	}
}

func (c *diagramCanvas) drawDashedVLine(x, y1, y2 int, role diagramRole) {
	if y1 > y2 {
		y1, y2 = y2, y1
	}
	for y := y1; y <= y2; y++ {
		if c.inBounds(x, y) && c.cells[y][x].lineMask != 0 {
			continue
		}
		c.setRune(x, y, '┆', role, false)
	}
}

func (c *diagramCanvas) isCellEmpty(x, y int) bool {
	if !c.inBounds(x, y) {
		return false
	}
	cell := c.cells[y][x]
	return cell.ch == 0 && !cell.wideCont && cell.lineMask == 0
}

func (c *diagramCanvas) setRuneIfEmpty(x, y int, r rune, role diagramRole, bold bool) {
	if !c.isCellEmpty(x, y) {
		return
	}
	rw := ansi.StringWidth(string(r))
	if rw == 2 && !c.isCellEmpty(x+1, y) {
		return
	}
	c.setRune(x, y, r, role, bold)
}

func (c *diagramCanvas) drawDashedHLineIfEmpty(x1, x2, y int, role diagramRole) {
	if x1 > x2 {
		x1, x2 = x2, x1
	}
	for x := x1; x <= x2; x++ {
		c.setRuneIfEmpty(x, y, '┄', role, false)
	}
}

func (c *diagramCanvas) drawDashedVLineIfEmpty(x, y1, y2 int, role diagramRole) {
	if y1 > y2 {
		y1, y2 = y2, y1
	}
	for y := y1; y <= y2; y++ {
		c.setRuneIfEmpty(x, y, '┆', role, false)
	}
}

func (c *diagramCanvas) drawTextIfEmpty(x, y int, text string, role diagramRole, bold bool) {
	cx := x
	for _, r := range text {
		rw := ansi.StringWidth(string(r))
		if rw <= 0 {
			continue
		}
		if cx+rw > c.width {
			break
		}
		if cx >= 0 {
			c.setRuneIfEmpty(cx, y, r, role, bold)
		}
		cx += rw
	}
}

func (c *diagramCanvas) drawText(x, y int, text string, role diagramRole, bold bool) {
	cx := x
	for _, r := range text {
		rw := ansi.StringWidth(string(r))
		if rw <= 0 {
			continue
		}
		if cx+rw > c.width {
			break
		}
		if cx >= 0 {
			c.setRune(cx, y, r, role, bold)
		}
		cx += rw
	}
}

func (c *diagramCanvas) drawCenteredText(x1, x2, y int, text string, role diagramRole, bold bool) {
	avail := x2 - x1 + 1
	if avail <= 0 {
		return
	}
	clipped := ClipToWidth(text, avail, "…")
	tw := VisibleWidth(clipped)
	startX := x1 + max((avail-tw)/2, 0)
	c.drawText(startX, y, clipped, role, bold)
}

func (c *diagramCanvas) drawBox(x, y, w, h int, lines []string, rounded bool, borderRole, textRole diagramRole, bold bool) {
	if w < 2 || h < 2 {
		return
	}
	x2 := x + w - 1
	y2 := y + h - 1
	c.drawHLine(x, x2, y, borderRole)
	c.drawHLine(x, x2, y2, borderRole)
	c.drawVLine(x, y, y2, borderRole)
	c.drawVLine(x2, y, y2, borderRole)
	if rounded {
		c.setRune(x, y, '╭', borderRole, false)
		c.setRune(x2, y, '╮', borderRole, false)
		c.setRune(x, y2, '╰', borderRole, false)
		c.setRune(x2, y2, '╯', borderRole, false)
	}
	innerW := max(w-2, 0)
	for i := 0; i < len(lines) && i < h-2; i++ {
		c.drawCenteredText(x+1, x+innerW, y+1+i, lines[i], textRole, bold)
	}
}

func (c *diagramCanvas) renderLines(maxWidth int, t Theme) []string {
	out := make([]string, 0, c.height)
	for y := 0; y < c.height; y++ {
		row := c.cells[y]
		lastNonEmpty := -1
		for x := len(row) - 1; x >= 0; x-- {
			if row[x].wideCont || (row[x].ch != 0 && row[x].ch != ' ') {
				lastNonEmpty = x
				break
			}
		}
		if lastNonEmpty < 0 {
			out = append(out, "")
			continue
		}

		var sb strings.Builder
		var run strings.Builder
		curRole := row[0].role
		curBold := row[0].bold

		flushRun := func() {
			if run.Len() == 0 {
				return
			}
			seg := run.String()
			run.Reset()
			if curRole == roleNone {
				sb.WriteString(seg)
				return
			}
			col := roleColor(curRole, t)
			if curBold {
				sb.WriteString(t.BoldFg(col, seg))
			} else {
				sb.WriteString(t.Fg(col, seg))
			}
		}

		for x := 0; x <= lastNonEmpty; x++ {
			cell := row[x]
			if cell.wideCont {
				continue
			}
			ch := cell.ch
			role := cell.role
			bold := cell.bold
			if ch == 0 {
				ch = ' '
				role = roleNone
				bold = false
			}
			if role != curRole || bold != curBold {
				flushRun()
				curRole = role
				curBold = bold
			}
			run.WriteRune(ch)
		}
		flushRun()

		rendered := sb.String()
		if maxWidth > 0 && VisibleWidth(rendered) > maxWidth {
			rendered = ClipToWidth(rendered, maxWidth, "…")
		}
		out = append(out, rendered)
	}
	// 去除末尾纯空行
	for len(out) > 0 && strings.TrimSpace(ansi.Strip(out[len(out)-1])) == "" {
		out = out[:len(out)-1]
	}
	return out
}

func roleColor(r diagramRole, t Theme) lipgloss.Color {
	switch r {
	case roleAccent:
		return t.Accent
	case roleOperator:
		return t.SyntaxOperator
	case roleKeyword:
		return t.SyntaxKeyword
	case roleSuccess:
		return t.Success
	case roleWarning:
		return t.Warning
	case roleError:
		return t.Error
	case roleMuted:
		return t.Muted
	case roleBorder:
		return t.BorderMuted
	case roleDim:
		return t.Dim
	default:
		return t.Text
	}
}
