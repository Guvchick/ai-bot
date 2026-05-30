package bot

import (
	"fmt"
	"strconv"
	"strings"

	"ai-bot/internal/payment"
	"ai-bot/internal/storage"
	"ai-bot/internal/telegram"
)

const (
	cbUserHome          = "u:home"
	cbUserStatus        = "u:status"
	cbUserBuy           = "u:buy"
	cbUserInfo          = "u:info"
	cbUserTrial         = "u:trial"
	cbUserPaymentCheck  = "u:paycheck"
	cbUserPaymentReview = "u:payreview"

	cbInfoPrefix = "info:"

	cbAdminPrefix          = "a:"
	cbAdminHome            = "a:home"
	cbAdminStats           = "a:stats"
	cbAdminUsers           = "a:users"
	cbAdminUserSearch      = "a:user:search"
	cbAdminUserViewPrefix  = "a:user:view:"
	cbAdminUserGrantPrefix = "a:user:premium:"
	cbAdminPayments        = "a:payments"
	cbAdminPaymentsPending = "a:payments:pending"
	cbAdminPaymentSearch   = "a:payment:search"
	cbAdminPaymentView     = "a:pay:view:"
	cbAdminPaymentOK       = "a:pay:ok:"
	cbAdminPaymentReject   = "a:pay:reject:"
	cbAdminProviders       = "a:providers"
	cbAdminProviderToggle  = "a:provider:toggle:"
	cbAdminBackups         = "a:backups"
	cbAdminBackupCreate    = "a:backup:create"
	cbAdminBackupList      = "a:backup:list"
	cbAdminBackupRestore   = "a:backup:restore:"
	cbAdminBackupConfirm   = "a:backup:confirm:"
	cbAdminNotifyTest      = "a:notify:test"
)

func markup(rows ...[]telegram.InlineKeyboardButton) telegram.InlineKeyboardMarkup {
	return telegram.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func row(buttons ...telegram.InlineKeyboardButton) []telegram.InlineKeyboardButton {
	return buttons
}

func btn(text, callbackData string) telegram.InlineKeyboardButton {
	return telegram.InlineKeyboardButton{Text: text, CallbackData: callbackData}
}

func urlBtn(text, url string) telegram.InlineKeyboardButton {
	return telegram.InlineKeyboardButton{Text: text, URL: url}
}

func mainKeyboard(admin bool) telegram.InlineKeyboardMarkup {
	rows := [][]telegram.InlineKeyboardButton{
		row(btn("💎 Подписка", cbUserBuy), btn("👤 Профиль", cbUserStatus)),
		row(btn("🎁 Пробный период", cbUserTrial), btn("ℹ️ Инфо", cbUserInfo)),
		row(btn("🔎 Проверить оплату", cbUserPaymentCheck)),
	}
	if admin {
		rows = append(rows, row(btn("⚙️ Админка", cbAdminHome)))
	}
	return telegram.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func adminKeyboard() telegram.InlineKeyboardMarkup {
	return markup(
		row(btn("📊 Статистика", cbAdminStats), btn("👥 Пользователи", cbAdminUsers)),
		row(btn("💳 Платежи", cbAdminPayments), btn("🔌 Платежки", cbAdminProviders)),
		row(btn("💾 Бэкапы", cbAdminBackups), btn("🔔 Тест", cbAdminNotifyTest)),
		row(btn("🏠 Главное меню", cbUserHome)),
	)
}

func adminUsersKeyboard() telegram.InlineKeyboardMarkup {
	return markup(
		row(btn("🔎 Поиск пользователя", cbAdminUserSearch)),
		row(btn("📊 Статистика", cbAdminStats)),
		row(btn("⬅️ Назад", cbAdminHome)),
	)
}

func adminUserCardKeyboard(userID int64) telegram.InlineKeyboardMarkup {
	id := strconv.FormatInt(userID, 10)
	return markup(
		row(btn("+30 дней Premium", cbAdminUserGrantPrefix+id+":30")),
		row(btn("+7 дней Premium", cbAdminUserGrantPrefix+id+":7")),
		row(btn("⬅️ Назад", cbAdminUsers)),
	)
}

func adminUserSearchKeyboard(users []storage.User) telegram.InlineKeyboardMarkup {
	var rows [][]telegram.InlineKeyboardButton
	for _, user := range users {
		rows = append(rows, row(btn(userLabel(user), cbAdminUserViewPrefix+strconv.FormatInt(user.TelegramID, 10))))
	}
	rows = append(rows, row(btn("⬅️ Назад", cbAdminUsers)))
	return telegram.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func adminPaymentsKeyboard() telegram.InlineKeyboardMarkup {
	return markup(
		row(btn("⏳ Pending платежи", cbAdminPaymentsPending)),
		row(btn("🔎 Найти по order_id", cbAdminPaymentSearch)),
		row(btn("⬅️ Назад", cbAdminHome)),
	)
}

func pendingPaymentsKeyboard(payments []storage.Payment) telegram.InlineKeyboardMarkup {
	var rows [][]telegram.InlineKeyboardButton
	for _, paymentRow := range payments {
		rows = append(rows, row(btn(paymentLabel(paymentRow), cbAdminPaymentView+paymentRow.OrderID)))
	}
	rows = append(rows, row(btn("⬅️ Назад", cbAdminPayments)))
	return telegram.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func adminProvidersKeyboard(settings []storage.ProviderSetting) telegram.InlineKeyboardMarkup {
	var rows [][]telegram.InlineKeyboardButton
	for _, setting := range settings {
		rows = append(rows, row(btn(fmt.Sprintf("%s %s", toggleIcon(setting.Enabled), setting.Provider), cbAdminProviderToggle+setting.Provider)))
	}
	rows = append(rows, row(btn("⬅️ Назад", cbAdminHome)))
	return telegram.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func backupsText() string {
	return "Бэкапы\n\nJSON-снимки основных таблиц хранятся в базе. Перед восстановлением лучше создать свежий бэкап."
}

func adminBackupsKeyboard() telegram.InlineKeyboardMarkup {
	return markup(
		row(btn("💾 Создать бэкап", cbAdminBackupCreate)),
		row(btn("📦 Список бэкапов", cbAdminBackupList)),
		row(btn("⬅️ Назад", cbAdminHome)),
	)
}

func backupListKeyboard(backups []storage.Backup) telegram.InlineKeyboardMarkup {
	var rows [][]telegram.InlineKeyboardButton
	for _, backup := range backups {
		text := fmt.Sprintf("#%d %s", backup.ID, backup.CreatedAt.Format("02.01 15:04"))
		rows = append(rows, row(btn(text, cbAdminBackupRestore+strconv.FormatInt(backup.ID, 10))))
	}
	rows = append(rows, row(btn("⬅️ Назад", cbAdminBackups)))
	return telegram.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func backupRestoreAskPanel(idText string) (string, telegram.InlineKeyboardMarkup) {
	return "Восстановление перезапишет совпадающие записи из снимка. Продолжить?", markup(
		row(btn("Да, восстановить", cbAdminBackupConfirm+idText)),
		row(btn("Отмена", cbAdminBackups)),
	)
}

func infoKeyboard() telegram.InlineKeyboardMarkup {
	return markup(
		row(btn("Правила", cbInfoPrefix+"rules"), btn("Приватность", cbInfoPrefix+"privacy")),
		row(btn("Оферта", cbInfoPrefix+"offer"), btn("Поддержка", cbInfoPrefix+"support")),
		row(btn("🏠 Меню", cbUserHome)),
	)
}

func paymentCheckKeyboard() telegram.InlineKeyboardMarkup {
	return markup(
		row(btn("🔄 Обновить", cbUserPaymentCheck), btn("🧾 Ручная проверка", cbUserPaymentReview)),
		row(btn("💎 Подписка", cbUserBuy), btn("🏠 Меню", cbUserHome)),
	)
}

func paymentAdminKeyboard(orderID string) telegram.InlineKeyboardMarkup {
	return markup(
		row(btn("✅ Подтвердить", cbAdminPaymentOK+orderID)),
		row(btn("❌ Отклонить", cbAdminPaymentReject+orderID)),
		row(btn("💳 К платежам", cbAdminPayments)),
	)
}

func paymentCardKeyboard(paymentRow storage.Payment) telegram.InlineKeyboardMarkup {
	rows := [][]telegram.InlineKeyboardButton{}
	if paymentRow.Status != "paid" {
		rows = append(rows, row(btn("✅ Подтвердить", cbAdminPaymentOK+paymentRow.OrderID)))
		rows = append(rows, row(btn("❌ Отклонить", cbAdminPaymentReject+paymentRow.OrderID)))
	}
	rows = append(rows, row(btn("💳 К платежам", cbAdminPayments)))
	return telegram.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func welcomeText() string {
	return "AI-бот\n\nПишите запрос обычным сообщением. Бот ответит сразу: текст, идеи, перевод, редактура — без выбора режима."
}

func providerButtonText(provider payment.ProviderName) string {
	switch provider {
	case payment.ProviderPally:
		return "Оплатить через Pally"
	case payment.ProviderHeleket:
		return "Оплатить через Heleket"
	case payment.ProviderCryptoBot:
		return "Оплатить через CryptoBot"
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

func paymentLabel(paymentRow storage.Payment) string {
	return fmt.Sprintf("%s · %s · %s %s", paymentRow.Status, paymentRow.Provider, paymentRow.Amount, paymentRow.Currency)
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
