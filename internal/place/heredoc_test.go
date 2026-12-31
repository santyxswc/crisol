/*
 * @file heredoc_test.go
 * @brief Test heredoc detection
 * @author Santiago Caicedo
 */

package place

import (
	"testing"
)

func TestHeredocDetection(t *testing.T) {
	src := `<?php echo <<<EOT
$x
EOT; ?>`
	block := lexPHP(src, 0)
	if block.broken {
		t.Fatal("the block could not be read")
	}
	literals := block.literals(block.codeEnd)
	if len(literals) != 1 || literals[0] != "$x" {
		t.Errorf("literals = %q, want the text of the heredoc", literals)
	}
	if block.end != len(src) {
		t.Errorf("the block ends at %d, want %d", block.end, len(src))
	}
}

func TestHeredocFull(t *testing.T) {
	src := `<?php echo <<<EOT
$x
EOT; ?>`
	idx := -1
	for i := 0; i < len(src)-1; i++ {
		if src[i] == '$' && src[i+1] == 'x' {
			idx = i
			break
		}
	}
	line, col := 1, 1
	for i := 0; i < idx; i++ {
		if src[i] == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	// Inside the text of the heredoc there is no statement.
	checkFragment(t, src, line, col, Unknown)
}
