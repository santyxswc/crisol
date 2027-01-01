/*
 * @file cache.go
 * @brief Stores the model's answers on disk so a second run repeats the first one exactly.
 * @author Santiago Caicedo
 */
package llm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ErrNotCached is returned by Cache when offline is set and the answer of a
// question is not stored on disk.
var ErrNotCached = errors.New("llm: the answer is not in the cache and the run is offline")

// attemptKey is the key of the attempt number in a context.
type attemptKey struct{}

// WithAttempt returns a context for a question that may repeat an earlier one
// word for word to get another answer, as the second try of a repair. Each
// attempt is kept apart, so that a later run gets the same answers in the
// same order.
func WithAttempt(ctx context.Context, attempt int) context.Context {
	return context.WithValue(ctx, attemptKey{}, attempt)
}

// cacheFile is the JSON stored for one question.
type cacheFile struct {
	Model   string `json:"model"`
	Created string `json:"created"`
	Answer  string `json:"answer"`
}

// cacheCall is one answer being fetched. Other calls with the same question
// wait for done and then read answer and err.
type cacheCall struct {
	done   chan struct{}
	answer string
	err    error
}

// Cache wraps a Chatter and keeps every answer on disk. A question (model
// name and messages) is answered from disk when it was asked before; only a
// new question reaches the wrapped Chatter. It is safe for concurrent use:
// two equal questions asked at the same time call the wrapped Chatter once,
// and the second one returns early when its context ends.
type Cache struct {
	next    Chatter
	dir     string
	model   string
	offline bool
	hits    atomic.Int64
	misses  atomic.Int64
	mu      sync.Mutex
	// inFlight maps a cache key to the call fetching it.
	inFlight map[string]*cacheCall
}

// NewCache returns a Cache that wraps next and stores answers under dir,
// creating the directory when needed. model names the model of the wrapped
// Chatter and is part of every cache key. With offline set, a question that
// is not on disk returns ErrNotCached and next may be nil.
func NewCache(next Chatter, dir, model string, offline bool) (*Cache, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("llm: cache dir is empty")
	}
	if strings.TrimSpace(model) == "" {
		return nil, errors.New("llm: cache model name is empty")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("llm: create cache dir: %w", err)
	}
	// MkdirAll does not tighten an existing directory.
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("llm: chmod cache dir: %w", err)
	}
	return &Cache{
		next:     next,
		dir:      dir,
		model:    model,
		offline:  offline,
		inFlight: make(map[string]*cacheCall),
	}, nil
}

// Hits returns how many Chat calls were answered from disk.
func (c *Cache) Hits() int64 {
	return c.hits.Load()
}

// Misses returns how many Chat calls were not answered from disk.
func (c *Cache) Misses() int64 {
	return c.misses.Load()
}

// key hashes the model name and every message, with the length of each role
// and content, so two different lists of messages never share a key. The
// attempts after the first have keys of their own.
func (c *Cache) key(ctx context.Context, msgs []Message) string {
	h := sha256.New()
	fmt.Fprintf(h, "model:%d:%s\n", len(c.model), c.model)
	for _, m := range msgs {
		fmt.Fprintf(h, "msg:%d:%s:%d:%s\n", len(m.Role), m.Role, len(m.Content), m.Content)
	}
	if attempt, _ := ctx.Value(attemptKey{}).(int); attempt > 0 {
		fmt.Fprintf(h, "attempt:%d\n", attempt)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// path returns the file where the answer of key is stored.
func (c *Cache) path(key string) string {
	return filepath.Join(c.dir, key[:2], key+".json")
}

// read returns the stored answer of key. A file that cannot be read or
// parsed counts as not found.
func (c *Cache) read(key string) (string, bool) {
	data, err := os.ReadFile(c.path(key))
	if err != nil {
		return "", false
	}
	var f cacheFile
	if err := json.Unmarshal(data, &f); err != nil {
		return "", false
	}
	return f.Answer, strings.TrimSpace(f.Answer) != ""
}

// write stores answer for key. It writes a temporary file in the same
// directory and renames it, so a half-written answer is never read.
func (c *Cache) write(key, answer string) error {
	sub := filepath.Join(c.dir, key[:2])
	if err := os.MkdirAll(sub, 0o700); err != nil {
		return fmt.Errorf("llm: create cache subdir: %w", err)
	}
	f := cacheFile{
		Model:   c.model,
		Created: time.Now().Format(time.RFC3339),
		Answer:  answer,
	}
	data, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("llm: encode cache entry: %w", err)
	}
	tmp, err := os.CreateTemp(sub, ".tmp-*")
	if err != nil {
		return fmt.Errorf("llm: create cache temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("llm: write cache temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("llm: close cache temp file: %w", err)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return fmt.Errorf("llm: chmod cache file: %w", err)
	}
	if err := os.Rename(tmpName, c.path(key)); err != nil {
		return fmt.Errorf("llm: rename cache file: %w", err)
	}
	return nil
}

// begin registers the caller as the one fetching key. It returns nil when
// another call is already fetching the same key, together with that call.
func (c *Cache) begin(key string) (mine *cacheCall, other *cacheCall) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if call, ok := c.inFlight[key]; ok {
		return nil, call
	}
	call := &cacheCall{done: make(chan struct{})}
	c.inFlight[key] = call
	return call, nil
}

// finish reports the result of a fetch and stops it being in flight.
func (c *Cache) finish(key string, call *cacheCall, answer string, err error) {
	call.answer, call.err = answer, err
	close(call.done)
	c.mu.Lock()
	delete(c.inFlight, key)
	c.mu.Unlock()
}

// Chat answers from disk when the question was asked before, and otherwise
// asks next and keeps the answer when there is no error and it is not blank.
func (c *Cache) Chat(ctx context.Context, msgs []Message) (string, error) {
	key := c.key(ctx, msgs)
	mine, other := c.begin(key)
	if mine == nil {
		select {
		case <-other.done:
			if other.err == nil {
				c.hits.Add(1)
			}
			return other.answer, other.err
		case <-ctx.Done():
			return "", fmt.Errorf("llm: cache wait aborted: %w", ctx.Err())
		}
	}
	answer, ok := c.read(key)
	if ok {
		c.hits.Add(1)
		c.finish(key, mine, answer, nil)
		return answer, nil
	}
	c.misses.Add(1)
	err := ErrNotCached
	if !c.offline && c.next != nil {
		answer, err = c.next.Chat(ctx, msgs)
	}
	if err == nil && strings.TrimSpace(answer) != "" {
		// An answer that cannot be kept is still an answer.
		_ = c.write(key, answer)
	}
	c.finish(key, mine, answer, err)
	return answer, err
}
