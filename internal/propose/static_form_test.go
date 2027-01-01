/*
 * @file static_form_test.go
 * @brief Tests of the calls on a new object that the model writes.
 * @author Santiago Caicedo
 */

package propose

import "testing"

// TestStaticForm: a call on a new object without arguments becomes the form
// that the bench takes, and nothing else is touched.
func TestStaticForm(t *testing.T) {
	t.Parallel()
	cases := []struct{ call, want string }{
		{"(new CSS())->strip($x)", "CSS::strip($x)"},
		{"(new CSS)->strip($x, '(')", "CSS::strip($x, '(')"},
		{`( new \App\View\CSS( ) ) -> strip ($x)`, "CSS::strip($x)"},
		{"CSS::strip($x)", "CSS::strip($x)"},
		{"(new CSS('a'))->strip($x)", "(new CSS('a'))->strip($x)"},
		{"(new OtherCSS())->strip($x)", "(new OtherCSS())->strip($x)"},
		{"(new CSS())->stripAll($x)", "(new CSS())->stripAll($x)"},
		{"$this->css->strip($x)", "$this->css->strip($x)"},
		{"trim((new CSS())->strip($x))", "trim((new CSS())->strip($x))"},
	}
	for _, c := range cases {
		if got := staticForm(c.call, "CSS::strip"); got != c.want {
			t.Errorf("staticForm(%q) = %q, want %q", c.call, got, c.want)
		}
	}
	if got := staticForm("strip($x)", "strip"); got != "strip($x)" {
		t.Errorf("a plain function changed to %q", got)
	}
}

// TestSanitizeDescriptionTakesACallOnANewObject: such a call used to be
// thrown away as one that does not name the function.
func TestSanitizeDescriptionTakesACallOnANewObject(t *testing.T) {
	t.Parallel()
	d := sanitizeDescription(descriptionJSON{Class: "html-escaper", Call: "(new CSS())->strip($x, true);"}, `App\CSS::strip`, 0)
	if d.Class != "html-escaper" || d.Call != "CSS::strip($x, true)" {
		t.Errorf("got %+v", d)
	}
}
