/*
 * @file pipeline.go
 * @brief Orchestrates scanning, testing and repairing candidate sanitizer functions.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/santyxswc/crisol/internal/attack"
	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/deps"
	"github.com/santyxswc/crisol/internal/engine"
	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/llm"
	"github.com/santyxswc/crisol/internal/oracle"
	"github.com/santyxswc/crisol/internal/place"
	"github.com/santyxswc/crisol/internal/propose"
)

// ClassUntold marks a description class when no model is configured
// to classify the function.
const ClassUntold = "untold"

// Scanner defines the interface for scanning source code.
type Scanner interface {
	Scan(ctx context.Context, dir string, ruleDirs []string) (engine.Report, error)
}

// scannerImpl implements Scanner by delegating to engine.Scan.
type scannerImpl struct {
	bin string // path to the scanner binary
}

// Scan runs the scanner on the given directory with the provided rule directories.
func (s *scannerImpl) Scan(ctx context.Context, dir string, ruleDirs []string) (engine.Report, error) {
	return engine.Scan(ctx, s.bin, dir, ruleDirs)
}

// NewScanner creates a Scanner that uses the given binary path.
func NewScanner(bin string) Scanner {
	return &scannerImpl{bin: bin}
}

// Config holds the parameters for a pipeline run.
type Config struct {
	Root    string       // project root directory
	Scanner Scanner      // scanner implementation
	Runner  bench.Runner // benchmark runner
	Model   llm.Chatter  // LLM for proposing descriptions and fixes
	OutDir  string       // output directory for facts and rules
	Max     int          // maximum candidates to process (0 = unlimited)
	Repair  bool         // whether to attempt repairs
	Rounds  int          // repair rounds per candidate
	Log     io.Writer    // optional log destination
}

// Outcome records the result of processing one candidate parameter.
type Outcome struct {
	Function    string               // candidate function name
	Path        string               // file path where function is declared
	StartLine   int                  // start line of declaration
	EndLine     int                  // end line of declaration
	Findings    int                  // number of XSS findings for this parameter
	Param       int                  // parameter index (0-based, -1 for receiver)
	Status      string               // overall status: resists, broken, not-run, etc.
	Reason      string               // human-readable reason for the status
	ReasonCode  string               // machine-readable reason code
	Description propose.Description  // model's description of the function
	Places      []facts.PlaceVerdict // verdict for each HTML place
	Fix         *Fix                 // repair attempt result, if any
	Added       []string             // extra functions/methods added during probing
	Rule        bool                 // whether a rule was written for this outcome
	NoRule      string               // missing places preventing rule creation
	Withdrawn   string               // reason a previously written rule was withdrawn
}

// Fix records the result of a repair attempt.
type Fix struct {
	Source   string   // fixed source code (the method body)
	Round    int      // round in which the fix was accepted
	Accepted bool     // whether the fix passed all checks
	Changes  []Change // benign input changes caused by the fix
	Tried    int      // number of benign inputs that changed
	Failure  string   // failure reason if not accepted
}

// Change records how a benign input's output changed after a fix.
type Change struct {
	Input   string // the benign input
	Before  string // output before the fix
	After   string // output after the fix
	Visible bool   // whether the change is visible after HTML unescaping
}

// Result aggregates the outcomes of a pipeline run.
type Result struct {
	Before    int       // findings before the run
	After     int       // findings after applying rules
	Outcomes  []Outcome // per-candidate results
	RulesFile string    // path to the generated rules file
	FactsFile string    // path to the saved facts file
	Silenced  int       // findings silenced by generated rules
}

// Run executes the full pipeline: scan, filter, test, optionally repair, and emit rules.
func Run(ctx context.Context, cfg Config) (Result, error) {
	if cfg.Rounds <= 0 {
		cfg.Rounds = 2
	}
	depIdx, err := deps.Index(cfg.Root)
	if err != nil {
		return Result{}, fmt.Errorf("building dependency index: %w", err)
	}
	report, err := cfg.Scanner.Scan(ctx, cfg.Root, nil)
	if err != nil {
		return Result{}, fmt.Errorf("initial scan: %w", err)
	}
	before := report.Findings

	candidates := filterXSSCandidates(report.Candidates)
	slices.SortFunc(candidates, func(a, b engine.Candidate) int {
		return len(b.Findings) - len(a.Findings)
	})
	if cfg.Max > 0 && len(candidates) > cfg.Max {
		candidates = candidates[:cfg.Max]
	}

	var outcomes []Outcome
	store := &facts.Store{}
	for _, cand := range candidates {
		for _, param := range collectParams(cand) {
			outcome := processCandidate(ctx, cfg, cand, store, param, depIdx)
			outcomes = append(outcomes, outcome)
			logCandidate(cfg.Log, outcome)
		}
	}

	factsFile := filepath.Join(cfg.OutDir, "facts.json")
	if err := store.Save(factsFile); err != nil {
		return Result{}, fmt.Errorf("saving facts: %w", err)
	}
	rulesDir := filepath.Join(cfg.OutDir, "rules")
	rulesFile := filepath.Join(rulesDir, "crisol.yaml")
	finalAfter, silenced, err := settle(ctx, cfg, store.Facts, rulesDir, outcomes, candidates)
	if err != nil {
		return Result{}, err
	}
	return Result{
		Before:    before,
		After:     finalAfter,
		Outcomes:  outcomes,
		RulesFile: rulesFile,
		FactsFile: factsFile,
		Silenced:  silenced,
	}, nil
}

// filterXSSCandidates keeps only candidates that have at least one XSS finding.
func filterXSSCandidates(cands []engine.Candidate) []engine.Candidate {
	var out []engine.Candidate
	for _, c := range cands {
		for _, f := range c.Findings {
			if strings.Contains(strings.ToLower(f.RuleID), "xss") {
				out = append(out, c)
				break
			}
		}
	}
	return out
}

// collectParams returns the set of parameter indices that have XSS findings.
func collectParams(cand engine.Candidate) []int {
	paramSet := make(map[int]struct{})
	for _, f := range cand.Findings {
		if !strings.Contains(strings.ToLower(f.RuleID), "xss") {
			continue
		}
		for _, p := range f.Params {
			paramSet[p] = struct{}{}
		}
	}
	if len(paramSet) == 0 {
		return []int{0}
	}
	params := make([]int, 0, len(paramSet))
	for p := range paramSet {
		params = append(params, p)
	}
	slices.Sort(params)
	return params
}

// subject represents a function or method under test.
type subject struct {
	name        string // callable name (e.g., "foo" or "Class::method")
	code        string // source code to send to the bench (wrapped for methods)
	method      bool   // whether this is a method
	originalSrc string // unwrapped original source
	callName    string // name used in Call field (same as name)
	wrapped     bool   // whether code is a wrapped class
}

// modelSource returns the source code to use for the benchmark.
func (s subject) modelSource() string {
	return s.code
}

// applyFix applies a fixed method body to the wrapped source.
func (s subject) applyFix(fixed string) string {
	if !s.wrapped {
		return fixed
	}
	return replaceMethodInWrapped(s.code, fixed)
}

// sourceHash returns a hash of the original source for fact identity.
func (s subject) sourceHash() string {
	return facts.HashSource(s.originalSrc)
}

// bareCall returns the function name without parentheses.
func (s subject) bareCall() string {
	return bareCallName(s.callName)
}

// newOutcome creates a base Outcome with common fields populated.
func newOutcome(cand engine.Candidate, param, findings int) Outcome {
	return Outcome{
		Function:  cand.Function,
		Path:      cand.Declared.Path,
		StartLine: cand.Declared.StartLine,
		EndLine:   cand.Declared.EndLine,
		Findings:  findings,
		Param:     param,
	}
}

// processCandidate runs the full test sequence for one candidate parameter.
func processCandidate(ctx context.Context, cfg Config, cand engine.Candidate, store *facts.Store, param int, depIdx *deps.Idx) Outcome {
	findings := countXSSFindingsForParam(cand, param)
	subj, early := resolveSubject(ctx, cfg, cand, param, depIdx, findings)
	if early != nil {
		return *early
	}
	places, unknownCount, desc, added, early := detectPlacesAndDescribe(ctx, cfg, cand, param, &subj, depIdx, findings)
	if early != nil {
		return *early
	}
	if early := validateDescriptionClass(desc, cand, param, findings, places, unknownCount, added); early != nil {
		return *early
	}
	result, early := runFullBattery(ctx, cfg, subj, desc, cand, param, findings, added)
	if early != nil {
		return *early
	}
	placeVerdicts := checkPlaces(places, result.Outputs, unknownCount)
	status := statusOf(placeVerdicts)
	ruleWritten, noRule := recordFactAndRule(store, cand, param, subj, desc, placeVerdicts)
	outcome := Outcome{
		Function:    cand.Function,
		Path:        cand.Declared.Path,
		StartLine:   cand.Declared.StartLine,
		EndLine:     cand.Declared.EndLine,
		Findings:    findings,
		Param:       param,
		Status:      status,
		Reason:      reasonFromVerdicts(placeVerdicts),
		ReasonCode:  reasonCodeFromVerdicts(placeVerdicts),
		Description: desc,
		Places:      placeVerdicts,
		Added:       added,
		Rule:        ruleWritten,
		NoRule:      noRule,
	}
	if cfg.Repair && cfg.Model != nil && status == "broken" && len(places) > 0 {
		outcome.Fix = attemptRepair(ctx, cfg, cand, subj, desc, places, result.Outputs)
	}
	return outcome
}

// resolveSubject extracts the source code and builds a subject for the candidate.
func resolveSubject(ctx context.Context, cfg Config, cand engine.Candidate, param int, depIdx *deps.Idx, findings int) (subject, *Outcome) {
	source, err := engine.Source(cfg.Root, cand.Declared)
	if err != nil {
		o := newOutcome(cand, param, findings)
		o.Status = "not-run"
		o.Reason = fmt.Sprintf("reading source: %v", err)
		o.ReasonCode = "unknown-place"
		return subject{}, &o
	}
	if strings.Contains(cand.Function, "::") {
		if param == -1 {
			o := newOutcome(cand, param, findings)
			o.Status = "not-run"
			o.Reason = "data kept in the object of a method is not tested yet"
			o.ReasonCode = "object"
			return subject{}, &o
		}
		parts := strings.Split(cand.Function, "::")
		if len(parts) != 2 {
			o := newOutcome(cand, param, findings)
			o.Status = "not-run"
			o.Reason = "invalid method name format"
			o.ReasonCode = "method"
			return subject{}, &o
		}
		fullClassName, methodName := parts[0], parts[1]
		shortClassName := fullClassName
		if idx := strings.LastIndex(fullClassName, "\\"); idx >= 0 {
			shortClassName = fullClassName[idx+1:]
		}
		if !isStaticMethod(source) {
			o := newOutcome(cand, param, findings)
			o.Status = "not-run"
			o.Reason = "the method is not static; testing it would require an object"
			o.ReasonCode = "method"
			return subject{}, &o
		}
		wrappedSource := wrapMethodInClass(shortClassName, methodName, source)
		callName := shortClassName + "::" + methodName
		return subject{
			name:        callName,
			code:        wrappedSource,
			method:      true,
			originalSrc: source,
			callName:    callName,
			wrapped:     true,
		}, nil
	}
	return subject{
		name:        cand.Function,
		code:        source,
		method:      false,
		originalSrc: source,
		callName:    cand.Function,
		wrapped:     false,
	}, nil
}

// detectPlacesAndDescribe finds the HTML places for the parameter and gets a description.
func detectPlacesAndDescribe(
	ctx context.Context,
	cfg Config,
	cand engine.Candidate,
	param int,
	subj *subject,
	depIdx *deps.Idx,
	findings int,
) ([]place.Place, int, propose.Description, []string, *Outcome) {
	places, unknownCount := detectPlacesForParam(cfg.Root, cand, param)
	if len(places) == 0 && unknownCount == 0 {
		o := newOutcome(cand, param, findings)
		o.Status = "not-run"
		o.Reason = "no place of use could be determined"
		o.ReasonCode = "unknown-place"
		return nil, 0, propose.Description{}, nil, &o
	}
	var desc propose.Description
	var added []string
	if cfg.Model != nil {
		usage := firstXSSUsageForParam(cand, param)
		probeResult, probeErr, probeAdded := probeWithDeps(ctx, cfg, &subj.code, subj.name, param, depIdx, cfg.Model, usage)
		added = probeAdded
		if probeErr != nil {
			reasonCode := "undefined-function"
			errMsg := probeErr.Error()
			if strings.Contains(errMsg, "Undefined class constant") || strings.Contains(errMsg, "Access to undeclared static property") {
				reasonCode = "needs-class"
			}
			o := newOutcome(cand, param, findings)
			o.Status = "not-run"
			o.Reason = probeErr.Error()
			o.ReasonCode = reasonCode
			o.Description = desc
			o.Added = added
			return nil, 0, propose.Description{}, nil, &o
		}
		desc = probeResult
	} else if param == 0 {
		desc = propose.Description{
			Class:   ClassUntold,
			Call:    fmt.Sprintf("%s($x)", subj.name),
			Prelude: "",
			Reason:  "no model configured: the function is tested, and nothing says it is meant as a defence",
		}
	} else {
		o := newOutcome(cand, param, findings)
		o.Status = "not-run"
		o.Reason = "a model is needed to fill the other arguments"
		o.ReasonCode = "needs-model"
		return nil, 0, propose.Description{}, nil, &o
	}
	return places, unknownCount, desc, added, nil
}

// validateDescriptionClass checks the description class and returns an early outcome if it disqualifies the candidate.
func validateDescriptionClass(
	desc propose.Description,
	cand engine.Candidate,
	param, findings int,
	places []place.Place,
	unknownCount int,
	added []string,
) *Outcome {
	switch desc.Class {
	case "none":
		return &Outcome{
			Function:    cand.Function,
			Path:        cand.Declared.Path,
			StartLine:   cand.Declared.StartLine,
			EndLine:     cand.Declared.EndLine,
			Findings:    findings,
			Param:       param,
			Status:      "not-a-defence",
			Reason:      desc.Reason,
			Description: desc,
			Places:      buildPlaceVerdicts(places, unknownCount, false, "model says function is not a defence"),
			Added:       added,
		}
	case "insufficient":
		return &Outcome{
			Function:    cand.Function,
			Path:        cand.Declared.Path,
			StartLine:   cand.Declared.StartLine,
			EndLine:     cand.Declared.EndLine,
			Findings:    findings,
			Param:       param,
			Status:      "insufficient",
			Reason:      desc.Reason,
			Description: desc,
			Places:      buildPlaceVerdicts(places, unknownCount, false, "model could not determine how to run the function"),
			Added:       added,
		}
	default:
		// Whatever the function was written for, its result is written
		// into a page: that is where the alarm is, and where it is tested.
		return nil
	}
}

// runFullBattery executes the full attack battery and validates the results.
func runFullBattery(
	ctx context.Context,
	cfg Config,
	subj subject,
	desc propose.Description,
	cand engine.Candidate,
	param, findings int,
	added []string,
) (bench.Result, *Outcome) {
	job := bench.Job{
		Prelude: desc.Prelude,
		Source:  subj.modelSource(),
		Call:    desc.Call,
		Inputs:  attack.Battery(),
	}
	result, err := cfg.Runner.Run(ctx, job)
	if err != nil {
		return bench.Result{}, &Outcome{
			Function:    cand.Function,
			Path:        cand.Declared.Path,
			StartLine:   cand.Declared.StartLine,
			EndLine:     cand.Declared.EndLine,
			Findings:    findings,
			Param:       param,
			Status:      "not-run",
			Reason:      fmt.Sprintf("bench run error: %v", err),
			ReasonCode:  "errors",
			Description: desc,
			Added:       added,
		}
	}
	if result.Fatal != "" {
		return bench.Result{}, &Outcome{
			Function:    cand.Function,
			Path:        cand.Declared.Path,
			StartLine:   cand.Declared.StartLine,
			EndLine:     cand.Declared.EndLine,
			Findings:    findings,
			Param:       param,
			Status:      "not-run",
			Reason:      "fatal error: " + result.Fatal,
			ReasonCode:  "errors",
			Description: desc,
			Added:       added,
		}
	}
	errorCount := 0
	for _, o := range result.Outputs {
		if o.Err != "" {
			errorCount++
		}
	}
	if errorCount*100 > len(result.Outputs) {
		return bench.Result{}, &Outcome{
			Function:  cand.Function,
			Path:      cand.Declared.Path,
			StartLine: cand.Declared.StartLine,
			EndLine:   cand.Declared.EndLine,
			Findings:  findings,
			Param:     param,
			Status:    "not-run",
			Reason: fmt.Sprintf(
				"more than 1%% of outputs had errors (%d/%d), the first one: %s",
				errorCount, len(result.Outputs), firstError(result.Outputs),
			),
			ReasonCode:  "errors",
			Description: desc,
			Added:       added,
		}
	}
	var firstVal string
	constantOutput, hasSuccess := true, false
	for _, o := range result.Outputs {
		if o.Err != "" {
			continue
		}
		if !hasSuccess {
			hasSuccess, firstVal = true, o.Value
		} else if o.Value != firstVal {
			constantOutput = false
			break
		}
	}
	if hasSuccess && constantOutput {
		return bench.Result{}, &Outcome{
			Function:    cand.Function,
			Path:        cand.Declared.Path,
			StartLine:   cand.Declared.StartLine,
			EndLine:     cand.Declared.EndLine,
			Findings:    findings,
			Param:       param,
			Status:      "not-run",
			Reason:      "the result is the same for every input, so the test says nothing about what the function does to the data",
			ReasonCode:  "constant-output",
			Description: desc,
			Added:       added,
		}
	}
	return result, nil
}

// recordFactAndRule stores a fact and decides whether to write a rule.
func recordFactAndRule(
	store *facts.Store,
	cand engine.Candidate,
	param int,
	subj subject,
	desc propose.Description,
	placeVerdicts []facts.PlaceVerdict,
) (bool, string) {
	fact := facts.Fact{
		Function:   cand.Function,
		Path:       cand.Declared.Path,
		StartLine:  cand.Declared.StartLine,
		EndLine:    cand.Declared.EndLine,
		SourceHash: subj.sourceHash(),
		Class:      desc.Class,
		Call:       subj.bareCall(),
		Param:      param,
		Places:     placeVerdicts,
		Checked:    time.Now().UTC().Truncate(time.Second),
	}
	store.Put(fact)
	ruleWritten := fact.Holds() && desc.Class != ClassUntold && desc.Class != "none" && desc.Class != "insufficient"
	var noRule string
	if statusOf(placeVerdicts) == "resists" && !ruleWritten {
		requiredPlaces := map[string]bool{"html-body": true, "attr-double": true, "attr-single": true}
		var missingPlaces []string
		for _, pv := range placeVerdicts {
			if !pv.Resists && (pv.Used || requiredPlaces[pv.Place]) {
				missingPlaces = append(missingPlaces, pv.Place)
			}
		}
		if len(missingPlaces) > 0 {
			noRule = strings.Join(missingPlaces, ", ")
		}
	}
	return ruleWritten, noRule
}

// countXSSFindingsForParam counts XSS findings that involve the given parameter.
func countXSSFindingsForParam(cand engine.Candidate, param int) int {
	n := 0
	for _, f := range cand.Findings {
		if !strings.Contains(strings.ToLower(f.RuleID), "xss") {
			continue
		}
		for _, p := range f.Params {
			if p == param {
				n++
				break
			}
		}
	}
	return n
}

// firstXSSUsageForParam returns the first XSS finding snippet for the parameter.
func firstXSSUsageForParam(cand engine.Candidate, param int) string {
	for _, f := range cand.Findings {
		if !strings.Contains(strings.ToLower(f.RuleID), "xss") {
			continue
		}
		for _, p := range f.Params {
			if p == param {
				return f.Snippet
			}
		}
	}
	return ""
}

// firstXSSUsage returns the first XSS finding snippet for the candidate.
func firstXSSUsage(cand engine.Candidate) string {
	for _, f := range cand.Findings {
		if strings.Contains(strings.ToLower(f.RuleID), "xss") {
			return f.Snippet
		}
	}
	return ""
}

// detectPlacesForParam finds the HTML places where the parameter is used.
func detectPlacesForParam(root string, cand engine.Candidate, param int) ([]place.Place, int) {
	placeSet, unknownCount, seen := make(map[place.Place]struct{}), 0, make(map[string]struct{})
	for _, f := range cand.Findings {
		if !strings.Contains(strings.ToLower(f.RuleID), "xss") {
			continue
		}
		hasParam := false
		for _, p := range f.Params {
			if p == param {
				hasParam = true
				break
			}
		}
		if !hasParam {
			continue
		}
		key := fmt.Sprintf("%s:%d:%d", f.Path, f.Line, f.Column)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		path := f.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			unknownCount++
			continue
		}
		p := place.Detect(data, f.Line, f.Column)
		if p == place.Unknown {
			unknownCount++
		} else {
			placeSet[p] = struct{}{}
		}
	}
	places := make([]place.Place, 0, len(placeSet))
	for p := range placeSet {
		places = append(places, p)
	}
	slices.SortFunc(places, func(a, b place.Place) int {
		return strings.Compare(string(a), string(b))
	})
	return places, unknownCount
}

// probeWithDeps asks the model for a description and resolves missing dependencies.
func probeWithDeps(
	ctx context.Context,
	cfg Config,
	source *string,
	function string,
	param int,
	depIdx *deps.Idx,
	model llm.Chatter,
	usage string,
) (propose.Description, error, []string) {
	var added []string
	var desc propose.Description
	var currentClass string
	if strings.Contains(function, "::") {
		parts := strings.Split(function, "::")
		if len(parts) == 2 {
			currentClass = parts[0]
			if idx := strings.LastIndex(currentClass, "\\"); idx >= 0 {
				currentClass = currentClass[idx+1:]
			}
		}
	}
	if model != nil {
		d, err := propose.Describe(ctx, model, propose.DescribeInput{
			Function: function,
			Source:   *source,
			Usage:    usage,
			Param:    param,
			Error:    "",
		})
		if err != nil {
			return propose.Description{}, err, added
		}
		desc = d
	} else if param == 0 {
		desc = propose.Description{
			Class:   ClassUntold,
			Call:    fmt.Sprintf("%s($x)", function),
			Prelude: "",
			Reason:  "no model configured: the function is tested, and nothing says it is meant as a defence",
		}
	} else {
		return propose.Description{}, fmt.Errorf("a model is needed to fill the other arguments"), added
	}
	if desc.Call == "" || desc.Class == "none" || desc.Class == "insufficient" {
		return desc, nil, added
	}
	probeInputs := attack.Battery()[:3]
	for len(added) <= maxAdded {
		result, err := cfg.Runner.Run(ctx, bench.Job{
			Prelude: desc.Prelude,
			Source:  *source,
			Call:    desc.Call,
			Inputs:  probeInputs,
		})
		if err != nil {
			return propose.Description{}, fmt.Errorf("bench run error: %w", err), added
		}
		missing, missingType := undefinedFunctionOrMethod(result)
		if missing == "" {
			return desc, nil, added
		}
		switch missingType {
		case "function":
			decls := depIdx.Find(missing)
			if len(decls) == 0 {
				return propose.Description{}, fmt.Errorf("undefined function %q not found in project", missing), added
			}
			if len(decls) > 1 {
				return propose.Description{}, fmt.Errorf("undefined function %q has %d declarations in project", missing, len(decls)), added
			}
			added = append(added, missing)
			if desc.Prelude != "" {
				desc.Prelude += "\n"
			}
			desc.Prelude += decls[0].Source
		case "method":
			if currentClass == "" {
				return propose.Description{}, fmt.Errorf("method call without class context: %s", missing), added
			}
			methodDecl, err := depIdx.FindStaticMethod(currentClass, missing)
			if err != nil {
				if errors.Is(err, deps.ErrNotFound) {
					return propose.Description{}, fmt.Errorf("undefined method %s::%s() not found in project", currentClass, missing), added
				}
				if errors.Is(err, deps.ErrAmbiguous) {
					return propose.Description{},
						fmt.Errorf("undefined method %s::%s() has multiple declarations in project", currentClass, missing),
						added
				}
				return propose.Description{}, err, added
			}
			added = append(added, currentClass+"::"+missing)
			*source = insertMethod(*source, methodDecl.Source)
		case "needs-class":
			fullMsg := ""
			for _, t := range append([]string{result.Fatal}, outputsErrors(result.Outputs)...) {
				if strings.Contains(t, "Undefined class constant") || strings.Contains(t, "Access to undeclared static property") {
					fullMsg = strings.TrimSpace(t)
					break
				}
			}
			if fullMsg == "" {
				fullMsg = missing
			}
			return propose.Description{}, fmt.Errorf("%s", fullMsg), added
		default:
			return propose.Description{}, fmt.Errorf("unknown missing type %s: %s", missingType, missing), added
		}
	}
	return propose.Description{}, fmt.Errorf("the function needs more than %d other functions/methods of the project", maxAdded), added
}

// outputsErrors collects all non-empty error strings from benchmark outputs.
func outputsErrors(outputs []bench.Output) []string {
	errs := make([]string, 0, len(outputs))
	for _, o := range outputs {
		if o.Err != "" {
			errs = append(errs, o.Err)
		}
	}
	return errs
}

// maxAdded limits how many project functions/methods can be added during probing.
const maxAdded = 25

// undefinedFunctionOrMethod scans benchmark errors for undefined function or method calls.
func undefinedFunctionOrMethod(result bench.Result) (string, string) {
	const (
		funcMark   = "Call to undefined function "
		methodMark = "Call to undefined method "
		constMark  = "Undefined class constant "
		propMark   = "Access to undeclared static property "
	)
	texts := append([]string{result.Fatal}, outputsErrors(result.Outputs)...)
	for _, t := range texts {
		if start := strings.Index(t, funcMark); start >= 0 {
			rest := t[start+len(funcMark):]
			if end := strings.Index(rest, "()"); end > 0 {
				return rest[:end], "function"
			}
		}
		if start := strings.Index(t, methodMark); start >= 0 {
			rest := t[start+len(methodMark):]
			if end := strings.Index(rest, "()"); end > 0 {
				full := rest[:end]
				if idx := strings.LastIndex(full, "::"); idx >= 0 {
					return full[idx+2:], "method"
				}
				return full, "method"
			}
		}
		if start := strings.Index(t, constMark); start >= 0 {
			rest := strings.Trim(strings.TrimSpace(t[start+len(constMark):]), "'\"")
			if end := strings.Index(rest, " "); end > 0 {
				return rest[:end], "needs-class"
			}
			return rest, "needs-class"
		}
		if start := strings.Index(t, propMark); start >= 0 {
			rest := strings.Trim(strings.TrimSpace(t[start+len(propMark):]), "'\"")
			if end := strings.Index(rest, " "); end > 0 {
				return rest[:end], "needs-class"
			}
			return rest, "needs-class"
		}
	}
	return "", ""
}

// checkPlaces evaluates each HTML place against the benchmark outputs.
func checkPlaces(places []place.Place, outputs []bench.Output, unknownCount int) []facts.PlaceVerdict {
	allPlaces := place.All()
	usedSet := make(map[place.Place]bool)
	for _, p := range places {
		usedSet[p] = true
	}
	everywhere := true
	var verdicts []facts.PlaceVerdict
	for _, p := range allPlaces {
		used := usedSet[p]
		brokenCount, firstBreakInput, firstBreakOutput := 0, "", ""
		for i, out := range outputs {
			if out.Err != "" {
				continue
			}
			if v := oracle.Check(p, out.Value); v.Broken {
				brokenCount++
				if firstBreakInput == "" {
					firstBreakInput, firstBreakOutput = attack.Battery()[i], out.Value
				}
			}
		}
		resists := brokenCount == 0
		reason := ""
		if !resists {
			everywhere = false
			reason = fmt.Sprintf("%d of %d inputs broke the place", brokenCount, len(outputs))
		}
		verdicts = append(verdicts, facts.PlaceVerdict{
			Place:    string(p),
			Resists:  resists,
			Inputs:   len(outputs),
			Broken:   brokenCount,
			BrokenBy: firstBreakInput,
			Output:   firstBreakOutput,
			Reason:   reason,
			Used:     used,
		})
	}
	if unknownCount > 0 {
		reason := ""
		if !everywhere {
			reason = "the place of a use could not be determined, and the function does not resist in every place"
		}
		verdicts = append(verdicts, facts.PlaceVerdict{
			Place:   "unknown",
			Resists: everywhere,
			Inputs:  len(outputs),
			Reason:  reason,
			Used:    true,
		})
	}
	return verdicts
}

// StatusUnplaced is the status when the only failure is in an unknown place.
const StatusUnplaced = "unplaced"

// statusOf computes the overall status from place verdicts.
func statusOf(verdicts []facts.PlaceVerdict) string {
	status := "resists"
	for _, v := range verdicts {
		if !v.Used || v.Resists {
			continue
		}
		if v.Place != "unknown" {
			return "broken"
		}
		status = StatusUnplaced
	}
	return status
}

// buildPlaceVerdicts creates verdicts for early outcomes where the battery was not run.
func buildPlaceVerdicts(places []place.Place, unknownCount int, resists bool, reason string) []facts.PlaceVerdict {
	allPlaces := place.All()
	usedSet := make(map[place.Place]bool)
	for _, p := range places {
		usedSet[p] = true
	}
	allUsed := unknownCount > 0
	var verdicts []facts.PlaceVerdict
	for _, p := range allPlaces {
		verdicts = append(verdicts, facts.PlaceVerdict{
			Place:   string(p),
			Resists: resists,
			Reason:  reason,
			Used:    usedSet[p] || allUsed,
		})
	}
	if unknownCount > 0 {
		verdicts = append(verdicts, facts.PlaceVerdict{
			Place:   "unknown",
			Resists: false,
			Reason:  "place of use could not be determined, so the fact does not hold",
			Used:    true,
		})
	}
	return verdicts
}

// reasonFromVerdicts creates a human-readable reason from place verdicts.
func reasonFromVerdicts(verdicts []facts.PlaceVerdict) string {
	if len(verdicts) == 0 {
		return "no places tested"
	}
	allResist := true
	for _, v := range verdicts {
		if v.Used && !v.Resists {
			allResist = false
			break
		}
	}
	if allResist {
		return "holds in every used place"
	}
	var brokenPlaces []string
	for _, v := range verdicts {
		if v.Used && !v.Resists {
			brokenPlaces = append(brokenPlaces, v.Place)
		}
	}
	if len(brokenPlaces) == 1 && brokenPlaces[0] == "unknown" {
		return "resists where its use is known, but a use is in a place that could not be determined and it does not resist in every place"
	}
	return "broken in used places: " + strings.Join(brokenPlaces, ", ")
}

// reasonCodeFromVerdicts creates a machine-readable reason code from place verdicts.
func reasonCodeFromVerdicts(verdicts []facts.PlaceVerdict) string {
	for _, v := range verdicts {
		if v.Used && !v.Resists {
			if v.Place == "unknown" {
				return "unknown-place"
			}
			return "broken"
		}
	}
	return "resists"
}

// bareCallName strips parentheses and arguments from a call string.
func bareCallName(call string) string {
	if idx := strings.Index(call, "("); idx >= 0 {
		return strings.TrimSpace(call[:idx])
	}
	return strings.TrimSpace(call)
}

// attemptRepair tries to fix a broken function by iterating with the model.
func attemptRepair(
	ctx context.Context,
	cfg Config,
	cand engine.Candidate,
	subj subject,
	desc propose.Description,
	places []place.Place,
	originalOutputs []bench.Output,
) *Fix {
	var previousSource, failure string
	for round := 1; round <= cfg.Rounds; round++ {
		targetPlace, breakInput, breakOutput := findBrokenPlace(places, originalOutputs)
		if targetPlace == "" {
			break
		}
		fixInput := propose.FixInput{
			Function: cand.Function,
			Source:   subj.modelSource(),
			Usage:    firstXSSUsage(cand),
			Place:    fmt.Sprintf("%s (broken by: %q -> %q)", targetPlace, breakInput, breakOutput),
			Previous: previousSource,
			Failure:  failure,
		}
		fixedSource, err := propose.Fix(ctx, cfg.Model, fixInput)
		if err != nil {
			failure = fmt.Sprintf("model fix error: %v", err)
			continue
		}
		fixedCode := subj.applyFix(fixedSource)
		fixResult, err := cfg.Runner.Run(ctx, bench.Job{
			Prelude: desc.Prelude,
			Source:  fixedCode,
			Call:    desc.Call,
			Inputs:  attack.Battery(),
		})
		if err != nil || fixResult.Fatal != "" {
			failure = fmt.Sprintf("bench run error: %v", err)
			if fixResult.Fatal != "" {
				failure = "fatal error: " + fixResult.Fatal
			}
			continue
		}
		if !allRequiredPlacesResist(places, fixResult.Outputs) {
			previousSource = fixedSource
			continue
		}
		if fix := testBenign(ctx, cfg, desc, subj.code, fixedCode, places); fix != nil {
			fix.Round = round
			fix.Source = fixedCode
			return fix
		}
	}
	return &Fix{
		Source:   previousSource,
		Round:    cfg.Rounds,
		Accepted: false,
		Tried:    0,
		Failure:  failure,
	}
}

// findBrokenPlace locates the first place and input that breaks the function.
func findBrokenPlace(places []place.Place, outputs []bench.Output) (place.Place, string, string) {
	for _, p := range places {
		for i, out := range outputs {
			if out.Err != "" {
				continue
			}
			if v := oracle.Check(p, out.Value); v.Broken {
				return p, attack.Battery()[i], out.Value
			}
		}
	}
	return "", "", ""
}

// allRequiredPlacesResist checks that the function resists in all required HTML places.
func allRequiredPlacesResist(places []place.Place, outputs []bench.Output) bool {
	requiredPlaces := map[string]bool{"html-body": true, "attr-double": true, "attr-single": true}
	verdicts := checkPlaces(places, outputs, 0)
	for _, v := range verdicts {
		if (v.Used || requiredPlaces[v.Place]) && !v.Resists {
			return false
		}
	}
	return true
}

// testBenign runs benign inputs on original and fixed code to detect visible changes.
func testBenign(ctx context.Context, cfg Config, desc propose.Description, originalCode, fixedCode string, places []place.Place) *Fix {
	benignResult, err := cfg.Runner.Run(ctx, bench.Job{
		Prelude: desc.Prelude,
		Source:  fixedCode,
		Call:    desc.Call,
		Inputs:  attack.Benign(),
	})
	if err != nil {
		return nil
	}
	origBenignResult, err := cfg.Runner.Run(ctx, bench.Job{
		Prelude: desc.Prelude,
		Source:  originalCode,
		Call:    desc.Call,
		Inputs:  attack.Benign(),
	})
	if err != nil {
		return nil
	}
	htmlPlaces := map[place.Place]bool{
		place.HTMLBody:     true,
		place.AttrDouble:   true,
		place.AttrSingle:   true,
		place.AttrUnquoted: true,
	}
	hasHTMLPlace := false
	for _, p := range places {
		if htmlPlaces[p] {
			hasHTMLPlace = true
			break
		}
	}
	var changes []Change
	tried := 0
	for i, input := range attack.Benign() {
		if i < len(origBenignResult.Outputs) && i < len(benignResult.Outputs) {
			origVal, fixVal := origBenignResult.Outputs[i].Value, benignResult.Outputs[i].Value
			if origVal != fixVal {
				tried++
				visible := !hasHTMLPlace || html.UnescapeString(origVal) != html.UnescapeString(fixVal)
				changes = append(changes, Change{
					Input:   input,
					Before:  origVal,
					After:   fixVal,
					Visible: visible,
				})
			}
		}
	}
	return &Fix{
		Accepted: true,
		Changes:  changes,
		Tried:    tried,
		Failure:  "",
	}
}

// writeRules generates the rules YAML from facts and writes it to the rules directory.
func writeRules(rulesDir string, factsList []facts.Fact) error {
	rulesData, err := facts.Rules(factsList)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(rulesDir, "crisol.yaml"), rulesData, 0o644)
}

// logCandidate writes a one-line summary of the outcome to the log writer.
func logCandidate(w io.Writer, o Outcome) {
	if w == nil {
		return
	}
	paramStr := fmt.Sprintf("param=%d", o.Param)
	if o.Param == -1 {
		paramStr = "param=-1 (receiver)"
	}
	fmt.Fprintf(
		w,
		"%s %s:%d-%d %s status=%s findings=%d reason=%s\n",
		o.Function, o.Path, o.StartLine, o.EndLine, paramStr, o.Status, o.Findings, o.Reason,
	)
}

// isStaticMethod checks if a function source contains the static keyword.
func isStaticMethod(source string) bool {
	parenIdx := strings.Index(source, "(")
	if parenIdx < 0 {
		return false
	}
	for _, w := range strings.Fields(source[:parenIdx]) {
		if strings.EqualFold(w, "static") {
			return true
		}
	}
	return false
}

// wrapMethodInClass wraps a method source in a minimal class definition.
func wrapMethodInClass(className, methodName, methodSource string) string {
	return fmt.Sprintf("class %s {\n%s\n}", className, methodSource)
}

// firstError returns the first non-empty error from benchmark outputs.
func firstError(outputs []bench.Output) string {
	for _, o := range outputs {
		if o.Err != "" {
			return o.Err
		}
	}
	return ""
}

// insertMethod inserts a method source into a wrapped class before the closing brace.
func insertMethod(wrapped, methodSource string) string {
	end := strings.LastIndex(wrapped, "}")
	if end < 0 {
		return wrapped
	}
	if strings.HasPrefix(strings.TrimSpace(methodSource), "function") {
		methodSource = "public static " + strings.TrimSpace(methodSource)
	}
	return wrapped[:end] + methodSource + "\n}"
}

// replaceMethodInWrapped replaces the method body inside a wrapped class source.
func replaceMethodInWrapped(wrappedSource, newMethodSource string) string {
	start := strings.Index(wrappedSource, "{")
	if start < 0 {
		return wrappedSource
	}
	end := strings.LastIndex(wrappedSource, "}")
	if end <= start {
		return wrappedSource
	}
	return wrappedSource[:start+1] + "\n" + strings.TrimSpace(newMethodSource) + "\n" + wrappedSource[end:]
}
