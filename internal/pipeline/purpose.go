/*
 * @file purpose.go
 * @brief Judges a tested defence function against what it was written for (HTML or JS escaping).
 * @author Santiago Caicedo
 */

package pipeline

import (
	"slices"

	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/place"
)

// PurposeResult holds the judgement of a function against its declared purpose
// and the place verdict that shows the failure (if any).
type PurposeResult struct {
	Purpose string             // "holds", "fails", "partial", "misused", "other", "unclear", or ""
	Verdict facts.PlaceVerdict // the first broken place of the purpose places, empty when Purpose is "holds" or ""
}

// Purpose judges an outcome against what the function was written for.
// A function is a tested defence when its battery ran (status resists, broken or unplaced)
// and its class is not "", "none", "insufficient" or ClassUntold.
// Returns "" when the function is not a tested defence.
// A missing verdict for one of the purpose places also gives "".
// This is a statement about the function against what it was written for.
// It is NOT a statement that the application is vulnerable: that depends on
// where the project writes the result of the function.
func Purpose(o Outcome) PurposeResult {
	// Check if it's a tested defence
	if o.Status != "resists" && o.Status != "broken" && o.Status != StatusUnplaced {
		return PurposeResult{Purpose: ""}
	}
	if o.Description.Class == "" || o.Description.Class == "none" || o.Description.Class == "insufficient" || o.Description.Class == ClassUntold {
		return PurposeResult{Purpose: ""}
	}

	// What it returned proves that it was not written for HTML or JavaScript,
	// whatever the model says.
	if o.Untouched {
		return PurposeResult{Purpose: "other"}
	}

	// The two readings of the model do not agree that it is a defence. That
	// is a mistake of the project only where it trusts the function.
	if o.Doubt != "" {
		if v, ok := brokenUse(o); ok {
			return PurposeResult{Purpose: "misused", Verdict: v}
		}
		return PurposeResult{Purpose: "unclear"}
	}

	// Helper to get a verdict by place
	getVerdict := func(placeName string) (facts.PlaceVerdict, bool) {
		for _, v := range o.Places {
			if v.Place == placeName {
				return v, true
			}
		}
		return facts.PlaceVerdict{}, false
	}

	// html-escaper: html-body, attr-double, attr-single
	if o.Description.Class == "html-escaper" {
		body, okBody := getVerdict("html-body")
		attrD, okAttrD := getVerdict("attr-double")
		attrS, okAttrS := getVerdict("attr-single")

		if !okBody || !okAttrD || !okAttrS {
			return PurposeResult{Purpose: ""}
		}

		if body.Resists && attrD.Resists && attrS.Resists {
			return PurposeResult{Purpose: "holds"}
		}
		if !body.Resists {
			// One that only escapes quotes does its work in an attribute.
			if attrD.Resists && attrS.Resists {
				return PurposeResult{Purpose: "partial", Verdict: body}
			}
			return PurposeResult{Purpose: "fails", Verdict: body}
		}
		// body resists, at least one attribute broken
		if !attrD.Resists {
			return PurposeResult{Purpose: "partial", Verdict: attrD}
		}
		return PurposeResult{Purpose: "partial", Verdict: attrS}
	}

	// js-escaper that returns the value with its quotes: script-value
	if o.Description.Class == "js-escaper" && o.OwnQuotes {
		v, ok := getVerdict(string(place.ScriptValue))
		switch {
		case !ok:
			return PurposeResult{Purpose: ""}
		case v.Resists:
			return PurposeResult{Purpose: "holds"}
		case runsNoCode(v):
			// No attack runs code. This one only keeps the script element
			// from ending where it should.
			return PurposeResult{Purpose: "partial", Verdict: v}
		}
		return PurposeResult{Purpose: "fails", Verdict: v}
	}

	// js-escaper: script-double, script-single
	if o.Description.Class == "js-escaper" {
		scriptD, okScriptD := getVerdict("script-double")
		scriptS, okScriptS := getVerdict("script-single")

		if !okScriptD || !okScriptS {
			return PurposeResult{Purpose: ""}
		}

		if scriptD.Resists && scriptS.Resists {
			return PurposeResult{Purpose: "holds"}
		}
		if !scriptD.Resists && !scriptS.Resists && !runsNoCode(scriptD) && !runsNoCode(scriptS) {
			return PurposeResult{Purpose: "fails", Verdict: scriptD}
		}
		// One holds and the other is broken, or no attack runs code.
		if !scriptD.Resists && (scriptS.Resists || !runsNoCode(scriptD)) {
			return PurposeResult{Purpose: "partial", Verdict: scriptD}
		}
		return PurposeResult{Purpose: "partial", Verdict: scriptS}
	}

	// Written for something else, but the project trusts it in a place where
	// it breaks.
	if v, ok := brokenUse(o); ok {
		return PurposeResult{Purpose: "misused", Verdict: v}
	}

	// any other class
	return PurposeResult{Purpose: "other"}
}

// WrongUse reports whether a broken function breaks because of where the
// project writes its result, so that what has to change is the use and not the
// function: it does what it was written for, or it returns a text and the
// project writes it where a whole JavaScript value goes. No version of an
// escaper of HTML is right in a script too.
func WrongUse(o Outcome) bool {
	if o.Status != "broken" {
		return false
	}
	return Purpose(o).Purpose == "holds" || !o.OwnQuotes && slices.ContainsFunc(o.Places, func(v facts.PlaceVerdict) bool {
		return v.Used && !v.Resists && v.Place == string(place.ScriptValue)
	})
}

// brokenUse returns the first known place where the project uses the function
// and it breaks.
func brokenUse(o Outcome) (facts.PlaceVerdict, bool) {
	if o.Status == "broken" {
		for _, v := range o.Places {
			if v.Used && !v.Resists {
				return v, true
			}
		}
	}
	return facts.PlaceVerdict{}, false
}

// purposePlaces returns the places that judge the purpose of a class: the
// HTML places for an html-escaper, the strings of a script for a js-escaper,
// or the whole value when it writes its own quotes. It is nil for any other
// class, whose purpose is not judged.
func purposePlaces(class string, ownQuotes bool) []place.Place {
	switch class {
	case "html-escaper":
		return []place.Place{place.HTMLBody, place.AttrDouble, place.AttrSingle}
	case "js-escaper":
		if ownQuotes {
			return []place.Place{place.ScriptValue}
		}
		return []place.Place{place.ScriptDouble, place.ScriptSingle}
	}
	return nil
}

// Summary holds the counts for a pipeline run, labelled in Spanish.
// The counts speak of the defences, not of the application: that a defence
// does not hold its purpose does not prove that a page is vulnerable.
type Summary struct {
	Alarmas            int `json:"alarmas"`
	AlarmasRestantes   int `json:"alarmas_restantes"`
	AlarmasSilenciadas int `json:"alarmas_silenciadas"`
	Funciones          int `json:"funciones"`
	DefensasProbadas   int `json:"defensas_probadas"`
	Cumplen            int `json:"cumplen"`
	Parciales          int `json:"parciales"`
	Fallan             int `json:"fallan"`
	// MalUsadas are functions written for something else, such as a query,
	// that the project uses in a place of the page where they break.
	MalUsadas     int `json:"mal_usadas"`
	OtroProposito int `json:"otro_proposito"`
	Reparadas     int `json:"reparadas"`
	// SinCambios are the repaired ones whose fix leaves every normal text as
	// a reader saw it.
	SinCambios  int `json:"reparadas_sin_cambios"`
	NoDefensas  int `json:"no_defensas"`
	SinEjecutar int `json:"sin_ejecutar"`
	// Dudosas are functions that one reading of the model calls a defence and
	// the other does not. They do not count as tested defences.
	Dudosas int `json:"dudosas"`
	// UsosPorRevisar are the points that write the result of a tested defence
	// in a place where it breaks, whether an alarm names them or not.
	UsosPorRevisar int `json:"usos_por_revisar"`
	// AtaquesPorDefensa is how many attacks each tested defence received.
	AtaquesPorDefensa int `json:"ataques_por_defensa"`
}

// Summarize builds a Summary from a pipeline Result.
// A function tested on two parameters counts as two outcomes.
func Summarize(res Result) Summary {
	var s Summary

	s.Alarmas = res.Before
	s.AlarmasRestantes = res.After
	s.AlarmasSilenciadas = res.Silenced
	s.Funciones = len(res.Outcomes)
	for _, r := range MisplacedRows(res) {
		s.UsosPorRevisar += len(r.Lines)
	}

	for _, o := range res.Outcomes {
		pr := Purpose(o)
		if pr.Purpose == "unclear" {
			s.Dudosas++
		} else if pr.Purpose != "" {
			s.DefensasProbadas++
			if pr.Purpose == "holds" {
				s.Cumplen++
			} else if pr.Purpose == "partial" {
				s.Parciales++
			} else if pr.Purpose == "fails" {
				s.Fallan++
			} else if pr.Purpose == "misused" {
				s.MalUsadas++
			} else if pr.Purpose == "other" {
				s.OtroProposito++
			}
			for _, p := range o.Places {
				s.AtaquesPorDefensa = max(s.AtaquesPorDefensa, p.Inputs)
			}
			if o.Fix != nil && o.Fix.Accepted && pr.Purpose != "other" {
				s.Reparadas++
				if o.Fix.VisibleChanges() == 0 {
					s.SinCambios++
				}
			}
		} else if o.Status == "not-a-defence" {
			s.NoDefensas++
		} else {
			s.SinEjecutar++
		}
	}

	return s
}
