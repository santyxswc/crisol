/*
 * @file model_test.go
 * @brief Tests of how the commands open the language model.
 * @author Santiago Caicedo
 */

package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/llm"
)

// TestOpenModel checks what each combination of flags needs. It changes the
// environment, so it does not run at the same time as other tests.
func TestOpenModel(t *testing.T) {
	for _, name := range []string{"CRISOL_LLM_BASE_URL", "CRISOL_LLM_MODEL", "CRISOL_LLM_API_KEY"} {
		t.Setenv(name, "")
	}
	if _, err := openModel("", false); err == nil {
		t.Error("without configuration: want an error")
	}
	if _, err := openModel("", true); err == nil || !strings.Contains(err.Error(), "-cache") {
		t.Errorf("offline without a cache: %v", err)
	}
	if _, err := openModel(t.TempDir(), true); err == nil || !strings.Contains(err.Error(), "CRISOL_LLM_MODEL") {
		t.Errorf("offline without a model name: %v", err)
	}
	t.Setenv("CRISOL_LLM_MODEL", "m")
	m, err := openModel(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.chatter.Chat(context.Background(), []llm.Message{{Role: "user", Content: "q"}}); !errors.Is(err, llm.ErrNotCached) {
		t.Errorf("offline question: %v, want ErrNotCached", err)
	}
	var out strings.Builder
	m.printUse(&out)
	if want := "Respuestas del modelo: 0 de la memoria, 1 nueva.\n"; out.String() != want {
		t.Errorf("use = %q, want %q", out.String(), want)
	}
	openedModel{}.printUse(&out)
	if strings.Count(out.String(), "\n") != 1 {
		t.Error("without a cache nothing is printed")
	}
}
