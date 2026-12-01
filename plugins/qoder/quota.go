package qoder

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"gp/internal/ai"
)

var qoderQuotaPaths = []string{
	"/api/v2/quota/usage",
	"/sash/api/v1/me/quota",
	"/sash/api/v1/me/credits",
	"/sash/api/v1/me/usage",
	"/api/v2/quota",
	"/api/v2/user/quota",
	"/api/v2/credits/usage",
}

// FetchQuota 查询 Qoder 账户当前 Credits 用量，个人可用额度为 0 时自动回退显示组织共享池。
func (p *Provider) FetchQuota(ctx context.Context) (*ai.QuotaSnapshot, error) {
	if p == nil {
		return nil, fmt.Errorf("qoder: provider is nil")
	}
	authInfo, err := p.getAuth(ctx, false)
	if err != nil {
		return nil, err
	}

	candidates := p.quotaCandidates(authInfo)
	if len(candidates) == 0 {
		return nil, fmt.Errorf("qoder: no quota host configured")
	}

	tokenRefreshed := false
	maxAttempts := min(len(candidates), 8)
	var lastErr error

	for idx := 0; idx < maxAttempts; idx++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		pair := candidates[idx]
		url := pair[0] + pair[1]

		snap, status, qErr := p.tryFetchQuota(ctx, authInfo, url, false)
		if qErr == nil && snap != nil {
			p.setQuotaSource(pair)
			return snap, nil
		}

		// 401/403 时先尝试 desktop 请求头；若仍 401 且尚未强制刷新过 token，则兑换新 token 再试一次
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			if snap2, status2, err2 := p.tryFetchQuota(ctx, authInfo, url, true); err2 == nil && snap2 != nil {
				p.setQuotaSource(pair)
				return snap2, nil
			} else if !tokenRefreshed && status2 == http.StatusUnauthorized {
				tokenRefreshed = true
				if refreshed, rErr := p.getAuth(ctx, true); rErr == nil {
					authInfo = refreshed
					if snap3, _, err3 := p.tryFetchQuota(ctx, authInfo, url, false); err3 == nil && snap3 != nil {
						p.setQuotaSource(pair)
						return snap3, nil
					}
				}
			}
		}

		if qErr != nil {
			lastErr = qErr
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("qoder: no quota endpoint returned usable balance")
	}
	return nil, lastErr
}

func (p *Provider) setQuotaSource(pair [2]string) {
	p.mu.Lock()
	cp := pair
	p.quotaSource = &cp
	p.mu.Unlock()
}

func (p *Provider) quotaCandidates(authInfo *exchangedAuth) [][2]string {
	var hosts []string
	addHost := func(raw string) {
		h := strings.TrimRight(strings.TrimSpace(raw), "/")
		if h == "" {
			return
		}
		for _, ex := range hosts {
			if ex == h {
				return
			}
		}
		hosts = append(hosts, h)
	}
	if authInfo != nil {
		addHost(authInfo.OpenAPI)
		addHost(authInfo.Website)
	}
	for _, r := range p.realms {
		if authInfo == nil || authInfo.Realm == "" || r.Name == authInfo.Realm {
			addHost(r.OpenAPI)
			addHost(r.Website)
		}
	}

	var out [][2]string
	addPair := func(host, path string) {
		for _, ex := range out {
			if ex[0] == host && ex[1] == path {
				return
			}
		}
		out = append(out, [2]string{host, path})
	}

	p.mu.Lock()
	cached := p.quotaSource
	p.mu.Unlock()
	if cached != nil && cached[0] != "" && cached[1] != "" {
		addPair(cached[0], cached[1])
	}
	for _, h := range hosts {
		for _, path := range qoderQuotaPaths {
			addPair(h, path)
		}
	}
	return out
}

func (p *Provider) tryFetchQuota(ctx context.Context, authInfo *exchangedAuth, url string, desktop bool) (*ai.QuotaSnapshot, int, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	if authInfo != nil && authInfo.Session != nil {
		req.Header.Set("Authorization", "Bearer "+authInfo.Session.AccessToken)
	}
	if desktop {
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "Qoder")
		req.Header.Set("cosy-clienttype", "10")
	} else {
		ua := "Qoder/1.1.75"
		if authInfo != nil && authInfo.UA != "" {
			ua = authInfo.UA
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/plain, */*")
		req.Header.Set("User-Agent", ua)
		if authInfo != nil && authInfo.Session != nil {
			req.Header.Set("X-Request-ID", randomUUID())
			req.Header.Set("X-Machine-ID", authInfo.Session.MachineID)
			req.Header.Set("X-Session-ID", p.sessionID)
		}
		if authInfo != nil && authInfo.Website != "" {
			req.Header.Set("Origin", authInfo.Website)
			req.Header.Set("Referer", authInfo.Website+"/")
		}
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	var payload any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("invalid quota json: %w", err)
	}
	snap := parseQoderQuotaSnapshot(payload)
	if snap == nil {
		return nil, resp.StatusCode, fmt.Errorf("unrecognized quota payload")
	}
	snap.Provider = "qoder"
	snap.Source = url
	snap.FetchedAt = time.Now()
	return snap, resp.StatusCode, nil
}

type parsedQuotaBucket struct {
	name      string
	kind      string // "plan" | "sota" | "pack" | "shared"
	prio      int
	remain    float64
	used      float64
	total     float64
	available bool
	unlimited bool
	expiresAt string
}

// parseQoderQuotaSnapshot 兼容 CN（userQuota+addOnQuota+orgResourcePackage）与 INTL（planQuota/resourcePackages/dedicatedResourcePackages），
// 按“个人可用剩余 > 0 展示个人汇总，否则（个人额度为 0）自动回退展示组织共享池”映射为 QuotaSnapshot，并保留完整分桶明细供 /usage 核对。
func parseQoderQuotaSnapshot(payload any) *ai.QuotaSnapshot {
	switch payload.(type) {
	case map[string]any, []any:
	default:
		return nil
	}

	bucketTable := []struct {
		prio  int
		kind  string
		label string
		keys  []string
	}{
		{0, "plan", "套餐内 Credits", []string{"userquota", "planquota", "subscriptionquota", "basequota", "plan"}},
		{1, "sota", "SOTA 专属积分", []string{"sota", "sotacredits", "sotaquota", "sotaspecial"}},
		{2, "pack", "资源包", []string{"addonquota", "resourcepackage", "resourcepackages", "addon", "package", "packages", "bonus"}},
		{3, "sota", "专属积分包", []string{"dedicatedresourcepackages", "dedicatedresourcepackage", "exclusivepackages", "sotapackages"}},
		{4, "shared", "组织共享池", []string{"orgresourcepackage", "sharedquota", "teamquota", "poolquota", "sharedcredits", "sharedcredit"}},
	}
	matchKey := func(k string) (int, string, string, bool) {
		low := strings.ToLower(k)
		for _, entry := range bucketTable {
			for _, candidate := range entry.keys {
				if low == candidate {
					return entry.prio, entry.kind, entry.label, true
				}
			}
		}
		return 0, "", "", false
	}

	var found []parsedQuotaBucket
	queue := []any{payload}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		switch node := cur.(type) {
		case map[string]any:
			keys := make([]string, 0, len(node))
			for k := range node {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				val := node[k]
				if prio, kind, label, ok := matchKey(k); ok {
					switch sub := val.(type) {
					case map[string]any:
						if b, ok := parseSingleQuotaBucket(sub, prio, kind, label); ok {
							found = append(found, b)
						}
					case []any:
						for idx, item := range sub {
							if b, ok := parseSingleQuotaBucket(item, prio, kind, label); ok {
								if len(sub) > 1 && b.name == label {
									b.name = fmt.Sprintf("%s #%d", label, idx+1)
								}
								found = append(found, b)
							}
						}
					default:
						if n, ok := jsonFloat(val); ok {
							found = append(found, parsedQuotaBucket{
								name: label, kind: kind, prio: prio, remain: n, total: n, available: true,
							})
						}
					}
				}
				switch val.(type) {
				case map[string]any, []any:
					queue = append(queue, val)
				}
			}
		case []any:
			for _, item := range node {
				switch item.(type) {
				case map[string]any, []any:
					queue = append(queue, item)
				}
			}
		}
	}

	if len(found) == 0 {
		return nil
	}

	sort.SliceStable(found, func(i, j int) bool {
		return found[i].prio < found[j].prio
	})
	seen := make(map[string]bool, len(found))
	var buckets []ai.QuotaBucket
	var personalRemain, personalUsed, personalTotal float64
	var hasPersonal bool
	var sharedRemain, sharedUsed, sharedTotal float64
	var hasShared, sharedUnlimited bool

	for _, b := range found {
		sig := fmt.Sprintf("%s|%.2f|%.2f|%.2f|%v|%s", b.kind, b.total, b.remain, b.used, b.unlimited, b.expiresAt)
		if seen[sig] {
			continue
		}
		seen[sig] = true
		buckets = append(buckets, ai.QuotaBucket{
			Name:      b.name,
			Kind:      b.kind,
			Used:      b.used,
			Total:     b.total,
			Remaining: b.remain,
			Unlimited: b.unlimited,
			Available: b.available,
			ExpiresAt: b.expiresAt,
		})
		if !b.available {
			continue
		}
		if b.kind == "shared" {
			hasShared = true
			if b.unlimited {
				sharedUnlimited = true
			} else {
				sharedTotal += b.total
			}
			sharedUsed += b.used
			sharedRemain += b.remain
			continue
		}
		hasPersonal = true
		personalRemain += b.remain
		personalUsed += b.used
		personalTotal += b.total
	}

	// 退化响应守卫：isQuotaExceeded=true 且个人/共享全为 0
	if top, ok := payload.(map[string]any); ok {
		if exc, _ := top["isQuotaExceeded"].(bool); exc && personalRemain == 0 && personalTotal == 0 && !hasShared {
			return nil
		}
	}

	// 1. 优先展示个人可用额度（当剩余额度 > 0）
	if hasPersonal && personalRemain > 0 {
		return &ai.QuotaSnapshot{
			Provider:  "qoder",
			Unit:      "cr",
			Used:      personalUsed,
			Total:     personalTotal,
			Remaining: personalRemain,
			Buckets:   buckets,
		}
	}
	// 2. 个人额度为 0（未分配或已耗尽）时，回退展示组织共享池
	if hasShared && (sharedRemain > 0 || sharedUnlimited || sharedTotal > 0) {
		return &ai.QuotaSnapshot{
			Provider:  "qoder",
			Label:     "org",
			Unit:      "cr",
			Used:      sharedUsed,
			Total:     sharedTotal,
			Remaining: sharedRemain,
			Unlimited: sharedUnlimited,
			Buckets:   buckets,
		}
	}
	// 3. 无共享池且存在个人额度记录（已耗尽 0 剩余）
	if hasPersonal && (personalTotal > 0 || personalUsed > 0) {
		return &ai.QuotaSnapshot{
			Provider:  "qoder",
			Unit:      "cr",
			Used:      personalUsed,
			Total:     personalTotal,
			Remaining: 0,
			Buckets:   buckets,
		}
	}
	return nil
}

func parseSingleQuotaBucket(raw any, prio int, kind, defaultLabel string) (parsedQuotaBucket, bool) {
	if n, ok := jsonFloat(raw); ok {
		return parsedQuotaBucket{name: defaultLabel, kind: kind, prio: prio, remain: n, total: n, available: true}, true
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return parsedQuotaBucket{}, false
	}

	avail := true
	if v, ok := m["available"]; ok && v != nil {
		if b, isBool := v.(bool); isBool {
			avail = b
		}
	}

	remain, hasRemain := firstJSONFloat(m, "remaining", "remain", "balance")
	used, hasUsed := firstJSONFloat(m, "used")
	total, hasTotal := firstJSONFloat(m, "cap", "total", "size")

	unlimited := kind == "shared" && hasTotal && total < 0
	if !hasTotal && hasRemain && hasUsed {
		total, hasTotal = remain+used, true
	}
	if !hasRemain && hasTotal && hasUsed && !unlimited {
		remain = total - used
		if remain < 0 {
			remain = 0
		}
		hasRemain = true
	}
	if !hasRemain && !hasTotal && !hasUsed {
		return parsedQuotaBucket{}, false
	}

	name := extractBucketLabel(m)
	if name == "" {
		name = defaultLabel
	}
	exp := extractBucketExpiry(m)

	return parsedQuotaBucket{
		name:      name,
		kind:      kind,
		prio:      prio,
		remain:    remain,
		used:      used,
		total:     total,
		available: avail,
		unlimited: unlimited,
		expiresAt: exp,
	}, true
}

func extractBucketLabel(m map[string]any) string {
	if labels, ok := m["displayLabels"].([]any); ok {
		for _, item := range labels {
			dl, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if dim, _ := dl["dimension"].(string); dim != "title" {
				continue
			}
			if i18n, ok := dl["valueI18n"].(map[string]any); ok {
				for _, k := range []string{"zh-CN", "en-US"} {
					if s, _ := i18n[k].(string); strings.TrimSpace(s) != "" {
						return strings.TrimSpace(s)
					}
				}
			}
			if v, _ := dl["value"].(string); strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
	}
	if s, _ := m["name"].(string); strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	return ""
}

func extractBucketExpiry(m map[string]any) string {
	for _, key := range []string{"expiresAt", "expireAt", "expires_at", "expiredAt", "validUntil", "dueAt"} {
		v, ok := m[key]
		if !ok || v == nil {
			continue
		}
		if s, isStr := v.(string); isStr {
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			if n, err := strconv.ParseFloat(s, 64); err == nil {
				return formatExpiryEpoch(int64(n))
			}
			return s
		}
		if f, ok := jsonFloat(v); ok && f > 0 {
			return formatExpiryEpoch(int64(f))
		}
	}
	return ""
}

func formatExpiryEpoch(sec int64) string {
	if sec <= 0 {
		return ""
	}
	if sec > 1e12 {
		sec /= 1000
	}
	// CN 永不过期占位符 253402214400 (9999 年)
	if sec >= 250000000000 {
		return ""
	}
	t := time.Unix(sec, 0)
	if t.Year() >= 9000 || t.Year() < 2020 {
		return ""
	}
	return t.Format("2006-01-02")
}

func firstJSONFloat(m map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if n, valid := jsonFloat(v); valid {
				return n, true
			}
		}
	}
	return 0, false
}

func jsonFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		s := strings.TrimSpace(n)
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil
	default:
		return 0, false
	}
}
