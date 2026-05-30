package ai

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

type OpenAICompatibleConfig struct {
	Provider string
	APIKey   string
	BaseURL  string
	Model    string
	Timeout  time.Duration
	Headers  map[string]string
}

type OpenAICompatible struct {
	provider string
	apiKey   string
	baseURL  string
	model    string
	headers  map[string]string
	client   *http.Client
}

func NewOpenAICompatible(cfg OpenAICompatibleConfig) *OpenAICompatible {
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 45 * time.Second
	}
	return &OpenAICompatible{
		provider: strings.TrimSpace(cfg.Provider),
		apiKey:   cfg.APIKey,
		baseURL:  strings.TrimRight(cfg.BaseURL, "/"),
		model:    cfg.Model,
		headers:  cfg.Headers,
		client:   &http.Client{Timeout: timeout},
	}
}

func (c *OpenAICompatible) Rewrite(ctx context.Context, text string) (string, error) {
	return c.generate(ctx, rewriteSystemPrompt(), text)
}

func (c *OpenAICompatible) Generate(ctx context.Context, prompt string) (string, error) {
	return c.generate(ctx, generalSystemPrompt(), prompt)
}

func (c *OpenAICompatible) Translate(ctx context.Context, text string, targetLanguage string) (string, error) {
	return c.generate(ctx, translateSystemPrompt(targetLanguage), text)
}

func (c *OpenAICompatible) generate(ctx context.Context, systemPrompt string, userText string) (string, error) {
	payload := chatCompletionRequest{
		Model: c.model,
		Messages: []chatCompletionMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userText},
		},
		Temperature: 0.35,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	for key, value := range c.headers {
		if strings.TrimSpace(value) != "" {
			req.Header.Set(key, value)
		}
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("%s status %d: %s", c.provider, resp.StatusCode, strings.TrimSpace(string(data)))
	}

	var out chatCompletionResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	for _, choice := range out.Choices {
		if text := strings.TrimSpace(choice.Message.Content.String()); text != "" {
			return text, nil
		}
	}
	return "", fmt.Errorf("%s returned an empty response", c.provider)
}

type chatCompletionRequest struct {
	Model       string                  `json:"model"`
	Messages    []chatCompletionMessage `json:"messages"`
	Temperature float64                 `json:"temperature,omitempty"`
}

type chatCompletionMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatCompletionResponse struct {
	Choices []struct {
		Message struct {
			Content chatCompletionContent `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

type chatCompletionContent struct {
	text string
}

func (c *chatCompletionContent) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		c.text = text
		return nil
	}

	var parts []struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(data, &parts); err == nil {
		var chunks []string
		for _, part := range parts {
			if part.Text != "" {
				chunks = append(chunks, part.Text)
			}
		}
		c.text = strings.Join(chunks, "")
		return nil
	}

	return fmt.Errorf("unsupported chat content format")
}

func (c chatCompletionContent) String() string {
	return c.text
}
