/*
 * @file model.go
 * @brief Opens the language model that the commands ask, with its memory of answers.
 * @author Santiago Caicedo
 */

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/santyxswc/crisol/internal/llm"
)

// openedModel is the language model of a command.
type openedModel struct {
	chatter llm.Chatter
	name    string
	cache   *llm.Cache // nil when the answers are not kept
}

// openModel reads the configuration of the model from the environment. With
// a cache directory the answers are kept there; offline, only those are used,
// and the address and the key of the service are not needed.
func openModel(cacheDir string, offline bool) (openedModel, error) {
	var m openedModel
	if offline {
		if cacheDir == "" {
			return m, errors.New("-offline needs -cache <dir>")
		}
		if m.name = strings.TrimSpace(os.Getenv("CRISOL_LLM_MODEL")); m.name == "" {
			return m, errors.New("CRISOL_LLM_MODEL is not set: it says whose answers to use")
		}
	} else {
		client, err := llm.FromEnv()
		if err != nil {
			return m, fmt.Errorf("model configuration error: %w\nSet CRISOL_LLM_BASE_URL and CRISOL_LLM_MODEL environment variables", err)
		}
		m.chatter, m.name = client, client.Model
	}
	if cacheDir != "" {
		cache, err := llm.NewCache(m.chatter, cacheDir, m.name, offline)
		if err != nil {
			return m, err
		}
		m.chatter, m.cache = cache, cache
	}
	return m, nil
}

// printUse says how many answers came from the memory, when there is one.
func (m openedModel) printUse(w io.Writer) {
	if m.cache == nil {
		return
	}
	fresh := "nuevas"
	if m.cache.Misses() == 1 {
		fresh = "nueva"
	}
	fmt.Fprintf(w, "Respuestas del modelo: %d de la memoria, %d %s.\n", m.cache.Hits(), m.cache.Misses(), fresh)
}
