/*
 * @file benign.go
 * @brief Provides the benign corpus for testing PHP sanitizers.
 * @author Santiago Caicedo
 */

package attack

import (
	"embed"
	"strings"
)

//go:embed benign_corpus.txt
var benignCorpus embed.FS

// Benign returns the lines of reference/benign_corpus.txt with empty lines dropped.
func Benign() []string {
	data, err := benignCorpus.ReadFile("benign_corpus.txt")
	if err != nil {
		panic(err)
	}
	lines := strings.Split(string(data), "\n")
	result := make([]string, 0, len(lines))
	for _, line := range lines {
		if line != "" {
			result = append(result, line)
		}
	}
	return result
}
