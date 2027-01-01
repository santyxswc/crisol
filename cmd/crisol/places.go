/*
 * @file places.go
 * @brief The places command: counts where the XSS findings of a project
 *        write, and why the place of some is unknown.
 * @author Santiago Caicedo
 */

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/santyxswc/crisol/internal/engine"
	"github.com/santyxswc/crisol/internal/pipeline"
	"github.com/santyxswc/crisol/internal/place"
)

// reasonSpanish says each reason in the table.
var reasonSpanish = map[place.Reason]string{
	place.ReasonPosition: "no es un echo, un print ni un <?= que se pueda leer",
	place.ReasonPHP:      "no se pudo leer el código PHP",
	place.ReasonNested:   "lo escrito no es el resultado directo de la función, sino de otro código que lo recibió",
	place.ReasonFragment: "el archivo no empieza la página",
	place.ReasonFunction: "está dentro de una función, que escribe donde la llamen",
	place.ReasonMarkup:   "hay HTML a medias en cadenas de PHP",
	place.ReasonHTML:     "el HTML anterior deja una duda",
	place.ReasonSeveral:  "escribe valores en lugares distintos",
	place.ReasonURL:      "comienzo de una dirección, como la de href",
	place.ReasonScript:   "código de un script o de un manejador, fuera de una cadena",
	place.ReasonStyle:    "estilos o srcdoc",
	place.ReasonTag:      "nombre de etiqueta o atributo, comentario u otro elemento sin texto",
}

// point is a position of the project where XSS findings write.
type point struct {
	path         string
	line, column int
	alarms       int // findings at the position
	place        place.Place
	reason       place.Reason
}

// runPlaces runs the command and returns its exit status.
func runPlaces(args []string, w io.Writer) int {
	fs := flag.NewFlagSet("places", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sinkPHP := fs.String("sink-php", "sink-php", "ruta del binario de sink-php")
	fragmentsInBody := fs.Bool("fragments-in-body", false, "supone que los archivos que no empiezan la página se incluyen en el texto de la página, y que ahí se llama a las funciones que escriben")
	list := fs.String("list", "", "lista los puntos cuyo lugar es desconocido por este motivo")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			fs.SetOutput(w)
			fs.Usage()
			return 0
		}
		fmt.Fprintf(os.Stderr, "flag error: %v\n", err)
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "places requires exactly one argument: <project dir>")
		return 2
	}
	if *list != "" && !slices.Contains(place.Reasons(), place.Reason(*list)) {
		fmt.Fprintf(os.Stderr, "unknown reason %q; the reasons are %v\n", *list, place.Reasons())
		return 2
	}
	root := fs.Arg(0)
	report, err := pipeline.NewScanner(*sinkPHP).Scan(context.Background(), root, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "scan error: %v\n", err)
		return 2
	}
	points := locate(root, report.Candidates, *fragmentsInBody)
	if *list != "" {
		for _, p := range points {
			if p.reason == place.Reason(*list) {
				fmt.Fprintf(w, "%s:%d:%d\n", p.path, p.line, p.column)
			}
		}
		return 0
	}
	printPlaces(w, points)
	return 0
}

// locate finds the place of every XSS finding, one point per position, in the
// order of the files. A place is known when the statement writes the result of
// one of the functions that the findings of that position go through.
func locate(root string, candidates []engine.Candidate, fragmentsInBody bool) []point {
	type key struct {
		path         string
		line, column int
	}
	functions := make(map[key][]string)
	alarms := make(map[key]map[string]bool)
	for _, c := range candidates {
		for _, f := range c.Findings {
			if !strings.Contains(strings.ToLower(f.RuleID), "xss") {
				continue
			}
			k := key{f.Path, f.Line, f.Column}
			if alarms[k] == nil {
				alarms[k] = make(map[string]bool)
			}
			alarms[k][f.Fingerprint] = true
			if !slices.Contains(functions[k], c.Function) {
				functions[k] = append(functions[k], c.Function)
			}
		}
	}
	var points []point
	for k, names := range functions {
		p := point{path: k.path, line: k.line, column: k.column, alarms: len(alarms[k]), place: place.Unknown, reason: place.ReasonPHP}
		path := k.path
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		if data, err := os.ReadFile(path); err == nil {
			p.place, p.reason = place.Locate(data, k.line, k.column, place.Options{FragmentsInBody: fragmentsInBody, Functions: names})
		}
		points = append(points, p)
	}
	slices.SortFunc(points, func(a, b point) int {
		if a.path != b.path {
			return strings.Compare(a.path, b.path)
		}
		if a.line != b.line {
			return a.line - b.line
		}
		return a.column - b.column
	})
	return points
}

// printPlaces writes the tables of places and reasons. Many findings may share
// one position, so both are counted.
func printPlaces(w io.Writer, points []point) {
	type count struct{ alarms, points int }
	places := make(map[place.Place]count)
	reasons := make(map[place.Reason]count)
	total := count{}
	for _, p := range points {
		c := places[p.place]
		places[p.place] = count{c.alarms + p.alarms, c.points + 1}
		total = count{total.alarms + p.alarms, total.points + 1}
		if p.place == place.Unknown {
			c := reasons[p.reason]
			reasons[p.reason] = count{c.alarms + p.alarms, c.points + 1}
		}
	}
	fmt.Fprintf(w, "%-16s %8s %7s\n", "Lugar", "Alarmas", "Puntos")
	for _, p := range append(place.All(), place.Unknown) {
		if c := places[p]; c.points > 0 {
			fmt.Fprintf(w, "%-16s %8d %7d\n", p, c.alarms, c.points)
		}
	}
	fmt.Fprintf(w, "%-16s %8d %7d\n", "total", total.alarms, total.points)
	if len(reasons) == 0 {
		return
	}
	fmt.Fprintf(w, "\n%-16s %8s %7s  %s\n", "Desconocido por", "Alarmas", "Puntos", "Qué significa")
	for _, r := range place.Reasons() {
		if c := reasons[r]; c.points > 0 {
			fmt.Fprintf(w, "%-16s %8d %7d  %s\n", r, c.alarms, c.points, reasonSpanish[r])
		}
	}
}
