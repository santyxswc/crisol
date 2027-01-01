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
	"regexp"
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
	All     bool         // also test functions that look like defences although no alarm names them
	Repair  bool         // whether to attempt repairs
	Rounds  int          // repair rounds per candidate
	Log     io.Writer    // optional log destination
	Jobs    int          // functions tested at the same time (0 or 1 = one by one)

	// FragmentsInBody takes the files that do not start the page to be
	// included in its text. Without it their places of use are unknown.
	FragmentsInBody bool
}

// Outcome records the result of processing one candidate parameter.
type Outcome struct {
	Function     string               // candidate function name
	Path         string               // file path where function is declared
	StartLine    int                  // start line of declaration
	EndLine      int                  // end line of declaration
	Findings     int                  // number of XSS findings for this parameter
	Param        int                  // parameter index (0-based, -1 for receiver)
	Status       string               // overall status: resists, broken, not-run, etc.
	Reason       string               // human-readable reason for the status
	ReasonCode   string               // machine-readable reason code
	Description  propose.Description  // model's description of the function
	Places       []facts.PlaceVerdict // verdict for each HTML place
	Fix          *Fix                 // repair attempt result, if any
	Added        []string             // functions and methods of the project added to run it
	State        []StateRead          // values of the program that it reads, when the status is needs-state
	Rule         bool                 // whether a rule was written for this outcome
	Audited      bool                 // no alarm goes through it; only its purpose is judged
	ObjectMethod bool                 // whether the subject is a non-static method run on a new object
	NoRule       string               // missing places preventing rule creation
	Withdrawn    string               // reason a previously written rule was withdrawn
	Untouched    bool                 // it returned every attack as it came, except for blanks: it does nothing for a page
	Misplaced    []PlacedUse          // points that write its result in a place where it breaks
	OwnQuotes    bool                 // it writes a whole JavaScript value, quotes included
	DeclConflict string               // multiple declarations with different bodies prevent rule creation
	Doubt        string               // what the second reading said, when it does not confirm that the function is a defence
}

// Fix records the result of a repair attempt.
type Fix struct {
	Source   string   // fixed source code of the function or method
	Round    int      // round in which the fix was accepted
	Accepted bool     // whether the fix passed all checks
	Changes  []Change // benign input changes caused by the fix
	Tried    int      // number of benign inputs that changed
	Failure  string   // failure reason if not accepted
}

// VisibleChanges counts the normal texts that a reader would see different with
// the fix.
func (f *Fix) VisibleChanges() int {
	n := 0
	for _, c := range f.Changes {
		if c.Visible {
			n++
		}
	}
	return n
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

	// FragmentsInBody repeats the setting of the run, for the report.
	FragmentsInBody bool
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
	if cfg.All {
		// The audit candidates carry no findings, so they must go in before
		// the cut by Max: they are added after the candidates of the alarms.
		candidates = share(candidates, auditCandidates(cfg.Root, depIdx, candidates), cfg.Max)
	} else if cfg.Max > 0 && len(candidates) > cfg.Max {
		candidates = candidates[:cfg.Max]
	}

	store, audited := &facts.Store{}, &facts.Store{}
	outcomes := processAll(ctx, cfg, candidates, store, audited, depIdx)
	if err := findMisplaced(cfg, outcomes, depIdx); err != nil {
		return Result{}, err
	}

	factsFile := filepath.Join(cfg.OutDir, "facts.json")
	if err := store.Save(factsFile); err != nil {
		return Result{}, fmt.Errorf("saving facts: %w", err)
	}
	if err := audited.Save(filepath.Join(cfg.OutDir, AuditedFile)); err != nil {
		return Result{}, fmt.Errorf("saving the facts of the audit: %w", err)
	}
	rulesDir := filepath.Join(cfg.OutDir, "rules")
	rulesFile := filepath.Join(rulesDir, "crisol.yaml")
	finalAfter, silenced, err := settle(ctx, cfg, store.Facts, rulesDir, outcomes, report.Candidates)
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

		FragmentsInBody: cfg.FragmentsInBody,
	}, nil
}

// share joins the functions that the alarms name and those of the audit, up to
// a maximum when it is not 0. Each list gets half, and what the other one
// leaves: most functions with an alarm are not defences, and in a large
// project they alone would fill the run.
func share(named, audit []engine.Candidate, limit int) []engine.Candidate {
	if limit > 0 && len(named)+len(audit) > limit {
		half := min(len(audit), limit/2)
		named = named[:min(len(named), limit-half)]
		audit = audit[:limit-len(named)]
	}
	return slices.Concat(named, audit)
}

// AuditedFile is the name of the file with the verdicts on the functions that
// no alarm names. It is apart from the facts because no rule may come from it.
const AuditedFile = "audited.json"

// processAll tests every parameter of the candidates, cfg.Jobs at a time. The
// outcomes, the facts and the log keep the order of the candidates, so that the
// result does not depend on which one ends first.
func processAll(ctx context.Context, cfg Config, candidates []engine.Candidate, store, audited *facts.Store, depIdx *deps.Idx) []Outcome {
	type task struct {
		cand    engine.Candidate
		param   int
		store   facts.Store
		audited facts.Store
		outcome Outcome
		done    chan struct{}
	}
	var tasks []*task
	for _, cand := range candidates {
		for _, param := range collectParams(cand) {
			tasks = append(tasks, &task{cand: cand, param: param, done: make(chan struct{})})
		}
	}
	slots := make(chan struct{}, max(cfg.Jobs, 1))
	go func() {
		for _, t := range tasks {
			slots <- struct{}{}
			go func() {
				defer func() { <-slots; close(t.done) }()
				t.outcome = processCandidate(ctx, cfg, t.cand, &t.store, &t.audited, t.param, depIdx)
			}()
		}
	}()
	outcomes := make([]Outcome, 0, len(tasks))
	for _, t := range tasks {
		<-t.done
		for _, f := range t.store.Facts {
			store.Put(f)
		}
		for _, f := range t.audited.Facts {
			audited.Put(f)
		}
		outcomes = append(outcomes, t.outcome)
		logCandidate(cfg.Log, t.outcome)
	}
	return outcomes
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
	name        string   // callable name (e.g., "foo" or "Class::method")
	code        string   // source code to send to the bench (wrapped for methods)
	method      bool     // whether this is a method
	originalSrc string   // unwrapped original source
	callName    string   // name used in Call field (same as name)
	wrapped     bool     // whether code is a wrapped class
	object      bool     // whether the method is non-static and runs on a new object
	class       string   // short name of the class of a method
	prelude     string   // code of the project functions that the code calls
	methods     []string // methods of the class added to the wrapped code
	added       []string // names of the functions and methods added
}

// applyFix returns the code to run for a fixed function. The fix of a method
// takes the place of the original in its class, next to the added methods: public
// so that the test can call it, and static only when the original is.
func (s subject) applyFix(fixed string) string {
	if !s.wrapped {
		return fixed
	}
	words := "public "
	if isStaticMethod(s.originalSrc) {
		words += "static "
	}
	decl := regexp.MustCompile(`(?i)(?:\b(?:public|protected|private|static|final)\s+)*\bfunction\s+(&?\s*` + regexp.QuoteMeta(s.declaredName()) + `\s*\()`)
	if at := decl.FindStringSubmatchIndex(fixed); at != nil {
		fixed = fixed[:at[0]] + words + "function " + fixed[at[2]:]
	}
	code := insertMethod(wrapMethodInClass(s.class, "", ""), strings.TrimSpace(fixed))
	for _, method := range s.methods {
		code = insertMethod(code, method)
	}
	return code
}

// declaredName returns the name in the declaration of the function or method,
// without its class or namespace.
func (s subject) declaredName() string {
	name := s.name[strings.LastIndex(s.name, `\`)+1:]
	if i := strings.LastIndex(name, "::"); i >= 0 {
		name = name[i+len("::"):]
	}
	return name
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
func processCandidate(ctx context.Context, cfg Config, cand engine.Candidate, store, auditStore *facts.Store, param int, depIdx *deps.Idx) Outcome {
	findings := countXSSFindingsForParam(cand, param)
	subj, early := resolveSubject(ctx, cfg, cand, param, depIdx, findings)
	if early != nil {
		return *early
	}
	if reads := stateReads(subj.originalSrc, ""); len(reads) > 0 {
		o := newOutcome(cand, param, findings)
		needsState(reads).apply(&o)
		return o
	}
	// An audited candidate is one that no alarm names: it comes from the
	// audit of functions that look like defences.
	audited := len(cand.Findings) == 0
	places, unknownCount, desc, comment, added, early := detectPlacesAndDescribe(ctx, cfg, cand, param, &subj, depIdx, findings)
	if early != nil {
		return *early
	}
	if early := validateDescriptionClass(desc, cand, param, findings, places, unknownCount, added); early != nil {
		return *early
	}
	result, early := runFullBattery(ctx, cfg, &subj, depIdx, desc, cand, param, findings)
	if early != nil {
		return *early
	}
	ownQuotes := writesValue(result.Outputs)
	judged := append(purposePlaces(desc.Class, ownQuotes), places...)
	own := writesMarkup(judged, attack.Battery()[:1], result.Outputs[:1]) // the first input is a harmless word
	var placeVerdicts []facts.PlaceVerdict
	if !own {
		placeVerdicts = checkPlaces(places, result.Outputs, unknownCount)
		if breaksAny(judged, placeVerdicts) {
			// Some functions only write markup of their own for a line break
			// or an address.
			plain, stop, err := runWithPieces(ctx, cfg, depIdx, &subj, desc.Call, attack.Harmless())
			own = err == nil && stop == nil && writesMarkup(judged, attack.Harmless(), plain.Outputs)
		}
	}
	if own {
		o := newOutcome(cand, param, findings)
		o.Status, o.ReasonCode = StatusWritesMarkup, StatusWritesMarkup
		o.Reason = "it writes tags or quotes of its own around the data, which this test cannot tell from an attack"
		o.Description, o.Added = desc, subj.added
		return o
	}
	status := statusOf(placeVerdicts)
	var ruleWritten bool
	var noRule, declConflict string
	fact := newFact(cand, param, subj, desc, placeVerdicts)
	if audited {
		// An audited function has no known use, so it gets no rule and its
		// verdicts are kept apart: nothing about it may silence an alarm.
		auditStore.Put(fact)
	} else {
		store.Put(fact)
		ruleWritten, noRule, declConflict = decideRule(fact, cand, subj, depIdx)
	}
	outcome := Outcome{
		Function:     cand.Function,
		Path:         cand.Declared.Path,
		StartLine:    cand.Declared.StartLine,
		EndLine:      cand.Declared.EndLine,
		Findings:     findings,
		Param:        param,
		Status:       status,
		Reason:       reasonFromVerdicts(placeVerdicts),
		ReasonCode:   reasonCodeFromVerdicts(placeVerdicts),
		Description:  desc,
		Places:       placeVerdicts,
		Added:        subj.added,
		Rule:         ruleWritten,
		Audited:      audited,
		ObjectMethod: subj.object,
		NoRule:       noRule,
		DeclConflict: declConflict,
		Untouched:    onlyBlanks(attack.Battery(), result.Outputs),
		OwnQuotes:    ownQuotes,
	}
	if audited {
		outcome.Reason = "no alarm goes through it; only its purpose is judged"
	}
	if pr := Purpose(outcome); cfg.Model != nil && (pr.Purpose == "fails" || pr.Purpose == "partial") {
		// Nobody's defence is called broken on one answer of the model: it is
		// asked again, in another way, what the function was written for.
		safe, reason, err := propose.ConfirmPurpose(ctx, cfg.Model, propose.DescribeInput{Source: subj.code, Comment: comment})
		if err != nil || reason == "" {
			reason = "the second question had no answer"
		}
		if !safe {
			outcome.Doubt = reason
		}
	}
	if WrongUse(outcome) {
		return outcome
	}
	if cfg.Repair && cfg.Model != nil && status == "broken" && len(places) > 0 {
		outcome.Fix = attemptRepair(ctx, cfg, cand, subj, depIdx, desc, places, result.Outputs)
	} else if cfg.Repair && cfg.Model != nil {
		// The battery ran and the purpose places have a verdict, so a
		// function that fails its purpose can be repaired even when its
		// place of use is unknown, or when it holds where it is used today.
		// The fix earns no rule.
		if pr := Purpose(outcome); pr.Purpose == "fails" || pr.Purpose == "partial" {
			wanted := slices.Clone(places)
			for _, p := range purposePlaces(desc.Class, ownQuotes) {
				if !slices.Contains(wanted, p) {
					wanted = append(wanted, p)
				}
			}
			outcome.Fix = attemptRepair(ctx, cfg, cand, subj, depIdx, desc, wanted, result.Outputs)
		}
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
			if isAbstractMethod(source) {
				o := newOutcome(cand, param, findings)
				o.Status = "not-run"
				o.Reason = "the method is abstract or has no body"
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
				object:      true,
				class:       shortClassName,
			}, nil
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
			class:       shortClassName,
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
) ([]place.Place, int, propose.Description, string, []string, *Outcome) {
	places, unknownCount := detectPlacesForParam(cfg, cand, param)
	if len(places) == 0 && unknownCount == 0 {
		if len(cand.Findings) > 0 {
			o := newOutcome(cand, param, findings)
			o.Status = "not-run"
			o.Reason = "no place of use could be determined"
			o.ReasonCode = "unknown-place"
			return nil, 0, propose.Description{}, "", nil, &o
		}
		// An audited candidate has no known use at all, so its single use
		// counts as one unknown place: nothing is concluded about a page.
		unknownCount = 1
	}
	var desc propose.Description
	var comment string
	var probed propose.Description
	var stop *halt
	if cfg.Model != nil {
		usage := firstXSSUsageForParam(cand, param)
		probed, comment, stop = probeWithDeps(ctx, cfg, cand.Declared.Path, cand.Declared.StartLine, subj, param, depIdx, usage)
		if stop != nil {
			o := newOutcome(cand, param, findings)
			stop.apply(&o)
			o.Description = probed
			o.Added = subj.added
			return nil, 0, propose.Description{}, "", nil, &o
		}
		desc = probed
	} else if param == 0 {
		desc = propose.Description{
			Class:  ClassUntold,
			Call:   fmt.Sprintf("%s($x)", subj.name),
			Reason: "no model configured: the function is tested, and nothing says it is meant as a defence",
		}
	} else {
		o := newOutcome(cand, param, findings)
		o.Status = "not-run"
		o.Reason = "a model is needed to fill the other arguments"
		o.ReasonCode = "needs-model"
		return nil, 0, propose.Description{}, "", nil, &o
	}
	return places, unknownCount, desc, comment, subj.added, nil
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
// The pieces that only some inputs ask for are added here.
func runFullBattery(
	ctx context.Context,
	cfg Config,
	subj *subject,
	depIdx *deps.Idx,
	desc propose.Description,
	cand engine.Candidate,
	param, findings int,
) (bench.Result, *Outcome) {
	result, stop, err := runWithPieces(ctx, cfg, depIdx, subj, desc.Call, attack.Battery())
	switch {
	case err != nil:
		stop = runFailed(err)
	case stop != nil:
	case result.Fatal != "":
		stop = notRun("errors", "fatal error: "+result.Fatal)
	case tooManyErrors(result.Outputs) != "":
		stop = notRun("errors", tooManyErrors(result.Outputs))
	}
	if stop != nil {
		o := newOutcome(cand, param, findings)
		stop.apply(&o)
		o.Description = desc
		o.Added = subj.added
		return bench.Result{}, &o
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
			Added:       subj.added,
		}
	}
	return result, nil
}

// tooManyErrors says why the outputs cannot be judged when more than 1% of
// them are errors of the function, and "" otherwise.
func tooManyErrors(outputs []bench.Output) string {
	errorCount := 0
	for _, o := range outputs {
		if o.Err != "" {
			errorCount++
		}
	}
	if errorCount*100 <= len(outputs) {
		return ""
	}
	return fmt.Sprintf(
		"more than 1%% of outputs had errors (%d/%d), the first one: %s",
		errorCount, len(outputs), firstError(outputs),
	)
}

// newFact returns what the run says about one parameter of a function.
func newFact(cand engine.Candidate, param int, subj subject, desc propose.Description, verdicts []facts.PlaceVerdict) facts.Fact {
	return facts.Fact{
		Function:   cand.Function,
		Path:       cand.Declared.Path,
		StartLine:  cand.Declared.StartLine,
		EndLine:    cand.Declared.EndLine,
		SourceHash: subj.sourceHash(),
		Class:      desc.Class,
		Call:       subj.bareCall(),
		Param:      param,
		Places:     verdicts,
		Checked:    time.Now().UTC().Truncate(time.Second),
	}
}

// decideRule says whether a fact becomes a rule, and if not, the places that
// it lacks or the conflict between declarations.
// It checks whether the project declares multiple functions/methods with
// the same name but different bodies, in which case no rule is written.
func decideRule(fact facts.Fact, cand engine.Candidate, subj subject, depIdx *deps.Idx) (bool, string, string) {
	// Check for multiple declarations with different bodies before writing a rule.
	declConflict := checkDeclarationConflict(cand, subj, depIdx)
	ruleWritten := fact.Holds() && fact.Class != ClassUntold && fact.Class != "none" && fact.Class != "insufficient" && declConflict == "" && !subj.object
	var noRule string
	if statusOf(fact.Places) == "resists" && !ruleWritten && declConflict == "" {
		requiredPlaces := map[string]bool{"html-body": true, "attr-double": true, "attr-single": true}
		var missingPlaces []string
		for _, pv := range fact.Places {
			if !pv.Resists && (pv.Used || requiredPlaces[pv.Place]) {
				missingPlaces = append(missingPlaces, pv.Place)
			}
		}
		if len(missingPlaces) > 0 {
			noRule = strings.Join(missingPlaces, ", ")
		}
	}
	return ruleWritten, noRule, declConflict
}

// checkDeclarationConflict checks if the project declares multiple functions
// or methods with the same name but different bodies. For a function, it
// counts all declarations with that name (case-insensitive, with or without
// namespace prefix). For a static method, it counts all classes with the same
// short class name that declare a method with that name. If more than one
// declaration exists and their texts are not identical (after trimming
// whitespace), it returns a Spanish reason string. Otherwise it returns "".
func checkDeclarationConflict(cand engine.Candidate, subj subject, depIdx *deps.Idx) string {
	if subj.method {
		// Static method: find all methods with the same name in classes with the same short name.
		methods := depIdx.FindAllMethodsForShortClass(subj.class, subj.declaredName())
		if len(methods) <= 1 {
			return ""
		}
		// Compare trimmed source texts.
		first := strings.TrimSpace(methods[0].Source)
		for _, m := range methods[1:] {
			if strings.TrimSpace(m.Source) != first {
				return fmt.Sprintf("el proyecto declara %d métodos con este nombre y solo se probó uno: sus alarmas se mantienen", len(methods))
			}
		}
		return ""
	}
	// Function: find all declarations with the same name (case-insensitive).
	decls := depIdx.FindAll(subj.declaredName())
	if len(decls) <= 1 {
		return ""
	}
	// Compare trimmed source texts.
	first := strings.TrimSpace(decls[0].Source)
	for _, d := range decls[1:] {
		if strings.TrimSpace(d.Source) != first {
			return fmt.Sprintf("el proyecto declara %d funciones con este nombre y solo se probó una: sus alarmas se mantienen", len(decls))
		}
	}
	return ""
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
func detectPlacesForParam(cfg Config, cand engine.Candidate, param int) ([]place.Place, int) {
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
			path = filepath.Join(cfg.Root, path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			unknownCount++
			continue
		}
		p := place.DetectWith(data, f.Line, f.Column, place.Options{FragmentsInBody: cfg.FragmentsInBody, Functions: []string{cand.Function}})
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

// probeWithDeps asks the model for a description and runs the call on a few
// inputs, to add the missing pieces before the full run.
// Returns the description, the comment that was read, and a halt if any.
func probeWithDeps(
	ctx context.Context,
	cfg Config,
	declPath string,
	declStartLine int,
	subj *subject,
	param int,
	depIdx *deps.Idx,
	usage string,
) (propose.Description, string, *halt) {
	comment := ""
	if cfg.Root != "" && declPath != "" && declStartLine > 0 {
		fullPath := declPath
		if !filepath.IsAbs(fullPath) {
			fullPath = filepath.Join(cfg.Root, fullPath)
		}
		if src, err := os.ReadFile(fullPath); err == nil {
			comment = deps.CommentAbove(string(src), declStartLine)
		}
	}
	desc, err := propose.Describe(ctx, cfg.Model, propose.DescribeInput{
		Function: subj.name,
		Source:   subj.code,
		Usage:    usage,
		Param:    param,
		Comment:  comment,
	})
	if err != nil {
		return propose.Description{}, "", notRun("errors", err.Error())
	}
	if desc.Call == "" || desc.Class == "none" || desc.Class == "insufficient" {
		return desc, comment, nil
	}
	_, stop, err := runWithPieces(ctx, cfg, depIdx, subj, desc.Call, attack.Battery()[:3])
	if err != nil {
		return desc, comment, runFailed(err)
	}
	return desc, comment, stop
}

// checkPlaces evaluates each HTML place against the benchmark outputs. A use
// in a place that could not be determined never counts as resisting, not even
// when every place is: it may be one that no test covers, such as the start of
// an address or the code of an event handler.
func checkPlaces(places []place.Place, outputs []bench.Output, unknownCount int) []facts.PlaceVerdict {
	allPlaces := place.All()
	usedSet := make(map[place.Place]bool)
	for _, p := range places {
		usedSet[p] = true
	}
	var verdicts []facts.PlaceVerdict
	for _, p := range allPlaces {
		used := usedSet[p]
		brokenCount, shown, firstBreakInput, firstBreakOutput := 0, 0, "", ""
		for i, out := range outputs {
			if out.Err != "" {
				continue
			}
			if v := oracle.Check(p, out.Value); v.Broken {
				brokenCount++
				if n := showing(p, out.Value); n > shown {
					shown, firstBreakInput, firstBreakOutput = n, attack.Battery()[i], out.Value
				}
			}
		}
		resists := brokenCount == 0
		reason := ""
		if !resists {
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
		verdicts = append(verdicts, facts.PlaceVerdict{
			Place:   string(place.Unknown),
			Resists: false,
			Inputs:  len(outputs),
			Reason:  "the place of a use could not be determined, and no test covers every place it may be",
			Used:    true,
		})
	}
	return verdicts
}

// StatusUnplaced is the status of a function that resists in every place of
// use that is known and has a use in a place that could not be determined.
// Nothing is concluded about it, whatever the places where it resists.
const StatusUnplaced = "unplaced"

// statusOf computes the overall status from place verdicts: broken when a
// known place of use is broken, else unplaced when a use is in an unknown
// place, else resists.
func statusOf(verdicts []facts.PlaceVerdict) string {
	status := "resists"
	for _, v := range verdicts {
		if v.Place == string(place.Unknown) {
			status = StatusUnplaced
		} else if v.Used && !v.Resists {
			return "broken"
		}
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
	var verdicts []facts.PlaceVerdict
	for _, p := range allPlaces {
		verdicts = append(verdicts, facts.PlaceVerdict{
			Place:   string(p),
			Resists: resists,
			Reason:  reason,
			Used:    usedSet[p],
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
		if v.Used && !v.Resists && v.Place != string(place.Unknown) {
			brokenPlaces = append(brokenPlaces, v.Place)
		}
	}
	if len(brokenPlaces) == 0 {
		return "resists where its use is known, but the place of a use could not be determined, so nothing is concluded"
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

// attemptRepair tries to fix a broken function by iterating with the model. It
// stops at the first fix that passes the attacks and leaves the normal texts as
// they were, and otherwise keeps the one that changes the fewest of them.
// A fix is judged as the function was: it cannot read state, and its runs
// cannot lack a piece. The model sees and returns the text of the function or
// method alone; a method is run back in its class.
func attemptRepair(
	ctx context.Context,
	cfg Config,
	cand engine.Candidate,
	subj subject,
	depIdx *deps.Idx,
	desc propose.Description,
	places []place.Place,
	originalOutputs []bench.Output,
) *Fix {
	var previousSource, failure string
	var best *Fix
	for round := 1; round <= cfg.Rounds; round++ {
		targetPlace, breakInput, breakOutput := findBrokenPlace(places, originalOutputs)
		if targetPlace == "" {
			break
		}
		fixInput := propose.FixInput{
			Function: subj.declaredName(),
			Source:   subj.originalSrc,
			Usage:    firstXSSUsage(cand),
			Place:    fmt.Sprintf("%s (broken by: %q -> %q)", targetPlace, breakInput, breakOutput),
			Places:   placeExamples(requiredPlaces(desc.Class, places, originalOutputs)),
			Previous: previousSource,
			Failure:  failure,
		}
		// Two rounds may ask the same words: each one wants its own answer.
		fixedSource, err := propose.Fix(llm.WithAttempt(ctx, round-1), cfg.Model, fixInput)
		if err != nil {
			failure = fmt.Sprintf("model fix error: %v", err)
			continue
		}
		if reads := stateReads(fixedSource, ""); len(reads) > 0 {
			previousSource, failure = fixedSource, "the fix "+needsState(reads).reason
			continue
		}
		fixed := subj.clone()
		fixed.code = subj.applyFix(fixedSource)
		fixResult, stop, err := runWithPieces(ctx, cfg, depIdx, &fixed, desc.Call, attack.Battery())
		switch {
		case err != nil:
			failure = fmt.Sprintf("bench run error: %v", err)
			continue
		case stop != nil:
			previousSource, failure = fixedSource, stop.reason
			continue
		case fixResult.Fatal != "":
			failure = "fatal error: " + fixResult.Fatal
			continue
		case tooManyErrors(fixResult.Outputs) != "":
			previousSource, failure = fixedSource, tooManyErrors(fixResult.Outputs)
			continue
		}
		if p, in, out := findBrokenPlace(requiredPlaces(desc.Class, places, fixResult.Outputs), fixResult.Outputs); p != "" {
			previousSource, failure = fixedSource, fmt.Sprintf("In %s the input %q gives %q, which breaks out of that place", p, in, out)
			continue
		}
		fix, err := testBenign(ctx, cfg, depIdx, desc, subj, fixed, places)
		if err != nil {
			previousSource, failure = fixedSource, fmt.Sprintf("running the normal texts: %v", err)
			continue
		}
		fix.Round = round
		fix.Source = fixedSource
		// One that changes most of the normal texts is another function.
		useful := 2*fix.VisibleChanges() <= len(attack.Benign())
		if useful && (best == nil || fix.VisibleChanges() < best.VisibleChanges()) {
			best = fix
		}
		if best != nil && best.VisibleChanges() == 0 {
			break
		}
		previousSource, failure = fixedSource, changedTexts(fix)
	}
	if best != nil {
		return best
	}
	if cfg.Log != nil {
		fmt.Fprintf(cfg.Log, "%s: no fix passed the tests: %s\n", cand.Function, failure)
	}
	return &Fix{
		Source:   previousSource,
		Round:    cfg.Rounds,
		Accepted: false,
		Tried:    0,
		Failure:  failure,
	}
}

// changedTexts tells the model which normal texts its fix changes.
func changedTexts(fix *Fix) string {
	var b strings.Builder
	fmt.Fprintf(&b, "It makes every attack harmless, but %d normal texts come out different from the original function. ", fix.VisibleChanges())
	shown := 0
	for _, c := range fix.Changes {
		if c.Visible && shown < 4 {
			fmt.Fprintf(&b, "%q gave %q and now gives %q. ", c.Input, c.Before, c.After)
			shown++
		}
	}
	b.WriteString("Keep what the original does with normal texts, such as removing tags or trimming, and add only what the attacks need")
	return b.String()
}

// findBrokenPlace locates the first place that breaks the function and the
// input that shows it best.
func findBrokenPlace(places []place.Place, outputs []bench.Output) (place.Place, string, string) {
	for _, v := range checkPlaces(places, outputs, 0) {
		if v.Used && !v.Resists {
			return place.Place(v.Place), v.BrokenBy, v.Output
		}
	}
	return "", "", ""
}

// requiredPlaces returns where a fix has to resist: the places of use and the
// three basic ones of a page. One that escapes JavaScript, or that writes the
// quotes of a JavaScript value, is not made for those, and is only asked to
// resist where it is used.
func requiredPlaces(class string, places []place.Place, outputs []bench.Output) []place.Place {
	required := slices.Clone(places)
	if class == "js-escaper" || writesValue(outputs) {
		return required
	}
	for _, p := range []place.Place{place.HTMLBody, place.AttrDouble, place.AttrSingle} {
		if !slices.Contains(required, p) {
			required = append(required, p)
		}
	}
	return required
}

// placeExamples returns the HTML of each place, with ... where the result goes.
func placeExamples(places []place.Place) []string {
	var examples []string
	for _, p := range places {
		if before, after := p.Template(); before != "" {
			examples = append(examples, before+"..."+strings.TrimSuffix(after, `<p id="after">t</p>`))
		}
	}
	return examples
}

// runBenign returns the outputs of the subject on the normal texts, or the
// reason why the run cannot be compared.
func runBenign(ctx context.Context, cfg Config, depIdx *deps.Idx, subj subject, call string) ([]bench.Output, error) {
	copied := subj.clone()
	result, stop, err := runWithPieces(ctx, cfg, depIdx, &copied, call, attack.Benign())
	switch {
	case err != nil:
		return nil, err
	case stop != nil:
		return nil, errors.New(stop.reason)
	case result.Fatal != "":
		return nil, errors.New("fatal error: " + result.Fatal)
	}
	return result.Outputs, nil
}

// testBenign runs benign inputs on original and fixed code to detect visible changes.
func testBenign(
	ctx context.Context,
	cfg Config,
	depIdx *deps.Idx,
	desc propose.Description,
	original, fixed subject,
	places []place.Place,
) (*Fix, error) {
	fixedOutputs, err := runBenign(ctx, cfg, depIdx, fixed, desc.Call)
	if err != nil {
		return nil, err
	}
	originalOutputs, err := runBenign(ctx, cfg, depIdx, original, desc.Call)
	if err != nil {
		return nil, err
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
		if i < len(originalOutputs) && i < len(fixedOutputs) {
			origVal, fixVal := originalOutputs[i].Value, fixedOutputs[i].Value
			if origVal != fixVal {
				tried++
				visible := !hasHTMLPlace || html.UnescapeString(origVal) != html.UnescapeString(fixVal)
				if sameValue(origVal, fixVal, desc.Class == "js-escaper") {
					visible = false
				}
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
	}, nil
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

// wrapMethodInClass wraps a method source in a minimal class definition. The
// copy that is run keeps the method non-static when it was non-static, and a
// private or protected method is made public so that the test can call it.
func wrapMethodInClass(className, methodName, methodSource string) string {
	return fmt.Sprintf("class %s {\n%s\n}", className, publicizeMethod(methodSource))
}

// publicizeMethod returns a copy of a method declaration whose visibility is
// public; a static method stays static and the rest of the text is untouched.
func publicizeMethod(source string) string {
	parenIdx := strings.Index(source, "(")
	if parenIdx < 0 {
		return source
	}
	fields := strings.Fields(source[:parenIdx])
	for i, w := range fields {
		if strings.EqualFold(w, "private") || strings.EqualFold(w, "protected") {
			fields[i] = "public"
		}
	}
	return strings.Join(fields, " ") + source[parenIdx:]
}

// isAbstractMethod tells whether a method declaration is abstract or has no
// body, so that no object of it can be made to run it.
func isAbstractMethod(source string) bool {
	parenIdx := strings.Index(source, "(")
	if parenIdx < 0 {
		return true
	}
	for _, w := range strings.Fields(source[:parenIdx]) {
		if strings.EqualFold(w, "abstract") {
			return true
		}
	}
	return !strings.Contains(source, "{")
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
