package storage

import (
	"database/sql"
	"time"
)

type User struct {
	TelegramID    int64
	Username      sql.NullString
	FirstName     sql.NullString
	LastName      sql.NullString
	RequestsToday int
	TotalRequests int
	RequestDay    time.Time
	IsPremium     bool
	PremiumUntil  sql.NullTime
	TrialUsed     bool
	TrialUntil    sql.NullTime
	LastSeenAt    sql.NullTime
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

type Usage struct {
	IsPremium     bool
	RequestsToday int
	FreeLimit     int
	Remaining     int
}

type ConversationMessage struct {
	ID         int64
	TelegramID int64
	Role       string
	Content    string
	CreatedAt  time.Time
}

type Payment struct {
	ID                int64
	OrderID           string
	Provider          string
	ProviderInvoiceID string
	TelegramID        int64
	Amount            string
	Currency          string
	Status            string
	PremiumDays       int
	CheckoutURL       string
	CreatedAt         time.Time
	UpdatedAt         time.Time
	PaidAt            sql.NullTime
}

type CreatePaymentParams struct {
	OrderID           string
	Provider          string
	ProviderInvoiceID string
	TelegramID        int64
	Amount            string
	Currency          string
	PremiumDays       int
	CheckoutURL       string
	RawResponse       []byte
}

type ProviderSetting struct {
	Provider   string
	Enabled    bool
	Configured bool
	UpdatedAt  time.Time
}

type Stats struct {
	TotalUsers        int
	PremiumUsers      int
	TrialUsers        int
	RequestsToday     int
	TotalRequests     int
	PendingPayments   int
	PaidPayments      int
	RevenueByCurrency map[string]string
}

type Backup struct {
	ID        int64
	Label     string
	CreatedBy int64
	CreatedAt time.Time
}
