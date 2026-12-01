package qoder

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"gp/internal/ai"
)

func inferQoderModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" {
		return false
	}
	if strings.Contains(m, "qoder") || strings.Contains(m, "qcorder") {
		return true
	}
	if _, ok := qoderCatalog[m]; ok {
		return true
	}
	if _, ok := qoderAliases[m]; ok {
		return true
	}
	switch m {
	case "auto", "ultimate", "fast", "efficient", "performance",
		"smodel", "cmodel", "qmodel", "qmodel_latest", "qmodel_38max", "qfmodel", "q37fmodel",
		"kmodel_latest", "kmodel", "gmodel", "gfmodel", "gm51model", "dmodel", "dfmodel", "mmodel":
		return true
	}
	return false
}

func init() {
	ai.RegisterThinkingProfileMatcher(func(providerID, modelName string) (ai.ThinkingProfile, bool) {
		p := strings.ToLower(strings.TrimSpace(providerID))
		if p == "qoder" || p == "qcorder" || inferQoderModel(modelName) {
			return ThinkingProfileForModel(modelName), true
		}
		return ai.ThinkingProfile{}, false
	})

	ai.RegisterContextWindowMatcher(func(providerID, modelName string) (int64, bool) {
		p := strings.ToLower(strings.TrimSpace(providerID))
		if p == "qoder" || p == "qcorder" || inferQoderModel(modelName) {
			return ContextWindowForModel(modelName), true
		}
		return 0, false
	})

	ai.RegisterProviderPlugin(ai.ProviderPlugin{
		ID:          "qoder",
		Aliases:     []string{"qcorder"},
		DisplayName: "Qoder",
		DefaultURL:  "https://api.qoder.com/v1",
		KeyHint:     "pt-... or Qoder API Key",
		EnvKeys:     []string{"QODER_PERSONAL_ACCESS_TOKEN", "QODER_PAT", "QODER_API_KEY", "QCORDER_API_KEY"},
		DefaultModels: []string{
			"auto",
			"ultimate",
			"fast",
			"efficient",
			"smodel",
			"cmodel",
			"qmodel_38max",
			"qfmodel",
			"qmodel_latest",
			"kmodel_latest",
			"gmodel",
			"gfmodel",
			"dmodel",
			"dfmodel",
			"mmodel",
		},
		InferModel: inferQoderModel,
		MatchCredential: func(apiKey, baseURL, model string) bool {
			if strings.HasPrefix(strings.TrimSpace(apiKey), "pt-") {
				return true
			}
			return baseURL == "" || baseURL == "https://api.qoder.com/v1"
		},
		NewProvider: func(apiKey, baseURL string) ai.Provider {
			return NewProvider(apiKey)
		},
		FetchModels:         fetchQoderModels,
		FetchModelsDetailed: fetchQoderModelsDetailed,
	})
}

func fetchQoderModels(apiKey, baseURL string) ([]string, error) {
	detailed, err := fetchQoderModelsDetailed(apiKey, baseURL)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(detailed))
	for _, m := range detailed {
		ids = append(ids, m.ID)
	}
	return ids, nil
}

func fetchQoderModelsDetailed(apiKey, baseURL string) ([]ai.ModelInfo, error) {
	endpoints := []string{
		"https://api.qoder.com/api/v1/forward/models",
		"https://api.qoder.com/api/v1/cloud/models",
	}
	if strings.TrimSpace(baseURL) != "" {
		endpoints = append(endpoints, strings.TrimRight(baseURL, "/")+"/models")
	}

	client := &http.Client{Timeout: 4 * time.Second}
	for _, ep := range endpoints {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep, nil)
		if err != nil {
			cancel()
			continue
		}
		req.Header.Set("Authorization", "Bearer "+apiKey)
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			continue
		}
		raw, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		cancel()
		if resp.StatusCode != http.StatusOK || readErr != nil {
			continue
		}
		models, parseErr := ai.ParseModelsPayload(raw)
		if parseErr != nil || len(models) == 0 {
			continue
		}
		for i := range models {
			if models[i].ContextWindow <= 0 {
				if meta, ok := LookupModelMeta(models[i].ID); ok && meta.MaxInputTokens > 0 {
					models[i].ContextWindow = int64(meta.MaxInputTokens)
				}
			}
		}
		return models, nil
	}
	return nil, fmt.Errorf("qoder: no models returned")
}
