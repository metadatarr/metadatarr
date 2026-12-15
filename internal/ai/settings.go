package ai

import (
	"context"
	"strconv"

	"github.com/metadatarr/metadatarr/internal/settings"
)

// SettingsConfig reads the AI configuration from the settings.
func SettingsConfig(st *settings.Service) ConfigFunc {
	return func(ctx context.Context) (Config, error) {
		cfg := Config{Models: map[string]string{}, Defaults: map[string]string{
			CaseTranslate: settings.DefaultAIModelTranslate,
			CaseWeb:       settings.DefaultAIModelWeb,
			CaseLogo:      settings.DefaultAIModelLogo,
			CaseImageText: settings.DefaultAIModelImageText,
		}}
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
		cfg.Models[CaseImageText] = get(settings.KeyAIModelImageText)
		cfg.Reasoning = map[string]string{}
		for st, keys := range map[string][2]string{
			StepPrepare:   {settings.KeyAIModelSubtitlePrepare, settings.KeyAIReasoningSubtitlePrepare},
			StepTranslate: {settings.KeyAIModelSubtitleTranslate, settings.KeyAIReasoningSubtitleTranslate},
			StepReview:    {settings.KeyAIModelSubtitleReview, settings.KeyAIReasoningSubtitleReview},
			StepEscalate:  {settings.KeyAIModelSubtitleEscalate, settings.KeyAIReasoningSubtitleEscalate},
		} {
			cfg.Models[subtitleCase(st)] = get(keys[0])
			if r := get(keys[1]); r != "default" {
				cfg.Reasoning[st] = r
			}
		}
		cfg.ReviewScope = get(settings.KeyAISubtitleReviewScope)
		cfg.Batch = get(settings.KeyAISubtitleBatch) != "off"
		if get(settings.KeyAISubtitleMix) != "custom" {
			cfg.Saver = map[string]string{
				CaseSubtitlePrepare:   settings.DefaultAIModelSubtitleStrong,
				CaseSubtitleTranslate: settings.DefaultAIModelSubtitleCheap,
				CaseSubtitleReview:    settings.DefaultAIModelSubtitleStrong,
				CaseSubtitleEscalate:  settings.DefaultAIModelSubtitleStrong,
			}
		}
		cfg.WebSearch = get(settings.KeyAIWebSearch) != "off"
		cfg.WebMaxResults, _ = strconv.Atoi(get(settings.KeyAIWebMaxResults))
		return cfg, err
	}
}
