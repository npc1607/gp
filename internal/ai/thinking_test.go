package ai

import (
	"slices"
	"testing"
)

func TestResolveAndNormalizeThinkingLevel(t *testing.T) {
	// 1. 通用模型族支持不同档位
	gptProf := ResolveThinkingProfile(nil, "openai", "gpt-5")
	if got := gptProf.OptionIDs(); !slices.Equal(got, []string{"off", "minimal", "low", "medium", "high", "xhigh"}) {
		t.Fatalf("unexpected gpt-5 options: %v", got)
	}
	if got := NormalizeThinkingLevel(gptProf, "max"); got != "xhigh" {
		t.Fatalf("expected max -> xhigh nearest fallback on gpt-5, got %q", got)
	}

	dsProf := ResolveThinkingProfile(nil, "deepseek", "deepseek-reasoner")
	if got := dsProf.OptionIDs(); !slices.Equal(got, []string{"off", "on"}) {
		t.Fatalf("unexpected deepseek-reasoner options: %v", got)
	}
	if got := NormalizeThinkingLevel(dsProf, "high"); got != "on" {
		t.Fatalf("expected high -> on on deepseek-reasoner, got %q", got)
	}
	if got := NormalizeThinkingLevel(dsProf, "none"); got != "off" {
		t.Fatalf("expected none -> off on deepseek-reasoner, got %q", got)
	}
}
