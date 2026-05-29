package ai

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

type GeminiConfig struct {
	APIKey         string
	BaseURL        string
	Model          string
	Timeout        time.Duration
	ThinkingBudget int
	ThinkingLevel  string
}

type Gemini struct {
	apiKey         string
	baseURL        string
	model          string
	thinkingBudget int
	thinkingLevel  string
	client         *http.Client
}

func NewGemini(cfg GeminiConfig) *Gemini {
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 45 * time.Second
	}
	return &Gemini{
		apiKey:         cfg.APIKey,
		baseURL:        strings.TrimRight(cfg.BaseURL, "/"),
		model:          cfg.Model,
		thinkingBudget: cfg.ThinkingBudget,
		thinkingLevel:  cfg.ThinkingLevel,
		client:         &http.Client{Timeout: timeout},
	}
}

func (g *Gemini) Rewrite(ctx context.Context, text string) (string, error) {
	return g.generate(ctx, rewriteSystemPrompt(), text)
}

func (g *Gemini) Generate(ctx context.Context, prompt string) (string, error) {
	return g.generate(ctx, generalSystemPrompt(), prompt)
}

func (g *Gemini) Translate(ctx context.Context, text string, targetLanguage string) (string, error) {
	return g.generate(ctx, translateSystemPrompt(targetLanguage), text)
}

func (g *Gemini) generate(ctx context.Context, systemPrompt string, userText string) (string, error) {
	payload := geminiRequest{
		SystemInstruction: geminiContent{
			Parts: []geminiPart{{Text: systemPrompt}},
		},
		Contents: []geminiContent{
			{Role: "user", Parts: []geminiPart{{Text: userText}}},
		},
		GenerationConfig: geminiGenerationConfig{
			Temperature:    0.35,
			ThinkingConfig: g.thinkingConfig(),
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent", g.baseURL, url.PathEscape(g.model))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("x-goog-api-key", g.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("gemini status %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}

	var out geminiResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	for _, candidate := range out.Candidates {
		for _, part := range candidate.Content.Parts {
			if strings.TrimSpace(part.Text) != "" {
				return strings.TrimSpace(part.Text), nil
			}
		}
	}
	return "", fmt.Errorf("gemini returned an empty response")
}

func (g *Gemini) thinkingConfig() geminiThinkingConfig {
	if g.thinkingLevel != "" {
		return geminiThinkingConfig{ThinkingLevel: g.thinkingLevel}
	}
	return geminiThinkingConfig{ThinkingBudget: &g.thinkingBudget}
}

type geminiRequest struct {
	SystemInstruction geminiContent          `json:"systemInstruction"`
	Contents          []geminiContent        `json:"contents"`
	GenerationConfig  geminiGenerationConfig `json:"generationConfig,omitempty"`
}

type geminiGenerationConfig struct {
	Temperature    float64              `json:"temperature,omitempty"`
	ThinkingConfig geminiThinkingConfig `json:"thinkingConfig"`
}

type geminiThinkingConfig struct {
	ThinkingBudget *int   `json:"thinkingBudget,omitempty"`
	ThinkingLevel  string `json:"thinkingLevel,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text string `json:"text"`
}

type geminiResponse struct {
	Candidates []struct {
		Content geminiContent `json:"content"`
	} `json:"candidates"`
}
