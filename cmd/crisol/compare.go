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
	"sync"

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
	jobs := fs.Int("jobs", 4, "cuántas preguntas se hacen a la vez")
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
	for i, r := range askAll(context.Background(), opened.chatter, projectDir, tested, *jobs) {
		f := tested[i]
		if r.omitted != "" {
			fmt.Fprintf(w, "Se omitió %s: %s\n", f.Function, r.omitted)
			errors = append(errors, f.Function)
			continue
		}
		answers[compare.Key(f)] = r.answer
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

// asked is what the model answered about one fact, or why it was not asked.
type asked struct {
	answer  compare.Answer
	omitted string
}

// askAll asks the model about every fact, some at a time, and returns the
// answers in the order of the facts.
func askAll(ctx context.Context, model llm.Chatter, projectDir string, list []facts.Fact, jobs int) []asked {
	answers := make([]asked, len(list))
	slots := make(chan struct{}, max(jobs, 1))
	var wg sync.WaitGroup
	for i, f := range list {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			answers[i] = askOne(ctx, model, projectDir, f)
		})
	}
	wg.Wait()
	return answers
}

// askOne asks the model about the function of a fact, unless its code is no
// longer the one that was tested.
func askOne(ctx context.Context, model llm.Chatter, projectDir string, f facts.Fact) asked {
	source, err := engine.Source(projectDir, engine.Declared{Path: f.Path, StartLine: f.StartLine, EndLine: f.EndLine})
	if err != nil {
		return asked{omitted: fmt.Sprintf("no se pudo leer su código: %v", err)}
	}
	if facts.Stale(f, source) {
		return asked{omitted: "el código del proyecto cambió desde la ejecución (la huella no coincide)."}
	}
	a, err := compare.Ask(ctx, model, f.Function, source, f.Param)
	if err != nil {
		return asked{omitted: fmt.Sprintf("el modelo no dio una respuesta válida: %v", err)}
	}
	return asked{answer: a}
}
