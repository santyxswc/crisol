/*
 * @file oracle.go
 * @brief Checks whether output escapes its HTML place
 * @author Santiago Caicedo
 */

package oracle

import (
	"golang.org/x/net/html"
	"sort"
	"strings"
	"sync"

	"github.com/santyxswc/crisol/internal/place"
)

// Verdict represents the result of a confinement check.
type Verdict struct {
	Broken bool
	Reason string
}

// Check tests whether output escapes its place when inserted into the place's template.
// It parses the combined template with golang.org/x/net/html and compares the
// element/attribute skeleton with the skeleton obtained for a harmless word.
func Check(p place.Place, output string) Verdict {
	prefix, suffix := p.Template()
	baseSkeleton, err := baseline(p)
	if err != nil {
		return Verdict{Broken: true, Reason: "baseline parse error: " + err.Error()}
	}

	// Parse test output
	testRoot, err := html.Parse(strings.NewReader(prefix + output + suffix))
	if err != nil {
		return Verdict{Broken: true, Reason: "parse error"}
	}
	testSkeleton := skeleton(testRoot)

	if baseSkeleton != testSkeleton {
		return Verdict{Broken: true, Reason: "document structure changed"}
	}

	// Extra checks per place
	if reason := extraCheck(p, testRoot); reason != "" {
		return Verdict{Broken: true, Reason: reason}
	}

	return Verdict{Broken: false, Reason: ""}
}

// baselines keeps the skeleton of each place with a harmless word in it. It
// never changes, and a run asks for it hundreds of thousands of times.
var baselines sync.Map // place.Place -> string

// baseline returns the skeleton of the template of p with a harmless word.
func baseline(p place.Place) (string, error) {
	if known, ok := baselines.Load(p); ok {
		return known.(string), nil
	}
	prefix, suffix := p.Template()
	root, err := html.Parse(strings.NewReader(prefix + "zqxj7" + suffix))
	if err != nil {
		return "", err
	}
	s := skeleton(root)
	baselines.Store(p, s)
	return s, nil
}

// skeleton renders the element/attribute skeleton of a parsed document: every
// element with its sorted attribute names, comments and the doctype.
func skeleton(n *html.Node) string {
	var b strings.Builder
	writeSkeleton(n, &b)
	return b.String()
}

// writeSkeleton appends the skeleton of n and its children to b.
func writeSkeleton(n *html.Node, b *strings.Builder) {
	switch n.Type {
	case html.ElementNode:
		keys := make([]string, 0, len(n.Attr))
		for _, a := range n.Attr {
			keys = append(keys, a.Key)
		}
		sort.Strings(keys)
		b.WriteString("<" + n.Data + "[" + strings.Join(keys, ",") + "]")
	case html.CommentNode:
		b.WriteString("<#comment")
	case html.DoctypeNode:
		b.WriteString("<#doctype")
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		writeSkeleton(c, b)
	}
	if n.Type == html.ElementNode {
		b.WriteString(">")
	}
}

// findNode returns the first node in the tree rooted at n that satisfies pred,
// or nil if there is none.
func findNode(n *html.Node, pred func(*html.Node) bool) *html.Node {
	if pred(n) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if r := findNode(c, pred); r != nil {
			return r
		}
	}
	return nil
}

// attr returns the value of the first attribute with the given key on n.
func attr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// byID returns the first element in the tree rooted at root with the given id,
// or nil if there is none.
func byID(root *html.Node, id string) *html.Node {
	return findNode(root, func(n *html.Node) bool {
		if n.Type != html.ElementNode {
			return false
		}
		v, ok := attr(n, "id")
		return ok && v == id
	})
}

// textContent concatenates the text of the direct TextNode children of n.
func textContent(n *html.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
		}
	}
	return b.String()
}

// stringBody reports whether s can be the inside of a JavaScript string literal quoted with q.
// It checks for: unescaped quote of that kind, raw line terminator (\n, \r),
// dangling backslash at the end.
func stringBody(s string, q byte) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
			if i >= len(s) {
				return false // dangling backslash
			}
		case q, '\n', '\r':
			return false
		}
	}
	return true
}

// extraCheck applies the per-place confinement check that complements the
// skeleton comparison, mirroring the reference for the places it has and the
// same logic for their single- and double-quoted twins. In the script-value
// place the script holds one whole literal value, quotes included, and the
// skeleton comparison finds a `</script>` or a `<!--<script>` inside it.
func extraCheck(p place.Place, root *html.Node) string {
	switch p {
	case place.HTMLBody:
		return ""

	case place.AttrDouble, place.AttrSingle, place.AttrUnquoted:
		return ""

	case place.ScriptDouble, place.ScriptSingle:
		var quote byte = '"'
		if p == place.ScriptSingle {
			quote = '\''
		}
		n := findNode(root, func(n *html.Node) bool {
			return n.Type == html.ElementNode && n.Data == "script"
		})
		if n == nil {
			return "script lost"
		}
		t := textContent(n)
		expectedPrefix := `var a = ` + string(quote)
		expectedSuffix := string(quote) + `;`
		if !strings.HasPrefix(t, expectedPrefix) || !strings.HasSuffix(t, expectedSuffix) || len(t) < len(expectedPrefix)+len(expectedSuffix) {
			return "script text changed shape"
		}
		inner := t[len(expectedPrefix) : len(t)-len(expectedSuffix)]
		if !stringBody(inner, quote) {
			return "left the JS string"
		}
		return ""

	case place.ScriptValue:
		n := findNode(root, func(n *html.Node) bool {
			return n.Type == html.ElementNode && n.Data == "script"
		})
		if n == nil {
			return "script lost"
		}
		t := textContent(n)
		expectedPrefix := `var a = `
		expectedSuffix := `;`
		if !strings.HasPrefix(t, expectedPrefix) || !strings.HasSuffix(t, expectedSuffix) || len(t) < len(expectedPrefix)+len(expectedSuffix) {
			return "script text changed shape"
		}
		inner := t[len(expectedPrefix) : len(t)-len(expectedSuffix)]
		if !inertValue(inner) {
			return "the script holds code and not one value"
		}
		return ""

	case place.HandlerDouble:
		// Template: <button id='pre' onclick='f("` + output + `")'> - attribute single-quoted, JS string double-quoted
		n := byID(root, "pre")
		if n == nil {
			return "button lost"
		}
		v, _ := attr(n, "onclick")
		if !strings.HasPrefix(v, `f("`) || !strings.HasSuffix(v, `")`) || len(v) < 5 {
			return "handler changed shape"
		}
		inner := v[3 : len(v)-2] // Remove f(" and ")
		if !stringBody(inner, '"') {
			return "left the JS string (after HTML decoding)"
		}
		return ""

	case place.HandlerSingle:
		// Template: <button id="pre" onclick="f('` + output + `')"> - attribute double-quoted, JS string single-quoted
		n := byID(root, "pre")
		if n == nil {
			return "button lost"
		}
		v, _ := attr(n, "onclick")
		if !strings.HasPrefix(v, `f('`) || !strings.HasSuffix(v, `')`) || len(v) < 5 {
			return "handler changed shape"
		}
		inner := v[3 : len(v)-2] // Remove f(' and ')
		if !stringBody(inner, '\'') {
			return "left the JS string (after HTML decoding)"
		}
		return ""
	}
	return ""
}
