/*
 * @file main.go
 * @brief Main entry point for the crisol command-line tool.
 * @author Santiago Caicedo
 */

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/patch"
	"github.com/santyxswc/crisol/internal/pipeline"
	"github.com/santyxswc/crisol/internal/report"
	"github.com/santyxswc/crisol/internal/webreport"
)

const version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "check":
		os.Exit(runCheck(args))
	case "compare":
		os.Exit(runCompare(args, os.Stdout, nil))
	case "places":
		os.Exit(runPlaces(args, os.Stdout))
	case "version":
		fmt.Println(version)
		os.Exit(0)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", cmd)
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "usage: crisol <command> [flags]")
	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "commands:")
	fmt.Fprintln(os.Stderr, "  check <project dir>   Scan project, test candidate sanitizers, and report results")
	fmt.Fprintln(os.Stderr, "  places <project dir>  Count the places where the XSS findings write, and why some are unknown")
	fmt.Fprintln(os.Stderr, "  compare <project dir> Ask the model what the execution already proved, and measure its errors")
	fmt.Fprintln(os.Stderr, "  version               Print version")
	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "Run 'crisol <command> -h' for its flags.")
}

func runCheck(args []string) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	sinkPHP := fs.String("sink-php", "sink-php", "path to sink-php analyzer binary")
	image := fs.String("image", "php:8.2-cli", "PHP container image for bench runs")
	outDir := fs.String("out", ".crisol", "output directory for facts, rules, and report")
	max := fs.Int("max", 0, "maximum candidates to test (0 = all)")
	repair := fs.Bool("repair", false, "attempt to repair broken defences")
	noModel := fs.Bool("no-model", false, "disable language model (use default HTML escaper call)")
	all := fs.Bool("all", false, "also test functions that look like defences although no alarm names them")
	rounds := fs.Int("rounds", 2, "repair rounds")
	jobs := fs.Int("jobs", 4, "functions tested at the same time; each one uses a container of 512 MB")
	fragmentsInBody := fs.Bool("fragments-in-body", false, "supone que los archivos que no empiezan la página se incluyen en el texto de la página, y que ahí se llama a las funciones que escriben")
	cacheDir := fs.String("cache", "", "directorio donde se guardan las respuestas del modelo (vacío: sin caché)")
	offline := fs.Bool("offline", false, "no llamar al modelo: usar solo las respuestas guardadas (requiere -cache)")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			fs.SetOutput(os.Stdout)
			fs.Usage()
			return 0
		}
		fmt.Fprintf(os.Stderr, "flag error: %v\n", err)
		return 2
	}

	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "check requires exactly one argument: <project dir>")
		fs.SetOutput(os.Stdout)
		fs.Usage()
		return 2
	}
	projectDir := fs.Arg(0)

	// Ensure project dir exists
	info, err := os.Stat(projectDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "project dir error: %v\n", err)
		return 2
	}
	if !info.IsDir() {
		fmt.Fprintf(os.Stderr, "project dir is not a directory\n")
		return 2
	}

	// Create output directory
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "creating output dir: %v\n", err)
		return 2
	}

	// Create log file
	logPath := filepath.Join(*outDir, "crisol.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		fmt.Fprintf(os.Stderr, "creating log file: %v\n", err)
		return 2
	}
	defer logFile.Close()

	// Create scanner
	scanner := pipeline.NewScanner(*sinkPHP)

	// Create runner
	runner := &bench.Docker{
		Image: *image,
	}

	// Create model if not disabled
	var model openedModel
	if !*noModel {
		if model, err = openModel(*cacheDir, *offline); err != nil {
			fmt.Fprintln(os.Stderr, err)
			fmt.Fprintln(os.Stderr, "Use -no-model to run without a model")
			return 2
		}
	}

	// Run pipeline
	ctx := context.Background()
	cfg := pipeline.Config{
		Root:    projectDir,
		Scanner: scanner,
		Runner:  runner,
		Model:   model.chatter,
		OutDir:  *outDir,
		Max:     *max,
		All:     *all,
		Repair:  *repair,
		Rounds:  *rounds,
		Jobs:    *jobs,
		Log:     logFile,

		FragmentsInBody: *fragmentsInBody,
	}

	result, err := pipeline.Run(ctx, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pipeline error: %v\n", err)
		return 2
	}

	// Generate report
	reportPath := filepath.Join(*outDir, "informe.md")
	projectAbs, _ := filepath.Abs(projectDir)
	md := report.Markdown(result, filepath.Base(projectAbs), time.Now())
	if err := os.WriteFile(reportPath, md, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "writing report: %v\n", err)
		return 2
	}

	// Shareable HTML report for non-programmers.
	htmlPath := filepath.Join(*outDir, "informe.html")
	htmlBytes, err := webreport.HTML(result, filepath.Base(projectAbs), time.Now())
	if err != nil {
		fmt.Fprintf(os.Stderr, "writing HTML report: %v\n", err)
		return 2
	}
	if err := os.WriteFile(htmlPath, htmlBytes, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "writing HTML report: %v\n", err)
		return 2
	}

	// Proposals of fixes as patches, for a person to review and apply.
	writePatches(*outDir, projectDir, result.Outcomes)

	summary := pipeline.Summarize(result)
	data, err := json.MarshalIndent(summary, "", "  ")
	if err == nil {
		err = os.WriteFile(filepath.Join(*outDir, "resumen.json"), append(data, '\n'), 0o644)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "writing summary: %v\n", err)
		return 2
	}

	brokenCount := printSummary(os.Stdout, result, projectDir, reportPath)
	model.printUse(os.Stdout)

	fmt.Println(defenceLine(summary))
	fmt.Printf("Informe para compartir: %s\n", htmlPath)

	// Exit status: 0 = no broken, 1 = some broken, 2 = error
	if brokenCount > 0 {
		return 1
	}
	return 0
}

// writePatches writes one patch per accepted fix into <outDir>/parches,
// after removing the old *.patch files of that directory. A patch that
// cannot be made is reported on stderr and does not stop the run.
func writePatches(outDir, projectDir string, outcomes []pipeline.Outcome) {
	patchDir := filepath.Join(outDir, "parches")
	if old, err := filepath.Glob(filepath.Join(patchDir, "*.patch")); err == nil {
		for _, p := range old {
			if err := os.Remove(p); err != nil {
				fmt.Fprintf(os.Stderr, "removing old patch %s: %v\n", p, err)
			}
		}
	}
	count := 0
	for _, o := range outcomes {
		if o.Fix == nil || !o.Fix.Accepted {
			continue
		}
		count++
		old, err := os.ReadFile(filepath.Join(projectDir, o.Path))
		if err != nil {
			fmt.Fprintf(os.Stderr, "leyendo %s para el parche de %s: %v\n", o.Path, o.Function, err)
			count--
			continue
		}
		diff, err := patch.Unified(o.Path, old, o.StartLine, o.EndLine, o.Fix.Source)
		if err != nil {
			fmt.Fprintf(os.Stderr, "parche de %s: %v\n", o.Function, err)
			count--
			continue
		}
		safe := sanitizeName(o.Function)
		name := fmt.Sprintf("%02d-%s.patch", count, safe)
		if err := os.MkdirAll(patchDir, 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "creando %s: %v\n", patchDir, err)
			count--
			continue
		}
		if err := os.WriteFile(filepath.Join(patchDir, name), []byte(diff), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "escribiendo %s: %v\n", name, err)
			count--
			continue
		}
	}
	if count == 1 {
		fmt.Printf("Parches listos para revisar y aplicar con git apply: 1 parche en %s\n", patchDir)
	} else if count > 1 {
		fmt.Printf("Parches listos para revisar y aplicar con git apply: %d parches en %s\n", count, patchDir)
	}
}

// sanitizeName replaces every character outside [A-Za-z0-9_] with "-".
func sanitizeName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// defenceLine says how the defences did against what they were written for.
func defenceLine(s pipeline.Summary) string {
	line := fmt.Sprintf("Defensas puestas a prueba: %d (cumplen %d, a medias %d, no cumplen %d", s.DefensasProbadas, s.Cumplen, s.Parciales, s.Fallan)
	if s.MalUsadas > 0 {
		line += fmt.Sprintf(", usadas donde no sirven %d", s.MalUsadas)
	}
	if s.OtroProposito > 0 {
		line += fmt.Sprintf(", escritas para otra cosa %d", s.OtroProposito)
	}
	if s.Dudosas > 0 {
		line += fmt.Sprintf(", de propósito dudoso %d", s.Dudosas)
	}
	return line + fmt.Sprintf("); con arreglo comprobado: %d.", s.Reparadas)
}

// printSummary writes the summary of a run to w and returns the number of
// broken functions.
func printSummary(w io.Writer, result pipeline.Result, projectDir, reportPath string) int {
	// Count outcomes (matching report logic)
	var resistCount, brokenCount, fixCount, notRunCount, unplacedCount int
	var notDefenceCount, stateCount int
	for _, o := range result.Outcomes {
		switch o.Status {
		case "resists":
			resistCount++
		case "broken":
			brokenCount++
			if o.Fix != nil && o.Fix.Accepted {
				fixCount++
			}
		case pipeline.StatusNeedsState:
			stateCount++
		case "not-a-defence":
			notDefenceCount++
		case pipeline.StatusUnplaced:
			unplacedCount++
		case "insufficient", "not-run", pipeline.StatusWritesMarkup:
			notRunCount++
		}
	}

	// Project name from absolute path
	absPath, _ := filepath.Abs(projectDir)
	projectName := filepath.Base(absPath)

	// Print summary with correct singular/plural
	fmt.Fprintf(w, "Proyecto: %s\n", projectName)
	fmt.Fprintf(w, "El analizador levantó %d alarmas; tras aplicar las defensas que resisten quedan %d.\n", result.Before, result.After)
	// Singular/plural for resistCount, brokenCount, fixCount
	resistStr := "resisten"
	if resistCount == 1 {
		resistStr = "resiste"
	}
	brokenStr := "están rotas"
	if brokenCount == 1 {
		brokenStr = "está rota"
	}
	fixStr := "tienen un arreglo"
	if fixCount == 1 {
		fixStr = "tiene un arreglo"
	}
	fmt.Fprintf(w, "Se probaron %d funciones: %d %s, %d %s y %d %s que pasó las mismas pruebas.\n",
		len(result.Outcomes), resistCount, resistStr, brokenCount, brokenStr, fixCount, fixStr)
	if unplacedCount == 1 {
		fmt.Fprintf(w, "De 1 función no se pudo determinar dónde se escribe su resultado.\n")
	} else if unplacedCount > 1 {
		fmt.Fprintf(w, "De %d funciones no se pudo determinar dónde se escribe su resultado.\n", unplacedCount)
	}
	if notDefenceCount == 1 {
		fmt.Fprintf(w, "1 función no fue escrita como defensa.\n")
	} else if notDefenceCount > 1 {
		fmt.Fprintf(w, "%d funciones no fueron escritas como defensa.\n", notDefenceCount)
	}
	if stateCount == 1 {
		fmt.Fprintf(w, "1 función depende del estado del programa y no se ejecutó.\n")
	} else if stateCount > 1 {
		fmt.Fprintf(w, "%d funciones dependen del estado del programa y no se ejecutaron.\n", stateCount)
	}
	if notRunCount > 0 {
		funcStr := "funciones no se pudieron probar"
		if notRunCount == 1 {
			funcStr = "función no se pudo probar"
		}
		fmt.Fprintf(w, "%d %s.\n", notRunCount, funcStr)
	} else if stateCount == 0 {
		fmt.Fprintf(w, "Todas las funciones se pudieron probar.\n")
	}
	if result.Silenced > 0 {
		silStr := "alarmas silenciadas, cada una revisada en su lugar"
		if result.Silenced == 1 {
			silStr = "alarma silenciada, revisada en su lugar"
		}
		fmt.Fprintf(w, "%d %s.\n", result.Silenced, silStr)
	}
	fmt.Fprintf(w, "Informe: %s\n", reportPath)
	return brokenCount
}

// BuildInfo returns version information from the build.
func BuildInfo() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		return info.Main.Version
	}
	return version
}
