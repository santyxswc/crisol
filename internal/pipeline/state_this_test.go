/*
 * @file state_this_test.go
 * @brief Tests the detection of reads of program state, including the object's own data.
 * @author Santiago Caicedo
 */

package pipeline

import "testing"

func TestStateReadsThis(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		source string
		want   []string
	}{
		{
			name:   "property read",
			source: "return $this->name;",
			want:   []string{"$this->name"},
		},
		{
			name:   "property write",
			source: "$this->name = $x;",
			want:   []string{"$this->name"},
		},
		{
			name:   "nullsafe property read",
			source: "return $this?->name;",
			want:   []string{"$this->name"},
		},
		{
			name:   "property read with spaces",
			source: "return $this -> name;",
			want:   []string{"$this->name"},
		},
		{
			name:   "array property push",
			source: "$this->items[] = 1;",
			want:   []string{"$this->items"},
		},
		{
			name:   "variable property name",
			source: "return $this->$name;",
			want:   []string{"$this->$name"},
		},
		{
			name:   "object alone as value",
			source: "return $this;",
			want:   []string{"$this"},
		},
		{
			name:   "object passed to function",
			source: "f($this);",
			want:   []string{"$this"},
		},
		{
			name:   "object as array",
			source: "$this[0];",
			want:   []string{"$this"},
		},
		{
			name:   "method call is not state",
			source: "$this->method(); $this?->other(1);",
			want:   nil,
		},
		{
			name:   "comment is not code",
			source: "// $this->name",
			want:   nil,
		},
		{
			// deps.CodeOnly keeps from the interpolated variable only its
			// name, so the read is the object alone.
			name:   "interpolated variable is a read",
			source: "echo \"{$this->name}\";",
			want:   []string{"$this"},
		},
		{
			name:   "each what once in order",
			source: "$this->name; return $this; $this->name; f($this);",
			want:   []string{"$this->name", "$this"},
		},
		{
			name:   "static code unchanged",
			source: "$x = $_GET['a']; return ini_get('x');",
			want:   []string{"$_GET", "ini_get()"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := stateReads(tt.source, "")
			whats := make([]string, len(got))
			for i, r := range got {
				if r.In != "" {
					t.Errorf("In = %q, want empty", r.In)
				}
				whats[i] = r.What
			}
			if len(whats) != len(tt.want) {
				t.Fatalf("stateReads(%q) = %v, want %v", tt.source, whats, tt.want)
			}
			for i := range whats {
				if whats[i] != tt.want[i] {
					t.Errorf("stateReads(%q)[%d] = %q, want %q", tt.source, i, whats[i], tt.want[i])
				}
			}
		})
	}
}
