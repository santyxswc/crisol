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
	t.Logf("Source bytes: %v", []byte(src))

	// Test containsHeredoc directly
	d := &detector{src: []byte(src)}
	result := d.containsHeredoc(0)
	t.Logf("containsHeredoc(0) = %v", result)
	if !result {
		t.Error("containsHeredoc should return true")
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
	result := Detect([]byte(src), line, col)
	t.Logf("Result: %v", result)
	if result != Unknown {
		t.Errorf("Expected Unknown, got %v", result)
	}
}
