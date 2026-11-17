package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestChatCompletionContentString(t *testing.T) {
	var content chatCompletionContent
	if err := json.Unmarshal([]byte(`"hello"`), &content); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if content.String() != "hello" {
		t.Fatalf("unexpected content %q", content.String())
	}
}

func TestChatCompletionContentParts(t *testing.T) {
	var content chatCompletionContent
	if err := json.Unmarshal([]byte(`[{"type":"text","text":"hello"},{"type":"text","text":" world"}]`), &content); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if content.String() != "hello world" {
		t.Fatalf("unexpected content %q", content.String())
	}
}

func TestOpenAICompatibleRetriesRateLimitWithBackoff(t *testing.T) {
	t.Parallel()
	var attempts atomic.Int32
	var firstBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt := attempts.Add(1)
		body, _ := io.ReadAll(r.Body)
		if attempt == 1 {
			firstBody = string(body)
		} else if string(body) != firstBody {
			t.Errorf("retry body changed: %q, want %q", body, firstBody)
		}
		if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-Test") != "preserved" {
			t.Errorf("request headers were not preserved: %v", r.Header)
		}
		if attempt < 3 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"message":"Rate limit exceeded","code":"1300"}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":" recovered "}}]}`)
	}))
	defer server.Close()
	client := NewOpenAICompatible(OpenAICompatibleConfig{
		Provider: "mistral", APIKey: "test-key", BaseURL: server.URL, Model: "test-model",
		Headers: map[string]string{"X-Test": "preserved"},
	})

	started := time.Now()
	answer, err := client.Generate(context.Background(), "hello")
	if err != nil || answer != "recovered" {
		t.Fatalf("Generate() = %q, %v; want recovered", answer, err)
	}
	if attempts.Load() != 3 {
		t.Fatalf("attempts = %d, want 3", attempts.Load())
	}
	if elapsed := time.Since(started); elapsed < 3*time.Second {
		t.Fatalf("retries did not back off: elapsed %s", elapsed)
	}
}

func TestOpenAICompatibleHonorsRetryAfter(t *testing.T) {
	for _, format := range []string{"seconds", "HTTP date"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			var attempts atomic.Int32
			var retryAt time.Time
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if attempts.Add(1) == 1 {
					retryAt = time.Now().Add(2 * time.Second)
					if format == "seconds" {
						w.Header().Set("Retry-After", "2")
					} else {
						retryAt = retryAt.UTC().Truncate(time.Second)
						w.Header().Set("Retry-After", retryAt.Format(http.TimeFormat))
					}
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				if time.Now().Before(retryAt) {
					t.Error("retried before Retry-After elapsed")
				}
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
			}))
			defer server.Close()
			client := NewOpenAICompatible(OpenAICompatibleConfig{Provider: "mistral", BaseURL: server.URL})
			answer, err := client.Generate(context.Background(), "hello")
			if err != nil || answer != "ok" {
				t.Fatalf("Generate() = %q, %v; want ok", answer, err)
			}
			if attempts.Load() != 2 {
				t.Fatalf("attempts = %d, want 2", attempts.Load())
			}
		})
	}
}

func TestOpenAICompatibleLimitsRetriesAndKeepsProviderError(t *testing.T) {
	t.Parallel()
	var attempts atomic.Int32
	const providerError = `{"object":"error","message":"Rate limit exceeded","type":"rate_limited","param":null,"code":"1300","raw_status_code":429}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, providerError)
	}))
	defer server.Close()
	client := NewOpenAICompatible(OpenAICompatibleConfig{Provider: "mistral", BaseURL: server.URL})
	_, err := client.Generate(context.Background(), "hello")
	if err == nil || err.Error() != "mistral status 429: "+providerError {
		t.Fatalf("unexpected error: %v", err)
	}
	if attempts.Load() != 3 {
		t.Fatalf("attempts = %d, want 3", attempts.Load())
	}
}

func TestOpenAICompatibleDoesNotRetryOtherErrors(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				w.WriteHeader(status)
			}))
			defer server.Close()
			client := NewOpenAICompatible(OpenAICompatibleConfig{Provider: "mistral", BaseURL: server.URL})
			if _, err := client.Generate(context.Background(), "hello"); err == nil {
				t.Fatal("expected provider error")
			}
			if attempts.Load() != 1 {
				t.Fatalf("attempts = %d, want 1", attempts.Load())
			}
		})
	}
}

func TestOpenAICompatibleCancelsRetryWait(t *testing.T) {
	for _, cancellation := range []string{"caller cancellation", "configured timeout"} {
		t.Run(cancellation, func(t *testing.T) {
			t.Parallel()
			var attempts atomic.Int32
			responseClosed := make(chan struct{})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cfg := OpenAICompatibleConfig{Provider: "mistral", BaseURL: "https://mistral.test"}
			wantErr := context.Canceled
			if cancellation == "configured timeout" {
				cfg.Timeout = 150 * time.Millisecond
				wantErr = context.DeadlineExceeded
			}
			client := NewOpenAICompatible(cfg)
			client.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				var body io.ReadCloser = io.NopCloser(strings.NewReader(`{"message":"Rate limit exceeded"}`))
				if attempts.Add(1) == 1 {
					body = &closeSignalBody{ReadCloser: body, closed: responseClosed}
				}
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     http.Header{"Retry-After": []string{"60"}},
					Body:       body,
				}, nil
			})
			done := make(chan error, 1)
			go func() {
				_, err := client.Generate(ctx, "hello")
				done <- err
			}()
			select {
			case <-responseClosed:
			case <-time.After(2 * time.Second):
				t.Fatal("rate-limit response was not closed before waiting")
			}
			if cancellation == "caller cancellation" {
				cancel()
			}
			select {
			case err := <-done:
				if !errors.Is(err, wantErr) {
					t.Fatalf("error = %v, want %v", err, wantErr)
				}
				if !strings.Contains(err.Error(), "mistral status 429") {
					t.Fatalf("last provider error was lost: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("retry wait ignored cancellation or timeout")
			}
			if attempts.Load() != 1 {
				t.Fatalf("attempts = %d, want 1", attempts.Load())
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type closeSignalBody struct {
	io.ReadCloser
	closed chan struct{}
}

func (b *closeSignalBody) Close() error {
	err := b.ReadCloser.Close()
	close(b.closed)
	return err
}
