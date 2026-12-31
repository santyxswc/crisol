/*
 * @file llm.go
 * @brief HTTP client for an OpenAI-compatible chat-completions endpoint.
 * @author Santiago Caicedo
 */
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	// defaultTimeout is the per-attempt timeout used when Client.Timeout is zero.
	defaultTimeout = 240 * time.Second
	// defaultMaxTokens is the completion budget used when Client.MaxTokens is zero.
	defaultMaxTokens = 8192 // a model that reasons first spends part of this before it answers
	// maxErrorBody is the number of body bytes kept in an *HTTPError.
	maxErrorBody = 300
	// maxResponseBody caps how many bytes of a response are read into memory.
	maxResponseBody = 8 << 20
)

// Message is a single chat message in the OpenAI chat-completions format.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// defaultWaits are the waits between attempts when Client.Waits is nil.
var defaultWaits = []time.Duration{5 * time.Second, 20 * time.Second, 60 * time.Second}

// Chatter is the behaviour the rest of the tool relies on: send messages,
// get the assistant's reply. *Client implements it.
type Chatter interface {
	// Chat sends the messages and returns the assistant's reply.
	Chat(ctx context.Context, msgs []Message) (string, error)
}

// Client talks to an OpenAI-compatible chat-completions endpoint.
type Client struct {
	BaseURL string
	Model   string
	APIKey  string
	// HTTP is the client used for requests. When nil a default client is used.
	HTTP *http.Client
	// Timeout bounds a single attempt. Zero means 240s.
	Timeout time.Duration
	// MaxTokens caps the completion length. Zero means 8192.
	MaxTokens int
	// Waits is how long to wait before each new attempt after a failure that
	// is worth one. Nil means 5, 20 and 60 seconds: a shared endpoint that
	// answers "too many requests" needs that long.
	Waits []time.Duration
}

// HTTPError reports a non-2xx answer from the endpoint. Body holds at most
// the first 300 bytes of the response body with any occurrence of the API
// key redacted.
type HTTPError struct {
	StatusCode int
	Body       string
}

// Error returns a human-readable description of the failed request.
func (e *HTTPError) Error() string {
	return fmt.Sprintf("llm: chat completions returned status %d: %s", e.StatusCode, e.Body)
}

// chatRequest is the wire format sent to the endpoint. Temperature is kept
// at zero so proposals are reproducible.
type chatRequest struct {
	Model       string    `json:"model"`
	Messages    []Message `json:"messages"`
	Temperature int       `json:"temperature"`
	MaxTokens   int       `json:"max_tokens"`
}

// chatResponse is the part of the endpoint answer this package uses.
// Only the first choice is read, per the contract of this package.
type chatResponse struct {
	Choices []struct {
		Message Message `json:"message"`
	} `json:"choices"`
}

// FromEnv builds a Client from CRISOL_LLM_BASE_URL, CRISOL_LLM_MODEL and
// CRISOL_LLM_API_KEY. The API key may be empty for a local server; the base
// URL and the model may not.
func FromEnv() (*Client, error) {
	base := strings.TrimSpace(os.Getenv("CRISOL_LLM_BASE_URL"))
	model := strings.TrimSpace(os.Getenv("CRISOL_LLM_MODEL"))
	key := os.Getenv("CRISOL_LLM_API_KEY")
	if base == "" {
		return nil, errors.New("llm: CRISOL_LLM_BASE_URL is not set")
	}
	if model == "" {
		return nil, errors.New("llm: CRISOL_LLM_MODEL is not set")
	}
	return &Client{BaseURL: base, Model: model, APIKey: key}, nil
}

// Chat posts the messages to <BaseURL>/chat/completions and returns the
// content of the first choice. It tries again, after a wait, when the attempt ended in
// a time-out, a network error or a 5xx/429 answer. The returned error never contains the API key.
func (c *Client) Chat(ctx context.Context, msgs []Message) (string, error) {
	if strings.TrimSpace(c.BaseURL) == "" {
		return "", errors.New("llm: BaseURL is empty")
	}
	if strings.TrimSpace(c.Model) == "" {
		return "", errors.New("llm: Model is empty")
	}

	timeout := c.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	maxTokens := c.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{}
	}

	payload, err := json.Marshal(chatRequest{
		Model:       c.Model,
		Messages:    msgs,
		Temperature: 0,
		MaxTokens:   maxTokens,
	})
	if err != nil {
		return "", fmt.Errorf("llm: encode request: %w", err)
	}
	url := strings.TrimSuffix(strings.TrimSpace(c.BaseURL), "/") + "/chat/completions"

	waits := c.Waits
	if waits == nil {
		waits = defaultWaits
	}
	var lastErr error
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return "", fmt.Errorf("llm: request context done: %w", ctx.Err())
		}
		content, retry, err := c.doAttempt(ctx, hc, url, payload, timeout)
		if err == nil {
			return content, nil
		}
		lastErr = err
		if !retry {
			return "", err
		}
		if attempt >= len(waits) {
			break
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("llm: request context done: %w", ctx.Err())
		case <-time.After(waits[attempt]):
		}
	}
	return "", fmt.Errorf("llm: chat failed after %d attempts: %w", len(waits)+1, lastErr)
}

// doAttempt performs a single request. It reports whether a retry is worth
// attempting along with any error.
func (c *Client) doAttempt(ctx context.Context, hc *http.Client, url string, payload []byte, timeout time.Duration) (string, bool, error) {
	attemptCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return "", false, fmt.Errorf("llm: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}

	resp, err := hc.Do(req)
	if err != nil {
		// The caller's own context being done is not worth a retry.
		if ctx.Err() != nil {
			return "", false, fmt.Errorf("llm: request context done: %w", ctx.Err())
		}
		// Time-outs and network errors are worth a single retry.
		return "", true, fmt.Errorf("llm: chat request failed: %s", redact(err.Error(), c.APIKey))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	if err != nil {
		return "", true, fmt.Errorf("llm: read response body: %w", err)
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var parsed chatResponse
		if err := json.Unmarshal(body, &parsed); err != nil {
			return "", false, fmt.Errorf("llm: decode response: %w", err)
		}
		if len(parsed.Choices) == 0 {
			return "", false, errors.New("llm: response contains no choices")
		}
		return parsed.Choices[0].Message.Content, false, nil
	}

	httpErr := &HTTPError{
		StatusCode: resp.StatusCode,
		Body:       redact(truncate(string(body), maxErrorBody), c.APIKey),
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return "", true, httpErr
	}
	return "", false, httpErr
}

// truncate keeps at most n bytes of s.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// redact removes occurrences of the API key from s when key is non-empty.
func redact(s, key string) string {
	if key == "" {
		return s
	}
	return strings.ReplaceAll(s, key, "[redacted]")
}
