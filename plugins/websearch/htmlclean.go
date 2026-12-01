package websearch

import (
	"html"
	"net/url"
	"regexp"
	"strings"
)

var (
	reComment    = regexp.MustCompile(`(?is)<!--.*?-->`)
	reMainTag    = regexp.MustCompile(`(?is)<main\b[^>]*>(.*?)</main>`)
	reArticleTag = regexp.MustCompile(`(?is)<article\b[^>]*>(.*?)</article>`)
	reBodyBlock  = regexp.MustCompile(`(?is)<body\b[^>]*>(.*?)</body>`)
	reTitleTag   = regexp.MustCompile(`(?is)<title\b[^>]*>(.*?)</title>`)
	reHeadingTag = regexp.MustCompile(`(?is)<h([1-6])\b[^>]*>(.*?)</h[1-6]>`)
	rePreTag     = regexp.MustCompile(`(?is)<pre\b[^>]*>(.*?)</pre>`)
	reAnchorTag  = regexp.MustCompile(`(?is)<a\b[^>]*href\s*=\s*["']([^"']+)["'][^>]*>(.*?)</a>`)
	reListItem   = regexp.MustCompile(`(?is)<li\b[^>]*>`)
	reBlockBreak = regexp.MustCompile(`(?is)</?(p|div|section|blockquote|tr|table|ul|ol|dl|dt|dd|hr|br)\b[^>]*/?>`)
	reAnyTag     = regexp.MustCompile(`(?s)<[^>]+>`)
	reMultiSpace = regexp.MustCompile(`[ \t\x{00a0}]+`)
	reMultiNL    = regexp.MustCompile(`\n{3,}`)

	dropBlockPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script>`),
		regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style>`),
		regexp.MustCompile(`(?is)<noscript\b[^>]*>.*?</noscript>`),
		regexp.MustCompile(`(?is)<svg\b[^>]*>.*?</svg>`),
		regexp.MustCompile(`(?is)<canvas\b[^>]*>.*?</canvas>`),
		regexp.MustCompile(`(?is)<iframe\b[^>]*>.*?</iframe>`),
		regexp.MustCompile(`(?is)<nav\b[^>]*>.*?</nav>`),
		regexp.MustCompile(`(?is)<footer\b[^>]*>.*?</footer>`),
		regexp.MustCompile(`(?is)<header\b[^>]*>.*?</header>`),
		regexp.MustCompile(`(?is)<aside\b[^>]*>.*?</aside>`),
		regexp.MustCompile(`(?is)<form\b[^>]*>.*?</form>`),
	}

	// DuckDuckGo HTML 解析正则
	reDDGLink    = regexp.MustCompile(`(?is)<a\b[^>]*class="[^"]*\bresult__a\b[^"]*"[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	reDDGSnippet = regexp.MustCompile(`(?is)<(?:a|div|span)\b[^>]*class="[^"]*\bresult__snippet\b[^"]*"[^>]*>(.*?)</(?:a|div|span)>`)
)

func extractHTMLTitle(raw string) string {
	m := reTitleTag.FindStringSubmatch(raw)
	if len(m) < 2 {
		return ""
	}
	return normalizeInlineText(m[1])
}

func normalizeInlineText(fragment string) string {
	s := reAnyTag.ReplaceAllString(fragment, " ")
	s = html.UnescapeString(s)
	s = reMultiSpace.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// cleanHTMLToText 从原始 HTML 提取主体内容并转为精简可读的 Markdown/纯文本
func cleanHTMLToText(rawHTML string, maxChars int) (title string, body string) {
	title = extractHTMLTitle(rawHTML)

	doc := reComment.ReplaceAllString(rawHTML, "")
	for _, pat := range dropBlockPatterns {
		doc = pat.ReplaceAllString(doc, "\n")
	}

	// 优先提取 <main>/<article> 主体，若太短则回退到 <body>
	selected := ""
	for _, re := range []*regexp.Regexp{reMainTag, reArticleTag} {
		if m := re.FindStringSubmatch(doc); len(m) >= 2 {
			candidate := strings.TrimSpace(reAnyTag.ReplaceAllString(m[1], ""))
			if len(candidate) >= 180 {
				selected = m[1]
				break
			}
		}
	}
	if selected == "" {
		if m := reBodyBlock.FindStringSubmatch(doc); len(m) >= 2 {
			selected = m[1]
		} else {
			selected = doc
		}
	}

	// 1. 保留代码块
	var codeBlocks []string
	selected = rePreTag.ReplaceAllStringFunc(selected, func(block string) string {
		m := rePreTag.FindStringSubmatch(block)
		if len(m) < 2 {
			return block
		}
		code := html.UnescapeString(reAnyTag.ReplaceAllString(m[1], ""))
		code = strings.Trim(code, "\r\n")
		if code == "" {
			return "\n"
		}
		idx := len(codeBlocks)
		codeBlocks = append(codeBlocks, "\n```\n"+code+"\n```\n")
		return "\n__GP_CODE_BLOCK_" + string(rune('A'+idx%26)) + "_" + itoa(idx) + "__\n"
	})

	// 2. 转换标题
	selected = reHeadingTag.ReplaceAllStringFunc(selected, func(block string) string {
		m := reHeadingTag.FindStringSubmatch(block)
		if len(m) < 3 {
			return block
		}
		level := 2
		if len(m[1]) == 1 && m[1][0] >= '1' && m[1][0] <= '6' {
			level = int(m[1][0] - '0')
		}
		text := normalizeInlineText(m[2])
		if text == "" {
			return "\n"
		}
		return "\n\n" + strings.Repeat("#", level) + " " + text + "\n"
	})

	// 3. 转换超链接（仅保留 http/https 链接，过滤 anchor/javascript）
	selected = reAnchorTag.ReplaceAllStringFunc(selected, func(block string) string {
		m := reAnchorTag.FindStringSubmatch(block)
		if len(m) < 3 {
			return block
		}
		href := strings.TrimSpace(html.UnescapeString(m[1]))
		label := normalizeInlineText(m[2])
		if label == "" {
			return ""
		}
		if strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") {
			if label == href {
				return href
			}
			return "[" + label + "](" + href + ")"
		}
		return label
	})

	// 4. 列表与块级换行
	selected = reListItem.ReplaceAllString(selected, "\n- ")
	selected = reBlockBreak.ReplaceAllString(selected, "\n")
	selected = reAnyTag.ReplaceAllString(selected, " ")
	selected = html.UnescapeString(selected)
	selected = strings.ReplaceAll(selected, "\r\n", "\n")

	// 逐行规整空白（在还原代码块之前做，保护代码缩进）
	lines := strings.Split(selected, "\n")
	cleaned := make([]string, 0, len(lines))
	for _, l := range lines {
		norm := strings.TrimSpace(reMultiSpace.ReplaceAllString(l, " "))
		if norm == "" {
			if len(cleaned) > 0 && cleaned[len(cleaned)-1] != "" {
				cleaned = append(cleaned, "")
			}
			continue
		}
		cleaned = append(cleaned, norm)
	}
	body = strings.TrimSpace(strings.Join(cleaned, "\n"))

	for idx, cb := range codeBlocks {
		placeholder := "__GP_CODE_BLOCK_" + string(rune('A'+idx%26)) + "_" + itoa(idx) + "__"
		body = strings.ReplaceAll(body, placeholder, cb)
	}
	body = strings.TrimSpace(reMultiNL.ReplaceAllString(body, "\n\n"))

	if maxChars > 0 {
		body = truncateRunes(body, maxChars)
	}
	return title, body
}

// parseDuckDuckGoHTML 解析 DuckDuckGo HTML 版搜索结果并解码 uddg 真实跳转 URL
func parseDuckDuckGoHTML(rawHTML string, limit int) []SearchResult {
	if limit <= 0 {
		limit = 5
	}
	matches := reDDGLink.FindAllStringSubmatchIndex(rawHTML, -1)
	if len(matches) == 0 {
		return nil
	}
	results := make([]SearchResult, 0, min(limit, len(matches)))
	seenURL := make(map[string]bool)

	for i, loc := range matches {
		if len(results) >= limit {
			break
		}
		rawHref := html.UnescapeString(rawHTML[loc[2]:loc[3]])
		targetURL := decodeDuckDuckGoURL(rawHref)
		if targetURL == "" || seenURL[targetURL] {
			continue
		}
		title := normalizeInlineText(rawHTML[loc[4]:loc[5]])
		if title == "" {
			continue
		}

		// 在当前链接与下一条结果链接之间寻找 snippet
		searchStart := loc[1]
		searchEnd := len(rawHTML)
		if i+1 < len(matches) {
			searchEnd = matches[i+1][0]
		}
		if searchEnd-searchStart > 4096 {
			searchEnd = searchStart + 4096
		}
		snippet := ""
		if sm := reDDGSnippet.FindStringSubmatch(rawHTML[searchStart:searchEnd]); len(sm) >= 2 {
			snippet = normalizeInlineText(sm[1])
		}

		seenURL[targetURL] = true
		results = append(results, SearchResult{
			Title:   title,
			URL:     targetURL,
			Snippet: snippet,
		})
	}
	return results
}

func decodeDuckDuckGoURL(rawHref string) string {
	rawHref = strings.TrimSpace(rawHref)
	if rawHref == "" {
		return ""
	}
	if strings.HasPrefix(rawHref, "//") {
		rawHref = "https:" + rawHref
	} else if strings.HasPrefix(rawHref, "/") {
		rawHref = "https://duckduckgo.com" + rawHref
	}
	u, err := url.Parse(rawHref)
	if err != nil {
		return ""
	}
	if uddg := u.Query().Get("uddg"); uddg != "" {
		if decoded, uErr := url.QueryUnescape(uddg); uErr == nil && (strings.HasPrefix(decoded, "http://") || strings.HasPrefix(decoded, "https://")) {
			return decoded
		}
		if strings.HasPrefix(uddg, "http://") || strings.HasPrefix(uddg, "https://") {
			return uddg
		}
	}
	if u.Scheme == "http" || u.Scheme == "https" {
		// 过滤 DuckDuckGo 内部广告/跳转页
		if strings.Contains(strings.ToLower(u.Host), "duckduckgo.com") && strings.HasPrefix(u.Path, "/y.js") {
			return ""
		}
		return u.String()
	}
	return ""
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "\n\n... [truncated]"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := false
	if n < 0 {
		neg = true
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
