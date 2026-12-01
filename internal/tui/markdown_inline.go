package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// renderInlineMarkdown 单遍词法扫描渲染行内 Markdown：
// 支持反斜杠转义、多反引号行内代码、链接/图片、[***加粗斜体*** / **加粗** / *斜体*]、~~删除线~~、以及代码块外的 Hex 色块。
func renderInlineMarkdown(line string, t Theme, cfg UIConfig) string {
	if line == "" {
		return ""
	}
	var out strings.Builder
	var plainBuf strings.Builder

	flushPlain := func() {
		if plainBuf.Len() == 0 {
			return
		}
		seg := plainBuf.String()
		plainBuf.Reset()
		if cfg.HexSwatches {
			seg = RenderHexSwatches(seg)
		}
		out.WriteString(t.Fg(t.Text, seg))
	}

	n := len(line)
	i := 0
	for i < n {
		ch := line[i]

		// 0. 行内 LaTeX 公式：\(...\)（必须在 ASCII 标点转义之前匹配，避免 \( 被当成普通转义）
		if ch == '\\' && i+1 < n && line[i+1] == '(' {
			if end := findClosingInlineMathParen(line, i+2); end >= 0 {
				flushPlain()
				rendered := renderInlineMath(line[i+2 : end])
				out.WriteString(t.Fg(t.SyntaxOperator, rendered))
				i = end + 2
				continue
			}
		}

		// 1. 反斜杠转义 ASCII 标点
		if ch == '\\' && i+1 < n && isASCIIPunct(line[i+1]) {
			plainBuf.WriteByte(line[i+1])
			i += 2
			continue
		}

		// 2. 多反引号行内代码（保护内部不被 hexSwatch 或星号误解析）
		if ch == '`' {
			ticks := countRun(line, i, '`')
			if end := findClosingTicks(line, i+ticks, ticks); end >= 0 {
				flushPlain()
				inner := strings.TrimSpace(line[i+ticks : end])
				out.WriteString(t.Fg(t.SyntaxKeyword, "`"+inner+"`"))
				i = end + ticks
				continue
			}
		}

		// 2.5 行内 LaTeX 公式：$...$（避开 $$ 块级公式、货币写法如 $5-$10 和空格边界）
		if ch == '$' {
			if end := findClosingDollarMath(line, i); end >= 0 {
				flushPlain()
				rendered := renderInlineMath(line[i+1 : end])
				out.WriteString(t.Fg(t.SyntaxOperator, rendered))
				i = end + 1
				continue
			}
		}

		// 3. 图片 ![alt](url) 与超链接 [text](url)
		if ch == '!' && i+1 < n && line[i+1] == '[' {
			if label, href, nextIdx, ok := parseMarkdownLink(line, i+1); ok {
				flushPlain()
				disp := label
				if disp == "" {
					disp = href
				}
				out.WriteString(t.Fg(t.Muted, "[img: "+disp+"]"))
				if href != "" && href != disp {
					out.WriteString(" " + t.Fg(t.Dim, "("+href+")"))
				}
				i = nextIdx
				continue
			}
		}
		if ch == '[' {
			if label, href, nextIdx, ok := parseMarkdownLink(line, i); ok {
				flushPlain()
				styledLabel := lipgloss.NewStyle().Foreground(t.Accent).Underline(true).Render(label)
				out.WriteString(styledLabel)
				if href != "" && !strings.EqualFold(strings.TrimSpace(label), strings.TrimSpace(href)) {
					out.WriteString(" " + t.Fg(t.Dim, "("+href+")"))
				}
				i = nextIdx
				continue
			}
		}

		// 4. 删除线 ~~text~~
		if ch == '~' && i+1 < n && line[i+1] == '~' {
			if end := strings.Index(line[i+2:], "~~"); end > 0 {
				flushPlain()
				inner := line[i+2 : i+2+end]
				out.WriteString(lipgloss.NewStyle().Foreground(t.Muted).Strikethrough(true).Render(inner))
				i = i + 2 + end + 2
				continue
			}
		}

		// 5. 加粗与斜体：*** / ** / * / __ / _（其中 _ 仅在词边界生效，避免破坏 snake_case 变量名）
		if ch == '*' || ch == '_' {
			run := countRun(line, i, ch)
			if run >= 1 && run <= 3 && canOpenDelimiter(line, i, ch) {
				if end := findClosingDelimiter(line, i+run, ch, run); end > i+run {
					flushPlain()
					inner := line[i+run : end]
					if cfg.HexSwatches {
						inner = RenderHexSwatches(inner)
					}
					switch run {
					case 3:
						out.WriteString(lipgloss.NewStyle().Foreground(t.Text).Bold(true).Italic(true).Render(inner))
					case 2:
						out.WriteString(t.BoldFg(t.Text, inner))
					default:
						out.WriteString(t.ItalicFg(t.Text, inner))
					}
					i = end + run
					continue
				}
			}
		}

		plainBuf.WriteByte(ch)
		i++
	}
	flushPlain()
	return out.String()
}

func isASCIIPunct(b byte) bool {
	return strings.IndexByte("\\`*_{}[]()#+-.!~|>$", b) >= 0
}

func findClosingInlineMathParen(s string, start int) int {
	for i := start; i+1 < len(s); i++ {
		if s[i] == '\\' {
			if s[i+1] == ')' {
				return i
			}
			i++
		}
	}
	return -1
}

func findClosingDollarMath(s string, openIdx int) int {
	n := len(s)
	if openIdx+1 >= n {
		return -1
	}
	next := s[openIdx+1]
	if next == '$' || next == ' ' || next == '\t' {
		return -1
	}
	for i := openIdx + 1; i < n; i++ {
		if s[i] == '\\' && i+1 < n {
			i++
			continue
		}
		if s[i] == '$' {
			if i == openIdx+1 {
				return -1
			}
			if i+1 < n && s[i+1] == '$' {
				return -1
			}
			prev := s[i-1]
			if prev == ' ' || prev == '\t' {
				return -1
			}
			if i+1 < n && s[i+1] >= '0' && s[i+1] <= '9' {
				return -1
			}
			return i
		}
	}
	return -1
}

func countRun(s string, idx int, ch byte) int {
	j := idx
	for j < len(s) && s[j] == ch {
		j++
	}
	return j - idx
}

func findClosingTicks(s string, start, count int) int {
	i := start
	for i < len(s) {
		if s[i] == '`' {
			r := countRun(s, i, '`')
			if r == count {
				return i
			}
			i += r
			continue
		}
		i++
	}
	return -1
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func canOpenDelimiter(s string, idx int, ch byte) bool {
	if idx+1 >= len(s) {
		return false
	}
	next := s[idx+1]
	if next == ' ' || next == '\t' {
		return false
	}
	if ch == '_' && idx > 0 && isWordByte(s[idx-1]) {
		return false
	}
	return true
}

func findClosingDelimiter(s string, start int, ch byte, count int) int {
	i := start
	for i < len(s) {
		if s[i] == '\\' && i+1 < len(s) {
			i += 2
			continue
		}
		if s[i] == '`' {
			ticks := countRun(s, i, '`')
			if end := findClosingTicks(s, i+ticks, ticks); end >= 0 {
				i = end + ticks
				continue
			}
		}
		if s[i] == ch {
			r := countRun(s, i, ch)
			if r >= count {
				prev := s[i-1]
				if prev != ' ' && prev != '\t' {
					if ch == '_' && i+count < len(s) && isWordByte(s[i+count]) {
						i += r
						continue
					}
					return i
				}
			}
			i += r
			continue
		}
		i++
	}
	return -1
}

func parseMarkdownLink(s string, openBracket int) (label, href string, nextIdx int, ok bool) {
	if openBracket >= len(s) || s[openBracket] != '[' {
		return "", "", 0, false
	}
	depth := 0
	closeBracket := -1
	for i := openBracket; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if s[i] == '[' {
			depth++
		} else if s[i] == ']' {
			depth--
			if depth == 0 {
				closeBracket = i
				break
			}
		}
	}
	if closeBracket < 0 || closeBracket+1 >= len(s) || s[closeBracket+1] != '(' {
		return "", "", 0, false
	}
	parenDepth := 0
	closeParen := -1
	for i := closeBracket + 1; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if s[i] == '(' {
			parenDepth++
		} else if s[i] == ')' {
			parenDepth--
			if parenDepth == 0 {
				closeParen = i
				break
			}
		}
	}
	if closeParen < 0 {
		return "", "", 0, false
	}
	label = strings.TrimSpace(s[openBracket+1 : closeBracket])
	href = strings.TrimSpace(s[closeBracket+2 : closeParen])
	if titleIdx := strings.IndexAny(href, " \t"); titleIdx > 0 {
		href = href[:titleIdx]
	}
	return label, href, closeParen + 1, true
}

// wrapStyledLine 按词边界与宽字符安全软折行（绝不产生尾部空格填充，超长连续串自动断行不溢出容器）
func wrapStyledLine(line string, width int) []string {
	if width <= 1 || VisibleWidth(line) <= width {
		return []string{line}
	}
	wrapped := ansi.Wordwrap(line, width, " /")
	rawLines := strings.Split(wrapped, "\n")
	var out []string
	for _, rl := range rawLines {
		if VisibleWidth(rl) <= width {
			out = append(out, rl)
			continue
		}
		hard := ansi.Wrap(rl, width, "")
		out = append(out, strings.Split(hard, "\n")...)
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}
