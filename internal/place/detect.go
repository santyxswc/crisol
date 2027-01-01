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

// Options says what may be assumed about the files that are read, and whose
// output is looked for.
type Options struct {
	// FragmentsInBody takes a file that does not start the document to be
	// included in the text of the page, and a function that writes to be
	// called there. Without it the place of an output in such a file or in a
	// function is Unknown, because it depends on who includes or calls it.
	FragmentsInBody bool

	// Functions are the functions whose output is looked for, as `name` or
	// `Class::method`. The place is then known only when the statement writes
	// what they return as it is: a call to another function may have put it
	// inside markup of its own. When empty, every value is taken to be written
	// as it is.
	Functions []string
}

// Reason is a short code that says why a place is Unknown.
type Reason string

const (
	// ReasonPosition: the position is not in an output statement that can be
	// read, such as echo.
	ReasonPosition Reason = "position"
	// ReasonPHP: the PHP code before or at the position cannot be read.
	ReasonPHP Reason = "php"
	// ReasonNested: the value written is not the result of the function but of
	// other code that got it, and may hold it inside markup of its own.
	ReasonNested Reason = "nested"
	// ReasonFragment: the file does not start the document.
	ReasonFragment Reason = "fragment"
	// ReasonFunction: the statement is in a function, which writes wherever it
	// is called.
	ReasonFunction Reason = "function"
	// ReasonMarkup: PHP strings hold markup that leaves the page in a state
	// that cannot be told.
	ReasonMarkup Reason = "markup"
	// ReasonHTML: the HTML before the position leaves a doubt.
	ReasonHTML Reason = "html"
	// ReasonSeveral: the statement writes values in different places.
	ReasonSeveral Reason = "several"
	// ReasonURL: the start of an address, where `javascript:` would fit.
	ReasonURL Reason = "url"
	// ReasonScript: code of a script or of an event handler, outside a string
	// that can be followed.
	ReasonScript Reason = "script"
	// ReasonStyle: a style, or a page inside an attribute.
	ReasonStyle Reason = "style"
	// ReasonTag: the name of a tag or attribute, a comment, or an element
	// whose content is not the text of the page.
	ReasonTag Reason = "tag"
)

// Reasons returns every reason there is.
func Reasons() []Reason {
	return []Reason{
		ReasonNested, ReasonFragment, ReasonFunction, ReasonMarkup, ReasonHTML, ReasonSeveral,
		ReasonURL, ReasonScript, ReasonStyle, ReasonTag, ReasonPosition, ReasonPHP,
	}
}

// Detect is DetectWith with nothing assumed about files that do not start
// the document.
func Detect(src []byte, line, col int) Place {
	return DetectWith(src, line, col, Options{})
}

// DetectWith is Locate without the reason.
func DetectWith(src []byte, line, col int, opts Options) Place {
	p, _ := Locate(src, line, col, opts)
	return p
}

// Locate returns the place of the page where the output statement at line and
// col of a PHP file writes, and the reason when it is Unknown. Both are
// 1-based and col counts bytes. The position is that of the `echo` keyword or
// any other point of the code of the statement, or a point of a `<?= ... ?>`
// block.
//
// The HTML outside the PHP blocks is read from the start of the file to the
// position, the way a browser does, and then the literals that an echo writes
// before the value. In a function the reading starts at its body. The answer
// is Unknown whenever that leaves a doubt, because a wrong place would silence
// an alarm that is real.
//
// What the reading assumes:
//
//   - What a variable or a call writes stays in its place and is not empty.
//   - The literals of the code before the statement may have been written or
//     not, in any order. In the text of the page they change nothing when each
//     expression that joins them closes every tag it opens; elsewhere, when
//     none has a character that could change the state. Otherwise nothing
//     after them is known.
//   - The file is written from top to bottom. The branches of a condition
//     are read one after the other and a loop is read once.
//   - With Functions, a file that is included does not change the variables
//     of the one that includes it.
func Locate(src []byte, line, col int, opts Options) (Place, Reason) {
	off := offsetOf(src, line, col)
	if off < 0 {
		return Unknown, ReasonPosition
	}
	text := string(src)
	all := readBlocks(text)
	at, reason := blockAt(all, off)
	if reason != "" {
		return Unknown, reason
	}
	return locateIn(text, all, at, off, opts)
}

// locateIn is Locate for an offset in the code of the block at, when the
// blocks of the file were read already.
func locateIn(text string, all []*phpBlock, at, off int, opts Options) (Place, Reason) {
	blocks, last := all[:at+1], all[at]
	scope := scopeOf(text, all, off)
	stmt := last.outputAt(text, off)
	if len(opts.Functions) > 0 {
		if stmt == nil {
			return Unknown, ReasonPosition
		}
		if !writesResultOf(text, all, stmt, scope, opts.Functions) {
			return Unknown, ReasonNested
		}
	}

	var pg page
	html := scope.start // where the HTML that was not read yet starts
	for _, block := range blocks {
		if block.end <= scope.start {
			continue
		}
		from := max(block.codeStart, scope.start)
		if html < block.start {
			if block.inFunction != scope.function {
				// It belongs to a function declared here, not to the page.
				return Unknown, ReasonHTML
			}
			pg.feed(text[html:block.start])
		}
		html = block.end
		if pg.lost || pg.cut {
			return Unknown, ReasonHTML
		}
		to := block.codeEnd
		if off < block.end {
			to = off
			if stmt != nil {
				to = stmt.start
			}
		}
		if !harmless(text, block, from, to, pg) {
			return Unknown, ReasonMarkup
		}
		if off >= block.end {
			pg.block()
		}
	}
	switch {
	case opts.FragmentsInBody:
	case scope.function > 0:
		return Unknown, ReasonFunction
	case !pg.document:
		return Unknown, ReasonFragment
	}
	if stmt == nil {
		if anyMatters(last.literalsIn(off, last.statementEnd(off)), pg.special()) {
			return Unknown, ReasonMarkup
		}
		return pg.place()
	}
	return stmt.place(pg, last.writtenAfter(text, last.statementEnd(off)))
}

// blockAt returns the index of the block that has the offset in its code, or
// the reason why there is none.
func blockAt(blocks []*phpBlock, off int) (int, Reason) {
	if n := len(blocks); n > 0 && blocks[n-1].broken {
		return 0, ReasonPHP
	}
	for i, b := range blocks {
		if off >= b.start && off < b.end && b.isCode(off) {
			return i, ""
		}
	}
	return 0, ReasonPosition // the position is in the HTML or in a text
}

// readBlocks returns the PHP blocks of the file. When one could not be read,
// it is the last.
func readBlocks(text string) (blocks []*phpBlock) {
	open := 0 // functions whose body is open
	var brackets []bool
	for i := 0; i < len(text); {
		start := nextPHP(text, i)
		if start == len(text) {
			break
		}
		block := lexPHP(text, start)
		block.inFunction = open
		blocks = append(blocks, &block)
		if block.broken {
			return blocks
		}
		for _, p := range block.pieces {
			switch p.kind {
			case pieceOpen:
				brackets = append(brackets, p.function)
				if p.function {
					open++
				}
			case pieceClose:
				if n := len(brackets); n > 0 {
					if brackets[n-1] {
						open--
					}
					brackets = brackets[:n-1]
				}
			}
		}
		i = block.end
	}
	return blocks
}

// harmless reports whether the literals of the code between two offsets leave
// the page as it is, whichever of them are written and in whatever order.
func harmless(text string, block *phpBlock, from, to int, pg page) bool {
	if pg.state != stateText {
		return !anyMatters(block.literalsIn(from, to), pg.special())
	}
	for _, c := range block.chains(text, from, to, false) {
		after := pg
		if !after.write(c.parts, nil) || after.state != stateText || after.cut || after.foreign != pg.foreign {
			return false
		}
	}
	return true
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
