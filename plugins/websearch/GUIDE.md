# Web Search Extension (`web-search`)

内置多后端联网搜索与网页正文清洗工具，通过 `ext_call(extension="web-search", action=..., args=...)` 调用，全部动作为 `read` 只读风险级别（主 Agent 与子 Agent 均可安全调用）。

## 后端自动路由顺序 (`backend: "auto"`)

1. **Tavily**（设置 `TAVILY_API_KEY`，或以 `tvly-` 开头的 `WEB_SEARCH_API_KEY`）
2. **Brave Search**（设置 `BRAVE_API_KEY`）
3. **Serper (Google)**（设置 `SERPER_API_KEY`）
4. **SearXNG**（设置自建实例地址 `SEARXNG_URL`，如 `http://127.0.0.1:8080`）
5. **DuckDuckGo HTML 兜底**（无需任何 API Key，自动解码真实目标链接）

若某个已配置的付费/自建后端请求失败，`auto` 模式会自动降级到下一个可用后端并在结果头部标注。

## 推荐工作流

1. 先用 `search` 搜索关键词，获取带标题、链接与摘要的候选列表：
   `ext_call(extension="web-search", action="search", args={"query": "bubbletea viewport scroll", "limit": 5})`
2. 对最相关的 1~2 个链接调用 `fetch_page` 提取清洗后的正文：
   `ext_call(extension="web-search", action="fetch_page", args={"url": "https://...", "max_chars": 8000})`
