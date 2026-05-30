package telegram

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

type Client struct {
	token   string
	baseURL string
	client  *http.Client
}

func New(token, baseURL string) *Client {
	return &Client{
		token:   token,
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: 75 * time.Second},
	}
}

func (c *Client) GetUpdates(ctx context.Context, offset int, timeoutSeconds int) ([]Update, error) {
	payload := map[string]any{
		"offset":          offset,
		"timeout":         timeoutSeconds,
		"allowed_updates": []string{"message", "callback_query", "pre_checkout_query"},
	}
	var updates []Update
	if err := c.do(ctx, "getUpdates", payload, &updates); err != nil {
		return nil, err
	}
	return updates, nil
}

func (c *Client) SendMessage(ctx context.Context, chatID int64, text string, replyMarkup any) error {
	_, err := c.SendMessageResult(ctx, chatID, text, replyMarkup)
	return err
}

func (c *Client) SendMessageResult(ctx context.Context, chatID int64, text string, replyMarkup any) (Message, error) {
	return c.SendMessageToThreadResult(ctx, chatID, 0, text, replyMarkup)
}

func (c *Client) SendMessageToThread(ctx context.Context, chatID int64, threadID int, text string, replyMarkup any) error {
	_, err := c.SendMessageToThreadResult(ctx, chatID, threadID, text, replyMarkup)
	return err
}

func (c *Client) SendMessageToThreadResult(ctx context.Context, chatID int64, threadID int, text string, replyMarkup any) (Message, error) {
	payload := map[string]any{
		"chat_id":                  chatID,
		"text":                     text,
		"disable_web_page_preview": true,
	}
	if threadID > 0 {
		payload["message_thread_id"] = threadID
	}
	if replyMarkup != nil {
		payload["reply_markup"] = replyMarkup
	}
	var message Message
	if err := c.do(ctx, "sendMessage", payload, &message); err != nil {
		return Message{}, err
	}
	return message, nil
}

func (c *Client) DeleteMessage(ctx context.Context, chatID int64, messageID int) error {
	payload := map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
	}
	return c.do(ctx, "deleteMessage", payload, nil)
}

func (c *Client) SendChatAction(ctx context.Context, chatID int64, action string) error {
	payload := map[string]any{
		"chat_id": chatID,
		"action":  action,
	}
	return c.do(ctx, "sendChatAction", payload, nil)
}

func (c *Client) SendInvoice(ctx context.Context, chatID int64, title, description, payload string, stars int) error {
	body := map[string]any{
		"chat_id":        chatID,
		"title":          title,
		"description":    description,
		"payload":        payload,
		"provider_token": "",
		"currency":       "XTR",
		"prices": []LabeledPrice{
			{Label: title, Amount: stars},
		},
	}
	return c.do(ctx, "sendInvoice", body, nil)
}

func (c *Client) AnswerPreCheckoutQuery(ctx context.Context, id string, ok bool, errorMessage string) error {
	payload := map[string]any{
		"pre_checkout_query_id": id,
		"ok":                    ok,
	}
	if !ok && errorMessage != "" {
		payload["error_message"] = errorMessage
	}
	return c.do(ctx, "answerPreCheckoutQuery", payload, nil)
}

func (c *Client) AnswerCallbackQuery(ctx context.Context, id string, text string, showAlert bool) error {
	payload := map[string]any{
		"callback_query_id": id,
		"show_alert":        showAlert,
	}
	if text != "" {
		payload["text"] = text
	}
	return c.do(ctx, "answerCallbackQuery", payload, nil)
}

func (c *Client) EditMessageText(ctx context.Context, chatID int64, messageID int, text string, replyMarkup any) error {
	payload := map[string]any{
		"chat_id":                  chatID,
		"message_id":               messageID,
		"text":                     text,
		"disable_web_page_preview": true,
	}
	if replyMarkup != nil {
		payload["reply_markup"] = replyMarkup
	}
	return c.do(ctx, "editMessageText", payload, nil)
}

func (c *Client) do(ctx context.Context, method string, payload any, result any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.methodURL(method), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("telegram status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var envelope apiResponse
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return err
	}
	if !envelope.OK {
		return fmt.Errorf("telegram error: %s", envelope.Description)
	}
	if result != nil && len(envelope.Result) > 0 {
		if err := json.Unmarshal(envelope.Result, result); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) methodURL(method string) string {
	return fmt.Sprintf("%s/bot%s/%s", c.baseURL, c.token, method)
}

type apiResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	Description string          `json:"description"`
}
