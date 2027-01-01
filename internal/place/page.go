/*
 * @file page.go
 * @brief Follows the state of an HTML page that is written in pieces, with
 *        PHP blocks between them.
 * @author Santiago Caicedo
 */

package place

import (
	"html"
	"slices"
	"strings"
)

// htmlState is a state of the HTML tokenizer. The names are those of the
// HTML standard; states that make no difference here are joined.
type htmlState int

const (
	stateText         htmlState = iota // text of the page
	stateRaw                           // content of an element that holds no tags
	stateComment                       // comment between <!-- and -->
	stateBogus                         // doctype or bogus comment, up to >
	stateTagName                       // name of a tag
	stateBeforeName                    // inside a tag, before an attribute
	stateAttrName                      // name of an attribute
	stateAfterName                     // after the name and a space
	stateBeforeValue                   // after the equals sign
	stateQuotedValue                   // value between quotes
	stateUnquotedText                  // value without quotes
)

const (
	// spaces are the bytes that HTML takes as white space.
	spaces = " \t\n\r\f"
	// tagSpecial are the bytes that can end or start something in a tag or
	// in a value without quotes.
	tagSpecial = spaces + "<>\"'=/`"
	// scriptSpecial are the bytes that can change what a script is in the
	// middle of.
	scriptSpecial = "\"'`\\/<\n\r"
)

// rawElements are the elements whose content is not read as tags. The
// content of noscript is, but only by browsers that run no scripts.
var rawElements = []string{
	"script", "style", "title", "textarea", "xmp", "iframe", "noembed",
	"noframes", "noscript", "plaintext",
}

// foreignElements are the elements whose content has other rules: there the
// raw elements may be read as tags.
var foreignElements = []string{"svg", "math"}

// urlAttributes are the attributes whose value is an address.
var urlAttributes = []string{
	"href", "src", "action", "formaction", "data", "poster", "background",
	"cite", "longdesc", "manifest", "ping", "xlink:href", "srcset",
}

// codeAttributes are the attributes whose value is read again as CSS or as
// a page of its own.
var codeAttributes = []string{"style", "srcdoc"}

// codeSchemes are the schemes whose address is a program or a page.
var codeSchemes = []string{"javascript:", "vbscript:", "data:"}

// scriptTypes are the types of a script element that a browser runs as
// JavaScript. No type at all is JavaScript too.
var scriptTypes = []string{
	"", "module",
	"application/ecmascript", "application/javascript",
	"application/x-ecmascript", "application/x-javascript",
	"text/ecmascript", "text/javascript", "text/javascript1.0",
	"text/javascript1.1", "text/javascript1.2", "text/javascript1.3",
	"text/javascript1.4", "text/javascript1.5", "text/jscript",
	"text/livescript", "text/x-ecmascript", "text/x-javascript",
}

// page is the state of the page at some point of the file. Its zero value is
// the text of the page.
type page struct {
	state    htmlState
	lost     bool // the state is no longer known
	cut      bool // the last piece ended where the next byte decides the state
	document bool // the file starts the document
	foreign  int  // foreign elements that are open

	tag     string          // name of the tag, up to its first PHP block
	tagPHP  bool            // a PHP block wrote part of the name
	closing bool            // it is an end tag
	slash   bool            // the last byte in the tag was a slash
	attrPHP bool            // a PHP block may have written attributes
	attrs   map[string]attr // attributes of the tag that say how a script runs

	attr  attr
	quote byte   // quote of the value
	code  script // code of the script element or of the event handler

	element string // raw element that is open
	escaped bool   // the script element is between <!-- and -->
	fresh   bool   // a comment was just opened
	rest    string // what is known to be written after the value being placed
}

// attr is an attribute of a tag.
type attr struct {
	name     string // in lower case, up to its first PHP block
	namePHP  bool   // a PHP block wrote part of the name
	value    string // what the file itself writes in the value
	valuePHP bool   // a PHP block wrote part of the value
}

// feed reads the next piece of HTML.
func (p *page) feed(text string) {
	if text == "" || p.lost {
		return
	}
	p.cut = false
	if p.fresh {
		// `<!-->` is a whole comment, if the block between wrote nothing.
		p.fresh = false
		p.lost = strings.HasPrefix(text, ">") || strings.HasPrefix(text, "->")
	}
	for i := 0; i < len(text) && !p.lost; {
		switch p.state {
		case stateText:
			i += p.inText(text[i:])
		case stateRaw:
			i += p.inRaw(text[i:])
		case stateComment:
			i += p.inComment(text[i:])
		case stateBogus:
			if text[i] == '>' {
				p.state = stateText
			}
			i++
		case stateQuotedValue:
			i += p.inQuoted(text[i:])
		default:
			p.inTag(text[i])
			i++
		}
	}
}

// inText reads text of the page up to the next tag or comment, and returns
// the number of bytes read.
func (p *page) inText(text string) int {
	n := strings.IndexByte(text, '<')
	if n < 0 {
		return len(text)
	}
	rest := text[n:]
	switch {
	case len(rest) == 1 || rest == "</" || isCutOf(rest, "<!--") || isCutOf(rest, "<!doctype"):
		p.cut = true
		return len(text)
	case isLetter(rest[1]):
		p.openTag(false)
		return n + 1
	case rest[1] == '/' && isLetter(rest[2]):
		p.openTag(true)
		return n + 2
	case strings.HasPrefix(rest, "</>"):
		return n + 3
	case strings.HasPrefix(rest, "<!--"):
		return n + p.openComment(rest)
	case hasPrefixFold(rest, "<![CDATA["):
		// It hides its content in foreign elements and nowhere else.
		p.lost = true
	case rest[1] == '!' || rest[1] == '/' || rest[1] == '?':
		if hasPrefixFold(rest, "<!doctype") {
			p.document = true
		}
		p.state = stateBogus
		return n + 2
	}
	return n + 1
}

// openComment reads the start of a comment and returns the number of bytes
// read. `<!-->` and `<!--->` are whole comments.
func (p *page) openComment(text string) int {
	const opening = len("<!--")
	rest := text[opening:]
	switch {
	case strings.HasPrefix(rest, ">"):
		return opening + 1
	case strings.HasPrefix(rest, "->"):
		return opening + 2
	}
	p.state = stateComment
	p.fresh = rest == ""
	return opening
}

// inComment reads a comment up to its end and returns the number of bytes
// read.
func (p *page) inComment(text string) int {
	for i := range len(text) {
		for _, end := range []string{"-->", "--!>"} {
			if strings.HasPrefix(text[i:], end) {
				p.state = stateText
				return i + len(end)
			}
			if isCutOf(text[i:], end) {
				p.cut = true
			}
		}
	}
	return len(text)
}

// inRaw reads the content of a raw element up to its end tag, and returns
// the number of bytes read. Nothing else ends it: in a script the end tag
// counts inside a string or a comment too.
func (p *page) inRaw(text string) int {
	isScript := p.element == "script"
	end := "</" + p.element
	for i := range len(text) {
		rest := text[i:]
		if strings.HasPrefix(rest, "-->") {
			p.escaped = false
		}
		if rest[0] != '<' {
			continue
		}
		if isCutOf(rest, end) || isScript && (isCutOf(rest, "<!--") || p.escaped && isCutOf(rest, "<script")) {
			p.cut = true
			break
		}
		if isTag(rest, end) {
			p.code.feed(text[:i])
			p.openTag(true)
			p.tag, p.state = p.element, stateBeforeName
			return i + len(end)
		}
		if p.foreign > 0 {
			// Whether this opens a tag depends on the element around.
			p.lost = true
			break
		}
		if isScript && strings.HasPrefix(rest, "<!--") {
			p.escaped = true
		}
		if isScript && p.escaped && isTag(rest, "<script") {
			// Now the next end tag does not end the element.
			p.lost = true
			break
		}
	}
	if isScript {
		p.code.feed(text)
	}
	return len(text)
}

// openTag starts a tag, just before its name.
func (p *page) openTag(closing bool) {
	p.state = stateTagName
	p.tag, p.tagPHP, p.closing = "", false, closing
	p.slash, p.attrPHP, p.attrs = false, false, nil
	p.attr = attr{}
}

// inTag reads one byte of a tag, outside the values between quotes.
func (p *page) inTag(c byte) {
	space := strings.IndexByte(spaces, c) >= 0
	switch p.state {
	case stateUnquotedText:
		switch {
		case space:
			p.endAttr()
			p.state = stateBeforeName
		case c == '>':
			p.endTag()
		case (c == '"' || c == '\'') && p.attr.value == "" && p.attr.valuePHP:
			// If the block before wrote nothing, this opens the value.
			p.lost = true
		default:
			p.attr.value += string([]byte{c})
		}
		return
	case stateBeforeValue:
		switch {
		case space:
		case c == '"' || c == '\'':
			p.state, p.quote = stateQuotedValue, c
			p.code = script{handler: true}
		case c == '>':
			p.endTag()
		default:
			p.state = stateUnquotedText
			p.attr.value = string([]byte{c})
		}
		return
	}
	switch {
	case c == '>':
		p.endTag()
		return
	case c == '/':
		p.endAttr()
		p.state = stateBeforeName
	case space:
		if p.state == stateAttrName {
			p.state = stateAfterName
		} else if p.state == stateTagName {
			p.state = stateBeforeName
		}
	case c == '=' && (p.state == stateAttrName || p.state == stateAfterName):
		p.state = stateBeforeValue
	case p.state == stateTagName:
		if !p.tagPHP {
			p.tag += strings.ToLower(string([]byte{c}))
		}
	default:
		if p.state != stateAttrName {
			p.endAttr()
			p.state = stateAttrName
		}
		if !p.attr.namePHP {
			p.attr.name += strings.ToLower(string([]byte{c}))
		}
	}
	p.slash = c == '/'
}

// inQuoted reads a value between quotes up to its end, and returns the
// number of bytes read.
func (p *page) inQuoted(text string) int {
	n := strings.IndexByte(text, p.quote)
	end := n >= 0
	if !end {
		n = len(text)
	}
	p.attr.value += text[:n]
	p.code.feed(text[:n])
	if !end {
		return n
	}
	p.endAttr()
	p.state = stateBeforeName
	return n + 1
}

// endAttr closes the attribute that is open, if any. Of two attributes with
// the same name the browser takes the first.
func (p *page) endAttr() {
	if p.attr.namePHP {
		p.attrPHP = true
	}
	if name := p.attr.name; name == "type" || name == "language" {
		if _, ok := p.attrs[name]; !ok {
			if p.attrs == nil {
				p.attrs = make(map[string]attr)
			}
			p.attrs[name] = p.attr
		}
	}
	p.attr = attr{}
	p.slash = false
}

// endTag closes the tag and enters its content.
func (p *page) endTag() {
	selfClosing := p.slash
	p.endAttr()
	p.state = stateText
	if p.tagPHP && (startsAny(p.tag, rawElements) || startsAny(p.tag, foreignElements)) {
		p.lost = true
		return
	}
	foreign := slices.Contains(foreignElements, p.tag)
	if p.closing {
		if foreign && p.foreign > 0 {
			p.foreign--
		}
		return
	}
	switch {
	case p.tag == "html" || p.tag == "head" || p.tag == "body":
		p.document = true
	case foreign && !selfClosing:
		p.foreign++
	case p.tag == "plaintext", slices.Contains(rawElements, p.tag) && p.foreign > 0 && selfClosing:
		// Nothing ends the first; the second is empty or not depending on
		// the element around.
		p.lost = true
	case slices.Contains(rawElements, p.tag):
		p.state, p.element, p.escaped = stateRaw, p.tag, false
		// The code of a script inside a foreign element has entities.
		p.code = script{unknown: p.foreign > 0 || !p.runsJavaScript()}
	}
}

// runsJavaScript reports whether the attributes of the script tag say for
// sure that its content is JavaScript.
func (p *page) runsJavaScript() bool {
	if p.attrPHP {
		return false
	}
	kind, ok := p.attrs["type"]
	if !ok {
		kind, ok = p.attrs["language"]
		if ok && kind.value != "" {
			kind.value = "text/" + kind.value
		}
	}
	if kind.valuePHP {
		return false
	}
	return slices.Contains(scriptTypes, strings.ToLower(strings.Trim(kind.value, spaces)))
}

// special returns the bytes that, written at this point, could change the
// state of the page.
func (p *page) special() string {
	switch p.state {
	case stateText:
		return "<"
	case stateRaw:
		if p.element == "script" {
			return scriptSpecial
		}
		return "<"
	case stateComment, stateBogus:
		return "->"
	case stateQuotedValue:
		if !p.isHandler() {
			return string([]byte{p.quote})
		}
		if p.code.openString() != 0 {
			return "\"'\\&\n\r"
		}
		return scriptSpecial + "&"
	}
	return tagSpecial
}

// block goes over a PHP block whose literals change nothing. Inside a tag it
// may have written part of a name or of a value.
func (p *page) block() {
	switch p.state {
	case stateTagName:
		p.tagPHP = true
	case stateBeforeName, stateAfterName:
		p.endAttr()
		p.state = stateAttrName
		p.attr.namePHP = true
	case stateAttrName:
		p.attr.namePHP = true
	case stateBeforeValue:
		p.state = stateUnquotedText
		p.attr.valuePHP = true
	case stateQuotedValue, stateUnquotedText:
		p.attr.valuePHP = true
		p.code.block()
	case stateRaw:
		p.code.block()
	}
}

// place returns the place of what is written at this point, and the reason
// when it is Unknown.
func (p *page) place() (Place, Reason) {
	switch p.state {
	case stateText:
		return HTMLBody, ""
	case stateRaw:
		switch p.element {
		case "title", "textarea":
			// Only the end tag means something here, and entities are
			// resolved as in the body. To do harm the text has to close the
			// element and then open a tag, and text that is harmless in the
			// body opens none.
			return HTMLBody, ""
		case "script":
			switch p.code.openString() {
			case '"':
				return ScriptDouble, ""
			case '\'':
				return ScriptSingle, ""
			}
			if p.code.wantsValue() && endsValue(p.rest) {
				return ScriptValue, ""
			}
			return Unknown, ReasonScript
		case "style":
			return Unknown, ReasonStyle
		}
	case stateBeforeValue, stateQuotedValue, stateUnquotedText:
		return p.valuePlace()
	}
	return Unknown, ReasonTag
}

// valuePlace returns the place of what is written in the value of the
// attribute that is open, and the reason when it is Unknown.
func (p *page) valuePlace() (Place, Reason) {
	name := p.attr.name
	quoted := p.state == stateQuotedValue
	switch {
	case p.closing:
		return Unknown, ReasonTag // the browser drops the attributes of an end tag
	case p.attr.namePHP && (p.isHandler() || strings.HasPrefix("on", name) || startsAny(name, urlAttributes) || startsAny(name, codeAttributes)):
		return Unknown, ReasonTag // the block may have completed any of those names
	case p.isHandler():
		// Outside a string it is code, which no escaping makes safe. The
		// templates have one quote for the attribute and the other for the
		// string.
		switch open := p.code.openString(); {
		case quoted && p.quote == '\'' && open == '"':
			return HandlerDouble, ""
		case quoted && p.quote == '"' && open == '\'':
			return HandlerSingle, ""
		}
		return Unknown, ReasonScript
	case slices.Contains(codeAttributes, name):
		return Unknown, ReasonStyle
	case slices.Contains(urlAttributes, name) && !hasSafeStart(p.attr.value):
		return Unknown, ReasonURL
	case !quoted:
		return AttrUnquoted, ""
	case p.quote == '"':
		return AttrDouble, ""
	}
	return AttrSingle, ""
}

// isHandler reports whether the attribute that is open is an event handler.
func (p *page) isHandler() bool {
	return strings.HasPrefix(p.attr.name, "on")
}

// hasSafeStart reports whether the start of an address already rules out
// that what follows turns it into code. Browsers skip spaces and control
// characters at the start, and line breaks and tabs anywhere.
func hasSafeStart(value string) bool {
	value = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(html.UnescapeString(value))
	value = strings.ToLower(strings.TrimLeftFunc(value, func(r rune) bool { return r <= ' ' }))
	for _, scheme := range codeSchemes {
		if strings.HasPrefix(value, scheme) || strings.HasPrefix(scheme, value) {
			return false
		}
	}
	return true
}

// startsAny reports whether one of the names starts with prefix.
func startsAny(prefix string, names []string) bool {
	return slices.ContainsFunc(names, func(name string) bool { return strings.HasPrefix(name, prefix) })
}

// isCutOf reports whether text, which goes up to a PHP block, is the start
// of token or all of it, in any case, so that what follows decides.
func isCutOf(text, token string) bool {
	return len(text) <= len(token) && strings.EqualFold(text, token[:len(text)]) &&
		(len(text) < len(token) || isLetter(token[len(token)-1]))
}

// isTag reports whether text starts with the opening of a tag, in any case,
// and its name ends there.
func isTag(text, opening string) bool {
	return len(text) > len(opening) && hasPrefixFold(text, opening) &&
		strings.IndexByte(spaces+"/>", text[len(opening)]) >= 0
}

// isLetter reports whether c is an ASCII letter.
func isLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
