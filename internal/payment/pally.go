package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type PallyClient struct {
	token   string
	shopID  string
	baseURL string
	client  *http.Client
}

func NewPallyClient(token, shopID, baseURL string, timeout time.Duration) *PallyClient {
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	return &PallyClient{
		token:   token,
		shopID:  shopID,
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: timeout},
	}
}

func (p *PallyClient) Name() ProviderName {
	return ProviderPally
}

func (p *PallyClient) CreateInvoice(ctx context.Context, req CreateInvoiceRequest) (Invoice, error) {
	form := url.Values{}
	form.Set("amount", req.Amount)
	form.Set("order_id", req.OrderID)
	form.Set("description", req.Description)
	form.Set("type", "normal")
	form.Set("currency_in", req.Currency)
	form.Set("custom", fmt.Sprintf("%d", req.TelegramID))
	form.Set("payer_pays_commission", "1")
	form.Set("name", "AI Bot Premium")
	if p.shopID != "" {
		form.Set("shop_id", p.shopID)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/api/v1/bill/create", strings.NewReader(form.Encode()))
	if err != nil {
		return Invoice{}, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+p.token)
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return Invoice{}, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Invoice{}, err
	}
	if resp.StatusCode >= 300 {
		return Invoice{}, fmt.Errorf("pally status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var out pallyCreateInvoiceResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return Invoice{}, err
	}
	if !out.Success.Bool() {
		return Invoice{}, fmt.Errorf("pally invoice was not successful: %s", strings.TrimSpace(string(raw)))
	}
	checkoutURL := out.LinkPageURL
	if checkoutURL == "" {
		checkoutURL = out.LinkURL
	}
	if checkoutURL == "" {
		return Invoice{}, fmt.Errorf("pally returned an empty checkout URL")
	}
	return Invoice{
		Provider:          ProviderPally,
		OrderID:           req.OrderID,
		ProviderInvoiceID: out.BillID,
		CheckoutURL:       checkoutURL,
		RawResponse:       raw,
	}, nil
}

func (p *PallyClient) VerifyPostback(form url.Values) (orderID string, paid bool, err error) {
	outSum := form.Get("OutSum")
	orderID = form.Get("InvId")
	signature := strings.ToUpper(form.Get("SignatureValue"))
	if outSum == "" || orderID == "" || signature == "" {
		return "", false, fmt.Errorf("missing required pally postback fields")
	}
	expected := pallySignature(outSum, orderID, p.token)
	if !constantTimeEqual(expected, signature) {
		return "", false, fmt.Errorf("invalid pally signature")
	}
	status := strings.ToUpper(form.Get("Status"))
	if status == "" {
		status = "SUCCESS"
	}
	return orderID, status == "SUCCESS", nil
}

type pallyCreateInvoiceResponse struct {
	Success     flexibleBool `json:"success"`
	LinkURL     string       `json:"link_url"`
	LinkPageURL string       `json:"link_page_url"`
	BillID      string       `json:"bill_id"`
}

type flexibleBool bool

func (b *flexibleBool) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	switch string(data) {
	case "true", `"true"`, `"1"`, "1":
		*b = true
	case "false", `"false"`, `"0"`, "0", "null":
		*b = false
	default:
		return fmt.Errorf("invalid bool value %s", data)
	}
	return nil
}

func (b flexibleBool) Bool() bool {
	return bool(b)
}
