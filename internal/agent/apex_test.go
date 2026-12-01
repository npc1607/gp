package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"gp/internal/ai"
	"gp/internal/core/compaction"
	"gp/internal/core/session"
	"gp/internal/core/storage"
	"gp/internal/core/storage/sqlite"
	"gp/internal/tools"
)

func TestE4Apex_DelaysSwitchOnSmallToolOutputs_ZeroNegativeROI(t *testing.T) {
	ag := NewAgent("apex-small-chain", "worker", nil, "claude-4-sonnet", tools.NewRegistry())
	ag.SetSystemPrompt("Base system instructions")
	ag.SetContextWindow(128000)

	st := ag.GetSessionTree()
	st.AppendMessage(ai.NewUserMessage("Inspect repository and summarize small checks"))

	// Seed a heavy initial context (~32k tokens) via an unmasked user/assistant pair so L_inv is large,
	// reproducing the Turn 72 / Turn 108 scenario where small tool intervals must NOT break ~32k cache.
	bigBlock := strings.Repeat("existing architecture context specification line for cache base\n", 1800)
	st.AppendMessage(ai.NewAssistantMessage(bigBlock, ""))

	smallToolOut := strings.Repeat("small tool status line ok\n", 18) // > 400B so maskable, ~115 tokens
	var prevBytes [][]byte
	prevEpoch := 0
	prevCommitTurn := 0

	for step := 0; step < 36; step++ {
		cid := fmt.Sprintf("call_small_%02d", step)
		st.AppendMessage(ai.Message{
			Role: ai.RoleAssistant,
			ToolCalls: []ai.ToolCall{{
				ID:       cid,
				Type:     "function",
				Function: ai.FunctionCall{Name: "bash", Arguments: json.RawMessage(`{}`)},
			}},
		})
		st.AppendMessage(ai.Message{
			Role:       ai.RoleTool,
			ToolCallID: cid,
			Content:    fmt.Sprintf("step=%02d\n%s", step, smallToolOut),
		})

		asm, meta := ag.assembleModelMessagesWithMetrics()
		ag.mu.RLock()
		curCommit := ag.adaptiveEpoch.EpochCommitTurn
		ag.mu.RUnlock()

		if curCommit < prevCommitTurn {
			t.Fatalf("epochCommitTurn regressed: %d -> %d at step %d", prevCommitTurn, curCommit, step)
		}
		if meta.epochID != prevEpoch {
			// Verify hard negative-ROI guard was respected whenever an epoch switch occurs at healthy rho.
			t.Fatalf("expected small ~115t outputs against ~32k cached base to delay Epoch switch (no Turn 72/108 break), switched at step %d: %+v", step, meta)
		}

		currBytes := marshalWireMessageBytes(t, asm)
		if len(prevBytes) > 0 {
			for i := 0; i < len(prevBytes); i++ {
				if string(prevBytes[i]) != string(currBytes[i]) {
					t.Fatalf("prefix mutated within Epoch 0 at msg[%d] step=%d!", i, step)
				}
			}
		}
		prevBytes = currBytes
		prevEpoch = meta.epochID
		prevCommitTurn = curCommit
	}
}

func TestE4Apex_LyapunovHighPressureTriggersSmoothRelief(t *testing.T) {
	if p := ComputeLyapunovPressure(0.40, 3.0); p != 1.0 {
		t.Fatalf("expected deadzone P(0.40)=1.0, got %.4f", p)
	}
	if p := ComputeLyapunovPressure(0.70, 3.0); p != 1.0 {
		t.Fatalf("expected deadzone P(0.70)=1.0, got %.4f", p)
	}
	p85 := ComputeLyapunovPressure(0.85, 3.0)
	p95 := ComputeLyapunovPressure(0.95, 3.0)
	if !(p85 > 1.0 && p95 > p85) {
		t.Fatalf("expected quadratic pressure growth above 0.70: P(0.85)=%.3f P(0.95)=%.3f", p85, p95)
	}

	ag := NewAgent("apex-pressure", "worker", nil, "claude-4-sonnet", tools.NewRegistry())
	ag.SetSystemPrompt("Base system prompt")
	// Small window so softLimit = 0.80 * 10000 = 8000 tokens; rho quickly exceeds 0.85.
	ag.SetContextWindow(10000)
	ag.SetAutoCompactThreshold(0.80)

	st := ag.GetSessionTree()
	st.AppendMessage(ai.NewUserMessage("Diagnose high pressure log stream"))

	medPayload := strings.Repeat("diagnostic log entry with service latency and queue metrics\n", 45) // ~600 tokens
	switched := false
	maxMsgsTokens := int64(0)
	prevCommit := 0

	for step := 0; step < 22; step++ {
		cid := fmt.Sprintf("call_press_%02d", step)
		st.AppendMessage(ai.Message{
			Role: ai.RoleAssistant,
			ToolCalls: []ai.ToolCall{{
				ID:       cid,
				Type:     "function",
				Function: ai.FunctionCall{Name: "read", Arguments: json.RawMessage(`{}`)},
			}},
		})
		st.AppendMessage(ai.Message{
			Role:       ai.RoleTool,
			ToolCallID: cid,
			Content:    fmt.Sprintf("step=%02d\n%s", step, medPayload),
		})

		_, meta := ag.assembleModelMessagesWithMetrics()
		if meta.msgsTokens > maxMsgsTokens {
			maxMsgsTokens = meta.msgsTokens
		}
		ag.mu.RLock()
		curCommit := ag.adaptiveEpoch.EpochCommitTurn
		ag.mu.RUnlock()
		if curCommit < prevCommit {
			t.Fatalf("epochCommitTurn must remain monotonic: %d -> %d", prevCommit, curCommit)
		}
		prevCommit = curCommit
		if meta.epochID >= 1 && meta.epochMaskedCount > 0 {
			switched = true
		}
	}

	if !switched {
		t.Fatalf("expected Lyapunov spatial pressure at rho > 0.85 to trigger smooth Epoch relief switch")
	}
	if maxMsgsTokens > 12000 {
		t.Fatalf("expected pressure relief to prevent unbounded context growth, maxMsgsTokens=%d", maxMsgsTokens)
	}
}

func TestE4Apex_HeavyHitterRetainsConsumptionWindowThenCondenses(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(&dummyReplayTool{name: "read", mode: tools.ReplaySafe})
	ag := NewAgent("apex-heavy", "worker", nil, "claude-4-sonnet", reg)
	ag.SetSystemPrompt("Base system prompt")

	// Verify heavyTokens threshold cannot be lowered below 1200 (write-then-fold cache trap guard).
	ag.SetHeavyAdmission(500, 300)
	ag.mu.RLock()
	clamped := ag.heavyTokens
	ag.mu.RUnlock()
	if clamped != 1200 {
		t.Fatalf("expected heavyTokens below 1200 clamped to 1200, got %d", clamped)
	}
	ag.SetHeavyAdmission(DefaultHeavyTokens, DefaultHeavyDigestTokens)

	// Build a > 3000-token (~14KB) tool output with structural anchors + multi-byte Chinese text.
	var lines []string
	lines = append(lines,
		"# Job Export Pipeline Specification",
		"file: data/job.go:105",
		"中文说明：任务导出接口需要避免全表扫描与无索引分页超时。",
	)
	for i := 0; i < 160; i++ {
		lines = append(lines, fmt.Sprintf("verbose trace row %03d: execution_status=ok worker=pool_a duration=12ms 中文诊断日志详情片段填充内容继续延伸", i))
	}
	lines = append(lines,
		"func iterateJobsForExport(ctx context.Context, afterID int64) error {",
		"SELECT id, status FROM jobs WHERE id > ? ORDER BY id ASC LIMIT ?",
	)
	for i := 160; i < 320; i++ {
		lines = append(lines, fmt.Sprintf("verbose trace row %03d: execution_status=ok worker=pool_b duration=14ms 中文诊断日志详情片段填充内容继续延伸", i))
	}
	lines = append(lines, "SUMMARY: total_rows=320 error_count=0 status=ready")
	heavyPayload := strings.Join(lines, "\n")
	if compaction.EstimateTextTokens(heavyPayload) <= DefaultHeavyTokens {
		t.Fatalf("test fixture must exceed DefaultHeavyTokens=%d, got %d", DefaultHeavyTokens, compaction.EstimateTextTokens(heavyPayload))
	}

	st := ag.GetSessionTree()
	st.AppendMessage(ai.NewUserMessage("Read data/job.go and analyze iterateJobsForExport"))
	st.AppendMessage(ai.Message{
		Role: ai.RoleAssistant,
		ToolCalls: []ai.ToolCall{{
			ID:       "call_heavy_01",
			Type:     "function",
			Function: ai.FunctionCall{Name: "read", Arguments: json.RawMessage(`{"path":"data/job.go"}`)},
		}},
	})
	st.AppendMessage(ai.Message{
		Role:       ai.RoleTool,
		ToolCallID: "call_heavy_01",
		Content:    heavyPayload,
	})

	// Step 1: Immediate consumption turn (no subsequent RoleAssistant yet) MUST stay 100% verbatim!
	asmConsume, _ := ag.assembleModelMessagesWithMetrics()
	var consumedToolContent string
	for _, m := range asmConsume {
		if m.Role == ai.RoleTool && m.ToolCallID == "call_heavy_01" {
			consumedToolContent = m.Content
			break
		}
	}
	if consumedToolContent != heavyPayload {
		t.Fatalf("expected heavy tool output to remain 100%% verbatim on immediate consumption turn, got len=%d vs %d", len(consumedToolContent), len(heavyPayload))
	}

	// Step 2: Model responds with next assistant turn -> heavy output has now been consumed,
	// so on the very next prompt assembly it MUST immediately condense to ~420t structural digest!
	st.AppendMessage(ai.Message{
		Role: ai.RoleAssistant,
		ToolCalls: []ai.ToolCall{{
			ID:       "call_small_next",
			Type:     "function",
			Function: ai.FunctionCall{Name: "bash", Arguments: json.RawMessage(`{}`)},
		}},
	})
	st.AppendMessage(ai.Message{
		Role:       ai.RoleTool,
		ToolCallID: "call_small_next",
		Content:    "git status clean",
	})

	asmPost, _ := ag.assembleModelMessagesWithMetrics()
	var condensedContent string
	for _, m := range asmPost {
		if m.Role == ai.RoleTool && m.ToolCallID == "call_heavy_01" {
			condensedContent = m.Content
			break
		}
	}
	if !strings.HasPrefix(condensedContent, heavyDigestHeaderPrefix) {
		t.Fatalf("expected post-consumption heavy digest header, got:\n%s", condensedContent)
	}
	if !utf8.ValidString(condensedContent) {
		t.Fatalf("condensed digest contains invalid UTF-8 sequence")
	}
	if tok := compaction.EstimateTextTokens(condensedContent); tok > 480 {
		t.Fatalf("expected condensed digest around <= 420t (margin 480), got %d tokens", tok)
	}
	for _, want := range []string{"# Job Export Pipeline Specification", "data/job.go:105", "iterateJobsForExport", "restore_observation(call_id=\"call_heavy_01\")", "SUMMARY: total_rows=320"} {
		if !strings.Contains(condensedContent, want) {
			t.Fatalf("expected condensed digest to retain structural anchor %q, got:\n%s", want, condensedContent)
		}
	}

	// Step 3: restore_observation still recovers middle lines losslessly from SessionTree.
	restoreTool, ok := reg.Get("restore_observation")
	if !ok {
		t.Fatalf("expected restore_observation registered")
	}
	res, err := restoreTool.Execute(&tools.ToolContext{Context: context.Background()}, json.RawMessage(`{"call_id":"call_heavy_01","start_line":150,"end_line":170}`))
	if err != nil || res.IsError || !strings.Contains(res.Content, "verbose trace row 155") {
		t.Fatalf("expected restore_observation to recover exact middle lines, err=%v res=%+v", err, res)
	}
}

func TestE4Apex_MonotonicAcrossCompactionAndLegacyStateSafe(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "apex_persist.db"))
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	prov := &mockProvider{
		chatHandlers: []func(req *ai.ChatRequest) []ai.StreamChunk{
			func(req *ai.ChatRequest) []ai.StreamChunk {
				return []ai.StreamChunk{{DeltaText: `{"ledger_events":[],"handoff_notes":"compacted mid session"}`}}
			},
		},
	}

	sessID := "apex-persist-sess"
	ag := NewAgent(sessID, "worker", prov, "claude-4-sonnet", tools.NewRegistry())
	ag.SetSystemPrompt("Base sys prompt")
	ag.SetContextWindow(12000) // Soft limit = 9600 so Epoch 1 advances cleanly during test
	ag.SetAutoCompactThreshold(0.80)
	ag.SetStorage(store)
	st, err := session.NewSessionTree(sessID, store)
	if err != nil {
		t.Fatalf("NewSessionTree() error = %v", err)
	}
	ag.SetSessionTree(st)

	st.AppendMessage(ai.NewUserMessage("Run multi-step refactoring"))
	toolPayload := strings.Repeat("detailed compilation and test diagnostic line\n", 45)
	for i := 0; i < 20; i++ {
		cid := fmt.Sprintf("call_comp_%02d", i)
		st.AppendMessage(ai.Message{
			Role: ai.RoleAssistant,
			ToolCalls: []ai.ToolCall{{
				ID:       cid,
				Type:     "function",
				Function: ai.FunctionCall{Name: "bash", Arguments: json.RawMessage(`{}`)},
			}},
		})
		st.AppendMessage(ai.Message{
			Role:       ai.RoleTool,
			ToolCallID: cid,
			Content:    fmt.Sprintf("step=%02d\n%s", i, toolPayload),
		})
		_, _ = ag.assembleModelMessagesWithMetrics()
	}

	ag.mu.RLock()
	preEpochID := ag.adaptiveEpoch.EpochID
	preCommitTurn := ag.adaptiveEpoch.EpochCommitTurn
	ag.mu.RUnlock()
	if preEpochID < 1 || preCommitTurn <= 0 {
		t.Fatalf("expected pre-compaction adaptive Epoch >= 1 and commitTurn > 0, got ep=%d commit=%d", preEpochID, preCommitTurn)
	}

	// Compact drops earlier turns -> priorToolTurnOffset rises.
	if _, err := ag.Compact(context.Background(), ""); err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	_, priorAfterCompact, _ := st.GetLinearState()
	asmPostCompact, metaPostCompact := ag.assembleModelMessagesWithMetrics()
	if len(asmPostCompact) == 0 {
		t.Fatalf("expected non-empty post-compaction assembled messages")
	}
	ag.mu.RLock()
	postCommitTurn := ag.adaptiveEpoch.EpochCommitTurn
	ag.mu.RUnlock()
	if postCommitTurn < preCommitTurn || postCommitTurn < priorAfterCompact {
		t.Fatalf("epochCommitTurn must stay monotonic and >= priorToolTurnOffset (%d): pre=%d post=%d", priorAfterCompact, preCommitTurn, postCommitTurn)
	}

	// Cold reload must restore persisted adaptive_epoch_state seamlessly.
	reloaded := NewAgent(sessID, "worker", prov, "claude-4-sonnet", tools.NewRegistry())
	reloaded.SetSystemPrompt("Base sys prompt")
	reloaded.SetContextWindow(12000)
	reloaded.SetAutoCompactThreshold(0.80)
	reloadedTree, err := session.NewSessionTree(sessID, store)
	if err != nil {
		t.Fatalf("reload SessionTree error = %v", err)
	}
	reloaded.SetStorage(store)
	reloaded.SetSessionTree(reloadedTree)

	reloaded.mu.RLock()
	reloadedState := reloaded.adaptiveEpoch
	reloaded.mu.RUnlock()
	if reloadedState.EpochID != metaPostCompact.epochID || reloadedState.EpochCommitTurn != postCommitTurn {
		t.Fatalf("expected cold reload to restore adaptiveEpoch (ep=%d, commit=%d), got %+v", metaPostCompact.epochID, postCommitTurn, reloadedState)
	}

	// Corrupt or legacy adaptive_epoch_state document must be ignored safely without panicking.
	if err := store.Commit(context.Background(), func(tx storage.Transaction) error {
		return tx.SetDocument(sessID, adaptiveEpochDocKey, []byte(`{"schema_version":999,"epoch_id":-5,"epoch_commit_turn":-10`))
	}); err != nil {
		t.Fatalf("seed corrupt adaptive_epoch_state error = %v", err)
	}
	safeAgent := NewAgent(sessID, "worker", prov, "claude-4-sonnet", tools.NewRegistry())
	safeTree, _ := session.NewSessionTree(sessID, store)
	safeAgent.SetStorage(store)
	safeAgent.SetSessionTree(safeTree)
	asmSafe, _ := safeAgent.assembleModelMessagesWithMetrics()
	if len(asmSafe) == 0 {
		t.Fatalf("expected assembly to succeed gracefully despite corrupt adaptive_epoch_state")
	}
}

func TestE4Apex_CalibratedInputTokensTriggersReliefAndHeavy8KB(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "calib.db"))
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	defer func() { _ = store.Close() }()

	sessID := "apex-calib-heavy8k"
	prov := &mockProvider{}
	ag := NewAgent(sessID, "worker", prov, "claude-4-sonnet", tools.NewRegistry())
	ag.SetSystemPrompt("Base sys prompt")
	ag.SetContextWindow(12000)
	ag.SetAutoCompactThreshold(0.80)
	ag.SetStorage(store)

	st, err := session.NewSessionTree(sessID, store)
	if err != nil {
		t.Fatalf("NewSessionTree() error = %v", err)
	}
	ag.SetSessionTree(st)
	st.AppendMessage(ai.NewUserMessage("Inspect 8KB Go source and check pressure"))

	var sb strings.Builder
	sb.WriteString("package demo\n\n// Auto-generated source block for heavy-hitter check.\n")
	for i := 0; sb.Len() < 8000; i++ {
		fmt.Fprintf(&sb, "func handler%03d(ctx context.Context, req *Request) (*Response, error) { return &Response{ID: req.ID, Code: %d}, nil }\n", i, i)
	}
	code8KB := sb.String()
	if len(code8KB) < 8000 || len(code8KB) > 9000 {
		t.Fatalf("expected ~8KB code payload, got %d bytes", len(code8KB))
	}

	st.AppendMessage(ai.Message{
		Role: ai.RoleAssistant,
		ToolCalls: []ai.ToolCall{{
			ID:       "call_heavy_8k",
			Type:     "function",
			Function: ai.FunctionCall{Name: "read_file", Arguments: json.RawMessage(`{"path":"demo.go"}`)},
		}},
	})
	st.AppendMessage(ai.Message{
		Role:       ai.RoleTool,
		ToolCallID: "call_heavy_8k",
		Content:    code8KB,
	})

	// Consumption window: latest 8KB tool output must remain verbatim.
	asm1, _ := ag.assembleModelMessagesWithMetrics()
	for _, m := range asm1 {
		if m.ToolCallID == "call_heavy_8k" && m.Content != code8KB {
			t.Fatalf("expected 8KB tool output to stay verbatim during consumption turn, got len=%d", len(m.Content))
		}
	}

	// Next turn consumes call_heavy_8k -> folded post-consumption even at ~8KB code size.
	st.AppendMessage(ai.Message{
		Role: ai.RoleAssistant,
		ToolCalls: []ai.ToolCall{{
			ID:       "call_next_small",
			Type:     "function",
			Function: ai.FunctionCall{Name: "bash", Arguments: json.RawMessage(`{}`)},
		}},
	})
	st.AppendMessage(ai.Message{
		Role:       ai.RoleTool,
		ToolCallID: "call_next_small",
		Content:    "ok",
	})

	asm2, _ := ag.assembleModelMessagesWithMetrics()
	var folded8K bool
	for _, m := range asm2 {
		if m.ToolCallID == "call_heavy_8k" {
			if strings.Contains(m.Content, heavyDigestHeaderPrefix) && strings.Contains(m.Content, `restore_observation(call_id="call_heavy_8k")`) {
				folded8K = true
			} else {
				t.Fatalf("expected ~8KB code tool output to fold post-consumption, got prefix=%q", m.Content[:min(80, len(m.Content))])
			}
		}
	}
	if !folded8K {
		t.Fatalf("call_heavy_8k message not found in assembled messages")
	}

	// Closed-loop calibration from observed API input_tokens:
	// Turn 1: est=2000, actual=4500 (includes ~2.5k upstream overhead)
	// Turn 2: est=4000, actual=7500 -> marginal delta = 3000/2000 = 1.5x
	ag.RecordObservedInputTokens(2000, 4500)
	ag.RecordObservedInputTokens(4000, 7500)

	ag.mu.RLock()
	stCalib := ag.adaptiveEpoch
	ag.mu.RUnlock()
	if stCalib.TokenScale < 1.49 || stCalib.TokenScale > 1.51 {
		t.Fatalf("expected marginal TokenScale ~= 1.5, got %v", stCalib.TokenScale)
	}
	if got := CalibrateContextTokens(6000, stCalib); got != 10500 {
		t.Fatalf("CalibrateContextTokens(6000) = %d, want 10500", got)
	}

	// Verify calibration state survives SQLite cold reload.
	reloaded := NewAgent(sessID, "worker", prov, "claude-4-sonnet", tools.NewRegistry())
	reloadedTree, err := session.NewSessionTree(sessID, store)
	if err != nil {
		t.Fatalf("reload SessionTree error = %v", err)
	}
	reloaded.SetStorage(store)
	reloaded.SetSessionTree(reloadedTree)

	reloaded.mu.RLock()
	reloadedCalib := reloaded.adaptiveEpoch
	reloaded.mu.RUnlock()
	if reloadedCalib.LastObservedInputTokens != 7500 || reloadedCalib.LastObservedEstTokens != 4000 || reloadedCalib.TokenScale != stCalib.TokenScale {
		t.Fatalf("expected calibration fields restored across reload, got %+v", reloadedCalib)
	}
}
