package qoder

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestParseQoderQuotaSnapshot_PersonalAndOrgFallback(t *testing.T) {
	// 1. 个人额度有剩余：汇总 userQuota + addOnQuota（排除 shared 组织池，忽略 available=false）
	personalPayload := map[string]any{
		"userQuota": map[string]any{
			"used":      100,
			"total":     500,
			"remaining": 400,
		},
		"addOnQuota": map[string]any{
			"used":      20,
			"total":     200,
			"remaining": 180,
		},
		"resourcePackage": map[string]any{
			"used":      50,
			"total":     100,
			"remaining": 50,
			"available": false,
		},
		"orgResourcePackage": map[string]any{
			"used":      300,
			"cap":       5000,
			"remaining": 4700,
		},
	}
	snap := parseQoderQuotaSnapshot(personalPayload)
	if snap == nil || snap.Label != "" || snap.Used != 120 || snap.Total != 700 || snap.Remaining != 580 || snap.Unit != "cr" {
		t.Fatalf("unexpected personal quota snapshot: %+v", snap)
	}
	if len(snap.Buckets) < 4 {
		t.Fatalf("expected detailed personal + shared buckets in snapshot, got: %+v", snap.Buckets)
	}

	// 2. 个人额度为 0（已耗尽），存在组织共享池：自动回退展示组织共享池
	orgFallbackPayload := map[string]any{
		"userQuota": map[string]any{
			"used":      500,
			"total":     500,
			"remaining": 0,
		},
		"orgResourcePackage": map[string]any{
			"used":      250,
			"cap":       2000,
			"remaining": 1750,
		},
	}
	orgSnap := parseQoderQuotaSnapshot(orgFallbackPayload)
	if orgSnap == nil || orgSnap.Label != "org" || orgSnap.Used != 250 || orgSnap.Total != 2000 || orgSnap.Remaining != 1750 {
		t.Fatalf("expected fallback to org shared pool, got: %+v", orgSnap)
	}

	// 3. 个人无额度，组织共享池为 cap=-1（不限额）
	unlimitedPayload := map[string]any{
		"sharedQuota": map[string]any{
			"used":      42,
			"cap":       -1,
			"remaining": 0,
		},
	}
	unlimSnap := parseQoderQuotaSnapshot(unlimitedPayload)
	if unlimSnap == nil || unlimSnap.Label != "org" || !unlimSnap.Unlimited || unlimSnap.Used != 42 {
		t.Fatalf("expected unlimited org pool snapshot, got: %+v", unlimSnap)
	}

	// 4. 退化空包（exceeded 且全 0）不误报
	degen := map[string]any{
		"isQuotaExceeded": true,
		"userQuota":       map[string]any{"used": 0, "total": 0, "remaining": 0},
	}
	if got := parseQoderQuotaSnapshot(degen); got != nil {
		t.Fatalf("expected nil for degenerate empty quota, got: %+v", got)
	}
}

func TestQoderProvider_FetchQuota_ProbeFallbackAndCache(t *testing.T) {
	var sashHits atomic.Int32
	var defaultHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case pathJobExchange:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "job-token-quota",
				"expires_in": 3600,
			})
		case pathUserInfo:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   "uid-1",
				"name": "tester",
			})
		case "/api/v2/quota/usage":
			defaultHits.Add(1)
			http.NotFound(w, r) // 模拟 INTL 默认路径 404
		case "/sash/api/v1/me/quota":
			sashHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"planQuota": map[string]any{
					"used":      0,
					"total":     0,
					"remaining": 0,
				},
				"orgResourcePackage": map[string]any{
					"used":      80,
					"cap":       1000,
					"remaining": 920,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	prov := NewProvider("pt-quota-test")
	prov.SetRealms([]realmEndpoint{{
		Name:    "intl",
		OpenAPI: srv.URL,
		Gateway: srv.URL,
		Website: srv.URL,
		UA:      "Qoder/1.1.75",
	}})

	snap1, err := prov.FetchQuota(context.Background())
	if err != nil {
		t.Fatalf("first FetchQuota failed: %v", err)
	}
	if snap1.Label != "org" || snap1.Used != 80 || snap1.Total != 1000 {
		t.Fatalf("unexpected first FetchQuota snapshot: %+v", snap1)
	}
	if defaultHits.Load() != 1 || sashHits.Load() != 1 {
		t.Fatalf("expected 1 default + 1 sash probe hit, got default=%d sash=%d", defaultHits.Load(), sashHits.Load())
	}

	// 第二次调用应直接命中记住的 /sash/api/v1/me/quota，不再打 /api/v2/quota/usage
	snap2, err := prov.FetchQuota(context.Background())
	if err != nil {
		t.Fatalf("second FetchQuota failed: %v", err)
	}
	if snap2.Used != 80 || snap2.Total != 1000 {
		t.Fatalf("unexpected second FetchQuota snapshot: %+v", snap2)
	}
	if defaultHits.Load() != 1 || sashHits.Load() != 2 {
		t.Fatalf("expected cached endpoint hit without re-probing 404, got default=%d sash=%d", defaultHits.Load(), sashHits.Load())
	}
}
