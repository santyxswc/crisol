/*
 * @file place.go
 * @brief Defines HTML output places and their template wrappers
 * @author Santiago Caicedo
 */

package place

// Place represents a context in an HTML document where untrusted text may be written.
type Place string

const (
	// HTMLBody is the place inside an HTML body element (e.g., <div>content</div>).
	HTMLBody Place = "html-body"
	// AttrDouble is the place inside a double-quoted attribute value (e.g., value="...").
	AttrDouble Place = "attr-double"
	// AttrSingle is the place inside a single-quoted attribute value (e.g., value='...').
	AttrSingle Place = "attr-single"
	// AttrUnquoted is the place inside an unquoted attribute value (e.g., value=...).
	AttrUnquoted Place = "attr-unquoted"
	// ScriptDouble is the place inside a double-quoted JavaScript string in a <script> element.
	ScriptDouble Place = "script-double"
	// ScriptSingle is the place inside a single-quoted JavaScript string in a <script> element.
	ScriptSingle Place = "script-single"
	// HandlerDouble is the place inside a double-quoted JavaScript string within an event-handler attribute (e.g., onclick="f(\"...\")").
	HandlerDouble Place = "handler-double"
	// HandlerSingle is the place inside a single-quoted JavaScript string within an event-handler attribute (e.g., onclick='f(...)').
	HandlerSingle Place = "handler-single"
	// ScriptValue is the place where a whole JavaScript value is written in a
	// <script> element, quotes included, as json_encode does in
	// <script>var a = <?= js_encode($x) ?>;</script>.
	ScriptValue Place = "script-value"
	// Unknown is returned when the place cannot be determined.
	Unknown Place = "unknown"
)

// All returns the nine known places.
func All() []Place {
	return []Place{
		HTMLBody,
		AttrDouble,
		AttrSingle,
		AttrUnquoted,
		ScriptDouble,
		ScriptSingle,
		HandlerDouble,
		HandlerSingle,
		ScriptValue,
	}
}

// Template returns a prefix and suffix that wrap a value for the given place.
// The element holding the value has id="pre"; attribute and handler places are
// followed by a trailing paragraph element with id="after", as in the measured
// reference templates. The script places hold the value inside a JavaScript
// assignment.
func (p Place) Template() (prefix, suffix string) {
	switch p {
	case HTMLBody:
		return `<div id="pre">`, `</div><p id="after">t</p>`
	case AttrDouble:
		return `<input id="pre" value="`, `"><p id="after">t</p>`
	case AttrSingle:
		return `<input id='pre' value='`, `'><p id="after">t</p>`
	case AttrUnquoted:
		return `<input id=pre value=`, `><p id="after">t</p>`
	case ScriptDouble:
		return `<script>var a = "`, `";</script><p id="after">t</p>`
	case ScriptSingle:
		return `<script>var a = '`, `';</script><p id="after">t</p>`
	case ScriptValue:
		// The value comes with its own quotes, as json_encode writes it.
		return `<script>var a = `, `;</script><p id="after">t</p>`
	case HandlerDouble:
		// onclick='f("OUTPUT")' - attribute single-quoted, JS string double-quoted
		return `<button id='pre' onclick='f("`, `")'>x</button><p id="after">t</p>`
	case HandlerSingle:
		// onclick="f('OUTPUT')" - attribute double-quoted, JS string single-quoted
		return `<button id="pre" onclick="f('`, `')">x</button><p id="after">t</p>`
	default:
		return ``, ``
	}
}
