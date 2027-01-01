/*
 * @file cache_test.go
 * @brief Tests for the answer cache against a fake Chatter.
 * @author Santiago Caicedo
 */
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// countingChatter returns a canned answer or error and counts the calls.
type countingChatter struct {
	mu     sync.Mutex
	calls  int
	answer string
	err    error
	delay  time.Duration
}

// Chat implements Chatter.
func (f *countingChatter) Chat(ctx context.Context, msgs []Message) (string, error) {
	if f.delay > 0 {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(f.delay):
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return "", f.err
	}
	return f.answer, nil
}

// callsCount returns the number of Chat calls so far.
func (f *countingChatter) callsCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func TestCacheHitsAndMisses(t *testing.T) {
	t.Parallel()
	next := &countingChatter{answer: "the answer"}
	dir := t.TempDir()
	c, err := NewCache(next, dir, "m1", false)
	if err != nil {
		t.Fatalf("NewCache: %v", err)
	}
	msgs := []Message{{Role: "user", Content: "hello"}}
	for i := 0; i < 2; i++ {
		got, err := c.Chat(context.Background(), msgs)
		if err != nil || got != "the answer" {
			t.Fatalf("call %d: got %q, %v", i, got, err)
		}
	}
	if next.callsCount() != 1 {
		t.Fatalf("next called %d times, want 1", next.callsCount())
	}
	if c.Hits() != 1 || c.Misses() != 1 {
		t.Fatalf("hits=%d misses=%d, want 1 and 1", c.Hits(), c.Misses())
	}
}

func TestCacheStoresEntryFields(t *testing.T) {
	t.Parallel()
	next := &countingChatter{answer: "resp"}
	dir := t.TempDir()
	c, _ := NewCache(next, dir, "model-x", false)
	if _, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "q"}}); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	entries, err := filepath.Glob(filepath.Join(dir, "*", "*.json"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("glob: %v, %d entries", err, len(entries))
	}
	data, err := os.ReadFile(entries[0])
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var f cacheFile
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if f.Model != "model-x" || f.Answer != "resp" {
		t.Fatalf("stored model=%q answer=%q", f.Model, f.Answer)
	}
	if _, err := time.Parse(time.RFC3339, f.Created); err != nil {
		t.Fatalf("created is not RFC 3339: %v", err)
	}
}

func TestCacheErrorNotStored(t *testing.T) {
	t.Parallel()
	boom := errors.New("endpoint down")
	next := &countingChatter{err: boom}
	c, _ := NewCache(next, t.TempDir(), "m", false)
	msgs := []Message{{Role: "user", Content: "q"}}
	for i := 0; i < 2; i++ {
		if _, err := c.Chat(context.Background(), msgs); !errors.Is(err, boom) {
			t.Fatalf("call %d: err=%v, want the endpoint error", i, err)
		}
	}
	if next.callsCount() != 2 {
		t.Fatalf("next called %d times, want 2: the error must not be stored", next.callsCount())
	}
}

func TestCacheBlankNotStored(t *testing.T) {
	t.Parallel()
	for _, blank := range []string{"", "   \n  "} {
		next := &countingChatter{answer: blank}
		c, _ := NewCache(next, t.TempDir(), "m", false)
		msgs := []Message{{Role: "user", Content: "q"}}
		for i := 0; i < 2; i++ {
			if _, err := c.Chat(context.Background(), msgs); err != nil {
				t.Fatalf("call %d: %v", i, err)
			}
		}
		if next.callsCount() != 2 {
			t.Fatalf("answer %q: next called %d times, want 2: blank must not be stored", blank, next.callsCount())
		}
	}
}

func TestCacheDamagedFileReplaced(t *testing.T) {
	t.Parallel()
	next := &countingChatter{answer: "fixed answer"}
	dir := t.TempDir()
	c, _ := NewCache(next, dir, "m", false)
	msgs := []Message{{Role: "user", Content: "q"}}
	key := c.key(context.Background(), msgs)
	if _, err := c.Chat(context.Background(), msgs); err != nil {
		t.Fatalf("first chat: %v", err)
	}
	if err := os.WriteFile(c.path(key), []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write damaged file: %v", err)
	}
	got, err := c.Chat(context.Background(), msgs)
	if err != nil || got != "fixed answer" {
		t.Fatalf("after damage: got %q, %v", got, err)
	}
	if next.callsCount() != 2 {
		t.Fatalf("next called %d times, want 2: a damaged file counts as not found", next.callsCount())
	}
	// The damaged file is replaced by a good one: the next call hits.
	if _, err := c.Chat(context.Background(), msgs); err != nil {
		t.Fatalf("third chat: %v", err)
	}
	if next.callsCount() != 2 {
		t.Fatalf("repaired file not used: next called %d times, want 2", next.callsCount())
	}
}

func TestCacheKeyDependsOnRoleAndSplit(t *testing.T) {
	t.Parallel()
	next := &countingChatter{answer: "a"}
	c, _ := NewCache(next, t.TempDir(), "m", false)
	cases := []struct {
		name string
		msgs []Message
	}{
		{"user", []Message{{Role: "user", Content: "x"}}},
		{"system", []Message{{Role: "system", Content: "x"}}},
		{"one message", []Message{{Role: "user", Content: "ab"}}},
		{"two messages", []Message{{Role: "user", Content: "a"}, {Role: "user", Content: "b"}}},
	}
	seen := make(map[string]bool)
	for _, tc := range cases {
		k := c.key(context.Background(), tc.msgs)
		if seen[k] {
			t.Errorf("%s: key %s already seen for other messages", tc.name, k)
		}
		seen[k] = true
	}
	// Behaviour check: a different role asks next again.
	c2, _ := NewCache(next, t.TempDir(), "m", false)
	if _, err := c2.Chat(context.Background(), []Message{{Role: "user", Content: "x"}}); err != nil {
		t.Fatalf("user: %v", err)
	}
	if _, err := c2.Chat(context.Background(), []Message{{Role: "system", Content: "x"}}); err != nil {
		t.Fatalf("system: %v", err)
	}
	if n := next.callsCount(); n != 2 { // 2 from c2, one per role
		t.Fatalf("next called %d times, want 2: the role changes the key", n)
	}
	// A different model name changes the key too.
	c3, _ := NewCache(next, t.TempDir(), "other", false)
	if _, err := c3.Chat(context.Background(), []Message{{Role: "user", Content: "x"}}); err != nil {
		t.Fatalf("other model: %v", err)
	}
	if next.callsCount() != 3 {
		t.Fatalf("next called %d times, want 3: the model name changes the key", next.callsCount())
	}
}

func TestCacheConcurrentSameQuestionCallsNextOnce(t *testing.T) {
	t.Parallel()
	next := &countingChatter{answer: "shared", delay: 20 * time.Millisecond}
	c, _ := NewCache(next, t.TempDir(), "m", false)
	msgs := []Message{{Role: "user", Content: "same question"}}
	const n = 8
	var wg sync.WaitGroup
	answers := make([]string, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			answers[i], errs[i] = c.Chat(context.Background(), msgs)
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil || answers[i] != "shared" {
			t.Fatalf("call %d: got %q, %v", i, answers[i], errs[i])
		}
	}
	if next.callsCount() != 1 {
		t.Fatalf("next called %d times, want 1", next.callsCount())
	}
}

func TestCacheConcurrentWaiterContextCancelled(t *testing.T) {
	t.Parallel()
	next := &countingChatter{answer: "late", delay: 200 * time.Millisecond}
	c, _ := NewCache(next, t.TempDir(), "m", false)
	msgs := []Message{{Role: "user", Content: "q"}}
	go func() {
		_, _ = c.Chat(context.Background(), msgs)
	}()
	time.Sleep(30 * time.Millisecond) // let the first call start fetching
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Chat(ctx, msgs); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v, want context.Canceled", err)
	}
}

func TestCacheOffline(t *testing.T) {
	t.Parallel()
	t.Run("next nil, question not cached", func(t *testing.T) {
		t.Parallel()
		c, err := NewCache(nil, t.TempDir(), "m", true)
		if err != nil {
			t.Fatalf("NewCache: %v", err)
		}
		_, err = c.Chat(context.Background(), []Message{{Role: "user", Content: "q"}})
		if !errors.Is(err, ErrNotCached) {
			t.Fatalf("err=%v, want ErrNotCached", err)
		}
	})
	t.Run("next non-nil is not called offline", func(t *testing.T) {
		t.Parallel()
		next := &countingChatter{answer: "no"}
		c, _ := NewCache(next, t.TempDir(), "m", true)
		_, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "q"}})
		if !errors.Is(err, ErrNotCached) {
			t.Fatalf("err=%v, want ErrNotCached", err)
		}
		if next.callsCount() != 0 {
			t.Fatalf("next called %d times offline, want 0", next.callsCount())
		}
	})
	t.Run("stored answer works offline", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		warm, _ := NewCache(&countingChatter{answer: "from disk"}, dir, "m", false)
		msgs := []Message{{Role: "user", Content: "q"}}
		if _, err := warm.Chat(context.Background(), msgs); err != nil {
			t.Fatalf("warm chat: %v", err)
		}
		cold, _ := NewCache(nil, dir, "m", true)
		got, err := cold.Chat(context.Background(), msgs)
		if err != nil || got != "from disk" {
			t.Fatalf("offline chat: got %q, %v", got, err)
		}
	})
}

// TestCacheKeepsAttemptsApart checks that asking the same words again on
// purpose reaches the model, and that a later run gets both answers in order.
func TestCacheKeepsAttemptsApart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	msgs := []Message{{Role: "user", Content: "q"}}
	for attempt, answer := range []string{"first", "second"} {
		next := &countingChatter{answer: answer}
		c, err := NewCache(next, dir, "m", false)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := c.Chat(WithAttempt(context.Background(), attempt), msgs); err != nil || got != answer || next.callsCount() != 1 {
			t.Errorf("attempt %d: %q, %v, %d calls", attempt, got, err, next.callsCount())
		}
	}
	later, err := NewCache(nil, dir, "m", true)
	if err != nil {
		t.Fatal(err)
	}
	for attempt, want := range []string{"first", "second"} {
		if got, err := later.Chat(WithAttempt(context.Background(), attempt), msgs); err != nil || got != want {
			t.Errorf("later attempt %d: %q, %v, want %q", attempt, got, err, want)
		}
	}
	if got, err := later.Chat(context.Background(), msgs); err != nil || got != "first" {
		t.Errorf("without an attempt: %q, %v", got, err)
	}
}

func TestCacheFileModes(t *testing.T) {
	t.Parallel()
	next := &countingChatter{answer: "a"}
	dir := t.TempDir()
	c, _ := NewCache(next, dir, "m", false)
	if _, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "q"}}); err != nil {
		t.Fatalf("chat: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v, %v; want 0700", info.Mode().Perm(), err)
	}
	entries, _ := filepath.Glob(filepath.Join(dir, "*", "*.json"))
	if len(entries) != 1 {
		t.Fatalf("glob: %d entries, want 1", len(entries))
	}
	fi, err := os.Stat(entries[0])
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v, %v; want 0600", fi.Mode().Perm(), err)
	}
	// The subdir keeps 0700.
	sub, _ := os.Stat(filepath.Dir(entries[0]))
	if sub.Mode().Perm() != 0o700 {
		t.Fatalf("subdir mode %v, want 0700", sub.Mode().Perm())
	}
}

func TestCacheNewCacheValidation(t *testing.T) {
	t.Parallel()
	if _, err := NewCache(nil, "", "m", false); err == nil {
		t.Error("empty dir: want error")
	}
	if _, err := NewCache(nil, t.TempDir(), "  ", false); err == nil {
		t.Error("empty model: want error")
	}
}

func TestCacheMissesCountedPerCallNotPerFetch(t *testing.T) {
	t.Parallel()
	var waits atomic.Int64
	next := &countingChatter{answer: "a"}
	c, _ := NewCache(next, t.TempDir(), "m", false)
	msgs := []Message{{Role: "user", Content: strings.Repeat("q", 10)}}
	_, _ = c.Chat(context.Background(), msgs)
	waits.Add(1)
	// Second identical question is a hit, not a miss.
	if _, err := c.Chat(context.Background(), msgs); err != nil {
		t.Fatalf("chat: %v", err)
	}
	if c.Misses() != 1 || waits.Load() != 1 {
		t.Fatalf("misses=%d waits=%d, want 1 and 1", c.Misses(), waits.Load())
	}
}
