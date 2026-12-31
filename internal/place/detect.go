/*
 * @file detect.go
 * @brief Detects the HTML output place from PHP source code
 * @author Santiago Caicedo
 */

package place

import (
	"strings"
)

// Detect analyzes PHP source code and a position (line, col) where an echoed
// expression starts, and returns the HTML output place.
// It runs a small HTML state machine over the text that precedes the expression:
// the inline HTML outside PHP tags since the beginning of the file.
// Returns Unknown whenever the state cannot be decided (dynamic pieces inside
// a tag, heredocs, the position not found, or position inside a PHP tag with
// complex content before the expression).
func Detect(src []byte, line, col int) Place {
	d := &detector{
		src:  src,
		line: line,
		col:  col,
	}
	return d.detect()
}

type detector struct {
	src  []byte
	line int
	col  int

	// State machine state
	inTag           bool
	inScript        bool
	tagName         string
	attrName        string
	attrValueQuote  byte // 0 = unquoted, '"' = double, '\'' = single
	inAttrValue     bool
	expectAttrValue bool // set after = in tag, before value starts
	inJSString      bool
	jsStringQuote   byte // '"' or '\''
	inHandler       bool
	handlerQuote    byte // '"' or '\''

	// Position tracking
	currentLine int
	currentCol  int
	foundPos    bool
	result      Place

	// PHP tag handling
	inPHPTag    bool
	savedState  *savedDetectorState
	phpTagDepth int // 0 = not in PHP tag, 1 = saw <, 2 = saw <? (in PHP tag)

	// Buffer for building names
	nameBuf strings.Builder
}

type savedDetectorState struct {
	inTag           bool
	inScript        bool
	tagName         string
	attrName        string
	attrValueQuote  byte
	inAttrValue     bool
	expectAttrValue bool
	inJSString      bool
	jsStringQuote   byte
	inHandler       bool
	handlerQuote    byte
}

func (d *detector) detect() Place {
	d.currentLine = 1
	d.currentCol = 1

	i := 0
	for i < len(d.src) {
		ch := d.src[i]

		// Check if we've reached the target position
		if d.currentLine == d.line && d.currentCol == d.col {
			d.foundPos = true
			// If inside a PHP tag, restore saved state
			if d.inPHPTag && d.savedState != nil {
				d.restoreState(d.savedState)
			} else if d.inPHPTag && d.savedState == nil {
				// Heredoc or dynamic content
				d.result = Unknown
				break
			}
			d.result = d.currentPlace()
			break
		}

		// Handle PHP tag state machine
		if d.phpTagDepth == 0 {
			// Not in PHP tag, check for start
			if ch == '<' && i+1 < len(d.src) && d.src[i+1] == '?' {
				// Save state before entering PHP tag
				d.savedState = &savedDetectorState{
					inTag:           d.inTag,
					inScript:        d.inScript,
					tagName:         d.tagName,
					attrName:        d.attrName,
					attrValueQuote:  d.attrValueQuote,
					inAttrValue:     d.inAttrValue,
					expectAttrValue: d.expectAttrValue,
					inJSString:      d.inJSString,
					jsStringQuote:   d.jsStringQuote,
					inHandler:       d.inHandler,
					handlerQuote:    d.handlerQuote,
				}
				if d.containsHeredoc(i) {
					d.savedState = nil
				}
				d.phpTagDepth = 1 // Saw <
				// Process < for position tracking, then skip ? in next iteration
			} else {
				// Normal HTML processing
				d.processChar(ch)
			}
		} else if d.phpTagDepth == 1 {
			// Saw <, now at ?
			d.phpTagDepth = 2 // Now in PHP tag
			d.inPHPTag = true
			// Don't process ? for HTML, just track position
		} else {
			// In PHP tag (phpTagDepth == 2)
			if ch == '?' && i+1 < len(d.src) && d.src[i+1] == '>' {
				// End of PHP tag
				d.phpTagDepth = 0
				d.inPHPTag = false
				// Skip > in next iteration
				i++ // Skip >
				// Update position for >
				if ch == '\n' { // ch is ?, not \n
					d.currentLine++
					d.currentCol = 1
				} else {
					d.currentCol++
				}
				// Update position for >
				d.currentCol++
				continue
			}
			// Inside PHP tag, just track position
		}

		// Update position
		if ch == '\n' {
			d.currentLine++
			d.currentCol = 1
		} else {
			d.currentCol++
		}
		i++
	}

	if !d.foundPos {
		return Unknown
	}
	return d.result
}

// containsHeredoc checks if the PHP tag starting at start contains heredoc/nowdoc syntax (<<<)
func (d *detector) containsHeredoc(start int) bool {
	// Scan forward from <? to ?> looking for <<<
	for i := start + 2; i < len(d.src); i++ {
		ch := d.src[i]
		if ch == '?' && i+1 < len(d.src) && d.src[i+1] == '>' {
			break // End of PHP tag
		}
		if ch == '<' && i+2 < len(d.src) {
			if d.src[i+1] == '<' && d.src[i+2] == '<' {
				return true
			}
		}
	}
	return false
}

func (d *detector) restoreState(s *savedDetectorState) {
	d.inTag = s.inTag
	d.inScript = s.inScript
	d.tagName = s.tagName
	d.attrName = s.attrName
	d.attrValueQuote = s.attrValueQuote
	d.inAttrValue = s.inAttrValue
	d.expectAttrValue = s.expectAttrValue
	d.inJSString = s.inJSString
	d.jsStringQuote = s.jsStringQuote
	d.inHandler = s.inHandler
	d.handlerQuote = s.handlerQuote
}

func (d *detector) processChar(ch byte) {
	// Inside a JavaScript string in a script element
	if d.inScript && d.inJSString {
		if ch == d.jsStringQuote {
			d.inJSString = false
			d.jsStringQuote = 0
		} else if ch == '\\' {
			// Escape sequence - next char is skipped by caller
		} else if ch == '\n' || ch == '\r' {
			d.inJSString = false
			d.jsStringQuote = 0
		}
		return
	}

	// Inside a JavaScript string in an event handler
	if d.inHandler && d.inJSString {
		if ch == d.handlerQuote {
			d.inJSString = false
			d.handlerQuote = 0
		} else if ch == '\\' {
			// Escape sequence
		} else if ch == '\n' || ch == '\r' {
			d.inJSString = false
			d.handlerQuote = 0
		}
		return
	}

	// Inside an attribute value (quoted or unquoted)
	if d.inAttrValue {
		if d.attrValueQuote != 0 {
			// Quoted attribute value
			if ch == d.attrValueQuote {
				d.inAttrValue = false
				d.attrValueQuote = 0
				d.attrName = ""
				d.inHandler = false
			} else if d.inHandler && !d.inJSString {
				// Inside handler attribute, check for JS string start
				if ch == '"' || ch == '\'' {
					d.inJSString = true
					d.handlerQuote = ch
				}
			}
		} else {
			// Unquoted attribute value - ends at whitespace, >, or /
			if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '>' || ch == '/' {
				d.inAttrValue = false
				d.attrValueQuote = 0
				d.attrName = ""
				d.inHandler = false
			} else if d.inHandler && !d.inJSString {
				// Inside handler attribute, check for JS string start
				if ch == '"' || ch == '\'' {
					d.inJSString = true
					d.handlerQuote = ch
				}
			}
		}
		return
	}

	// Expecting attribute value after = (but not yet in value)
	if d.expectAttrValue {
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			// Whitespace before value - continue expecting
			return
		}
		if ch == '"' || ch == '\'' {
			// Quoted attribute value
			d.inAttrValue = true
			d.attrValueQuote = ch
			d.expectAttrValue = false
			if strings.HasPrefix(strings.ToLower(d.attrName), "on") {
				d.inHandler = true
			}
			return
		}
		if ch == '>' || ch == '/' {
			// Tag ended without value
			d.expectAttrValue = false
			return
		}
		// Unquoted attribute value starts
		d.inAttrValue = true
		d.attrValueQuote = 0
		d.expectAttrValue = false
		if strings.HasPrefix(strings.ToLower(d.attrName), "on") {
			d.inHandler = true
		}
		return
	}

	// Inside a tag
	if d.inTag {
		if ch == '>' {
			// Finalize tag name if not already set
			if d.tagName == "" {
				d.tagName = d.nameBuf.String()
			}
			d.inTag = false
			d.expectAttrValue = false
			if strings.EqualFold(d.tagName, "script") {
				d.inScript = true
			}
			d.tagName = ""
			d.attrName = ""
			d.nameBuf.Reset()
			return
		}

		if ch == '"' || ch == '\'' {
			d.inAttrValue = true
			d.attrValueQuote = ch
			d.expectAttrValue = false
			if strings.HasPrefix(strings.ToLower(d.attrName), "on") {
				d.inHandler = true
			}
			d.nameBuf.Reset()
			return
		}

		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '/' {
			if d.tagName == "" {
				d.tagName = d.nameBuf.String()
				d.nameBuf.Reset()
			} else if d.attrName == "" {
				d.attrName = d.nameBuf.String()
				d.nameBuf.Reset()
			}
			return
		}

		if ch == '=' {
			if d.tagName == "" {
				d.tagName = d.nameBuf.String()
				d.nameBuf.Reset()
			} else if d.attrName == "" {
				d.attrName = d.nameBuf.String()
				d.nameBuf.Reset()
			}
			d.expectAttrValue = true
			return
		}

		// Building tag name or attribute name
		d.nameBuf.WriteByte(ch)
		return
	}

	// Outside any tag
	if ch == '<' {
		// Check for closing tag
		if d.currentCol < len(d.src) && d.src[d.currentCol] == '/' {
			d.inTag = true
			d.tagName = ""
			d.attrName = ""
			d.nameBuf.Reset()
			return
		}
		d.inTag = true
		d.tagName = ""
		d.attrName = ""
		d.nameBuf.Reset()
		return
	}

	// Inside script element but not in JS string - check for quote starting JS string
	if d.inScript && !d.inJSString {
		if ch == '"' || ch == '\'' {
			d.inJSString = true
			d.jsStringQuote = ch
		}
		return
	}
}

func (d *detector) currentPlace() Place {
	if d.inHandler && d.inJSString {
		switch d.handlerQuote {
		case '"':
			return HandlerDouble
		case '\'':
			return HandlerSingle
		}
		return Unknown
	}

	if d.inScript && d.inJSString {
		switch d.jsStringQuote {
		case '"':
			return ScriptDouble
		case '\'':
			return ScriptSingle
		}
		return Unknown
	}

	if d.inAttrValue || d.expectAttrValue {
		switch d.attrValueQuote {
		case '"':
			return AttrDouble
		case '\'':
			return AttrSingle
		case 0:
			return AttrUnquoted
		}
		return Unknown
	}

	if d.inTag {
		return Unknown
	}

	if d.inScript {
		return Unknown
	}

	return HTMLBody
}
