/*
 * @file analyze.go
 * @brief Runs the analysis pipeline for a PHP project and writes outputs.
 * @author Santiago Caicedo
 */

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/pipeline"
	"github.com/santyxswc/crisol/internal/report"
	"github.com/santyxswc/crisol/internal/webreport"
)

// analysis holds the configuration for a single pipeline run.
type analysis struct {
	projectDir      string
	name            string
	outDir          string
	sinkPHP         string
	image           string
	max             int
	rounds          int
	jobs            int
	all             bool
	repair          bool
	fragmentsInBody bool
	log             io.Writer
	model           openedModel
}

// run executes the full pipeline once and writes informe.md, informe.html,
// patches, and resumen.json to outDir.
func (a analysis) run(ctx context.Context) (pipeline.Result, error) {
	// Run pipeline
	cfg := pipeline.Config{
		Root:            a.projectDir,
		Scanner:         pipeline.NewScanner(a.sinkPHP),
		Runner:          &bench.Docker{Image: a.image},
		Model:           a.model.chatter,
		OutDir:          a.outDir,
		Max:             a.max,
		All:             a.all,
		Repair:          a.repair,
		Rounds:          a.rounds,
		Jobs:            a.jobs,
		Log:             a.log,
		FragmentsInBody: a.fragmentsInBody,
	}

	result, err := pipeline.Run(ctx, cfg)
	if err != nil {
		return pipeline.Result{}, err
	}

	// Generate report (informe.md)
	reportPath := filepath.Join(a.outDir, "informe.md")
	md := report.Markdown(result, a.name, time.Now())
	if err := os.WriteFile(reportPath, md, 0o644); err != nil {
		return pipeline.Result{}, fmt.Errorf("writing report: %w", err)
	}

	// Shareable HTML report for non-programmers (informe.html)
	htmlPath := filepath.Join(a.outDir, "informe.html")
	htmlBytes, err := webreport.HTML(result, a.name, time.Now())
	if err != nil {
		return pipeline.Result{}, fmt.Errorf("writing HTML report: %w", err)
	}
	if err := os.WriteFile(htmlPath, htmlBytes, 0o644); err != nil {
		return pipeline.Result{}, fmt.Errorf("writing HTML report: %w", err)
	}

	// Proposals of fixes as patches
	writePatches(a.outDir, a.projectDir, result.Outcomes)

	// Write resumen.json
	summary := pipeline.Summarize(result)
	data, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return pipeline.Result{}, fmt.Errorf("marshaling summary: %w", err)
	}
	if err := os.WriteFile(filepath.Join(a.outDir, "resumen.json"), append(data, '\n'), 0o644); err != nil {
		return pipeline.Result{}, fmt.Errorf("writing summary: %w", err)
	}

	return result, nil
}
