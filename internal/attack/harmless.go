/*
 * @file harmless.go
 * @brief Provides harmless texts that a visitor might write without bad intention.
 * @author Santiago Caicedo
 */
package attack

// Harmless returns a list of texts that a visitor writes without bad intention
// and that formatting functions might turn into markup.
// None of them contain < > " ' & or a backslash.
// None of them may break any place by itself when used as input to oracle.Check
// over place.All(), except the line break or the space in places where a raw
// line break or space does break: the comparison is done by writesMarkup.
func Harmless() []string {
	return []string{
		"line one\nline two",         // two lines
		"line one\n\nline three",     // empty line between
		"tab\there",                  // tab
		"https://ejemplo.com/pagina", // URL
		"www.ejemplo.com",            // www URL
		"persona@ejemplo.com",        // email
		"_hola_ *hola* /hola/ y",     // markdown-like
		"**hola**",                   // bold markdown
		"[b]hola[/b]",                // bbcode
		":)",                         // smiley
		"#12",                        // shortcode
		"@hola",                      // mention
		"- uno\n- dos",               // list
		"`hola`",                     // code markdown
		"12.5",                       // number
	}
}
