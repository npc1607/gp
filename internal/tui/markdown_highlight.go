package tui

import (
	"strings"
	"unicode/utf8"
)

type langHighlightProfile struct {
	lineComment string
	keywords    map[string]bool
	builtins    map[string]bool
}

var (
	kwGo = setOf("break", "case", "chan", "const", "continue", "default", "defer", "else", "fallthrough", "for", "func", "go", "goto", "if", "import", "interface", "map", "package", "range", "return", "select", "struct", "switch", "type", "var")
	biGo = setOf("any", "append", "bool", "byte", "cap", "close", "complex", "copy", "delete", "error", "false", "float32", "float64", "int", "int64", "len", "make", "new", "nil", "panic", "print", "println", "recover", "rune", "string", "true", "uint", "uint64")

	kwJS = setOf("async", "await", "break", "case", "catch", "class", "const", "continue", "debugger", "default", "delete", "do", "else", "enum", "export", "extends", "finally", "for", "from", "function", "if", "implements", "import", "in", "instanceof", "interface", "let", "new", "of", "private", "protected", "public", "readonly", "return", "static", "switch", "throw", "try", "type", "typeof", "var", "void", "while", "yield")
	biJS = setOf("Array", "Boolean", "Error", "JSON", "Map", "Math", "Number", "Object", "Promise", "Set", "String", "console", "false", "null", "true", "undefined")

	kwPy = setOf("and", "as", "assert", "async", "await", "break", "class", "continue", "def", "del", "elif", "else", "except", "finally", "for", "from", "global", "if", "import", "in", "is", "lambda", "nonlocal", "not", "or", "pass", "raise", "return", "try", "while", "with", "yield")
	biPy = setOf("False", "None", "True", "bool", "dict", "enumerate", "float", "int", "len", "list", "print", "range", "set", "str", "tuple")

	kwRust = setOf("as", "async", "await", "break", "const", "continue", "crate", "dyn", "else", "enum", "extern", "fn", "for", "if", "impl", "in", "let", "loop", "match", "mod", "move", "mut", "pub", "ref", "return", "self", "Self", "static", "struct", "super", "trait", "type", "unsafe", "use", "where", "while")
	biRust = setOf("Err", "None", "Ok", "Option", "Result", "Some", "String", "Vec", "bool", "false", "i32", "i64", "str", "true", "u32", "u64", "usize")

	kwSQL = setOf("SELECT", "FROM", "WHERE", "JOIN", "LEFT", "RIGHT", "INNER", "OUTER", "ON", "AS", "AND", "OR", "NOT", "IN", "IS", "NULL", "GROUP", "BY", "ORDER", "LIMIT", "OFFSET", "INSERT", "INTO", "VALUES", "UPDATE", "SET", "DELETE", "CREATE", "TABLE", "ALTER", "DROP", "INDEX", "HAVING", "DISTINCT", "UNION", "CASE", "WHEN", "THEN", "ELSE", "END", "select", "from", "where", "join", "left", "right", "inner", "on", "as", "and", "or", "not", "in", "is", "null", "group", "by", "order", "limit", "insert", "into", "values", "update", "set", "delete", "create", "table")
	biSQL = setOf("COUNT", "SUM", "AVG", "MIN", "MAX", "COALESCE", "COUNT(*)", "true", "false", "count", "sum", "avg", "min", "max")

	kwData = setOf("true", "false", "null", "none", "yes", "no")
)

var langProfiles = map[string]langHighlightProfile{
	"go":         {lineComment: "//", keywords: kwGo, builtins: biGo},
	"golang":     {lineComment: "//", keywords: kwGo, builtins: biGo},
	"js":         {lineComment: "//", keywords: kwJS, builtins: biJS},
	"javascript": {lineComment: "//", keywords: kwJS, builtins: biJS},
	"ts":         {lineComment: "//", keywords: kwJS, builtins: biJS},
	"typescript": {lineComment: "//", keywords: kwJS, builtins: biJS},
	"tsx":        {lineComment: "//", keywords: kwJS, builtins: biJS},
	"jsx":        {lineComment: "//", keywords: kwJS, builtins: biJS},
	"rust":       {lineComment: "//", keywords: kwRust, builtins: biRust},
	"rs":         {lineComment: "//", keywords: kwRust, builtins: biRust},
	"c":          {lineComment: "//", keywords: kwRust, builtins: biGo},
	"cpp":        {lineComment: "//", keywords: kwRust, builtins: biGo},
	"java":       {lineComment: "//", keywords: kwJS, builtins: biJS},
	"py":         {lineComment: "#", keywords: kwPy, builtins: biPy},
	"python":     {lineComment: "#", keywords: kwPy, builtins: biPy},
	"sql":        {lineComment: "--", keywords: kwSQL, builtins: biSQL},
	"yaml":       {lineComment: "#", keywords: kwData},
	"yml":        {lineComment: "#", keywords: kwData},
	"toml":       {lineComment: "#", keywords: kwData},
	"json":       {lineComment: "//", keywords: kwData},
	"jsonc":      {lineComment: "//", keywords: kwData},
}

func setOf(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}

// HighlightCodeLine 使用 Theme.Syntax* 对常见编程语言与配置格式做轻量词法高亮
func HighlightCodeLine(line, lang string, t Theme) string {
	l := strings.ToLower(strings.TrimSpace(lang))
	switch l {
	case "bash", "sh", "zsh", "shell":
		return HighlightBashCommand(line, t)
	}
	prof, ok := langProfiles[l]
	if !ok {
		return t.Fg(t.Text, line)
	}

	var out strings.Builder
	n := len(line)
	i := 0
	for i < n {
		// 行注释
		if prof.lineComment != "" && strings.HasPrefix(line[i:], prof.lineComment) {
			out.WriteString(t.Fg(t.SyntaxComment, line[i:]))
			break
		}

		ch := line[i]

		// 字符串字面量 ("..." / '...' / `...`)
		if ch == '"' || ch == '\'' || ch == '`' {
			quote := ch
			j := i + 1
			for j < n {
				if line[j] == '\\' && quote != '`' && j+1 < n {
					j += 2
					continue
				}
				if line[j] == quote {
					j++
					break
				}
				j++
			}
			tok := line[i:j]
			// JSON/YAML key 检测："key":
			if (l == "json" || l == "jsonc") && j < n && strings.HasPrefix(strings.TrimLeft(line[j:], " "), ":") {
				out.WriteString(t.Fg(t.SyntaxVariable, tok))
			} else {
				out.WriteString(t.Fg(t.SyntaxString, tok))
			}
			i = j
			continue
		}

		// 数字
		if isDigitByte(ch) && (i == 0 || !isIdentCont(line[i-1])) {
			j := i + 1
			for j < n && (isDigitByte(line[j]) || line[j] == '.' || line[j] == '_' || line[j] == 'x' || line[j] == 'X' || (line[j] >= 'a' && line[j] <= 'f') || (line[j] >= 'A' && line[j] <= 'F')) {
				j++
			}
			out.WriteString(t.Fg(t.SyntaxNumber, line[i:j]))
			i = j
			continue
		}

		// 标识符 / 关键字 / 函数调用 / YAML key
		if isIdentStart(ch) {
			j := i + 1
			for j < n && isIdentCont(line[j]) {
				j++
			}
			tok := line[i:j]
			switch {
			case (l == "yaml" || l == "yml" || l == "toml") && j < n && (line[j] == ':' || strings.HasPrefix(strings.TrimLeft(line[j:], " "), "=")):
				out.WriteString(t.Fg(t.SyntaxVariable, tok))
			case prof.keywords[tok]:
				out.WriteString(t.Fg(t.SyntaxKeyword, tok))
			case prof.builtins[tok]:
				out.WriteString(t.Fg(t.SyntaxNumber, tok))
			case j < n && line[j] == '(':
				out.WriteString(t.Fg(t.SyntaxFunction, tok))
			default:
				out.WriteString(t.Fg(t.Text, tok))
			}
			i = j
			continue
		}

		// 操作符
		if strings.IndexByte("+-*/%=!<>&|^~.:", ch) >= 0 {
			j := i + 1
			for j < n && strings.IndexByte("=<>+-&|:", line[j]) >= 0 && j-i < 3 {
				j++
			}
			out.WriteString(t.Fg(t.SyntaxOperator, line[i:j]))
			i = j
			continue
		}

		// 其他字符（空白、括号、UTF-8 多字节等）原样写入，使用 DecodeRuneInString 防止截断/非法 UTF-8 切片越界
		if ch < 0x80 {
			out.WriteString(t.Fg(t.Text, line[i:i+1]))
			i++
		} else {
			_, size := utf8.DecodeRuneInString(line[i:])
			if size <= 0 || i+size > n {
				size = 1
			}
			out.WriteString(t.Fg(t.Text, line[i:i+size]))
			i += size
		}
	}
	return out.String()
}

func isDigitByte(b byte) bool {
	return b >= '0' && b <= '9'
}

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isIdentCont(b byte) bool {
	return isIdentStart(b) || isDigitByte(b) || b == '-'
}
