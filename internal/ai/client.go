package ai

import (
	"context"
	"errors"
	"fmt"

	"ai-bot/internal/config"
)

type Client interface {
	Generate(ctx context.Context, prompt string) (string, error)
	Rewrite(ctx context.Context, text string) (string, error)
	Translate(ctx context.Context, text string, targetLanguage string) (string, error)
}

func New(cfg config.Config) (Client, error) {
	switch cfg.AIProvider {
	case "deepseek":
		if cfg.DeepSeekAPIKey == "" {
			return nil, errors.New("DEEPSEEK_API_KEY is required when AI_PROVIDER=deepseek")
		}
		return NewDeepSeek(DeepSeekConfig{
			APIKey:  cfg.DeepSeekAPIKey,
			BaseURL: cfg.DeepSeekBaseURL,
			Model:   cfg.DeepSeekModel,
			Timeout: cfg.RequestTimeout,
		}), nil
	case "gemini":
		if cfg.GeminiAPIKey == "" {
			return nil, errors.New("GEMINI_API_KEY is required when AI_PROVIDER=gemini")
		}
		return NewGemini(GeminiConfig{
			APIKey:         cfg.GeminiAPIKey,
			BaseURL:        cfg.GeminiBaseURL,
			Model:          cfg.GeminiModel,
			Timeout:        cfg.RequestTimeout,
			ThinkingBudget: cfg.GeminiThinkingBudget,
			ThinkingLevel:  cfg.GeminiThinkingLevel,
		}), nil
	default:
		return nil, fmt.Errorf("unsupported AI_PROVIDER %q", cfg.AIProvider)
	}
}

func rewriteSystemPrompt() string {
	return "Ты профессиональный редактор. Улучшай текст без изменения фактов, смысла, имен, цифр и намерения автора. Сохраняй язык исходного текста. Верни только улучшенный текст без пояснений."
}

func generalSystemPrompt() string {
	return "Ты полезный AI-ассистент в Telegram. Отвечай по делу, ясно и аккуратно. Если пользователь просит переписать, улучшить, перевести, сократить или придумать текст — выполни задачу без лишних пояснений. Если вопрос общий — дай полезный ответ. Сохраняй факты, имена, числа и смысл, не выдумывай уверенно то, чего не знаешь."
}

func translateSystemPrompt(targetLanguage string) string {
	return fmt.Sprintf("Ты профессиональный переводчик. Переведи текст на %s, сохраняя смысл, тон, структуру, имена, числа и важные нюансы. Верни только перевод без пояснений.", targetLanguage)
}
