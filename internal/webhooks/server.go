package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"ai-bot/internal/config"
	"ai-bot/internal/payment"
	"ai-bot/internal/storage"
	"ai-bot/internal/telegram"
)

type Server struct {
	cfg       config.Config
	store     *storage.Store
	tg        *telegram.Client
	pally     *payment.PallyClient
	heleket   *payment.HeleketClient
	cryptoBot *payment.CryptoBotClient
	logger    *log.Logger
}

func New(cfg config.Config, store *storage.Store, tg *telegram.Client, providers map[payment.ProviderName]payment.Provider, logger *log.Logger) *Server {
	server := &Server{
		cfg:    cfg,
		store:  store,
		tg:     tg,
		logger: logger,
	}
	if provider, ok := providers[payment.ProviderPally].(*payment.PallyClient); ok {
		server.pally = provider
	}
	if provider, ok := providers[payment.ProviderHeleket].(*payment.HeleketClient); ok {
		server.heleket = provider
	}
	if provider, ok := providers[payment.ProviderCryptoBot].(*payment.CryptoBotClient); ok {
		server.cryptoBot = provider
	}
	return server
}

func (s *Server) Run(ctx context.Context) error {
	httpServer := &http.Server{
		Addr:              s.cfg.HTTPAddr,
		Handler:           s.routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
	}()

	err := httpServer.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	register := func(path string, handler http.HandlerFunc) {
		mux.HandleFunc(path, handler)
		if s.cfg.WebhookBasePath != "" {
			mux.HandleFunc(s.cfg.WebhookBasePath+path, handler)
		}
	}

	register("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	register("/payment/return", s.simplePaymentPage)
	register("/payment/success", s.simplePaymentPage)
	register("/webhooks/pally", s.handlePally)
	register("/webhooks/heleket", s.handleHeleket)
	register("/webhooks/cryptobot", s.handleCryptoBot)
	register("/webhooks/cryptobot/", s.handleCryptoBot)
	return mux
}

func (s *Server) simplePaymentPage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("Платеж обрабатывается. Вернитесь в Telegram-бота."))
}

func (s *Server) handlePally(w http.ResponseWriter, r *http.Request) {
	if s.pally == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	orderID, paid, err := s.pally.VerifyPostback(r.Form)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	raw, _ := json.Marshal(r.Form)
	status := "failed"
	if paid {
		status = "paid"
	}
	s.activatePayment(w, r, orderID, status, raw)
}

func (s *Server) handleHeleket(w http.ResponseWriter, r *http.Request) {
	if s.heleket == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "read body failed", http.StatusBadRequest)
		return
	}
	webhook, err := s.heleket.ParseWebhook(raw)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	status := webhook.Status
	if webhook.Paid() {
		status = "paid"
	}
	s.activatePayment(w, r, webhook.OrderID, status, raw)
}

func (s *Server) handleCryptoBot(w http.ResponseWriter, r *http.Request) {
	if s.cryptoBot == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.cfg.CryptoPayWebhookSecret != "" {
		plainPath := "/webhooks/cryptobot/" + s.cfg.CryptoPayWebhookSecret
		prefixedPath := s.cfg.WebhookBasePath + plainPath
		if r.URL.Path != plainPath && r.URL.Path != prefixedPath {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "read body failed", http.StatusBadRequest)
		return
	}
	webhook, err := s.cryptoBot.ParseWebhook(raw, r.Header.Get("crypto-pay-api-signature"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	orderID := strings.TrimSpace(webhook.Payload.Payload)
	if orderID == "" {
		http.Error(w, "empty payload", http.StatusBadRequest)
		return
	}
	status := webhook.Payload.Status
	if webhook.Paid() {
		status = "paid"
	}
	s.activatePayment(w, r, orderID, status, raw)
}

func (s *Server) activatePayment(w http.ResponseWriter, r *http.Request, orderID, status string, raw []byte) {
	if strings.TrimSpace(orderID) == "" {
		http.Error(w, "empty order id", http.StatusBadRequest)
		return
	}
	stored, err := s.store.GetPaymentByOrderID(r.Context(), orderID)
	if errors.Is(err, storage.ErrNotFound) {
		http.Error(w, "payment not found", http.StatusNotFound)
		return
	}
	if err != nil {
		s.logger.Printf("get payment %s: %v", orderID, err)
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	if stored.Status == "paid" {
		_, _ = w.Write([]byte("ok"))
		return
	}
	if status == "" {
		status = "unknown"
	}
	if err := s.store.MarkPaymentStatus(r.Context(), orderID, status, raw); err != nil {
		s.logger.Printf("mark payment %s: %v", orderID, err)
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	if status == "paid" {
		if err := s.store.GrantPremium(r.Context(), stored.TelegramID, stored.PremiumDays); err != nil {
			s.logger.Printf("grant premium %s: %v", orderID, err)
			http.Error(w, "storage error", http.StatusInternalServerError)
			return
		}
		s.notify(r.Context(), "payments", fmt.Sprintf("Webhook подтвердил платеж %s через %s. Premium выдан пользователю %d на %d дней.", orderID, stored.Provider, stored.TelegramID, stored.PremiumDays))
		_ = s.tg.SendMessage(r.Context(), stored.TelegramID, fmt.Sprintf("Оплата получена. Premium активирован на %d дней.", stored.PremiumDays), nil)
	}
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) notify(ctx context.Context, kind, text string) {
	if s.cfg.NotifyChatID == 0 {
		return
	}
	threadID := 0
	switch kind {
	case "payments":
		threadID = s.cfg.NotifyTopicPayments
	case "errors":
		threadID = s.cfg.NotifyTopicErrors
	default:
		threadID = s.cfg.NotifyTopicAdmin
	}
	if err := s.tg.SendMessageToThread(ctx, s.cfg.NotifyChatID, threadID, text, nil); err != nil {
		s.logger.Printf("notify %s: %v", kind, err)
	}
}
