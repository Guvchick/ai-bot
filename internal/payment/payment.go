package payment

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
)

type ProviderName string

const (
	ProviderStars     ProviderName = "stars"
	ProviderPally     ProviderName = "pally"
	ProviderHeleket   ProviderName = "heleket"
	ProviderCryptoBot ProviderName = "cryptobot"
)

type CreateInvoiceRequest struct {
	OrderID     string
	TelegramID  int64
	Amount      string
	Currency    string
	Description string
	ReturnURL   string
	SuccessURL  string
	WebhookURL  string
	PremiumDays int
}

type Invoice struct {
	Provider          ProviderName
	OrderID           string
	ProviderInvoiceID string
	CheckoutURL       string
	RawResponse       []byte
}

type Provider interface {
	Name() ProviderName
	CreateInvoice(ctx context.Context, req CreateInvoiceRequest) (Invoice, error)
}

func NewOrderID(provider ProviderName, telegramID int64) (string, error) {
	var randomBytes [6]byte
	if _, err := rand.Read(randomBytes[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s_%d_%s", provider, telegramID, hex.EncodeToString(randomBytes[:])), nil
}

func JoinURL(baseURL, path string) string {
	if strings.TrimSpace(baseURL) == "" {
		return ""
	}
	return strings.TrimRight(baseURL, "/") + "/" + strings.TrimLeft(path, "/")
}
