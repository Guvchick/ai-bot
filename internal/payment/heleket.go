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

type HeleketClient struct {
	merchantID string
	apiKey     string
	baseURL    string
	toCurrency string
	network    string
	client     *http.Client
}

func NewHeleketClient(merchantID, apiKey, baseURL, toCurrency, network string, timeout time.Duration) *HeleketClient {
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	return &HeleketClient{
		merchantID: merchantID,
		apiKey:     apiKey,
		baseURL:    strings.TrimRight(baseURL, "/"),
		toCurrency: toCurrency,
		network:    network,
		client:     &http.Client{Timeout: timeout},
	}
}

func (h *HeleketClient) Name() ProviderName {
	return ProviderHeleket
}

func (h *HeleketClient) CreateInvoice(ctx context.Context, req CreateInvoiceRequest) (Invoice, error) {
	payload := map[string]any{
		"amount":          req.Amount,
		"currency":        req.Currency,
		"order_id":        req.OrderID,
		"lifetime":        3600,
		"additional_data": fmt.Sprintf("%d", req.TelegramID),
	}
	if req.WebhookURL != "" {
		payload["url_callback"] = req.WebhookURL
	}
	if req.ReturnURL != "" {
		payload["url_return"] = req.ReturnURL
	}
	if req.SuccessURL != "" {
		payload["url_success"] = req.SuccessURL
	}
	if h.toCurrency != "" {
		payload["to_currency"] = h.toCurrency
	}
	if h.network != "" {
		payload["network"] = h.network
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return Invoice{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, h.baseURL+"/v1/payment", bytes.NewReader(body))
	if err != nil {
		return Invoice{}, err
	}
	httpReq.Header.Set("merchant", h.merchantID)
	httpReq.Header.Set("sign", heleketSignature(body, h.apiKey))
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := h.client.Do(httpReq)
	if err != nil {
		return Invoice{}, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Invoice{}, err
	}
	if resp.StatusCode >= 300 {
		return Invoice{}, fmt.Errorf("heleket status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var out heleketCreateInvoiceResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return Invoice{}, err
	}
	if out.State != 0 {
		return Invoice{}, fmt.Errorf("heleket invoice error: %s", strings.TrimSpace(string(raw)))
	}
	if out.Result.URL == "" {
		return Invoice{}, fmt.Errorf("heleket returned an empty checkout URL")
	}
	return Invoice{
		Provider:          ProviderHeleket,
		OrderID:           req.OrderID,
		ProviderInvoiceID: out.Result.UUID,
		CheckoutURL:       out.Result.URL,
		RawResponse:       raw,
	}, nil
}

func (h *HeleketClient) ParseWebhook(raw []byte) (HeleketWebhook, error) {
	bodyWithoutSign, sign, err := removeTopLevelSign(raw)
	if err != nil {
		return HeleketWebhook{}, err
	}
	expected := heleketSignature(bodyWithoutSign, h.apiKey)
	if !constantTimeEqual(expected, sign) {
		return HeleketWebhook{}, fmt.Errorf("invalid heleket signature")
	}
	var webhook HeleketWebhook
	if err := json.Unmarshal(raw, &webhook); err != nil {
		return HeleketWebhook{}, err
	}
	return webhook, nil
}

type HeleketWebhook struct {
	Type    string `json:"type"`
	UUID    string `json:"uuid"`
	OrderID string `json:"order_id"`
	Status  string `json:"status"`
	Sign    string `json:"sign"`
}

func (w HeleketWebhook) Paid() bool {
	return w.Status == "paid" || w.Status == "paid_over"
}

type heleketCreateInvoiceResponse struct {
	State  int `json:"state"`
	Result struct {
		UUID string `json:"uuid"`
		URL  string `json:"url"`
	} `json:"result"`
}

func removeTopLevelSign(raw []byte) ([]byte, string, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil {
		return nil, "", err
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return nil, "", fmt.Errorf("heleket webhook must be a JSON object")
	}

	var buf bytes.Buffer
	buf.WriteByte('{')
	first := true
	var sign string
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return nil, "", err
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil, "", fmt.Errorf("invalid JSON object key")
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, "", err
		}
		if key == "sign" {
			if err := json.Unmarshal(value, &sign); err != nil {
				return nil, "", err
			}
			continue
		}
		if !first {
			buf.WriteByte(',')
		}
		first = false
		keyBytes, _ := json.Marshal(key)
		buf.Write(keyBytes)
		buf.WriteByte(':')
		buf.Write(bytes.TrimSpace(value))
	}
	if sign == "" {
		return nil, "", fmt.Errorf("missing heleket sign")
	}
	buf.WriteByte('}')
	return buf.Bytes(), sign, nil
}
