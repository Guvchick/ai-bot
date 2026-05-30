package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	TelegramToken      string
	TelegramAPIBaseURL string
	DatabaseURL        string
	DBConnectAttempts  int
	DBConnectDelay     time.Duration

	AIProvider             string
	RequestTimeout         time.Duration
	MaxInputChars          int
	FreeContextMessages    int
	PremiumContextMessages int
	ContextMessageMaxChars int

	DeepSeekAPIKey  string
	DeepSeekBaseURL string
	DeepSeekModel   string

	GroqAPIKey  string
	GroqBaseURL string
	GroqModel   string

	MistralAPIKey  string
	MistralBaseURL string
	MistralModel   string

	OpenRouterAPIKey      string
	OpenRouterBaseURL     string
	OpenRouterModel       string
	OpenRouterHTTPReferer string
	OpenRouterTitle       string

	GeminiAPIKey         string
	GeminiBaseURL        string
	GeminiModel          string
	GeminiThinkingBudget int
	GeminiThinkingLevel  string

	FreeDailyLimit       int
	SubscriptionAmount   string
	SubscriptionCurrency string
	SubscriptionStars    int
	PremiumDays          int
	TrialDays            int

	PublicBaseURL   string
	WebhookBasePath string
	HTTPAddr        string

	PallyToken   string
	PallyShopID  string
	PallyBaseURL string

	HeleketMerchantID string
	HeleketAPIKey     string
	HeleketBaseURL    string
	HeleketCurrency   string
	HeleketToCurrency string
	HeleketNetwork    string

	CryptoPayToken         string
	CryptoPayBaseURL       string
	CryptoPayWebhookSecret string
	CryptoPayFiat          string
	CryptoPayAsset         string
	CryptoPayUseCrypto     bool

	SupportText string
	TermsText   string
	RulesText   string
	PrivacyText string
	OfferText   string

	AdminIDs            []int64
	NotifyChatID        int64
	NotifyTopicUsers    int
	NotifyTopicPayments int
	NotifyTopicAdmin    int
	NotifyTopicBackups  int
	NotifyTopicErrors   int
}

func Load() (Config, error) {
	cfg := Config{
		TelegramToken:      env("TELEGRAM_BOT_TOKEN", ""),
		TelegramAPIBaseURL: env("TELEGRAM_API_BASE_URL", "https://api.telegram.org"),
		DatabaseURL:        env("DATABASE_URL", ""),
		DBConnectAttempts:  envInt("DB_CONNECT_ATTEMPTS", 30),
		DBConnectDelay:     time.Duration(envInt("DB_CONNECT_DELAY_SECONDS", 2)) * time.Second,

		AIProvider:             strings.ToLower(env("AI_PROVIDER", "gemini")),
		RequestTimeout:         time.Duration(envInt("REQUEST_TIMEOUT_SECONDS", 45)) * time.Second,
		MaxInputChars:          envInt("MAX_INPUT_CHARS", 4000),
		FreeContextMessages:    envInt("FREE_CONTEXT_MESSAGES", 5),
		PremiumContextMessages: envInt("PREMIUM_CONTEXT_MESSAGES", 20),
		ContextMessageMaxChars: envInt("CONTEXT_MESSAGE_MAX_CHARS", 1200),

		DeepSeekAPIKey:  env("DEEPSEEK_API_KEY", ""),
		DeepSeekBaseURL: env("DEEPSEEK_BASE_URL", "https://api.deepseek.com"),
		DeepSeekModel:   env("DEEPSEEK_MODEL", "deepseek-v4-flash"),

		GroqAPIKey:  env("GROQ_API_KEY", ""),
		GroqBaseURL: env("GROQ_BASE_URL", "https://api.groq.com/openai/v1"),
		GroqModel:   env("GROQ_MODEL", "llama-3.1-8b-instant"),

		MistralAPIKey:  env("MISTRAL_API_KEY", ""),
		MistralBaseURL: env("MISTRAL_BASE_URL", "https://api.mistral.ai/v1"),
		MistralModel:   env("MISTRAL_MODEL", "mistral-small-latest"),

		OpenRouterAPIKey:      env("OPENROUTER_API_KEY", ""),
		OpenRouterBaseURL:     env("OPENROUTER_BASE_URL", "https://openrouter.ai/api/v1"),
		OpenRouterModel:       env("OPENROUTER_MODEL", "openrouter/free"),
		OpenRouterHTTPReferer: env("OPENROUTER_HTTP_REFERER", env("PUBLIC_BASE_URL", "")),
		OpenRouterTitle:       env("OPENROUTER_TITLE", "AI Telegram Bot"),

		GeminiAPIKey:         env("GEMINI_API_KEY", ""),
		GeminiBaseURL:        env("GEMINI_BASE_URL", "https://generativelanguage.googleapis.com"),
		GeminiModel:          env("GEMINI_MODEL", "gemini-flash-latest"),
		GeminiThinkingBudget: envInt("GEMINI_THINKING_BUDGET", 0),
		GeminiThinkingLevel:  strings.ToLower(env("GEMINI_THINKING_LEVEL", "")),

		FreeDailyLimit:       envInt("FREE_DAILY_LIMIT", 10),
		SubscriptionAmount:   env("SUBSCRIPTION_AMOUNT", "149.00"),
		SubscriptionCurrency: strings.ToUpper(env("SUBSCRIPTION_CURRENCY", "RUB")),
		SubscriptionStars:    envInt("SUBSCRIPTION_STARS", 149),
		PremiumDays:          envInt("PREMIUM_DAYS", 30),
		TrialDays:            envInt("TRIAL_DAYS", 3),

		PublicBaseURL:   strings.TrimRight(env("PUBLIC_BASE_URL", ""), "/"),
		WebhookBasePath: normalizePathPrefix(env("WEBHOOK_BASE_PATH", "/ai-bot")),
		HTTPAddr:        env("HTTP_ADDR", ":8080"),

		PallyToken:   env("PALLY_TOKEN", ""),
		PallyShopID:  env("PALLY_SHOP_ID", ""),
		PallyBaseURL: env("PALLY_BASE_URL", "https://pal24.pro"),

		HeleketMerchantID: env("HELEKET_MERCHANT_ID", ""),
		HeleketAPIKey:     env("HELEKET_API_KEY", ""),
		HeleketBaseURL:    env("HELEKET_BASE_URL", "https://api.heleket.com"),
		HeleketCurrency:   strings.ToUpper(env("HELEKET_CURRENCY", "RUB")),
		HeleketToCurrency: strings.ToUpper(env("HELEKET_TO_CURRENCY", "USDT")),
		HeleketNetwork:    env("HELEKET_NETWORK", ""),

		CryptoPayToken:         env("CRYPTO_PAY_TOKEN", ""),
		CryptoPayBaseURL:       env("CRYPTO_PAY_BASE_URL", "https://pay.crypt.bot"),
		CryptoPayWebhookSecret: env("CRYPTO_PAY_WEBHOOK_SECRET", ""),
		CryptoPayFiat:          strings.ToUpper(env("CRYPTO_PAY_FIAT", "RUB")),
		CryptoPayAsset:         strings.ToUpper(env("CRYPTO_PAY_ASSET", "USDT")),
		CryptoPayUseCrypto:     envBool("CRYPTO_PAY_USE_CRYPTO", false),

		SupportText: env("SUPPORT_TEXT", "Напишите администратору бота по вопросам оплаты и доступа."),
		TermsText:   env("TERMS_TEXT", "Подписка открывает безлимитные AI-запросы на 30 дней. Возвраты и поддержка обрабатываются владельцем бота."),
		RulesText:   env("RULES_TEXT", "Правила сервиса: используйте бота законно, не отправляйте чужие персональные данные без основания и не нарушайте права третьих лиц."),
		PrivacyText: env("PRIVACY_TEXT", "Политика конфиденциальности: бот хранит Telegram ID, username, счетчики запросов, статусы подписки и платежей для работы сервиса."),
		OfferText:   env("OFFER_TEXT", "Оферта: оплата подписки открывает безлимитные AI-запросы на указанный период. Фактические условия задает владелец бота."),

		AdminIDs:            envInt64List("ADMIN_IDS"),
		NotifyChatID:        envInt64("NOTIFY_CHAT_ID", 0),
		NotifyTopicUsers:    envInt("NOTIFY_TOPIC_USERS", 0),
		NotifyTopicPayments: envInt("NOTIFY_TOPIC_PAYMENTS", 0),
		NotifyTopicAdmin:    envInt("NOTIFY_TOPIC_ADMIN", 0),
		NotifyTopicBackups:  envInt("NOTIFY_TOPIC_BACKUPS", 0),
		NotifyTopicErrors:   envInt("NOTIFY_TOPIC_ERRORS", 0),
	}

	var missing []string
	if cfg.TelegramToken == "" {
		missing = append(missing, "TELEGRAM_BOT_TOKEN")
	}
	if cfg.DatabaseURL == "" {
		missing = append(missing, "DATABASE_URL")
	}
	if len(missing) > 0 {
		return cfg, fmt.Errorf("missing required env vars: %s", strings.Join(missing, ", "))
	}
	if cfg.FreeDailyLimit < 1 {
		return cfg, errors.New("FREE_DAILY_LIMIT must be greater than zero")
	}
	if cfg.PremiumDays < 1 {
		return cfg, errors.New("PREMIUM_DAYS must be greater than zero")
	}
	if cfg.MaxInputChars < 100 {
		return cfg, errors.New("MAX_INPUT_CHARS must be at least 100")
	}
	if cfg.FreeContextMessages < 0 {
		return cfg, errors.New("FREE_CONTEXT_MESSAGES cannot be negative")
	}
	if cfg.PremiumContextMessages < 0 {
		return cfg, errors.New("PREMIUM_CONTEXT_MESSAGES cannot be negative")
	}
	if cfg.ContextMessageMaxChars < 100 {
		return cfg, errors.New("CONTEXT_MESSAGE_MAX_CHARS must be at least 100")
	}
	return cfg, nil
}

func env(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}

func envInt(key string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func envInt64(key string, fallback int64) int64 {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return fallback
	}
	return parsed
}

func envInt64List(key string) []int64 {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	result := make([]int64, 0, len(parts))
	for _, part := range parts {
		parsed, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err == nil {
			result = append(result, parsed)
		}
	}
	return result
}

func envBool(key string, fallback bool) bool {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func normalizePathPrefix(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "/" {
		return ""
	}
	value = "/" + strings.Trim(value, "/")
	return value
}
