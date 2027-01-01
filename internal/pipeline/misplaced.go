/*
 * @file misplaced.go
 * @brief Finds the points of a project that trust a defence in a place where
 *        the test broke it.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/santyxswc/crisol/internal/deps"
	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/place"
)

// PlacedUse is a point of the project that writes the result of a function in
// a place where an attack gets through it.
type PlacedUse struct {
	Path     string
	Line     int
	Place    string
	BrokenBy string // the attack
	Output   string // what the function returned for it
}

// findMisplaced looks for the points of the project that write the result of a
// tested defence of a page, in a place that is known and where the battery
// broke it. An analyzer that trusts the function never names them: to it,
// `htmlspecialchars` is as good in the text of a page as in an event handler.
//
// That the function breaks there is proven. That a visitor controls what
// arrives is not, so these are points to review and nothing more.
func findMisplaced(cfg Config, outcomes []Outcome, idx *deps.Idx) error {
	tested := make(map[string]*Outcome)
	var names []string
	for i := range outcomes {
		o := &outcomes[i]
		switch Purpose(*o).Purpose {
		case "holds", "partial", "fails":
		default:
			continue
		}
		if tested[o.Function] != nil || !declaredOnce(o.Function, idx) {
			continue
		}
		tested[o.Function] = o
		names = append(names, o.Function)
		if _, method, ok := strings.Cut(o.Function, "::"); ok && o.ObjectMethod && idx.ClassesWith(method) == 1 {
			name := "->" + method
			tested[name] = o
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	return filepath.WalkDir(cfg.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := auditRelative(cfg.Root, path)
		if d.IsDir() {
			if auditSkipDirs[strings.ToLower(d.Name())] && rel != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if ext := strings.ToLower(filepath.Ext(path)); ext != ".php" && ext != ".phtml" || !d.Type().IsRegular() {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("looking for the uses of the defences: %w", err)
		}
		for _, u := range place.Uses(src, names, place.Options{FragmentsInBody: cfg.FragmentsInBody}) {
			o := tested[u.Function]
			if slices.ContainsFunc(o.Misplaced, func(p PlacedUse) bool { return p.Path == rel && p.Line == u.Line && p.Place == string(u.Place) }) {
				continue
			}
			for _, v := range o.Places {
				if v.Place == string(u.Place) && !v.Resists && !runsNoCode(v) {
					o.Misplaced = append(o.Misplaced, PlacedUse{
						Path: rel, Line: u.Line, Place: v.Place, BrokenBy: v.BrokenBy, Output: v.Output,
					})
				}
			}
		}
		return nil
	})
}

// runsNoCode reports whether the best attack on a place of a script only leaves
// a script that does not run, or that does not end where it should: a line
// break in a string, or `<!--<script>`, which json_encode allows unless it is
// told otherwise. It is a mistake, but not worth a visit to every point that
// uses the function.
func runsNoCode(v facts.PlaceVerdict) bool {
	return !v.Resists && showing(place.Place(v.Place), v.Output) == weakest
}

// declaredOnce reports whether a name stands for a single declaration of the
// project, so that a call with it is a call to the function that was tested. A
// function that the tests of the project declare is another one only there, and
// their files are not read.
func declaredOnce(function string, idx *deps.Idx) bool {
	name := function[strings.LastIndexByte(function, '\\')+1:]
	if class, method, ok := strings.Cut(name, "::"); ok {
		return len(idx.FindAllMethodsForShortClass(class, method)) == 1
	}
	return len(idx.Find(name)) == 1
}

// MisplacedRow is a file that trusts a function in a place where it breaks,
// with every line that does.
type MisplacedRow struct {
	Function string
	PlacedUse
	Lines []int
}

// MisplacedRows gathers the points to review of a run by file, function and
// place, in the order of the files.
func MisplacedRows(res Result) []MisplacedRow {
	var rows []MisplacedRow
	for _, o := range res.Outcomes {
		first := len(rows)
		for _, u := range o.Misplaced {
			at := slices.IndexFunc(rows[first:], func(r MisplacedRow) bool { return r.Path == u.Path && r.Place == u.Place })
			if at < 0 {
				rows = append(rows, MisplacedRow{Function: o.Function, PlacedUse: u, Lines: []int{u.Line}})
			} else if r := &rows[first+at]; !slices.Contains(r.Lines, u.Line) {
				r.Lines = append(r.Lines, u.Line)
			}
		}
	}
	slices.SortStableFunc(rows, func(a, b MisplacedRow) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), a.Line-b.Line)
	})
	return rows
}

// advices say, in Spanish, what to write in a place where a defence breaks.
var advices = map[place.Place]string{
	place.AttrSingle:    "escapar también la comilla simple (ENT_QUOTES) o usar comillas dobles en el atributo",
	place.AttrUnquoted:  "poner comillas alrededor del valor del atributo",
	place.ScriptDouble:  "quitar las comillas y escribir json_encode($dato, JSON_HEX_TAG)",
	place.ScriptSingle:  "quitar las comillas y escribir json_encode($dato, JSON_HEX_TAG)",
	place.ScriptValue:   "escribir json_encode($dato, JSON_HEX_TAG)",
	place.HandlerDouble: "quitar las comillas y escribir htmlspecialchars(json_encode($dato), ENT_QUOTES)",
	place.HandlerSingle: "quitar las comillas y escribir htmlspecialchars(json_encode($dato), ENT_QUOTES)",
}

// Advice returns what to do at a point that writes in the place p, where the
// function that it trusts breaks.
func Advice(p string) string {
	if a, ok := advices[place.Place(p)]; ok {
		return a
	}
	return "usar una función que escape lo que hace falta ahí, o arreglar esta"
}
