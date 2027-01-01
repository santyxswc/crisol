/*
 * @file settle.go
 * @brief Writes the rules, scans again and withdraws the rules that silenced
 *        an alarm in a place where their function is not known to resist.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/santyxswc/crisol/internal/engine"
	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/place"
)

// settle writes the rules of the outcomes that earned one and scans the
// project again. A rule silences its function wherever the project calls it,
// also inside another function, where the analyzer did not list it, and also
// in a place where the function does not resist. So every alarm that the rules
// silenced is located, and the rules that silenced one where they must not are
// withdrawn; see culprits.
//
// When it returns, every alarm that is silent stays silent with only the rules
// whose function resists in the place of that alarm, and no alarm in a place
// that could not be determined is silent. Each round withdraws at least one
// rule and the check starts again with the rest, so the loop ends.
//
// It returns the number of alarms left and the number silenced.
func settle(ctx context.Context, cfg Config, all []facts.Fact, rulesDir string, outcomes []Outcome, first []engine.Candidate) (after, silenced int, err error) {
	before := xssFindings(first)
	checkDir := rulesDir + "-check"
	defer os.RemoveAll(checkDir)
	for {
		live := ruled(all, outcomes)
		report, err := scanWith(ctx, cfg, rulesDir, live)
		if err != nil {
			return 0, 0, err
		}
		gone := silencedBy(before, report)
		byPlace := make(map[place.Place][]engine.Finding)
		for _, f := range gone {
			p := placeOf(cfg, f, live)
			byPlace[p] = append(byPlace[p], f)
		}
		places := make([]place.Place, 0, len(byPlace))
		for p := range byPlace {
			places = append(places, p)
		}
		slices.Sort(places)

		withdrawn := false
		for _, p := range places {
			guilty, err := culprits(ctx, cfg, checkDir, live, p, byPlace[p])
			if err != nil {
				return 0, 0, err
			}
			for i := range outcomes {
				if len(ruled(guilty, outcomes[i:i+1])) > 0 {
					outcomes[i].Rule = false
					outcomes[i].Withdrawn = string(p)
					withdrawn = true
				}
			}
			if withdrawn {
				break
			}
		}
		if !withdrawn {
			return report.Findings, len(gone), nil
		}
	}
}

// culprits returns the facts whose rules silenced an alarm of place p, where
// their function does not resist. The silent alarms of p are given. The ones
// that are silent with only the rules that hold in p are well silenced. For
// the others, each remaining rule is added to those on its own: it is a
// culprit when one of the alarms goes silent with it.
//
// An alarm whose data arrives by several routes may need several of the
// remaining rules at once. When no rule silences any alarm on its own, all the
// remaining ones are returned, guilty or not: which of them work together is
// not looked for, and keeping a guilty one would hide an alarm.
func culprits(ctx context.Context, cfg Config, dir string, live []facts.Fact, p place.Place, silent []engine.Finding) ([]facts.Fact, error) {
	var hold, rest []facts.Fact
	for _, f := range live {
		if resistsIn(f.Places, p) {
			hold = append(hold, f)
		} else {
			rest = append(rest, f)
		}
	}
	if len(rest) == 0 {
		return nil, nil
	}
	unsound := silent
	if len(hold) > 0 {
		report, err := scanWith(ctx, cfg, dir, hold)
		if err != nil {
			return nil, err
		}
		unsound = nil
		left := xssFindings(report.Candidates)
		for _, f := range silent {
			if _, back := left[f.Fingerprint]; back {
				unsound = append(unsound, f)
			}
		}
	}
	if len(unsound) == 0 {
		return nil, nil
	}
	var guilty []facts.Fact
	for _, f := range rest {
		report, err := scanWith(ctx, cfg, dir, append(slices.Clone(hold), f))
		if err != nil {
			return nil, err
		}
		left := xssFindings(report.Candidates)
		if slices.ContainsFunc(unsound, func(a engine.Finding) bool {
			_, back := left[a.Fingerprint]
			return !back
		}) {
			guilty = append(guilty, f)
		}
	}
	if len(guilty) == 0 {
		return rest, nil
	}
	return guilty, nil
}

// scanWith writes the rules of the facts into dir and scans the project
// with them.
func scanWith(ctx context.Context, cfg Config, dir string, with []facts.Fact) (engine.Report, error) {
	if err := writeRules(dir, with); err != nil {
		return engine.Report{}, fmt.Errorf("writing rules: %w", err)
	}
	report, err := cfg.Scanner.Scan(ctx, cfg.Root, []string{dir})
	if err != nil {
		return engine.Report{}, fmt.Errorf("scan with rules: %w", err)
	}
	return report, nil
}

// silencedBy returns the findings of before that the report no longer
// lists, in the order of their fingerprints.
func silencedBy(before map[string]engine.Finding, report engine.Report) []engine.Finding {
	left := xssFindings(report.Candidates)
	var gone []engine.Finding
	for fingerprint, f := range before {
		if _, ok := left[fingerprint]; !ok {
			gone = append(gone, f)
		}
	}
	slices.SortFunc(gone, func(a, b engine.Finding) int {
		return strings.Compare(a.Fingerprint, b.Fingerprint)
	})
	return gone
}

// xssFindings returns the XSS findings that the candidates list, by
// fingerprint.
func xssFindings(cands []engine.Candidate) map[string]engine.Finding {
	out := make(map[string]engine.Finding)
	for _, c := range cands {
		for _, f := range c.Findings {
			if strings.Contains(strings.ToLower(f.RuleID), "xss") {
				out[f.Fingerprint] = f
			}
		}
	}
	return out
}

// ruled returns the facts of the outcomes that have a rule.
func ruled(all []facts.Fact, outcomes []Outcome) []facts.Fact {
	var out []facts.Fact
	for _, f := range all {
		for _, o := range outcomes {
			if o.Rule && o.Function == f.Function && o.Path == f.Path && o.StartLine == f.StartLine && o.Param == f.Param {
				out = append(out, f)
				break
			}
		}
	}
	return out
}

// placeOf returns the place where the finding writes what one of the functions
// of the facts returned, or place.Unknown when the file cannot be read, the
// place is not determined or something else is written.
func placeOf(cfg Config, f engine.Finding, live []facts.Fact) place.Place {
	opts := place.Options{FragmentsInBody: cfg.FragmentsInBody}
	for _, fact := range live {
		opts.Functions = append(opts.Functions, fact.Function)
	}
	path := f.Path
	if !filepath.IsAbs(path) {
		path = filepath.Join(cfg.Root, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return place.Unknown
	}
	return place.DetectWith(data, f.Line, f.Column, opts)
}

// resistsIn reports whether the verdicts say that the function resists in
// place p. No function resists in a place that could not be determined: it may
// be one that no test covers.
func resistsIn(verdicts []facts.PlaceVerdict, p place.Place) bool {
	if p == place.Unknown {
		return false
	}
	for _, v := range verdicts {
		if v.Place == string(p) {
			return v.Resists
		}
	}
	return false
}
