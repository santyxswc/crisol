/*
 * @file llm_test.go
 * @brief Tests for the chat-completions client against a fake endpoint.
 * @author Santiago Caicedo
 */
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// capturedRequest records what the fake endpoint received.
type capturedRequest struct {
	Path          string
	Authorization string
	Body          []byte
}

// requestLog collects the requests a test server received. It is safe for
// use from handler goroutines.
type requestLog struct {
	mu   sync.Mutex
	reqs []capturedRequest
}

// add records r.
func (l *requestLog) add(r capturedRequest) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reqs = append(l.reqs, r)
}

// all returns a copy of the recorded requests.
func (l *requestLog) all() []capturedRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]capturedRequest, len(l.reqs))
	copy(out, l.reqs)
	return out
}

// newServer returns a test server running handler and a log of its requests.
func newServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, body []byte)) (*httptest.Server, *requestLog) {
	t.Helper()
	log := &requestLog{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		log.add(capturedRequest{Path: r.URL.Path, Authorization: r.Header.Get("Authorization"), Body: body})
		handler(w, r, body)
	}))
	t.Cleanup(srv.Close)
	return srv, log
}

// writeChatResponse writes a minimal successful chat-completions answer.
func writeChatResponse(w http.ResponseWriter, content string) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q}}]}`, content)
}

// TestChat exercises the request/response cycle table-driven.
func TestChat(t *testing.T) {
	tests := []struct {
		name           string
		client         Client
		handler        func(w http.ResponseWriter, r *http.Request, body []byte)
		msgs           []Message
		want           string
		wantErr        string
		wantHeader     *string
		wantHits       int
		checkBody      bool
		checkNoErrBody string
	}{
		{
			name:   "success",
			client: Client{Model: "m", APIKey: "secret"},
			handler: func(w http.ResponseWriter, r *http.Request, body []byte) {
				writeChatResponse(w, "hello")
			},
			msgs:      []Message{{Role: "user", Content: "hi"}},
			want:      "hello",
			wantHits:  1,
			checkBody: true,
		},
		{
			name:   "sends api key as bearer token",
			client: Client{Model: "m", APIKey: "secret"},
			handler: func(w http.ResponseWriter, r *http.Request, body []byte) {
				writeChatResponse(w, "ok")
			},
			want:       "ok",
			wantHeader: strPtr("Bearer secret"),
			wantHits:   1,
		},
		{
			name:   "omits authorization header without a key",
			client: Client{Model: "m"},
			handler: func(w http.ResponseWriter, r *http.Request, body []byte) {
				writeChatResponse(w, "ok")
			},
			want:       "ok",
			wantHeader: strPtr(""),
			wantHits:   1,
		},
		{
			name:   "retries once on 500 and succeeds",
			client: Client{Model: "m"},
			handler: func() func(http.ResponseWriter, *http.Request, []byte) {
				var calls int32
				return func(w http.ResponseWriter, r *http.Request, body []byte) {
					if atomic.AddInt32(&calls, 1) == 1 {
						http.Error(w, "boom", http.StatusInternalServerError)
						return
					}
					writeChatResponse(w, "recovered")
				}
			}(),
			want:     "recovered",
			wantHits: 2,
		},
		{
			name:   "retries once on 429 and gives up",
			client: Client{Model: "m"},
			handler: func(w http.ResponseWriter, r *http.Request, body []byte) {
				http.Error(w, "slow down", http.StatusTooManyRequests)
			},
			wantErr:  "status 429",
			wantHits: 2,
		},
		{
			name:   "does not retry a 400",
			client: Client{Model: "m"},
			handler: func(w http.ResponseWriter, r *http.Request, body []byte) {
				http.Error(w, "bad request", http.StatusBadRequest)
			},
			wantErr:  "status 400",
			wantHits: 1,
		},
		{
			name:   "error after retry carries only the first 300 bytes of the body",
			client: Client{Model: "m"},
			handler: func(w http.ResponseWriter, r *http.Request, body []byte) {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(strings.Repeat("a", 300) + strings.Repeat("b", 100)))
			},
			wantErr:        strings.Repeat("a", 300),
			wantHits:       2,
			checkNoErrBody: strings.Repeat("b", 100),
		},
		{
			name:   "error never carries the api key",
			client: Client{Model: "m", APIKey: "supersecret-key-123"},
			handler: func(w http.ResponseWriter, r *http.Request, body []byte) {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("key was supersecret-key-123, oops"))
			},
			wantErr:  "[redacted]",
			wantHits: 2,
		},
		{
			name:   "malformed success body is an error and is not retried",
			client: Client{Model: "m"},
			handler: func(w http.ResponseWriter, r *http.Request, body []byte) {
				_, _ = w.Write([]byte("not json"))
			},
			wantErr:  "decode response",
			wantHits: 1,
		},
		{
			name:   "answer without choices is an error",
			client: Client{Model: "m"},
			handler: func(w http.ResponseWriter, r *http.Request, body []byte) {
				_, _ = w.Write([]byte(`{"choices":[]}`))
			},
			wantErr:  "no choices",
			wantHits: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, log := newServer(t, tt.handler)
			c := tt.client
			c.BaseURL = srv.URL

			got, err := c.Chat(context.Background(), tt.msgs)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %q does not contain %q", err, tt.wantErr)
				}
				if tt.checkNoErrBody != "" && strings.Contains(err.Error(), tt.checkNoErrBody) {
					t.Fatalf("error contains bytes past the 300 byte limit: %q", err)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			} else if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}

			reqs := log.all()
			if len(reqs) != tt.wantHits {
				t.Fatalf("server saw %d requests, want %d", len(reqs), tt.wantHits)
			}
			for _, r := range reqs {
				if r.Path != "/chat/completions" {
					t.Errorf("path = %q, want /chat/completions", r.Path)
				}
			}
			if tt.wantHeader != nil && len(reqs) > 0 {
				if got := reqs[0].Authorization; got != *tt.wantHeader {
					t.Errorf("Authorization = %q, want %q", got, *tt.wantHeader)
				}
			}
			if tt.checkBody && len(reqs) > 0 {
				var payload map[string]any
				if err := json.Unmarshal(reqs[0].Body, &payload); err != nil {
					t.Fatalf("request body is not JSON: %v", err)
				}
				if payload["temperature"] != float64(0) {
					t.Errorf("temperature = %v, want 0", payload["temperature"])
				}
				if payload["max_tokens"] != float64(8192) {
					t.Errorf("max_tokens = %v, want 8192", payload["max_tokens"])
				}
				if payload["model"] != "m" {
					t.Errorf("model = %v, want m", payload["model"])
				}
			}
		})
	}
}

// strPtr returns a pointer to s.
func strPtr(s string) *string { return &s }

// TestChatOmitsAPIKeyFromErrors checks errors never leak the key and wrap *HTTPError.
func TestChatOmitsAPIKeyFromErrors(t *testing.T) {
	srv, _ := newServer(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		http.Error(w, "nope", http.StatusInternalServerError)
	})
	c := &Client{BaseURL: srv.URL, Model: "m", APIKey: "topsecret"}
	_, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}})
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "topsecret") {
		t.Fatalf("error contains the API key: %q", err)
	}
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("error %T does not wrap *HTTPError", err)
	}
	if httpErr.StatusCode != http.StatusInternalServerError {
		t.Fatalf("StatusCode = %d, want 500", httpErr.StatusCode)
	}
}

// TestChatRetriesAfterTimeout checks a timed-out attempt is retried once.
func TestChatRetriesAfterTimeout(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		time.Sleep(200 * time.Millisecond)
		writeChatResponse(w, "late")
	}))
	t.Cleanup(srv.Close)

	c := &Client{BaseURL: srv.URL, Model: "m", Timeout: 50 * time.Millisecond}
	start := time.Now()
	_, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}})
	if err == nil {
		t.Fatal("expected a timeout error")
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("server saw %d calls, want 2", got)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("two timed-out attempts took too long: %v", elapsed)
	}
}

// TestChatRespectsCallerCancellation checks a canceled caller context is not retried.
func TestChatRespectsCallerCancellation(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		time.Sleep(100 * time.Millisecond)
		writeChatResponse(w, "ok")
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := &Client{BaseURL: srv.URL, Model: "m"}
	_, err := c.Chat(ctx, []Message{{Role: "user", Content: "hi"}})
	if err == nil {
		t.Fatal("expected error for cancelled context")
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("server saw %d calls, want 0", got)
	}
}

// TestChatHonorsCustomMaxTokens checks a custom MaxTokens reaches the wire.
func TestChatHonorsCustomMaxTokens(t *testing.T) {
	srv, log := newServer(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		writeChatResponse(w, "ok")
	})
	c := &Client{BaseURL: srv.URL, Model: "m", MaxTokens: 17}
	if _, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(log.all()[0].Body, &payload); err != nil {
		t.Fatalf("request body is not JSON: %v", err)
	}
	if payload["max_tokens"] != float64(17) {
		t.Fatalf("max_tokens = %v, want 17", payload["max_tokens"])
	}
}

// TestFromEnv checks env parsing table-driven.
func TestFromEnv(t *testing.T) {
	tests := []struct {
		name    string
		envs    map[string]string
		wantErr string
	}{
		{name: "ok with api key", envs: map[string]string{"CRISOL_LLM_BASE_URL": "http://localhost:8080/v1", "CRISOL_LLM_MODEL": "m", "CRISOL_LLM_API_KEY": "k"}},
		{name: "ok without api key", envs: map[string]string{"CRISOL_LLM_BASE_URL": "http://localhost:8080/v1", "CRISOL_LLM_MODEL": "m"}},
		{name: "missing base url", envs: map[string]string{"CRISOL_LLM_MODEL": "m"}, wantErr: "CRISOL_LLM_BASE_URL"},
		{name: "missing model", envs: map[string]string{"CRISOL_LLM_BASE_URL": "http://localhost:8080/v1"}, wantErr: "CRISOL_LLM_MODEL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, k := range []string{"CRISOL_LLM_BASE_URL", "CRISOL_LLM_MODEL", "CRISOL_LLM_API_KEY"} {
				t.Setenv(k, "")
			}
			for k, v := range tt.envs {
				t.Setenv(k, v)
			}
			c, err := FromEnv()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to mention %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if c.BaseURL != tt.envs["CRISOL_LLM_BASE_URL"] || c.Model != tt.envs["CRISOL_LLM_MODEL"] {
				t.Fatalf("client = %+v", c)
			}
			if c.APIKey != tt.envs["CRISOL_LLM_API_KEY"] {
				t.Fatalf("APIKey = %q, want %q", c.APIKey, tt.envs["CRISOL_LLM_API_KEY"])
			}
		})
	}
}
