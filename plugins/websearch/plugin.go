package websearch

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"gp/internal/extensions"
)

//go:embed extension.yaml
var embeddedSpecYAML []byte

//go:embed GUIDE.md
var embeddedGuideMD []byte

func init() {
	extensions.RegisterBuiltin(extensions.BuiltinExtension{
		Name:     "web-search",
		SpecYAML: embeddedSpecYAML,
		GuideMD:  embeddedGuideMD,
		AdapterFactory: func(spec *extensions.ExtensionSpec) extensions.Adapter {
			return NewAdapter(spec)
		},
	})
}

const (
	defaultTavilyURL     = "https://api.tavily.com/search"
	defaultBraveURL      = "https://api.search.brave.com/res/v1/web/search"
	defaultSerperURL     = "https://google.serper.dev/search"
	defaultDuckDuckGoURL = "https://html.duckduckgo.com/html/"
	maxHTTPBodyBytes     = 2 * 1024 * 1024
	defaultUserAgent     = "Mozilla/5.0 (compatible; gp-websearch/1.0)"
)

// SearchResult 表示单条标准化搜索结果
type SearchResult struct {
	Title   string
	URL     string
	Snippet string
}

// BackendEndpoints 允许测试覆盖各搜索后端的端点 URL
type BackendEndpoints struct {
	Tavily     string
	Brave      string
	Serper     string
	SearXNG    string
	DuckDuckGo string
}

// Adapter 实现内置 web-search 扩展（多后端联网搜索 + 网页正文清洗）
type Adapter struct {
	spec      *extensions.ExtensionSpec
	client    *http.Client
	endpoints BackendEndpoints
}

// NewAdapter 创建 web-search 适配器实例
func NewAdapter(spec *extensions.ExtensionSpec) *Adapter {
	return &Adapter{
		spec:   spec,
		client: &http.Client{},
		endpoints: BackendEndpoints{
			Tavily:     defaultTavilyURL,
			Brave:      defaultBraveURL,
			Serper:     defaultSerperURL,
			DuckDuckGo: defaultDuckDuckGoURL,
		},
	}
}

func (a *Adapter) Type() string { return "builtin" }

func (a *Adapter) DiscoverActions(_ context.Context) ([]extensions.ActionDef, error) {
	return extensions.BuildActionDefs(a.spec), nil
}

func (a *Adapter) Invoke(ctx context.Context, req extensions.InvokeRequest) (*extensions.InvokeResult, error) {
	start := time.Now()
	timeout := req.Timeout
	if timeout <= 0 && a.spec != nil {
		timeout = a.spec.EffectiveTimeout("")
	}
	if timeout <= 0 {
		timeout = 25 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	switch req.Action {
	case "search":
		return a.invokeSearch(cctx, req, start)
	case "fetch_page":
		return a.invokeFetchPage(cctx, req, start)
	default:
		return errResult(extensions.ErrNotFound, fmt.Sprintf("unknown action %q in web-search", req.Action), start), nil
	}
}

func (a *Adapter) HealthCheck(ctx context.Context) error {
	if searxURL := a.resolveSearXNGURL(); searxURL != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(searxURL, "/")+"/", nil)
		if err != nil {
			return err
		}
		resp, err := a.client.Do(req)
		if err != nil {
			return fmt.Errorf("searxng unreachable: %w", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode >= 500 {
			return fmt.Errorf("searxng HTTP %d", resp.StatusCode)
		}
	}
	return nil
}

func (a *Adapter) Close() error { return nil }

func (a *Adapter) envValue(key string) string {
	if a.spec != nil && a.spec.Adapter.Env != nil {
		if v := strings.TrimSpace(a.spec.Adapter.Env[key]); v != "" {
			return v
		}
	}
	return strings.TrimSpace(os.Getenv(key))
}

func (a *Adapter) resolveSearXNGURL() string {
	if u := strings.TrimSpace(a.endpoints.SearXNG); u != "" {
		return strings.TrimRight(u, "/")
	}
	return strings.TrimRight(a.envValue("SEARXNG_URL"), "/")
}

func (a *Adapter) resolveKeyForBackend(backend string, authToken string) string {
	switch backend {
	case "tavily":
		if k := a.envValue("TAVILY_API_KEY"); k != "" {
			return k
		}
		if strings.HasPrefix(authToken, "tvly-") || a.envValue("BRAVE_API_KEY") == "" && a.envValue("SERPER_API_KEY") == "" {
			return authToken
		}
	case "brave":
		if k := a.envValue("BRAVE_API_KEY"); k != "" {
			return k
		}
		return authToken
	case "serper":
		if k := a.envValue("SERPER_API_KEY"); k != "" {
			return k
		}
		return authToken
	}
	return ""
}

func (a *Adapter) invokeSearch(ctx context.Context, req extensions.InvokeRequest, start time.Time) (*extensions.InvokeResult, error) {
	query := strings.TrimSpace(strArg(req.Args, "query"))
	if query == "" {
		return errResult(extensions.ErrInvalidArgs, "query is required", start), nil
	}
	limit := clampInt(intArg(req.Args, "limit", 5), 1, 10)
	backend := strings.ToLower(strings.TrimSpace(strArg(req.Args, "backend")))
	if backend == "" {
		backend = "auto"
	}
	timeRange := strings.ToLower(strings.TrimSpace(strArg(req.Args, "time_range")))

	if backend != "auto" {
		results, code, err := a.runSingleBackend(ctx, backend, query, limit, timeRange, req.Auth.Token)
		if err != nil {
			return errResult(code, err.Error(), start), nil
		}
		out := formatSearchResults(backend, query, results, nil)
		return &extensions.InvokeResult{Content: out, Duration: time.Since(start), RawBytes: len(out)}, nil
	}

	candidates := a.autoBackendCandidates(req.Auth.Token)
	var fallbackNotes []string
	for _, cand := range candidates {
		results, _, err := a.runSingleBackend(ctx, cand, query, limit, timeRange, req.Auth.Token)
		if err != nil {
			fallbackNotes = append(fallbackNotes, fmt.Sprintf("%s failed (%v)", cand, err))
			continue
		}
		out := formatSearchResults(cand, query, results, fallbackNotes)
		return &extensions.InvokeResult{Content: out, Duration: time.Since(start), RawBytes: len(out)}, nil
	}

	return errResult(extensions.ErrUpstream, "all web search backends failed: "+strings.Join(fallbackNotes, "; "), start), nil
}

func (a *Adapter) autoBackendCandidates(authToken string) []string {
	var cands []string
	if a.envValue("TAVILY_API_KEY") != "" || strings.HasPrefix(authToken, "tvly-") {
		cands = append(cands, "tavily")
	}
	if a.envValue("BRAVE_API_KEY") != "" {
		cands = append(cands, "brave")
	}
	if a.envValue("SERPER_API_KEY") != "" {
		cands = append(cands, "serper")
	}
	if a.resolveSearXNGURL() != "" {
		cands = append(cands, "searxng")
	}
	if len(cands) == 0 && authToken != "" {
		cands = append(cands, "tavily")
	}
	cands = append(cands, "duckduckgo")
	return cands
}

func (a *Adapter) runSingleBackend(ctx context.Context, backend, query string, limit int, timeRange, authToken string) ([]SearchResult, string, error) {
	switch backend {
	case "tavily":
		key := a.resolveKeyForBackend("tavily", authToken)
		if key == "" {
			return nil, extensions.ErrAuthMissing, fmt.Errorf("TAVILY_API_KEY or WEB_SEARCH_API_KEY is not set")
		}
		res, err := a.searchTavily(ctx, key, query, limit, timeRange)
		return res, classifyNetErr(ctx, err), err
	case "brave":
		key := a.resolveKeyForBackend("brave", authToken)
		if key == "" {
			return nil, extensions.ErrAuthMissing, fmt.Errorf("BRAVE_API_KEY is not set")
		}
		res, err := a.searchBrave(ctx, key, query, limit, timeRange)
		return res, classifyNetErr(ctx, err), err
	case "serper":
		key := a.resolveKeyForBackend("serper", authToken)
		if key == "" {
			return nil, extensions.ErrAuthMissing, fmt.Errorf("SERPER_API_KEY is not set")
		}
		res, err := a.searchSerper(ctx, key, query, limit, timeRange)
		return res, classifyNetErr(ctx, err), err
	case "searxng":
		base := a.resolveSearXNGURL()
		if base == "" {
			return nil, extensions.ErrAuthMissing, fmt.Errorf("SEARXNG_URL is not set")
		}
		res, err := a.searchSearXNG(ctx, base, query, limit, timeRange)
		return res, classifyNetErr(ctx, err), err
	case "duckduckgo":
		res, err := a.searchDuckDuckGo(ctx, query, limit)
		return res, classifyNetErr(ctx, err), err
	default:
		return nil, extensions.ErrInvalidArgs, fmt.Errorf("unsupported backend %q", backend)
	}
}

func (a *Adapter) searchTavily(ctx context.Context, apiKey, query string, limit int, timeRange string) ([]SearchResult, error) {
	payload := map[string]any{
		"api_key":      apiKey,
		"query":        query,
		"max_results":  limit,
		"search_depth": "basic",
	}
	if days := timeRangeToDays(timeRange); days > 0 {
		payload["days"] = days
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoints.Tavily, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	body, err := a.doRead(req)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode tavily response: %w", err)
	}
	out := make([]SearchResult, 0, len(parsed.Results))
	for _, r := range parsed.Results {
		out = append(out, SearchResult{Title: strings.TrimSpace(r.Title), URL: strings.TrimSpace(r.URL), Snippet: normalizeSnippet(r.Content)})
	}
	return out, nil
}

func (a *Adapter) searchBrave(ctx context.Context, apiKey, query string, limit int, timeRange string) ([]SearchResult, error) {
	u, err := url.Parse(a.endpoints.Brave)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", query)
	q.Set("count", strconv.Itoa(limit))
	if f := mapTimeRange(timeRange, map[string]string{"day": "pd", "week": "pw", "month": "pm", "year": "py"}); f != "" {
		q.Set("freshness", f)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", apiKey)

	body, err := a.doRead(req)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Web struct {
			Results []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
			} `json:"results"`
		} `json:"web"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode brave response: %w", err)
	}
	out := make([]SearchResult, 0, len(parsed.Web.Results))
	for _, r := range parsed.Web.Results {
		out = append(out, SearchResult{Title: strings.TrimSpace(r.Title), URL: strings.TrimSpace(r.URL), Snippet: normalizeSnippet(r.Description)})
	}
	return out, nil
}

func (a *Adapter) searchSerper(ctx context.Context, apiKey, query string, limit int, timeRange string) ([]SearchResult, error) {
	payload := map[string]any{
		"q":   query,
		"num": limit,
	}
	if tbs := mapTimeRange(timeRange, map[string]string{"day": "qdr:d", "week": "qdr:w", "month": "qdr:m", "year": "qdr:y"}); tbs != "" {
		payload["tbs"] = tbs
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoints.Serper, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-KEY", apiKey)

	body, err := a.doRead(req)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Organic []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
		} `json:"organic"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode serper response: %w", err)
	}
	out := make([]SearchResult, 0, len(parsed.Organic))
	for _, r := range parsed.Organic {
		out = append(out, SearchResult{Title: strings.TrimSpace(r.Title), URL: strings.TrimSpace(r.Link), Snippet: normalizeSnippet(r.Snippet)})
	}
	return out, nil
}

func (a *Adapter) searchSearXNG(ctx context.Context, baseURL, query string, limit int, timeRange string) ([]SearchResult, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/") + "/search")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", query)
	q.Set("format", "json")
	if timeRange != "" {
		q.Set("time_range", timeRange)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")

	body, err := a.doRead(req)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode searxng response: %w", err)
	}
	n := min(limit, len(parsed.Results))
	out := make([]SearchResult, 0, n)
	for _, r := range parsed.Results[:n] {
		out = append(out, SearchResult{Title: strings.TrimSpace(r.Title), URL: strings.TrimSpace(r.URL), Snippet: normalizeSnippet(r.Content)})
	}
	return out, nil
}

func (a *Adapter) searchDuckDuckGo(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	form := url.Values{}
	form.Set("q", query)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoints.DuckDuckGo, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", defaultUserAgent)

	body, err := a.doRead(req)
	if err != nil {
		return nil, err
	}
	return parseDuckDuckGoHTML(string(body), limit), nil
}

func (a *Adapter) invokeFetchPage(ctx context.Context, req extensions.InvokeRequest, start time.Time) (*extensions.InvokeResult, error) {
	rawURL := strings.TrimSpace(strArg(req.Args, "url"))
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return errResult(extensions.ErrInvalidArgs, fmt.Sprintf("invalid http/https url %q", rawURL), start), nil
	}
	maxChars := clampInt(intArg(req.Args, "max_chars", 8000), 500, 24000)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return errResult(extensions.ErrInvalidArgs, err.Error(), start), nil
	}
	httpReq.Header.Set("User-Agent", defaultUserAgent)
	httpReq.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain,text/markdown,application/json;q=0.9,*/*;q=0.5")

	resp, err := a.client.Do(httpReq)
	if err != nil {
		return errResult(classifyNetErr(ctx, err), fmt.Sprintf("fetch %s failed: %v", parsed.Host, unwrapNetErr(err)), start), nil
	}
	defer resp.Body.Close()

	bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, maxHTTPBodyBytes))
	if readErr != nil {
		return errResult(extensions.ErrUpstream, fmt.Sprintf("read body failed: %v", readErr), start), nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errResult(extensions.ErrUpstream, fmt.Sprintf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode)), start), nil
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	rawText := strings.TrimSpace(string(bodyBytes))

	var sb strings.Builder
	fmt.Fprintf(&sb, "[fetch_page] url=%s\n", parsed.String())

	switch {
	case strings.Contains(ct, "application/json"):
		var pretty bytes.Buffer
		if json.Indent(&pretty, bodyBytes, "", "  ") == nil {
			rawText = pretty.String()
		}
		sb.WriteByte('\n')
		sb.WriteString(truncateRunes(rawText, maxChars))

	case strings.Contains(ct, "text/plain") || strings.Contains(ct, "text/markdown"):
		sb.WriteByte('\n')
		sb.WriteString(truncateRunes(rawText, maxChars))

	default:
		title, cleaned := cleanHTMLToText(rawText, maxChars)
		if title != "" {
			fmt.Fprintf(&sb, "title: %s\n", title)
		}
		sb.WriteByte('\n')
		if cleaned == "" {
			sb.WriteString("(empty page content after cleaning)")
		} else {
			sb.WriteString(cleaned)
		}
	}

	out := sb.String()
	return &extensions.InvokeResult{
		Content:  out,
		Duration: time.Since(start),
		RawBytes: len(out),
	}, nil
}

func (a *Adapter) doRead(req *http.Request) ([]byte, error) {
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", defaultUserAgent)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, unwrapNetErr(err)
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxHTTPBodyBytes))
	if readErr != nil {
		return nil, fmt.Errorf("read response: %w", readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		preview := strings.TrimSpace(string(body))
		if len(preview) > 240 {
			preview = preview[:240] + "…"
		}
		return nil, fmt.Errorf("HTTP %d %s: %s", resp.StatusCode, http.StatusText(resp.StatusCode), preview)
	}
	return body, nil
}

func formatSearchResults(backend, query string, results []SearchResult, fallbackNotes []string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "[web-search] backend=%s query=%q results=%d\n", backend, query, len(results))
	if len(fallbackNotes) > 0 {
		fmt.Fprintf(&sb, "fallback_note: %s\n", strings.Join(fallbackNotes, "; "))
	}
	if len(results) == 0 {
		sb.WriteString("\n(no search results found)")
		return sb.String()
	}
	for i, r := range results {
		fmt.Fprintf(&sb, "\n%d. **%s**\n   %s\n", i+1, r.Title, r.URL)
		if r.Snippet != "" {
			fmt.Fprintf(&sb, "   %s\n", r.Snippet)
		}
	}
	return strings.TrimRight(sb.String(), "\n")
}

func normalizeSnippet(s string) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	runes := []rune(s)
	if len(runes) > 360 {
		return strings.TrimSpace(string(runes[:360])) + "…"
	}
	return s
}

func timeRangeToDays(tr string) int {
	switch tr {
	case "day":
		return 1
	case "week":
		return 7
	case "month":
		return 30
	case "year":
		return 365
	default:
		return 0
	}
}

func mapTimeRange(tr string, m map[string]string) string {
	return m[tr]
}

func classifyNetErr(ctx context.Context, err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return extensions.ErrTimeout
	}
	return extensions.ErrUpstream
}

func unwrapNetErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err
	}
	return err
}

func errResult(code, msg string, start time.Time) *extensions.InvokeResult {
	return &extensions.InvokeResult{
		IsError:   true,
		ErrorCode: code,
		Content:   fmt.Sprintf("[%s] %s", code, msg),
		Duration:  time.Since(start),
	}
}

func strArg(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	if s, ok := args[key].(string); ok {
		return s
	}
	return ""
}

func intArg(args map[string]any, key string, def int) int {
	if args == nil {
		return def
	}
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return i
		}
	}
	return def
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
