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

type DeepSeekConfig struct {
	APIKey  string
	BaseURL string
	Model   string
	Timeout time.Duration
}

type DeepSeek struct {
	apiKey  string
	baseURL string
	model   string
	client  *http.Client
}

func NewDeepSeek(cfg DeepSeekConfig) *DeepSeek {
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 45 * time.Second
	}
	return &DeepSeek{
		apiKey:  cfg.APIKey,
		baseURL: strings.TrimRight(cfg.BaseURL, "/"),
		model:   cfg.Model,
		client:  &http.Client{Timeout: timeout},
	}
}

func (d *DeepSeek) Rewrite(ctx context.Context, text string) (string, error) {
	return d.generate(ctx, rewriteSystemPrompt(), text)
}

func (d *DeepSeek) Generate(ctx context.Context, prompt string) (string, error) {
	return d.generate(ctx, generalSystemPrompt(), prompt)
}

func (d *DeepSeek) Translate(ctx context.Context, text string, targetLanguage string) (string, error) {
	return d.generate(ctx, translateSystemPrompt(targetLanguage), text)
}

func (d *DeepSeek) generate(ctx context.Context, systemPrompt string, userText string) (string, error) {
	payload := deepSeekRequest{
		Model: d.model,
		Messages: []deepSeekMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userText},
		},
		Temperature: 0.35,
		Thinking: deepSeekThinking{
			Type: "disabled",
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+d.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := d.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("deepseek status %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}

	var out deepSeekResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if len(out.Choices) == 0 || strings.TrimSpace(out.Choices[0].Message.Content) == "" {
		return "", fmt.Errorf("deepseek returned an empty response")
	}
	return strings.TrimSpace(out.Choices[0].Message.Content), nil
}

type deepSeekRequest struct {
	Model       string            `json:"model"`
	Messages    []deepSeekMessage `json:"messages"`
	Temperature float64           `json:"temperature,omitempty"`
	Thinking    deepSeekThinking  `json:"thinking,omitempty"`
}

type deepSeekThinking struct {
	Type string `json:"type"`
}

type deepSeekMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type deepSeekResponse struct {
	Choices []struct {
		Message deepSeekMessage `json:"message"`
	} `json:"choices"`
}
