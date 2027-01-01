/*
 * @file class_test.go
 * @brief Tests that a function written to clean data for something other
 *        than HTML is still tested where its result is written.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/engine"
	"github.com/santyxswc/crisol/internal/propose"
)

// TestRunTestsEveryKindOfDefence: the model says that the function is a
// file-name filter, a SQL escaper and so on. The alarm is in a page, so the
// function is run and judged there like an HTML escaper.
func TestRunTestsEveryKindOfDefence(t *testing.T) {
	t.Parallel()
	for _, class := range []string{"path-check", "sql-escaper", "shell-escaper", "url-check", "number", "js-escaper"} {
		t.Run(class, func(t *testing.T) {
			root := t.TempDir()
			lib := "<?php\nfunction clean_input($x) {\n    return htmlspecialchars($x, ENT_QUOTES);\n}\n"
			if err := os.WriteFile(filepath.Join(root, "lib.php"), []byte(lib), 0o644); err != nil {
				t.Fatal(err)
			}
			page := "<!doctype html><html><body><?php\necho clean_input($_GET['x']);\n"
			if err := os.WriteFile(filepath.Join(root, "page.php"), []byte(page), 0o644); err != nil {
				t.Fatal(err)
			}
			cfg := Config{
				Root:   root,
				OutDir: t.TempDir(),
				Log:    io.Discard,
				Runner: &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}},
				Model: &fakeModel{describeResp: propose.Description{
					Class:  class,
					Call:   "clean_input($x)",
					Reason: "cleans the value",
				}},
				Scanner: &fakeScanner{report: engine.Report{
					Version:  1,
					Findings: 1,
					Candidates: []engine.Candidate{{
						Function: "clean_input",
						Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 4},
						Findings: []engine.Finding{{
							RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6,
							Snippet: "echo clean_input($_GET['x']);", Params: []int{0},
						}},
					}},
				}},
			}
			res, err := Run(context.Background(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Outcomes) != 1 {
				t.Fatalf("got %d outcomes, want 1", len(res.Outcomes))
			}
			o := res.Outcomes[0]
			if o.Status != "resists" || !o.Rule {
				t.Errorf("status %q, rule %v, reason %q; want resists with a rule", o.Status, o.Rule, o.Reason)
			}
		})
	}
}
