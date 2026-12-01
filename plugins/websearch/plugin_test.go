package websearch

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"gp/internal/extensions"
	"gp/internal/tools"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func httpResp(status int, ct, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     http.Header{"Content-Type": []string{ct}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestWebSearch_BuiltinRegisteredInRegistryAndTools(t *testing.T) {
	cwd := t.TempDir()
	reg := extensions.NewRegistry(extensions.RegistryConfig{Load: extensions.LoadOptions{Cwd: cwd}})
	defer reg.CloseAll()

	dirPrompt := reg.RenderDirectoryPrompt()
	if !strings.Contains(dirPrompt, "web-search [builtin]") || !strings.Contains(dirPrompt, "search, fetch_page") {
		t.Fatalf("expected web-search builtin in Stage 0 directory, got:\n%s", dirPrompt)
	}

	tReg := tools.NewRegistry()
	if err := extensions.RegisterTools(tReg, reg); err != nil {
		t.Fatalf("RegisterTools failed: %v", err)
	}

	descTool, _ := tReg.Get("ext_describe")
	descOut, err := descTool.Execute(&tools.ToolContext{Context: context.Background(), IsSubagent: true}, json.RawMessage(`{"extension":"web-search"}`))
	if err != nil || descOut.IsError {
		t.Fatalf("ext_describe failed for subagent: err=%v out=%+v", err, descOut)
	}
	if !strings.Contains(descOut.Content, "### search (risk=read)") || !strings.Contains(descOut.Content, "### fetch_page (risk=read)") {
		t.Fatalf("expected both read-risk actions in ext_describe, got:\n%s", descOut.Content)
	}
}

func TestWebSearch_MultiBackendRoutingAndFallback(t *testing.T) {
	t.Setenv("TAVILY_API_KEY", "tvly-secret-12345678")
	t.Setenv("BRAVE_API_KEY", "brave-secret-87654321")

	var hitOrder []string
	spec := &extensions.ExtensionSpec{
		Name: "web-search",
		Adapter: extensions.AdapterSpec{
			Type: "builtin",
			Env: map[string]string{
				"TAVILY_API_KEY": "tvly-secret-12345678",
				"BRAVE_API_KEY":  "brave-secret-87654321",
			},
		},
	}
	ad := NewAdapter(spec)
	ad.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hitOrder = append(hitOrder, r.URL.Host)
		switch r.URL.Host {
		case "api.tavily.com":
			// 模拟 Tavily 临时失败，验证 auto 自动降级到 Brave
			return httpResp(503, "application/json", `{"error":"rate limit"}`), nil
		case "api.search.brave.com":
			if r.Header.Get("X-Subscription-Token") != "brave-secret-87654321" {
				t.Fatalf("missing Brave API key header")
			}
			return httpResp(200, "application/json", `{
				"web": {"results": [
					{"title": "Go BubbleTea", "url": "https://pkg.go.dev/github.com/charmbracelet/bubbletea", "description": "Powerful TUI framework"}
				]}
			}`), nil
		default:
			return httpResp(404, "text/plain", "not found"), nil
		}
	})

	res, err := ad.Invoke(context.Background(), extensions.InvokeRequest{
		Action: "search",
		Args:   map[string]any{"query": "bubbletea", "limit": 3, "backend": "auto"},
	})
	if err != nil || res.IsError {
		t.Fatalf("expected auto fallback to succeed, err=%v res=%+v", err, res)
	}
	if len(hitOrder) != 2 || hitOrder[0] != "api.tavily.com" || hitOrder[1] != "api.search.brave.com" {
		t.Fatalf("unexpected backend hit order: %v", hitOrder)
	}
	if !strings.Contains(res.Content, "backend=brave") || !strings.Contains(res.Content, "fallback_note: tavily failed") || !strings.Contains(res.Content, "Go BubbleTea") {
		t.Fatalf("unexpected formatted search output:\n%s", res.Content)
	}
}

func TestWebSearch_DuckDuckGoKeylessFallbackAndFetchPageCleanHTML(t *testing.T) {
	t.Setenv("TAVILY_API_KEY", "")
	t.Setenv("BRAVE_API_KEY", "")
	t.Setenv("SERPER_API_KEY", "")
	t.Setenv("SEARXNG_URL", "")
	t.Setenv("WEB_SEARCH_API_KEY", "")

	ddgHTML := `
	<div class="results">
	  <div class="result">
	    <a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fgo.dev%2Fdoc%2F&amp;rut=1">Documentation - The Go Programming Language</a>
	    <a class="result__snippet">Official Go &amp; standard library docs.</a>
	  </div>
	</div>`

	pageHTML := `<!doctype html>
	<html>
	<head><title>Go Docs &amp; Guide</title><style>.x{color:red}</style><script>alert(1)</script></head>
	<body>
	  <nav>Home | Pricing | Login</nav>
	  <main>
	    <h1>Getting Started</h1>
	    <p>Install <a href="https://go.dev/dl/">Go toolchain</a> and run:</p>
	    <pre><code>go test ./...</code></pre>
	    <ul><li>Fast builds</li><li>Great stdlib</li></ul>
	    <p>` + strings.Repeat("Detailed content for testing main block extraction threshold. ", 4) + `</p>
	  </main>
	  <footer>Copyright 2026</footer>
	</body>
	</html>`

	ad := NewAdapter(&extensions.ExtensionSpec{Name: "web-search", Adapter: extensions.AdapterSpec{Type: "builtin"}})
	ad.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "html.duckduckgo.com":
			return httpResp(200, "text/html; charset=utf-8", ddgHTML), nil
		case "go.dev":
			return httpResp(200, "text/html; charset=utf-8", pageHTML), nil
		default:
			return httpResp(404, "text/plain", "not found"), nil
		}
	})

	// 1. 无 Key 时自动走 DuckDuckGo 并解码 uddg 真实 URL
	sRes, err := ad.Invoke(context.Background(), extensions.InvokeRequest{
		Action: "search",
		Args:   map[string]any{"query": "golang docs", "limit": 5},
	})
	if err != nil || sRes.IsError {
		t.Fatalf("duckduckgo search failed: err=%v res=%+v", err, sRes)
	}
	if !strings.Contains(sRes.Content, "backend=duckduckgo") || !strings.Contains(sRes.Content, "https://go.dev/doc/") || !strings.Contains(sRes.Content, "Official Go & standard library docs.") {
		t.Fatalf("unexpected duckduckgo output:\n%s", sRes.Content)
	}

	// 2. fetch_page 清洗 script/style/nav/footer，保留标题、Markdown 链接与代码块
	fRes, err := ad.Invoke(context.Background(), extensions.InvokeRequest{
		Action: "fetch_page",
		Args:   map[string]any{"url": "https://go.dev/doc/", "max_chars": 4000},
	})
	if err != nil || fRes.IsError {
		t.Fatalf("fetch_page failed: err=%v res=%+v", err, fRes)
	}
	for _, banned := range []string{"alert(1)", "color:red", "Pricing", "Copyright 2026"} {
		if strings.Contains(fRes.Content, banned) {
			t.Fatalf("expected boilerplate %q stripped from fetch_page output, got:\n%s", banned, fRes.Content)
		}
	}
	for _, want := range []string{"title: Go Docs & Guide", "# Getting Started", "[Go toolchain](https://go.dev/dl/)", "go test ./...", "- Fast builds"} {
		if !strings.Contains(fRes.Content, want) {
			t.Fatalf("expected %q in fetch_page output, got:\n%s", want, fRes.Content)
		}
	}

	// 3. 显式指定未配置 Key 的后端应返回 ERR_AUTH_MISSING
	errRes, err := ad.Invoke(context.Background(), extensions.InvokeRequest{
		Action: "search",
		Args:   map[string]any{"query": "test", "backend": "serper"},
	})
	if err != nil || !errRes.IsError || errRes.ErrorCode != extensions.ErrAuthMissing {
		t.Fatalf("expected ErrAuthMissing for unconfigured serper, got err=%v res=%+v", err, errRes)
	}
}
