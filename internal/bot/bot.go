package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"ai-bot/internal/ai"
	"ai-bot/internal/config"
	"ai-bot/internal/payment"
	"ai-bot/internal/storage"
	"ai-bot/internal/telegram"
)

const (
	modeAdminUserSearch    = "admin_user_search"
	modeAdminPaymentSearch = "admin_payment_search"
)

var oldReplyKeyboardLabels = map[string]bool{
	"✍️ Рерайт":        true,
	"🌐 Перевод":        true,
	"💎 Подписка":       true,
	"📊 Профиль":        true,
	"ℹ️ Инфо":          true,
	"🎁 Пробный период": true,
	"⚙️ Админка":       true,
}

type Bot struct {
	cfg       config.Config
	tg        *telegram.Client
	ai        ai.Client
	store     *storage.Store
	providers map[payment.ProviderName]payment.Provider
	admins    map[int64]bool
	pending   map[int64]pendingAction
	mu        sync.Mutex
	logger    *log.Logger
}

type pendingAction struct {
	Mode      string
	CreatedAt time.Time
}

func New(cfg config.Config, tg *telegram.Client, aiClient ai.Client, store *storage.Store, providers map[payment.ProviderName]payment.Provider, logger *log.Logger) *Bot {
	admins := make(map[int64]bool, len(cfg.AdminIDs))
	for _, id := range cfg.AdminIDs {
		admins[id] = true
	}
	return &Bot{
		cfg:       cfg,
		tg:        tg,
		ai:        aiClient,
		store:     store,
		providers: providers,
		admins:    admins,
		pending:   make(map[int64]pendingAction),
		logger:    logger,
	}
}

func (b *Bot) Run(ctx context.Context) error {
	offset := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		updates, err := b.tg.GetUpdates(ctx, offset, 50)
		if err != nil {
			b.logger.Printf("telegram getUpdates: %v", err)
			sleep(ctx, 2*time.Second)
			continue
		}
		for _, update := range updates {
			if update.UpdateID >= offset {
				offset = update.UpdateID + 1
			}
			b.handleUpdate(ctx, update)
		}
	}
}

func (b *Bot) handleUpdate(ctx context.Context, update telegram.Update) {
	if update.CallbackQuery != nil {
		b.handleCallback(ctx, update.CallbackQuery)
		return
	}
	if update.PreCheckoutQuery != nil {
		b.handlePreCheckout(ctx, update.PreCheckoutQuery)
		return
	}
	if update.Message != nil {
		b.handleMessage(ctx, update.Message)
	}
}

func (b *Bot) handleCallback(ctx context.Context, query *telegram.CallbackQuery) {
	_ = b.tg.AnswerCallbackQuery(ctx, query.ID, "", false)
	_ = b.trackUser(ctx, query.From)

	if query.Message == nil {
		return
	}
	chatID := query.Message.Chat.ID
	userID := query.From.ID
	data := strings.TrimSpace(query.Data)

	switch {
	case data == "u:home":
		b.editOrSend(ctx, query, welcomeText(), mainKeyboard(b.isAdmin(userID)))
	case data == "u:status":
		text, err := b.statusText(ctx, userID)
		if err != nil {
			text = "Не смог получить профиль."
		}
		b.editOrSend(ctx, query, text, mainKeyboard(b.isAdmin(userID)))
	case data == "u:buy":
		b.handleBuy(ctx, chatID, userID)
	case data == "u:info":
		b.editOrSend(ctx, query, "Информация", infoKeyboard())
	case data == "u:trial":
		text := b.trialText(ctx, userID)
		b.editOrSend(ctx, query, text, mainKeyboard(b.isAdmin(userID)))
	case data == "u:paycheck":
		text, markup := b.paymentCheckPanel(ctx, userID)
		b.editOrSend(ctx, query, text, markup)
	case data == "u:payreview":
		b.handlePaymentReviewRequest(ctx, chatID, userID)
	case strings.HasPrefix(data, "info:"):
		text := b.infoItemText(ctx, strings.TrimPrefix(data, "info:"))
		b.editOrSend(ctx, query, text, mainKeyboard(b.isAdmin(userID)))
	case data == "a:home":
		b.requireAdmin(ctx, query, func() { b.editOrSend(ctx, query, "Админ-панель", adminKeyboard()) })
	case data == "a:stats":
		b.requireAdmin(ctx, query, func() { b.handleAdminStats(ctx, chatID) })
	case data == "a:users":
		b.requireAdmin(ctx, query, func() { b.handleAdminUsers(ctx, chatID) })
	case data == "a:user:search":
		b.requireAdmin(ctx, query, func() {
			b.setPending(userID, pendingAction{Mode: modeAdminUserSearch, CreatedAt: time.Now()})
			b.editOrSend(ctx, query, "Отправьте Telegram ID, username или имя пользователя для поиска.", adminKeyboard())
		})
	case strings.HasPrefix(data, "a:user:view:"):
		b.requireAdmin(ctx, query, func() { b.handleAdminUserCard(ctx, chatID, strings.TrimPrefix(data, "a:user:view:")) })
	case strings.HasPrefix(data, "a:user:premium:"):
		b.requireAdmin(ctx, query, func() { b.handleAdminGrantPremium(ctx, chatID, data) })
	case data == "a:payments":
		b.requireAdmin(ctx, query, func() { b.handleAdminPayments(ctx, chatID) })
	case data == "a:payments:pending":
		b.requireAdmin(ctx, query, func() { b.handlePendingPayments(ctx, chatID) })
	case data == "a:payment:search":
		b.requireAdmin(ctx, query, func() {
			b.setPending(userID, pendingAction{Mode: modeAdminPaymentSearch, CreatedAt: time.Now()})
			b.editOrSend(ctx, query, "Отправьте order_id платежа.", adminKeyboard())
		})
	case strings.HasPrefix(data, "a:pay:ok:"):
		b.requireAdmin(ctx, query, func() { b.handleAdminApprovePayment(ctx, chatID, userID, strings.TrimPrefix(data, "a:pay:ok:")) })
	case strings.HasPrefix(data, "a:pay:reject:"):
		b.requireAdmin(ctx, query, func() { b.handleAdminRejectPayment(ctx, chatID, strings.TrimPrefix(data, "a:pay:reject:")) })
	case data == "a:providers":
		b.requireAdmin(ctx, query, func() { b.handleAdminProviders(ctx, chatID) })
	case strings.HasPrefix(data, "a:provider:toggle:"):
		b.requireAdmin(ctx, query, func() { b.handleProviderToggle(ctx, chatID, strings.TrimPrefix(data, "a:provider:toggle:")) })
	case data == "a:backups":
		b.requireAdmin(ctx, query, func() { b.handleAdminBackups(ctx, chatID) })
	case data == "a:backup:create":
		b.requireAdmin(ctx, query, func() { b.handleBackupCreate(ctx, chatID, userID) })
	case data == "a:backup:list":
		b.requireAdmin(ctx, query, func() { b.handleBackupList(ctx, chatID) })
	case strings.HasPrefix(data, "a:backup:restore:"):
		b.requireAdmin(ctx, query, func() { b.handleBackupRestoreAsk(ctx, chatID, strings.TrimPrefix(data, "a:backup:restore:")) })
	case strings.HasPrefix(data, "a:backup:confirm:"):
		b.requireAdmin(ctx, query, func() { b.handleBackupRestore(ctx, chatID, userID, strings.TrimPrefix(data, "a:backup:confirm:")) })
	case data == "a:notify:test":
		b.requireAdmin(ctx, query, func() { b.handleNotifyTest(ctx, chatID) })
	default:
		_ = b.tg.SendMessage(ctx, chatID, "Кнопка устарела. Откройте меню заново.", mainKeyboard(b.isAdmin(userID)))
	}
}

func (b *Bot) handleMessage(ctx context.Context, msg *telegram.Message) {
	if msg.From == nil {
		return
	}
	userID := msg.From.ID
	chatID := msg.Chat.ID
	_ = b.trackUser(ctx, *msg.From)

	if msg.SuccessfulPayment != nil {
		b.handleSuccessfulPayment(ctx, msg)
		return
	}

	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return
	}

	if action, ok := b.popPending(userID); ok {
		b.handlePendingText(ctx, chatID, userID, action, text)
		return
	}

	if command, args, ok := parseCommand(text); ok {
		b.handleCommand(ctx, chatID, userID, command, args)
		return
	}
	if oldReplyKeyboardLabels[text] {
		b.clearReplyKeyboard(ctx, chatID)
		_ = b.tg.SendMessage(ctx, chatID, welcomeText(), mainKeyboard(b.isAdmin(userID)))
		return
	}
	b.processPrompt(ctx, chatID, userID, text)
}

func (b *Bot) handlePendingText(ctx context.Context, chatID, userID int64, action pendingAction, text string) {
	switch action.Mode {
	case modeAdminUserSearch:
		if !b.isAdmin(userID) {
			return
		}
		b.handleAdminUserSearch(ctx, chatID, text)
	case modeAdminPaymentSearch:
		if !b.isAdmin(userID) {
			return
		}
		b.handleAdminPaymentCard(ctx, chatID, text)
	}
}

func (b *Bot) handleCommand(ctx context.Context, chatID, userID int64, command, args string) {
	switch command {
	case "start", "help":
		b.clearReplyKeyboard(ctx, chatID)
		_ = b.tg.SendMessage(ctx, chatID, welcomeText(), mainKeyboard(b.isAdmin(userID)))
	case "admin":
		if b.isAdmin(userID) {
			_ = b.tg.SendMessage(ctx, chatID, "Админ-панель", adminKeyboard())
		} else {
			_ = b.tg.SendMessage(ctx, chatID, "Нет доступа.", mainKeyboard(false))
		}
	default:
		if args != "" {
			b.processPrompt(ctx, chatID, userID, strings.TrimSpace(command+" "+args))
			return
		}
		_ = b.tg.SendMessage(ctx, chatID, "Напишите запрос обычным сообщением.", mainKeyboard(b.isAdmin(userID)))
	}
}

func (b *Bot) processPrompt(ctx context.Context, chatID, userID int64, text string) {
	if utf8.RuneCountInString(text) > b.cfg.MaxInputChars {
		_ = b.tg.SendMessage(ctx, chatID, fmt.Sprintf("Текст слишком длинный. Лимит: %d символов.", b.cfg.MaxInputChars), mainKeyboard(b.isAdmin(userID)))
		return
	}

	usage, allowed, err := b.store.ConsumeRequest(ctx, userID, b.cfg.FreeDailyLimit)
	if err != nil {
		b.logger.Printf("consume request: %v", err)
		b.notify(ctx, "errors", fmt.Sprintf("Ошибка лимита у %d: %v", userID, err))
		_ = b.tg.SendMessage(ctx, chatID, "Не смог проверить лимит. Попробуйте еще раз.", mainKeyboard(b.isAdmin(userID)))
		return
	}
	if !allowed {
		_ = b.tg.SendMessage(ctx, chatID, fmt.Sprintf("Бесплатный лимит на сегодня закончился: %d/%d. Подписка открывает безлимит.", usage.RequestsToday, usage.FreeLimit), mainKeyboard(b.isAdmin(userID)))
		return
	}

	_ = b.tg.SendChatAction(ctx, chatID, "typing")
	result, err := b.ai.Generate(ctx, text)
	if err != nil {
		b.logger.Printf("ai request: %v", err)
		b.notify(ctx, "errors", fmt.Sprintf("AI ошибка у %d: %v", userID, err))
		if !usage.IsPremium {
			_ = b.store.RefundRequest(ctx, userID)
		}
		_ = b.tg.SendMessage(ctx, chatID, "AI-сервис сейчас не ответил. Запрос не списал, попробуйте еще раз.", mainKeyboard(b.isAdmin(userID)))
		return
	}

	if !usage.IsPremium {
		result = strings.TrimSpace(result) + fmt.Sprintf("\n\nОсталось сегодня: %d/%d", usage.Remaining, usage.FreeLimit)
	}
	if err := b.sendLongMessage(ctx, chatID, result, mainKeyboard(b.isAdmin(userID))); err != nil {
		b.logger.Printf("send result: %v", err)
		return
	}
}

func (b *Bot) handleStatus(ctx context.Context, chatID, userID int64) {
	text, err := b.statusText(ctx, userID)
	if err != nil {
		b.logger.Printf("get user: %v", err)
		_ = b.tg.SendMessage(ctx, chatID, "Не смог получить профиль.", mainKeyboard(b.isAdmin(userID)))
		return
	}
	_ = b.tg.SendMessage(ctx, chatID, text, mainKeyboard(b.isAdmin(userID)))
}

func (b *Bot) statusText(ctx context.Context, userID int64) (string, error) {
	user, err := b.store.GetUser(ctx, userID)
	if err != nil {
		return "", err
	}
	if user.IsPremium {
		until := "без даты окончания"
		if user.PremiumUntil.Valid {
			until = user.PremiumUntil.Time.Format("02.01.2006 15:04")
		}
		return "Профиль\n\nPremium активен\nДо: " + until, nil
	}
	remaining := max(b.cfg.FreeDailyLimit-user.RequestsToday, 0)
	return fmt.Sprintf("Профиль\n\nБесплатные запросы: %d/%d\nОсталось сегодня: %d\nВсего запросов: %d", user.RequestsToday, b.cfg.FreeDailyLimit, remaining, user.TotalRequests), nil
}

func (b *Bot) handleTrial(ctx context.Context, chatID, userID int64) {
	_ = b.tg.SendMessage(ctx, chatID, b.trialText(ctx, userID), mainKeyboard(b.isAdmin(userID)))
}

func (b *Bot) trialText(ctx context.Context, userID int64) string {
	if b.cfg.TrialDays <= 0 {
		return "Пробный период сейчас отключен."
	}
	user, started, err := b.store.StartTrial(ctx, userID, b.cfg.TrialDays)
	if err != nil {
		b.logger.Printf("start trial: %v", err)
		return "Не смог включить пробный период. Попробуйте позже."
	}
	if !started {
		if user.TrialUntil.Valid && user.TrialUntil.Time.After(time.Now()) {
			return "Пробный период уже активен до " + user.TrialUntil.Time.Format("02.01.2006 15:04")
		}
		return "Пробный период уже был использован."
	}
	b.notify(ctx, "users", fmt.Sprintf("Пользователь %d активировал пробный период на %d дней.", userID, b.cfg.TrialDays))
	return fmt.Sprintf("Готово\n\nПробный Premium активирован на %d дней.", b.cfg.TrialDays)
}

func (b *Bot) handleInfo(ctx context.Context, chatID int64) {
	_ = b.tg.SendMessage(ctx, chatID, "Информация", infoKeyboard())
}

func infoKeyboard() telegram.InlineKeyboardMarkup {
	return telegram.InlineKeyboardMarkup{InlineKeyboard: [][]telegram.InlineKeyboardButton{
		{{Text: "Правила", CallbackData: "info:rules"}, {Text: "Приватность", CallbackData: "info:privacy"}},
		{{Text: "Оферта", CallbackData: "info:offer"}, {Text: "Поддержка", CallbackData: "info:support"}},
		{{Text: "Меню", CallbackData: "u:home"}},
	}}
}

func (b *Bot) handleInfoItem(ctx context.Context, chatID, userID int64, key string) {
	_ = b.tg.SendMessage(ctx, chatID, b.infoItemText(ctx, key), mainKeyboard(b.isAdmin(userID)))
}

func (b *Bot) infoItemText(ctx context.Context, key string) string {
	fallbacks := map[string]string{
		"rules":   b.cfg.RulesText,
		"privacy": b.cfg.PrivacyText,
		"offer":   b.cfg.OfferText,
		"support": b.cfg.SupportText,
	}
	text, ok := fallbacks[key]
	if !ok {
		text = b.cfg.TermsText
	}
	value, err := b.store.GetSetting(ctx, "info_"+key, text)
	if err != nil {
		value = text
	}
	return value
}

func (b *Bot) handleBuy(ctx context.Context, chatID, userID int64) {
	description := fmt.Sprintf("Безлимитные AI-запросы на %d дней", b.cfg.PremiumDays)
	var rows [][]telegram.InlineKeyboardButton
	var failed []string

	if b.providerAvailable(ctx, payment.ProviderStars) && b.cfg.SubscriptionStars > 0 {
		orderID, err := payment.NewOrderID(payment.ProviderStars, userID)
		if err != nil {
			failed = append(failed, "Stars")
		} else {
			payload := fmt.Sprintf("stars:%d:%d:%s", userID, b.cfg.PremiumDays, orderID)
			err = b.store.CreatePayment(ctx, storage.CreatePaymentParams{
				OrderID:           orderID,
				Provider:          string(payment.ProviderStars),
				ProviderInvoiceID: "",
				TelegramID:        userID,
				Amount:            strconv.Itoa(b.cfg.SubscriptionStars),
				Currency:          "XTR",
				PremiumDays:       b.cfg.PremiumDays,
				RawResponse:       []byte(`{"source":"telegram_stars"}`),
			})
			if err != nil {
				b.logger.Printf("create stars payment: %v", err)
				failed = append(failed, "Stars")
			} else if err := b.tg.SendInvoice(ctx, chatID, "AI Bot Premium", description, payload, b.cfg.SubscriptionStars); err != nil {
				b.logger.Printf("send stars invoice: %v", err)
				_ = b.store.MarkPaymentStatus(ctx, orderID, "failed", []byte(`{"error":"send_invoice_failed"}`))
				failed = append(failed, "Stars")
			} else {
				b.notify(ctx, "payments", fmt.Sprintf("Создан Stars счет %s для %d", orderID, userID))
			}
		}
	}

	for _, providerName := range []payment.ProviderName{payment.ProviderPally, payment.ProviderHeleket, payment.ProviderCryptoBot} {
		provider := b.providers[providerName]
		if provider == nil || !b.providerAvailable(ctx, providerName) {
			continue
		}
		invoice, err := b.createExternalInvoice(ctx, provider, userID, description)
		if err != nil {
			b.logger.Printf("create %s invoice: %v", providerName, err)
			failed = append(failed, string(providerName))
			continue
		}
		rows = append(rows, []telegram.InlineKeyboardButton{{
			Text: providerButtonText(providerName),
			URL:  invoice.CheckoutURL,
		}})
		b.notify(ctx, "payments", fmt.Sprintf("Создан счет %s через %s для %d", invoice.OrderID, providerName, userID))
	}
	rows = append(rows, []telegram.InlineKeyboardButton{{Text: "Проверить оплату", CallbackData: "u:paycheck"}})
	rows = append(rows, []telegram.InlineKeyboardButton{{Text: "Меню", CallbackData: "u:home"}})

	if len(rows) > 1 {
		_ = b.tg.SendMessage(ctx, chatID, fmt.Sprintf("Подписка\n\nPremium на %d дней\nСтоимость: %s %s", b.cfg.PremiumDays, b.cfg.SubscriptionAmount, b.cfg.SubscriptionCurrency), telegram.InlineKeyboardMarkup{InlineKeyboard: rows})
	} else if b.cfg.SubscriptionStars > 0 && b.providerAvailable(ctx, payment.ProviderStars) {
		_ = b.tg.SendMessage(ctx, chatID, "Счет Stars отправлен выше.", telegram.InlineKeyboardMarkup{InlineKeyboard: rows})
	} else {
		_ = b.tg.SendMessage(ctx, chatID, "Платежные провайдеры сейчас отключены или не настроены.", mainKeyboard(b.isAdmin(userID)))
	}
	if len(failed) > 0 {
		b.logger.Printf("payment providers failed for user %d: %s", userID, strings.Join(failed, ", "))
	}
}

func (b *Bot) createExternalInvoice(ctx context.Context, provider payment.Provider, userID int64, description string) (payment.Invoice, error) {
	orderID, err := payment.NewOrderID(provider.Name(), userID)
	if err != nil {
		return payment.Invoice{}, err
	}
	prefix := strings.Trim(b.cfg.WebhookBasePath, "/")
	webhookPath := prefix + "/webhooks/" + string(provider.Name())
	if provider.Name() == payment.ProviderCryptoBot && b.cfg.CryptoPayWebhookSecret != "" {
		webhookPath += "/" + b.cfg.CryptoPayWebhookSecret
	}
	invoice, err := provider.CreateInvoice(ctx, payment.CreateInvoiceRequest{
		OrderID:     orderID,
		TelegramID:  userID,
		Amount:      b.cfg.SubscriptionAmount,
		Currency:    b.cfg.SubscriptionCurrency,
		Description: description,
		ReturnURL:   payment.JoinURL(b.cfg.PublicBaseURL, prefix+"/payment/return"),
		SuccessURL:  payment.JoinURL(b.cfg.PublicBaseURL, prefix+"/payment/success"),
		WebhookURL:  payment.JoinURL(b.cfg.PublicBaseURL, webhookPath),
		PremiumDays: b.cfg.PremiumDays,
	})
	if err != nil {
		return payment.Invoice{}, err
	}
	if err := b.store.CreatePayment(ctx, storage.CreatePaymentParams{
		OrderID:           invoice.OrderID,
		Provider:          string(invoice.Provider),
		ProviderInvoiceID: invoice.ProviderInvoiceID,
		TelegramID:        userID,
		Amount:            b.cfg.SubscriptionAmount,
		Currency:          b.cfg.SubscriptionCurrency,
		PremiumDays:       b.cfg.PremiumDays,
		CheckoutURL:       invoice.CheckoutURL,
		RawResponse:       invoice.RawResponse,
	}); err != nil {
		return payment.Invoice{}, err
	}
	return invoice, nil
}

func (b *Bot) handlePaymentCheck(ctx context.Context, chatID, userID int64) {
	text, markup := b.paymentCheckPanel(ctx, userID)
	_ = b.tg.SendMessage(ctx, chatID, text, markup)
}

func (b *Bot) paymentCheckPanel(ctx context.Context, userID int64) (string, telegram.InlineKeyboardMarkup) {
	paymentRow, err := b.store.LatestPaymentForUser(ctx, userID)
	if errors.Is(err, storage.ErrNotFound) {
		return "Платежей пока нет.\n\nОткройте подписку и создайте счет.", mainKeyboard(b.isAdmin(userID))
	}
	if err != nil {
		b.logger.Printf("latest payment: %v", err)
		return "Не смог проверить платеж.", mainKeyboard(b.isAdmin(userID))
	}
	if paymentRow.Status == "paid" {
		return "Оплата дошла\n\nPremium уже активирован.", mainKeyboard(b.isAdmin(userID))
	}
	statusText := "Еще жду подтверждение от платежной системы."
	if paymentRow.Status == "failed" || paymentRow.Status == "rejected" {
		statusText = "Платеж не подтвержден. Можно создать новый счет."
	}
	rows := [][]telegram.InlineKeyboardButton{
		{{Text: "Обновить", CallbackData: "u:paycheck"}, {Text: "Ручная проверка", CallbackData: "u:payreview"}},
		{{Text: "Подписка", CallbackData: "u:buy"}, {Text: "Меню", CallbackData: "u:home"}},
	}
	return fmt.Sprintf("Платеж\n\nСтатус: %s\nНомер: %s\n\n%s", paymentRow.Status, paymentRow.OrderID, statusText), telegram.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func (b *Bot) handlePaymentReviewRequest(ctx context.Context, chatID, userID int64) {
	paymentRow, err := b.store.LatestPaymentForUser(ctx, userID)
	if errors.Is(err, storage.ErrNotFound) {
		_ = b.tg.SendMessage(ctx, chatID, "Платежей пока нет.", mainKeyboard(b.isAdmin(userID)))
		return
	}
	if err != nil {
		b.logger.Printf("latest payment: %v", err)
		_ = b.tg.SendMessage(ctx, chatID, "Не смог открыть платеж.", mainKeyboard(b.isAdmin(userID)))
		return
	}
	text := paymentText(paymentRow) + "\n\nПользователь запросил ручную проверку."
	b.notifyWithMarkup(ctx, "payments", text, paymentAdminKeyboard(paymentRow.OrderID))
	_ = b.tg.SendMessage(ctx, chatID, "Отправил на ручную проверку.", mainKeyboard(b.isAdmin(userID)))
}

func (b *Bot) handlePreCheckout(ctx context.Context, query *telegram.PreCheckoutQuery) {
	payload, err := parseStarsPayload(query.InvoicePayload)
	if err != nil || payload.TelegramID != query.From.ID {
		_ = b.tg.AnswerPreCheckoutQuery(ctx, query.ID, false, "Не удалось проверить счет.")
		return
	}
	if query.Currency != "XTR" || query.TotalAmount != b.cfg.SubscriptionStars {
		_ = b.tg.AnswerPreCheckoutQuery(ctx, query.ID, false, "Сумма счета изменилась. Создайте счет заново.")
		return
	}
	if _, err := b.store.GetPaymentByOrderID(ctx, payload.OrderID); err != nil {
		_ = b.tg.AnswerPreCheckoutQuery(ctx, query.ID, false, "Счет не найден. Создайте счет заново.")
		return
	}
	_ = b.tg.AnswerPreCheckoutQuery(ctx, query.ID, true, "")
}

func (b *Bot) handleSuccessfulPayment(ctx context.Context, msg *telegram.Message) {
	userID := msg.From.ID
	chatID := msg.Chat.ID
	payload, err := parseStarsPayload(msg.SuccessfulPayment.InvoicePayload)
	if err != nil || payload.TelegramID != userID {
		_ = b.tg.SendMessage(ctx, chatID, "Платеж прошел, но payload не распознан. Напишите в поддержку.", mainKeyboard(b.isAdmin(userID)))
		return
	}
	raw, _ := json.Marshal(msg.SuccessfulPayment)
	if _, err := b.store.GetPaymentByOrderID(ctx, payload.OrderID); errors.Is(err, storage.ErrNotFound) {
		_ = b.store.CreatePayment(ctx, storage.CreatePaymentParams{
			OrderID:           payload.OrderID,
			Provider:          string(payment.ProviderStars),
			ProviderInvoiceID: msg.SuccessfulPayment.TelegramPaymentChargeID,
			TelegramID:        userID,
			Amount:            strconv.Itoa(msg.SuccessfulPayment.TotalAmount),
			Currency:          msg.SuccessfulPayment.Currency,
			PremiumDays:       payload.Days,
			RawResponse:       raw,
		})
	}
	if err := b.store.MarkPaymentStatus(ctx, payload.OrderID, "paid", raw); err != nil {
		b.logger.Printf("mark stars paid: %v", err)
		_ = b.tg.SendMessage(ctx, chatID, "Платеж получен, но доступ не выдан автоматически. Напишите в поддержку.", mainKeyboard(b.isAdmin(userID)))
		return
	}
	if err := b.store.GrantPremium(ctx, userID, payload.Days); err != nil {
		b.logger.Printf("grant premium: %v", err)
		_ = b.tg.SendMessage(ctx, chatID, "Платеж получен, но доступ не выдан автоматически. Напишите в поддержку.", mainKeyboard(b.isAdmin(userID)))
		return
	}
	b.notify(ctx, "payments", fmt.Sprintf("Stars платеж %s оплачен. Premium выдан пользователю %d на %d дней.", payload.OrderID, userID, payload.Days))
	_ = b.tg.SendMessage(ctx, chatID, fmt.Sprintf("Оплата дошла\n\nPremium активирован на %d дней.", payload.Days), mainKeyboard(b.isAdmin(userID)))
}

func (b *Bot) handleAdminStats(ctx context.Context, chatID int64) {
	stats, err := b.store.GetStats(ctx)
	if err != nil {
		_ = b.tg.SendMessage(ctx, chatID, "Не смог получить статистику.", adminKeyboard())
		return
	}
	var revenue []string
	for currency, amount := range stats.RevenueByCurrency {
		revenue = append(revenue, amount+" "+currency)
	}
	sort.Strings(revenue)
	if len(revenue) == 0 {
		revenue = append(revenue, "0")
	}
	text := fmt.Sprintf(
		"Статистика\n\nПользователей: %d\nPremium: %d\nTrial активен: %d\nЗапросов сегодня: %d\nЗапросов всего: %d\nПлатежей pending: %d\nПлатежей paid: %d\nВыручка: %s",
		stats.TotalUsers, stats.PremiumUsers, stats.TrialUsers, stats.RequestsToday, stats.TotalRequests, stats.PendingPayments, stats.PaidPayments, strings.Join(revenue, ", "),
	)
	_ = b.tg.SendMessage(ctx, chatID, text, adminKeyboard())
}

func (b *Bot) handleAdminUsers(ctx context.Context, chatID int64) {
	rows := [][]telegram.InlineKeyboardButton{
		{{Text: "🔎 Поиск пользователя", CallbackData: "a:user:search"}},
		{{Text: "📊 Статистика", CallbackData: "a:stats"}},
		{{Text: "Назад", CallbackData: "a:home"}},
	}
	_ = b.tg.SendMessage(ctx, chatID, "Пользователи", telegram.InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (b *Bot) handleAdminUserSearch(ctx context.Context, chatID int64, query string) {
	users, err := b.store.SearchUsers(ctx, query, 10)
	if err != nil {
		_ = b.tg.SendMessage(ctx, chatID, "Ошибка поиска пользователей.", adminKeyboard())
		return
	}
	if len(users) == 0 {
		_ = b.tg.SendMessage(ctx, chatID, "Ничего не найдено.", adminKeyboard())
		return
	}
	var rows [][]telegram.InlineKeyboardButton
	for _, user := range users {
		rows = append(rows, []telegram.InlineKeyboardButton{{
			Text:         userLabel(user),
			CallbackData: "a:user:view:" + strconv.FormatInt(user.TelegramID, 10),
		}})
	}
	rows = append(rows, []telegram.InlineKeyboardButton{{Text: "Назад", CallbackData: "a:users"}})
	_ = b.tg.SendMessage(ctx, chatID, "Результаты поиска:", telegram.InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (b *Bot) handleAdminUserCard(ctx context.Context, chatID int64, idText string) {
	userID, err := strconv.ParseInt(idText, 10, 64)
	if err != nil {
		_ = b.tg.SendMessage(ctx, chatID, "Некорректный Telegram ID.", adminKeyboard())
		return
	}
	user, err := b.store.GetUser(ctx, userID)
	if err != nil {
		_ = b.tg.SendMessage(ctx, chatID, "Пользователь не найден.", adminKeyboard())
		return
	}
	rows := [][]telegram.InlineKeyboardButton{
		{{Text: "+30 дней Premium", CallbackData: fmt.Sprintf("a:user:premium:%d:30", userID)}},
		{{Text: "+7 дней Premium", CallbackData: fmt.Sprintf("a:user:premium:%d:7", userID)}},
		{{Text: "Назад", CallbackData: "a:users"}},
	}
	_ = b.tg.SendMessage(ctx, chatID, userCardText(user), telegram.InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (b *Bot) handleAdminGrantPremium(ctx context.Context, chatID int64, data string) {
	parts := strings.Split(data, ":")
	if len(parts) != 5 {
		_ = b.tg.SendMessage(ctx, chatID, "Некорректная кнопка.", adminKeyboard())
		return
	}
	userID, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		_ = b.tg.SendMessage(ctx, chatID, "Некорректный пользователь.", adminKeyboard())
		return
	}
	days, err := strconv.Atoi(parts[4])
	if err != nil {
		_ = b.tg.SendMessage(ctx, chatID, "Некорректный срок.", adminKeyboard())
		return
	}
	if err := b.store.GrantPremium(ctx, userID, days); err != nil {
		_ = b.tg.SendMessage(ctx, chatID, "Не смог выдать Premium.", adminKeyboard())
		return
	}
	b.notify(ctx, "admin", fmt.Sprintf("Админ выдал Premium пользователю %d на %d дней.", userID, days))
	_ = b.tg.SendMessage(ctx, chatID, fmt.Sprintf("Premium выдан пользователю %d на %d дней.", userID, days), adminKeyboard())
	_ = b.tg.SendMessage(ctx, userID, fmt.Sprintf("Администратор активировал Premium на %d дней.", days), nil)
}

func (b *Bot) handleAdminPayments(ctx context.Context, chatID int64) {
	rows := [][]telegram.InlineKeyboardButton{
		{{Text: "⏳ Pending платежи", CallbackData: "a:payments:pending"}},
		{{Text: "🔎 Найти по order_id", CallbackData: "a:payment:search"}},
		{{Text: "Назад", CallbackData: "a:home"}},
	}
	_ = b.tg.SendMessage(ctx, chatID, "Платежи", telegram.InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (b *Bot) handlePendingPayments(ctx context.Context, chatID int64) {
	payments, err := b.store.ListPendingPayments(ctx, 10)
	if err != nil {
		_ = b.tg.SendMessage(ctx, chatID, "Не смог получить платежи.", adminKeyboard())
		return
	}
	if len(payments) == 0 {
		_ = b.tg.SendMessage(ctx, chatID, "Pending платежей нет.", adminKeyboard())
		return
	}
	for _, paymentRow := range payments {
		_ = b.tg.SendMessage(ctx, chatID, paymentText(paymentRow), paymentAdminKeyboard(paymentRow.OrderID))
	}
}

func (b *Bot) handleAdminPaymentCard(ctx context.Context, chatID int64, orderID string) {
	paymentRow, err := b.store.GetPaymentByOrderID(ctx, strings.TrimSpace(orderID))
	if errors.Is(err, storage.ErrNotFound) {
		_ = b.tg.SendMessage(ctx, chatID, "Платеж не найден.", adminKeyboard())
		return
	}
	if err != nil {
		_ = b.tg.SendMessage(ctx, chatID, "Ошибка поиска платежа.", adminKeyboard())
		return
	}
	_ = b.tg.SendMessage(ctx, chatID, paymentText(paymentRow), paymentAdminKeyboard(paymentRow.OrderID))
}

func (b *Bot) handleAdminApprovePayment(ctx context.Context, chatID, adminID int64, orderID string) {
	paymentRow, err := b.store.ManualActivatePayment(ctx, orderID, adminID)
	if errors.Is(err, storage.ErrNotFound) {
		_ = b.tg.SendMessage(ctx, chatID, "Платеж не найден.", adminKeyboard())
		return
	}
	if err != nil {
		b.logger.Printf("manual activate payment: %v", err)
		_ = b.tg.SendMessage(ctx, chatID, "Не смог активировать платеж.", adminKeyboard())
		return
	}
	b.notify(ctx, "payments", fmt.Sprintf("Платеж %s вручную отмечен оплаченным админом %d.", orderID, adminID))
	_ = b.tg.SendMessage(ctx, chatID, "Платеж отмечен оплаченным, Premium выдан.", adminKeyboard())
	_ = b.tg.SendMessage(ctx, paymentRow.TelegramID, fmt.Sprintf("Оплата подтверждена. Premium активирован на %d дней.", paymentRow.PremiumDays), nil)
}

func (b *Bot) handleAdminRejectPayment(ctx context.Context, chatID int64, orderID string) {
	paymentRow, err := b.store.GetPaymentByOrderID(ctx, orderID)
	if err != nil {
		_ = b.tg.SendMessage(ctx, chatID, "Платеж не найден.", adminKeyboard())
		return
	}
	if paymentRow.Status == "paid" {
		_ = b.tg.SendMessage(ctx, chatID, "Оплаченный платеж нельзя отклонить через эту кнопку.", adminKeyboard())
		return
	}
	if err := b.store.MarkPaymentStatus(ctx, orderID, "rejected", []byte(`{"source":"manual_admin"}`)); err != nil {
		_ = b.tg.SendMessage(ctx, chatID, "Не смог отклонить платеж.", adminKeyboard())
		return
	}
	b.notify(ctx, "payments", "Платеж "+orderID+" отклонен администратором.")
	_ = b.tg.SendMessage(ctx, chatID, "Платеж отклонен.", adminKeyboard())
}

func (b *Bot) handleAdminProviders(ctx context.Context, chatID int64) {
	settings, err := b.store.GetProviderSettings(ctx, b.configuredProviders())
	if err != nil {
		_ = b.tg.SendMessage(ctx, chatID, "Не смог получить настройки платежек.", adminKeyboard())
		return
	}
	var rows [][]telegram.InlineKeyboardButton
	var lines []string
	for _, setting := range settings {
		state := "выкл"
		if setting.Enabled {
			state = "вкл"
		}
		configured := "не настроен"
		if setting.Configured {
			configured = "настроен"
		}
		lines = append(lines, fmt.Sprintf("%s: %s, %s", setting.Provider, state, configured))
		rows = append(rows, []telegram.InlineKeyboardButton{{
			Text:         fmt.Sprintf("%s %s", toggleIcon(setting.Enabled), setting.Provider),
			CallbackData: "a:provider:toggle:" + setting.Provider,
		}})
	}
	rows = append(rows, []telegram.InlineKeyboardButton{{Text: "Назад", CallbackData: "a:home"}})
	_ = b.tg.SendMessage(ctx, chatID, "Платежки\n\n"+strings.Join(lines, "\n"), telegram.InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (b *Bot) handleProviderToggle(ctx context.Context, chatID int64, provider string) {
	enabled, err := b.store.ToggleProvider(ctx, provider)
	if err != nil {
		_ = b.tg.SendMessage(ctx, chatID, "Не смог переключить платежку.", adminKeyboard())
		return
	}
	b.notify(ctx, "admin", fmt.Sprintf("Платежка %s переключена: %v", provider, enabled))
	b.handleAdminProviders(ctx, chatID)
}

func (b *Bot) handleAdminBackups(ctx context.Context, chatID int64) {
	rows := [][]telegram.InlineKeyboardButton{
		{{Text: "💾 Создать бэкап", CallbackData: "a:backup:create"}},
		{{Text: "📦 Список бэкапов", CallbackData: "a:backup:list"}},
		{{Text: "Назад", CallbackData: "a:home"}},
	}
	_ = b.tg.SendMessage(ctx, chatID, "Бэкапы хранятся в таблице backups как JSON-снимки основных таблиц.", telegram.InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (b *Bot) handleBackupCreate(ctx context.Context, chatID, adminID int64) {
	backup, err := b.store.CreateBackup(ctx, adminID, "")
	if err != nil {
		b.logger.Printf("create backup: %v", err)
		_ = b.tg.SendMessage(ctx, chatID, "Не смог создать бэкап.", adminKeyboard())
		return
	}
	b.notify(ctx, "backups", fmt.Sprintf("Создан бэкап #%d (%s) админом %d.", backup.ID, backup.Label, adminID))
	_ = b.tg.SendMessage(ctx, chatID, fmt.Sprintf("Бэкап создан: #%d\n%s", backup.ID, backup.Label), adminKeyboard())
}

func (b *Bot) handleBackupList(ctx context.Context, chatID int64) {
	backups, err := b.store.ListBackups(ctx, 10)
	if err != nil {
		_ = b.tg.SendMessage(ctx, chatID, "Не смог получить список бэкапов.", adminKeyboard())
		return
	}
	if len(backups) == 0 {
		_ = b.tg.SendMessage(ctx, chatID, "Бэкапов пока нет.", adminKeyboard())
		return
	}
	var rows [][]telegram.InlineKeyboardButton
	for _, backup := range backups {
		rows = append(rows, []telegram.InlineKeyboardButton{{
			Text:         fmt.Sprintf("#%d %s", backup.ID, backup.CreatedAt.Format("02.01 15:04")),
			CallbackData: "a:backup:restore:" + strconv.FormatInt(backup.ID, 10),
		}})
	}
	rows = append(rows, []telegram.InlineKeyboardButton{{Text: "Назад", CallbackData: "a:backups"}})
	_ = b.tg.SendMessage(ctx, chatID, "Выберите бэкап для восстановления:", telegram.InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (b *Bot) handleBackupRestoreAsk(ctx context.Context, chatID int64, idText string) {
	rows := [][]telegram.InlineKeyboardButton{
		{{Text: "Да, восстановить", CallbackData: "a:backup:confirm:" + idText}},
		{{Text: "Отмена", CallbackData: "a:backups"}},
	}
	_ = b.tg.SendMessage(ctx, chatID, "Восстановление перезапишет совпадающие записи из снимка. Продолжить?", telegram.InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (b *Bot) handleBackupRestore(ctx context.Context, chatID, adminID int64, idText string) {
	backupID, err := strconv.ParseInt(idText, 10, 64)
	if err != nil {
		_ = b.tg.SendMessage(ctx, chatID, "Некорректный ID бэкапа.", adminKeyboard())
		return
	}
	if err := b.store.RestoreBackup(ctx, backupID); err != nil {
		b.logger.Printf("restore backup: %v", err)
		_ = b.tg.SendMessage(ctx, chatID, "Не смог восстановить бэкап.", adminKeyboard())
		return
	}
	b.notify(ctx, "backups", fmt.Sprintf("Бэкап #%d восстановлен админом %d.", backupID, adminID))
	_ = b.tg.SendMessage(ctx, chatID, fmt.Sprintf("Бэкап #%d восстановлен.", backupID), adminKeyboard())
}

func (b *Bot) handleNotifyTest(ctx context.Context, chatID int64) {
	b.notify(ctx, "admin", "Тестовое уведомление из админ-панели.")
	_ = b.tg.SendMessage(ctx, chatID, "Тест отправлен.", adminKeyboard())
}

func (b *Bot) sendLongMessage(ctx context.Context, chatID int64, text string, markup any) error {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) == 0 {
		return b.tg.SendMessage(ctx, chatID, "AI вернул пустой ответ.", markup)
	}
	const chunkSize = 3900
	for start := 0; start < len(runes); start += chunkSize {
		end := start + chunkSize
		if end > len(runes) {
			end = len(runes)
		}
		messageMarkup := any(nil)
		if end == len(runes) {
			messageMarkup = markup
		}
		if err := b.tg.SendMessage(ctx, chatID, string(runes[start:end]), messageMarkup); err != nil {
			return err
		}
	}
	return nil
}

func (b *Bot) setPending(userID int64, action pendingAction) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pending[userID] = action
}

func (b *Bot) popPending(userID int64) (pendingAction, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	action, ok := b.pending[userID]
	if ok {
		delete(b.pending, userID)
	}
	if ok && time.Since(action.CreatedAt) > 30*time.Minute {
		return pendingAction{}, false
	}
	return action, ok
}

func (b *Bot) isAdmin(userID int64) bool {
	return b.admins[userID]
}

func (b *Bot) requireAdmin(ctx context.Context, query *telegram.CallbackQuery, fn func()) {
	if !b.isAdmin(query.From.ID) {
		_ = b.tg.AnswerCallbackQuery(ctx, query.ID, "Нет доступа", true)
		return
	}
	fn()
}

func (b *Bot) providerAvailable(ctx context.Context, provider payment.ProviderName) bool {
	configured := b.configuredProviders()[string(provider)]
	if !configured {
		return false
	}
	enabled, err := b.store.IsProviderEnabled(ctx, string(provider))
	if err != nil {
		b.logger.Printf("provider setting %s: %v", provider, err)
		return false
	}
	return enabled
}

func (b *Bot) configuredProviders() map[string]bool {
	return map[string]bool{
		string(payment.ProviderStars):     b.cfg.SubscriptionStars > 0,
		string(payment.ProviderPally):     b.providers[payment.ProviderPally] != nil,
		string(payment.ProviderHeleket):   b.providers[payment.ProviderHeleket] != nil,
		string(payment.ProviderCryptoBot): b.providers[payment.ProviderCryptoBot] != nil,
	}
}

func (b *Bot) trackUser(ctx context.Context, user telegram.User) error {
	_, err := b.store.UpsertUserProfile(ctx, user.ID, user.Username, user.FirstName, user.LastName)
	if err != nil {
		b.logger.Printf("track user %d: %v", user.ID, err)
		return err
	}
	return nil
}

func (b *Bot) notify(ctx context.Context, kind, text string) {
	b.notifyWithMarkup(ctx, kind, text, nil)
}

func (b *Bot) notifyWithMarkup(ctx context.Context, kind, text string, markup any) {
	if b.cfg.NotifyChatID == 0 {
		return
	}
	threadID := 0
	switch kind {
	case "users":
		threadID = b.cfg.NotifyTopicUsers
	case "payments":
		threadID = b.cfg.NotifyTopicPayments
	case "backups":
		threadID = b.cfg.NotifyTopicBackups
	case "errors":
		threadID = b.cfg.NotifyTopicErrors
	default:
		threadID = b.cfg.NotifyTopicAdmin
	}
	if err := b.tg.SendMessageToThread(ctx, b.cfg.NotifyChatID, threadID, text, markup); err != nil {
		b.logger.Printf("notify %s: %v", kind, err)
	}
}

func (b *Bot) editOrSend(ctx context.Context, query *telegram.CallbackQuery, text string, markup any) {
	if query.Message != nil {
		if err := b.tg.EditMessageText(ctx, query.Message.Chat.ID, query.Message.MessageID, text, markup); err == nil {
			return
		}
	}
	if query.Message != nil {
		_ = b.tg.SendMessage(ctx, query.Message.Chat.ID, text, markup)
	}
}

func (b *Bot) clearReplyKeyboard(ctx context.Context, chatID int64) {
	_ = b.tg.SendMessage(ctx, chatID, "Меню обновлено.", telegram.ReplyKeyboardRemove{RemoveKeyboard: true})
}

func parseCommand(text string) (command, args string, ok bool) {
	if !strings.HasPrefix(text, "/") {
		return "", "", false
	}
	parts := strings.Fields(text)
	if len(parts) == 0 {
		return "", "", false
	}
	command = strings.TrimPrefix(parts[0], "/")
	if at := strings.Index(command, "@"); at >= 0 {
		command = command[:at]
	}
	args = strings.TrimSpace(strings.TrimPrefix(text, parts[0]))
	return strings.ToLower(command), args, true
}

func parseTranslateArgs(args string) (targetLanguage, text string, ok bool) {
	args = strings.TrimSpace(args)
	if args == "" {
		return "", "", false
	}
	if before, after, found := strings.Cut(args, "|"); found {
		target := strings.TrimSpace(before)
		body := strings.TrimSpace(after)
		if target == "" || body == "" {
			return "", "", false
		}
		return target, body, true
	}
	if before, after, found := strings.Cut(args, "\n"); found {
		target := strings.TrimSpace(before)
		body := strings.TrimSpace(after)
		if target == "" || body == "" {
			return "", "", false
		}
		return target, body, true
	}
	fields := strings.Fields(args)
	if len(fields) >= 2 && utf8.RuneCountInString(fields[0]) <= 20 {
		return fields[0], strings.TrimSpace(strings.TrimPrefix(args, fields[0])), true
	}
	return "русский", args, true
}

type starsPayload struct {
	TelegramID int64
	Days       int
	OrderID    string
}

func parseStarsPayload(raw string) (starsPayload, error) {
	parts := strings.Split(raw, ":")
	if len(parts) != 4 || parts[0] != "stars" {
		return starsPayload{}, fmt.Errorf("invalid stars payload")
	}
	telegramID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return starsPayload{}, err
	}
	days, err := strconv.Atoi(parts[2])
	if err != nil {
		return starsPayload{}, err
	}
	if parts[3] == "" {
		return starsPayload{}, fmt.Errorf("empty order id")
	}
	return starsPayload{TelegramID: telegramID, Days: days, OrderID: parts[3]}, nil
}

func mainKeyboard(admin bool) telegram.InlineKeyboardMarkup {
	keyboard := [][]telegram.InlineKeyboardButton{
		{{Text: "Подписка", CallbackData: "u:buy"}, {Text: "Профиль", CallbackData: "u:status"}},
		{{Text: "Пробный период", CallbackData: "u:trial"}, {Text: "Инфо", CallbackData: "u:info"}},
		{{Text: "Проверить оплату", CallbackData: "u:paycheck"}},
	}
	if admin {
		keyboard = append(keyboard, []telegram.InlineKeyboardButton{{Text: "Админка", CallbackData: "a:home"}})
	}
	return telegram.InlineKeyboardMarkup{InlineKeyboard: keyboard}
}

func adminKeyboard() telegram.InlineKeyboardMarkup {
	return telegram.InlineKeyboardMarkup{InlineKeyboard: [][]telegram.InlineKeyboardButton{
		{{Text: "📊 Статистика", CallbackData: "a:stats"}, {Text: "👥 Пользователи", CallbackData: "a:users"}},
		{{Text: "💳 Платежи", CallbackData: "a:payments"}, {Text: "🔌 Платежки", CallbackData: "a:providers"}},
		{{Text: "💾 Бэкапы", CallbackData: "a:backups"}, {Text: "🔔 Тест уведомлений", CallbackData: "a:notify:test"}},
	}}
}

func paymentAdminKeyboard(orderID string) telegram.InlineKeyboardMarkup {
	return telegram.InlineKeyboardMarkup{InlineKeyboard: [][]telegram.InlineKeyboardButton{
		{{Text: "✅ Подтвердить", CallbackData: "a:pay:ok:" + orderID}},
		{{Text: "❌ Отклонить", CallbackData: "a:pay:reject:" + orderID}},
	}}
}

func welcomeText() string {
	return "AI-бот\n\nНапишите любой запрос обычным сообщением. Например: «переведи на английский…», «улучши текст…», «придумай пост…»."
}

func providerButtonText(provider payment.ProviderName) string {
	switch provider {
	case payment.ProviderPally:
		return "Оплатить Pally"
	case payment.ProviderHeleket:
		return "Оплатить Heleket"
	case payment.ProviderCryptoBot:
		return "Оплатить CryptoBot"
	default:
		return "Оплатить"
	}
}

func paymentText(paymentRow storage.Payment) string {
	return fmt.Sprintf(
		"Платеж\n\norder_id: %s\nprovider: %s\nuser: %d\namount: %s %s\nstatus: %s\npremium: %d дней\ncreated: %s",
		paymentRow.OrderID,
		paymentRow.Provider,
		paymentRow.TelegramID,
		paymentRow.Amount,
		paymentRow.Currency,
		paymentRow.Status,
		paymentRow.PremiumDays,
		paymentRow.CreatedAt.Format("02.01.2006 15:04"),
	)
}

func userCardText(user storage.User) string {
	parts := []string{
		fmt.Sprintf("Пользователь %d", user.TelegramID),
		"name: " + strings.TrimSpace(user.FirstName.String+" "+user.LastName.String),
		"username: @" + user.Username.String,
		fmt.Sprintf("requests_today: %d", user.RequestsToday),
		fmt.Sprintf("total_requests: %d", user.TotalRequests),
		fmt.Sprintf("premium: %v", user.IsPremium),
		fmt.Sprintf("trial_used: %v", user.TrialUsed),
	}
	if user.PremiumUntil.Valid {
		parts = append(parts, "premium_until: "+user.PremiumUntil.Time.Format("02.01.2006 15:04"))
	}
	if user.TrialUntil.Valid {
		parts = append(parts, "trial_until: "+user.TrialUntil.Time.Format("02.01.2006 15:04"))
	}
	if user.LastSeenAt.Valid {
		parts = append(parts, "last_seen: "+user.LastSeenAt.Time.Format("02.01.2006 15:04"))
	}
	return strings.Join(parts, "\n")
}

func userLabel(user storage.User) string {
	name := strings.TrimSpace(user.FirstName.String + " " + user.LastName.String)
	if user.Username.Valid && user.Username.String != "" {
		name = "@" + user.Username.String + " " + name
	}
	if name == "" {
		name = strconv.FormatInt(user.TelegramID, 10)
	}
	return name
}

func toggleIcon(enabled bool) string {
	if enabled {
		return "✅"
	}
	return "⛔"
}

func sleep(ctx context.Context, duration time.Duration) {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
