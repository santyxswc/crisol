/*
 * @file settle.go
 * @brief Writes the rules, scans again and withdraws the rules that silenced
 *        an alarm in a place where their function does not resist.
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
// project again. A rule silences its function wherever the project calls
// it, also inside another function, where the analyzer did not list it, and
// also in a place where the function does not resist. So every alarm that
// the rules silenced is located, and for each place the project is scanned
// once more with only the rules whose function resists there: an alarm of
// that place that comes back was silenced by a function that does not
// resist in it. Those rules are withdrawn and the whole check is repeated.
// Each round withdraws at least one rule, so the loop ends.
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
			p := placeOf(cfg.Root, f)
			byPlace[p] = append(byPlace[p], f)
		}
		places := make([]place.Place, 0, len(byPlace))
		for p := range byPlace {
			places = append(places, p)
		}
		slices.Sort(places)

		withdrawn := false
		for _, p := range places {
			var hold []facts.Fact
			for _, f := range live {
				if resistsIn(f.Places, p) {
					hold = append(hold, f)
				}
			}
			if len(hold) == len(live) {
				continue
			}
			sound := false
			if len(hold) > 0 {
				check, err := scanWith(ctx, cfg, checkDir, hold)
				if err != nil {
					return 0, 0, err
				}
				left := xssFindings(check.Candidates)
				sound = true
				for _, f := range byPlace[p] {
					if _, back := left[f.Fingerprint]; back {
						sound = false
						break
					}
				}
			}
			if sound {
				continue
			}
			for i := range outcomes {
				if outcomes[i].Rule && !resistsIn(outcomes[i].Places, p) {
					outcomes[i].Rule = false
					outcomes[i].Withdrawn = string(p)
					withdrawn = true
				}
			}
			break
		}
		if !withdrawn {
			return report.Findings, len(gone), nil
		}
	}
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

// placeOf returns the place where the finding writes its data, or
// place.Unknown when the file cannot be read or the place not determined.
func placeOf(root string, f engine.Finding) place.Place {
	path := f.Path
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return place.Unknown
	}
	return place.Detect(data, f.Line, f.Column)
}

// resistsIn reports whether the verdicts say that the function resists in
// place p. In a place that could not be determined the function must
// resist in every place that is known.
func resistsIn(verdicts []facts.PlaceVerdict, p place.Place) bool {
	found := false
	for _, v := range verdicts {
		if v.Place == string(place.Unknown) {
			continue
		}
		if p == place.Unknown {
			found = true
			if !v.Resists {
				return false
			}
		} else if v.Place == string(p) {
			return v.Resists
		}
	}
	return found
}
