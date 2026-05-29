package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"ai-bot/internal/ai"
	"ai-bot/internal/bot"
	"ai-bot/internal/config"
	"ai-bot/internal/payment"
	"ai-bot/internal/storage"
	"ai-bot/internal/telegram"
	"ai-bot/internal/webhooks"
)

func main() {
	logger := log.New(os.Stdout, "", log.LstdFlags|log.Lmsgprefix)
	if err := run(logger); err != nil && !errors.Is(err, context.Canceled) {
		logger.Printf("fatal: %v", err)
		os.Exit(1)
	}
}

func run(logger *log.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := connectStore(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		return err
	}

	aiClient, err := ai.New(cfg)
	if err != nil {
		return err
	}

	tg := telegram.New(cfg.TelegramToken, cfg.TelegramAPIBaseURL)
	providers := paymentProviders(cfg)

	appBot := bot.New(cfg, tg, aiClient, store, providers, logger)
	webhookServer := webhooks.New(cfg, store, tg, providers, logger)

	errCh := make(chan error, 2)
	go func() {
		logger.Printf("webhook server listening on %s", cfg.HTTPAddr)
		errCh <- webhookServer.Run(ctx)
	}()
	go func() {
		logger.Printf("telegram polling started")
		errCh <- appBot.Run(ctx)
	}()

	err = <-errCh
	stop()
	return err
}

func connectStore(ctx context.Context, cfg config.Config, logger *log.Logger) (*storage.Store, error) {
	attempts := cfg.DBConnectAttempts
	if attempts < 1 {
		attempts = 1
	}
	delay := cfg.DBConnectDelay
	if delay <= 0 {
		delay = 2 * time.Second
	}

	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		store, err := storage.New(ctx, cfg.DatabaseURL)
		if err == nil {
			if attempt > 1 {
				logger.Printf("database connection established after %d attempts", attempt)
			}
			return store, nil
		}
		lastErr = err
		logger.Printf("database is not ready yet, attempt %d/%d: %v", attempt, attempts, err)

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return nil, lastErr
}

func paymentProviders(cfg config.Config) map[payment.ProviderName]payment.Provider {
	providers := make(map[payment.ProviderName]payment.Provider)
	if cfg.PallyToken != "" {
		providers[payment.ProviderPally] = payment.NewPallyClient(
			cfg.PallyToken,
			cfg.PallyShopID,
			cfg.PallyBaseURL,
			cfg.RequestTimeout,
		)
	}
	if cfg.HeleketMerchantID != "" && cfg.HeleketAPIKey != "" {
		providers[payment.ProviderHeleket] = payment.NewHeleketClient(
			cfg.HeleketMerchantID,
			cfg.HeleketAPIKey,
			cfg.HeleketBaseURL,
			cfg.HeleketToCurrency,
			cfg.HeleketNetwork,
			cfg.RequestTimeout,
		)
	}
	if cfg.CryptoPayToken != "" {
		providers[payment.ProviderCryptoBot] = payment.NewCryptoBotClient(
			cfg.CryptoPayToken,
			cfg.CryptoPayBaseURL,
			cfg.CryptoPayFiat,
			cfg.CryptoPayAsset,
			cfg.CryptoPayUseCrypto,
			cfg.RequestTimeout,
		)
	}
	return providers
}
