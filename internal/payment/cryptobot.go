package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type CryptoBotClient struct {
	token     string
	baseURL   string
	useCrypto bool
	asset     string
	fiat      string
	client    *http.Client
}

func NewCryptoBotClient(token, baseURL, fiat, asset string, useCrypto bool, timeout time.Duration) *CryptoBotClient {
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	return &CryptoBotClient{
		token:     token,
		baseURL:   strings.TrimRight(baseURL, "/"),
		useCrypto: useCrypto,
		asset:     asset,
		fiat:      fiat,
		client:    &http.Client{Timeout: timeout},
	}
}

func (c *CryptoBotClient) Name() ProviderName {
	return ProviderCryptoBot
}

func (c *CryptoBotClient) CreateInvoice(ctx context.Context, req CreateInvoiceRequest) (Invoice, error) {
	payload := map[string]any{
		"amount":          req.Amount,
		"description":     req.Description,
		"payload":         req.OrderID,
		"allow_comments":  false,
		"allow_anonymous": false,
		"expires_in":      3600,
	}
	if c.useCrypto {
		payload["currency_type"] = "crypto"
		payload["asset"] = c.asset
	} else {
		payload["currency_type"] = "fiat"
		payload["fiat"] = req.Currency
		if req.Currency == "" {
			payload["fiat"] = c.fiat
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return Invoice{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/createInvoice", bytes.NewReader(body))
	if err != nil {
		return Invoice{}, err
	}
	httpReq.Header.Set("Crypto-Pay-API-Token", c.token)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return Invoice{}, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Invoice{}, err
	}
	if resp.StatusCode >= 300 {
		return Invoice{}, fmt.Errorf("cryptobot status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var out cryptoCreateInvoiceResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return Invoice{}, err
	}
	if !out.OK {
		return Invoice{}, fmt.Errorf("cryptobot invoice error: %s", strings.TrimSpace(string(raw)))
	}
	checkoutURL := out.Result.BotInvoiceURL
	if checkoutURL == "" {
		checkoutURL = out.Result.MiniAppInvoiceURL
	}
	if checkoutURL == "" {
		checkoutURL = out.Result.WebAppInvoiceURL
	}
	if checkoutURL == "" {
		return Invoice{}, fmt.Errorf("cryptobot returned an empty checkout URL")
	}
	return Invoice{
		Provider:          ProviderCryptoBot,
		OrderID:           req.OrderID,
		ProviderInvoiceID: fmt.Sprintf("%d", out.Result.InvoiceID),
		CheckoutURL:       checkoutURL,
		RawResponse:       raw,
	}, nil
}

func (c *CryptoBotClient) ParseWebhook(raw []byte, signature string) (CryptoBotWebhook, error) {
	expected := cryptoBotSignature(raw, c.token)
	if !constantTimeEqual(expected, strings.ToLower(signature)) {
		return CryptoBotWebhook{}, fmt.Errorf("invalid cryptobot signature")
	}
	var webhook CryptoBotWebhook
	if err := json.Unmarshal(raw, &webhook); err != nil {
		return CryptoBotWebhook{}, err
	}
	return webhook, nil
}

type CryptoBotWebhook struct {
	UpdateID    int64  `json:"update_id"`
	UpdateType  string `json:"update_type"`
	RequestDate string `json:"request_date"`
	Payload     struct {
		InvoiceID int64  `json:"invoice_id"`
		Status    string `json:"status"`
		Payload   string `json:"payload"`
	} `json:"payload"`
}

func (w CryptoBotWebhook) Paid() bool {
	return w.UpdateType == "invoice_paid" && w.Payload.Status == "paid"
}

type cryptoCreateInvoiceResponse struct {
	OK     bool `json:"ok"`
	Result struct {
		InvoiceID         int64  `json:"invoice_id"`
		BotInvoiceURL     string `json:"bot_invoice_url"`
		MiniAppInvoiceURL string `json:"mini_app_invoice_url"`
		WebAppInvoiceURL  string `json:"web_app_invoice_url"`
	} `json:"result"`
}
