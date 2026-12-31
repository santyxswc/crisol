/*
 * @file detect.go
 * @brief Finds the place of the page where an output statement of a PHP file
 *        writes.
 * @author Santiago Caicedo
 */

package place

import (
	"bytes"
	"strings"
)

// Options says what may be assumed about the files that are read.
type Options struct {
	// FragmentsInBody takes a file that does not start the document to be
	// included in the text of the page. Without it the place of an output
	// in such a file is Unknown, because it depends on who includes it.
	FragmentsInBody bool
}

// Detect is DetectWith with nothing assumed about files that do not start
// the document.
func Detect(src []byte, line, col int) Place {
	return DetectWith(src, line, col, Options{})
}

// DetectWith returns the place of the page where the output statement at
// line and col of a PHP file writes. Both are 1-based and col counts bytes.
// The position is that of the `echo` keyword or any other point of the code
// of the statement, or a point of a `<?= ... ?>` block.
//
// The HTML outside the PHP blocks is read from the start of the file to the
// position, the way a browser does. The answer is Unknown whenever that
// reading leaves a doubt, because a wrong place would silence an alarm that
// is real.
//
// What the reading assumes:
//
//   - What a variable or a call writes stays in its place and is not empty.
//     Only the string literals of a block are looked at: when one contains a
//     character that could change the state of the page, nothing after it is
//     known. It does not matter whether the literal is written or is only an
//     argument.
//   - The file is written from top to bottom. The branches of a condition
//     are read one after the other, a loop is read once, and the HTML in the
//     body of a function is read where it is declared.
func DetectWith(src []byte, line, col int, opts Options) Place {
	off := offsetOf(src, line, col)
	if off < 0 {
		return Unknown
	}
	text := string(src)
	var pg page
	for i := 0; i < len(text); {
		start := nextPHP(text, i)
		if off < start {
			return Unknown // the position is in the HTML
		}
		pg.feed(text[i:start])
		if start == len(text) {
			return Unknown
		}
		block := lexPHP(text, start)
		if pg.lost || pg.cut || block.broken {
			return Unknown
		}
		if off >= block.end {
			if anyMatters(block.literals(block.codeEnd), pg.special()) {
				return Unknown
			}
			pg.block()
			i = block.end
			continue
		}
		if !block.isCode(off) || !pg.document && !opts.FragmentsInBody {
			return Unknown
		}
		// The literals of the block up to the end of the statement: the
		// ones before the position may have been written already, and the
		// rest are written next to the data.
		if anyMatters(block.literals(block.statementEnd(off)), pg.special()) {
			return Unknown
		}
		return pg.place()
	}
	return Unknown
}

// offsetOf returns the offset in src of a 1-based line and byte column, or
// -1 when the file has no such position.
func offsetOf(src []byte, line, col int) int {
	if line < 1 || col < 1 {
		return -1
	}
	start := 0
	for n := 1; n < line; n++ {
		next := bytes.IndexByte(src[start:], '\n')
		if next < 0 {
			return -1
		}
		start += next + 1
	}
	length := bytes.IndexByte(src[start:], '\n')
	if length < 0 {
		length = len(src) - start
	}
	if col > length {
		return -1
	}
	return start + col - 1
}

// anyMatters reports whether one of the literals contains one of the bytes
// of special.
func anyMatters(literals []string, special string) bool {
	for _, literal := range literals {
		if strings.ContainsAny(literal, special) {
			return true
		}
	}
	return false
}
