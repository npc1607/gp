package agent

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"gp/internal/ai"
	"gp/internal/tools"
)

func TestPromptAssembler_OrderDedupAndIdReplacement(t *testing.T) {
	pa := NewPromptAssembler()
	pa.Register(
		NewFuncPromptContributor("tui.markdown", 30, func(ctx PromptContext) bool { return ctx.IsInteractive }, func(PromptContext) string {
			return "TUI_CAP"
		}),
		NewFuncPromptContributor("ext.dir", 20, nil, func(PromptContext) string {
			return "EXT_DIR_V1"
		}),
		NewFuncPromptContributor("ext.dir", 20, nil, func(PromptContext) string {
			return "EXT_DIR_V2"
		}),
	)

	// 1. 非交互模式：仅保留 ext.dir
	nonInteractive := pa.Assemble(PromptContext{IsInteractive: false}, "")
	if nonInteractive != "EXT_DIR_V2" {
		t.Fatalf("expected only EXT_DIR_V2 in non-interactive mode, got %q", nonInteractive)
	}

	// 2. 交互模式按 Priority 排序并逐段去重（已有 EXT_DIR_V2 时只补 TUI_CAP）
	interactiveDedup := pa.Assemble(PromptContext{IsInteractive: true}, "Base\n\nEXT_DIR_V2")
	if interactiveDedup != "TUI_CAP" {
		t.Fatalf("expected per-section dedup leaving only TUI_CAP, got %q", interactiveDedup)
	}
}

func TestAgentLoop_UnifiedPromptContributorsAndCacheStability(t *testing.T) {
	var mu sync.Mutex
	var reqSnapshots [][]ai.Message

	mock := &mockProvider{
		chatHandlers: []func(req *ai.ChatRequest) []ai.StreamChunk{
			func(req *ai.ChatRequest) []ai.StreamChunk {
				mu.Lock()
				reqSnapshots = append(reqSnapshots, append([]ai.Message(nil), req.Messages...))
				mu.Unlock()
				return []ai.StreamChunk{{DeltaText: "收到"}}
			},
			func(req *ai.ChatRequest) []ai.StreamChunk {
				mu.Lock()
				reqSnapshots = append(reqSnapshots, append([]ai.Message(nil), req.Messages...))
				mu.Unlock()
				return []ai.StreamChunk{{DeltaText: "完成"}}
			},
		},
	}

	ag := NewAgent("ag-unified", "coder", mock, "mock-model", tools.NewRegistry())
	ag.SetSystemPrompt("BaseSys")
	ag.SetInteractiveMode(true)
	ag.RegisterPromptContributors(
		NewFuncPromptContributor("extensions.directory", 20, nil, func(PromptContext) string { return "ExtDir" }),
		NewFuncPromptContributor("tui.markdown", 30, func(ctx PromptContext) bool { return ctx.IsInteractive }, func(PromptContext) string { return "TuiRenderCap" }),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if _, err := ag.Prompt(ctx, "梳理一下接口性能"); err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if _, err := ag.Prompt(ctx, "继续优化"); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(reqSnapshots) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(reqSnapshots))
	}

	sys0 := reqSnapshots[0][0]
	sys1 := reqSnapshots[1][0]
	if sys0.Role != ai.RoleSystem || !sys0.CacheControl {
		t.Fatalf("expected cached RoleSystem message, got %+v", sys0)
	}
	wantSys := "BaseSys\n\nExtDir\n\nTuiRenderCap"
	if sys0.Content != wantSys {
		t.Fatalf("system content got %q, want %q", sys0.Content, wantSys)
	}
	if sys1.Content != sys0.Content {
		t.Fatalf("expected byte-identical system prefix across turns: %q vs %q", sys0.Content, sys1.Content)
	}

	// 验证持久 SessionTree 不被注入内容污染
	for _, m := range ag.GetSessionTree().GetLinearContext() {
		if strings.Contains(m.Content, "TuiRenderCap") || strings.Contains(m.Content, "ExtDir") {
			t.Fatalf("persistent SessionTree polluted with runtime prompt: %+v", m)
		}
	}
}
