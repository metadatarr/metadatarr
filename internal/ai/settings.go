package ai

import (
	"context"
	"strconv"

	"github.com/metadatarr/metadatarr/internal/settings"
)

// SettingsConfig reads the AI configuration from the settings.
func SettingsConfig(st *settings.Service) ConfigFunc {
	return func(ctx context.Context) (Config, error) {
		cfg := Config{Models: map[string]string{}}
		var err error
		if cfg.APIKey, err = st.GetSecret(ctx, settings.KeyOpenRouterAPIKey); err != nil {
			return cfg, err
		}
		get := func(key string) string {
			if err != nil {
				return ""
			}
			var v string
			v, err = st.Get(ctx, key)
			return v
		}
		cfg.BaseURL = get(settings.KeyOpenRouterBaseURL)
		cfg.Models[CaseTranslate] = get(settings.KeyAIModelTranslate)
		cfg.Models[CaseWeb] = get(settings.KeyAIModelWeb)
		cfg.Models[CaseDraft] = get(settings.KeyAIModelDraft)
		cfg.Models[CaseLogo] = get(settings.KeyAIModelLogo)
		cfg.Models[CaseSubtitle] = get(settings.KeyAIModelSubtitle)
		cfg.WebSearch = get(settings.KeyAIWebSearch) != "off"
		cfg.WebMaxResults, _ = strconv.Atoi(get(settings.KeyAIWebMaxResults))
		return cfg, err
	}
}
