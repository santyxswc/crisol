/*
 * @file compare.go
 * @brief The compare command: asks the model what the execution already
 *        proved, and measures how often the model is wrong.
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

	"github.com/santyxswc/crisol/internal/compare"
	"github.com/santyxswc/crisol/internal/engine"
	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/llm"
	"github.com/santyxswc/crisol/internal/pipeline"
)

// runCompare runs the command and returns its exit status. When model is nil
// the model is built from the environment, as in check.
func runCompare(args []string, w io.Writer, model llm.Chatter) int {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	factsPath := fs.String("facts", "", "ruta del archivo facts.json (obligatorio)")
	outDir := fs.String("out", "", "directorio donde escribir comparacion.md y comparacion.json")
	cacheDir := fs.String("cache", "", "directorio donde se guardan las respuestas del modelo (vacío: sin caché)")
	offline := fs.Bool("offline", false, "no llamar al modelo: usar solo las respuestas guardadas (requiere -cache)")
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
		fmt.Fprintln(os.Stderr, "compare requires exactly one argument: <project dir>")
		fs.SetOutput(os.Stdout)
		fs.Usage()
		return 2
	}
	if *factsPath == "" {
		fmt.Fprintln(os.Stderr, "compare requires -facts <facts.json>")
		return 2
	}
	projectDir := fs.Arg(0)
	if info, err := os.Stat(projectDir); err != nil || !info.IsDir() {
		fmt.Fprintf(os.Stderr, "project dir error: %v\n", err)
		return 2
	}

	opened := openedModel{chatter: model}
	if model == nil {
		var err error
		if opened, err = openModel(*cacheDir, *offline); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
	}

	store, err := facts.Load(*factsPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "facts error: %v\n", err)
		return 2
	}

	// The functions that no alarm names were tested too, and check leaves
	// their verdicts next to the facts.
	audited, err := facts.Load(filepath.Join(filepath.Dir(*factsPath), pipeline.AuditedFile))
	if err != nil {
		fmt.Fprintf(os.Stderr, "facts error: %v\n", err)
		return 2
	}
	tested := slices.Concat(store.Facts, audited.Facts)

	answers := make(map[string]compare.Answer)
	var errors []string
	ctx := context.Background()
	for _, f := range tested {
		source, err := engine.Source(projectDir, engine.Declared{
			Path:      f.Path,
			StartLine: f.StartLine,
			EndLine:   f.EndLine,
		})
		if err != nil {
			fmt.Fprintf(w, "Se omitió %s: no se pudo leer su código: %v\n", f.Function, err)
			errors = append(errors, f.Function)
			continue
		}
		if facts.Stale(f, source) {
			fmt.Fprintf(w, "Se omitió %s: el código del proyecto cambió desde la ejecución (la huella no coincide).\n", f.Function)
			errors = append(errors, f.Function)
			continue
		}
		a, err := compare.Ask(ctx, opened.chatter, f.Function, source, f.Param)
		if err != nil {
			fmt.Fprintf(w, "Se omitió %s: el modelo no dio una respuesta válida: %v\n", f.Function, err)
			errors = append(errors, f.Function)
			continue
		}
		answers[compare.Key(f)] = a
	}
	opened.printUse(w)

	rep := compare.Compare(tested, answers)
	rep.Model = opened.name
	rep.Errors = errors

	dir := *outDir
	if dir == "" {
		dir = filepath.Dir(*factsPath)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "creating output dir: %v\n", err)
		return 2
	}
	jsonData, err := compare.JSON(rep)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 2
	}
	mdPath := filepath.Join(dir, "comparacion.md")
	jsonPath := filepath.Join(dir, "comparacion.json")
	if err := os.WriteFile(mdPath, compare.Markdown(rep), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "writing %s: %v\n", mdPath, err)
		return 2
	}
	if err := os.WriteFile(jsonPath, jsonData, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "writing %s: %v\n", jsonPath, err)
		return 2
	}

	fmt.Fprintf(w, "Falsos seguros: %d (en %d funciones). Falsas alarmas: %d.\n", rep.Total.FalseSafe, rep.FalseSafeFunctions, rep.Total.FalseAlarm)
	fmt.Fprintf(w, "Informe: %s\nDatos: %s\n", mdPath, jsonPath)
	return 0
}
