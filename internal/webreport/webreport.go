/*
 * @file webreport.go
 * @brief Renders a self-contained HTML report of the pipeline results for non-programmers.
 * @author Santiago Caicedo
 */

package webreport

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"strconv"
	"strings"
	"time"

	"github.com/santyxswc/crisol/internal/pipeline"
)

//go:embed page.tmpl
var pageTmpl string

// figure is one large number shown at the top of the page.
type figure struct {
	Label string
	Value string
}

// placeChip is a small label for one place verdict in the resisting table.
type placeChip struct {
	Label  string
	Broken bool
}

// fixView is the proposed fix of a broken defence.
type fixView struct {
	Source   string
	Changes  string // sentence about changes in normal texts, empty when nothing is known
	Accepted bool
}

// placeBlock is one place of a broken defence, with the attack that broke it.
type placeBlock struct {
	Label   string
	Broke   bool   // whether this place broke
	Summary string // resists summary or how many inputs broke it
	Attack  string // the attack string that broke it, empty when it resists
	Output  string // what the function gave back for that attack
	Danger  string // plain sentence about what that lets an attacker do
}

// brokenCard is one defence that does not fulfil its purpose, shown as a card.
type brokenCard struct {
	Name         string
	Path         string
	Lines        string
	Label        string // "no cumple", "cumple a medias" or "se usa donde no sirve", empty when the purpose is unknown
	UnknownPlace bool   // whether the place where the result is used is unknown
	Places       []placeBlock
	Verdict      *placeBlock // the purpose verdict that failed, when the status is not broken
	Fix          *fixView    // nil when no accepted fix
	Advice       []string    // what to write where the project uses it, when the use is what is wrong
	Elsewhere    []string    // places where it would also break but the project does not use it
}

// resistRow is one row of the resisting defences table.
type resistRow struct {
	Name   string
	Path   string
	Lines  string
	Chips  []placeChip
	Inputs string
}

// misplacedRow is a file that trusts a defence where it breaks.
type misplacedRow struct {
	Where, Name, Place, Attack, Output, Advice string
}

// misplacedRows turns the points to review into rows of the page.
func misplacedRows(res pipeline.Result) []misplacedRow {
	var rows []misplacedRow
	for _, r := range pipeline.MisplacedRows(res) {
		lines := make([]string, len(r.Lines))
		for i, n := range r.Lines {
			lines[i] = strconv.Itoa(n)
		}
		rows = append(rows, misplacedRow{
			Where: r.Path + ":" + strings.Join(lines, ", "), Name: r.Function, Place: placeLabels[r.Place],
			Attack: r.BrokenBy, Output: r.Output, Advice: pipeline.Advice(r.Place),
		})
	}
	return rows
}

// untestedGroup is a group of functions that could not be tested, by reason.
type untestedGroup struct {
	Reason    string
	Functions []string
}

// pageData is everything the template needs to render the page.
type pageData struct {
	Project     string
	When        string
	Sentence    string
	Figures     []figure
	Broken      []brokenCard
	Resists     []resistRow
	HasResists  bool
	Misplaced   []misplacedRow
	Other       []string
	HasOther    bool
	Untested    []untestedGroup
	HasUntested bool
}

// dangerSentences maps each HTML place to a plain sentence about what a
// breaking output lets an attacker do there.
var dangerSentences = map[string]string{
	"html-body":      "escribir etiquetas HTML en la página, por ejemplo un bloque de código que se ejecuta al abrirla",
	"attr-double":    "cerrar el atributo con comillas dobles y agregar atributos o código que se ejecuta al abrir la página",
	"attr-single":    "cerrar el atributo y agregar código que se ejecuta al abrir la página",
	"attr-unquoted":  "terminar el atributo sin comillas y agregar atributos o código que se ejecuta al abrir la página",
	"script-double":  "cerrar la cadena de JavaScript y ejecutar código propio dentro del script",
	"script-single":  "cerrar la cadena de JavaScript y ejecutar código propio dentro del script",
	"script-value":   "escribir código JavaScript propio en el lugar del valor, sin tener que cerrar ninguna cadena",
	"handler-double": "cerrar el manejador de eventos y ejecutar código propio cuando se usa la página",
	"handler-single": "cerrar el manejador de eventos y ejecutar código propio cuando se usa la página",
}

// placeLabels maps each place code to a Spanish name.
var placeLabels = map[string]string{
	"html-body":      "cuerpo HTML",
	"attr-double":    "atributo con comillas dobles",
	"attr-single":    "atributo con comillas simples",
	"attr-unquoted":  "atributo sin comillas",
	"script-double":  "cadena JS con comillas dobles en script",
	"script-single":  "cadena JS con comillas simples en script",
	"script-value":   "valor completo en script",
	"handler-double": "manejador de eventos con comillas dobles",
	"handler-single": "manejador de eventos con comillas simples",
	"unknown":        "desconocido",
}

// reasonTexts maps reason codes to short plain Spanish reasons.
var reasonTexts = map[string]string{
	"method":             "es un método abstracto o que no se puede ejecutar solo",
	"object":             "los datos van en el objeto de un método, algo que aún no se prueba",
	"needs-model":        "hace falta un modelo para completar sus otros argumentos",
	"constant-output":    "su resultado es el mismo para toda entrada, así que la prueba no dice nada",
	"undefined-function": "la función no está definida en el proyecto",
	"needs-class":        "necesita una clase, una constante o una propiedad que la prueba no tiene",
	"needs-state":        "lee por su cuenta la configuración o los datos de la petición, así que probarla sola mediría otra cosa",
	"errors":             "se produjeron errores al ejecutarla",
	"unknown-place":      "no se pudo determinar en qué lugar de la página se escribe su resultado",
	"not-html":           "solo se prueban contextos HTML por ahora",
	"not-a-defence":      "un modelo de lenguaje juzgó que no fue escrita para limpiar datos",
	"insufficient":       "no hubo información suficiente para clasificarla",
	"not-run":            "no se pudo ejecutar",
	"writes-markup":      "escribe etiquetas o comillas propias alrededor del dato, así que esta prueba no la puede juzgar",
	"builtin-name":       "tiene el nombre de una función que PHP ya trae, así que no se puede cargar",
}

// HTML renders a self-contained Spanish HTML report of the pipeline results.
// Every value from the project, the attacks or the model is escaped by
// html/template; the function never disables that escaping.
func HTML(res pipeline.Result, project string, when time.Time) ([]byte, error) {
	data := buildPage(res, project, when)
	tmpl, err := template.New("page").Parse(pageTmpl)
	if err != nil {
		return nil, fmt.Errorf("parsing report template: %w", err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("rendering report: %w", err)
	}
	return buf.Bytes(), nil
}

// buildPage computes all the numbers, cards and rows shown in the report.
func buildPage(res pipeline.Result, project string, when time.Time) pageData {
	var brokenCards []brokenCard
	var resistRows []resistRow
	var other []string
	groups := map[string][]string{}
	var groupOrder []string

	for _, o := range res.Outcomes {
		pr := pipeline.Purpose(o)
		switch {
		case pr.Purpose == "unclear":
			reason := "no está claro que se escribieran como defensa: el modelo respondió distinto al preguntarle dos veces, y una persona debe decidir"
			if _, ok := groups[reason]; !ok {
				groupOrder = append(groupOrder, reason)
			}
			groups[reason] = append(groups[reason], o.Function+" ("+o.Path+")")
		case pr.Purpose == "other":
			other = append(other, o.Function+" ("+o.Path+")")
		case pr.Purpose == "fails" || pr.Purpose == "partial" || o.Status == "broken" ||
			(o.Status == pipeline.StatusUnplaced && pr.Purpose != "holds"):
			brokenCards = append(brokenCards, buildBrokenCard(o, pr))
		case pr.Purpose == "holds":
			resistRows = append(resistRows, buildResistRow(o))
		default:
			reason := untestedReason(o)
			key := reason
			if _, ok := groups[key]; !ok {
				groupOrder = append(groupOrder, key)
			}
			groups[key] = append(groups[key], o.Function+" ("+o.Path+")")
		}
	}

	var untested []untestedGroup
	for _, key := range groupOrder {
		untested = append(untested, untestedGroup{Reason: key, Functions: groups[key]})
	}

	// The sentence and the large figures come from the pipeline summary.
	sum := pipeline.Summarize(res)
	data := pageData{
		Project:     project,
		When:        when.Format("2006-01-02 15:04"),
		Sentence:    summarySentence(sum),
		Figures:     figures(sum),
		Broken:      brokenCards,
		Resists:     resistRows,
		HasResists:  len(resistRows) > 0,
		Misplaced:   misplacedRows(res),
		Other:       other,
		HasOther:    len(other) > 0,
		Untested:    untested,
		HasUntested: len(untested) > 0,
	}
	return data
}

// summarySentence writes the one-sentence outcome from the pipeline summary,
// with correct singular and plural and without the parts that are 0.
func summarySentence(s pipeline.Summary) string {
	if s.DefensasProbadas == 0 {
		return "No se puso a prueba ninguna defensa del proyecto, así que este informe no dice nada sobre ellas."
	}
	var b strings.Builder
	if s.DefensasProbadas == 1 {
		b.WriteString("Se puso a prueba 1 defensa propia del proyecto: ")
	} else {
		fmt.Fprintf(&b, "Se pusieron a prueba %d defensas propias del proyecto: ", s.DefensasProbadas)
	}
	parts := []string{countPhrase(s.Cumplen, "cumple", "cumplen")}
	if s.Parciales > 0 {
		parts = append(parts, countPhrase(s.Parciales, "cumple a medias", "cumplen a medias"))
	}
	if s.Fallan > 0 {
		parts = append(parts, countPhrase(s.Fallan, "no cumple", "no cumplen"))
	}
	if s.MalUsadas > 0 {
		parts = append(parts, countPhrase(s.MalUsadas, "se usa donde no sirve", "se usan donde no sirven"))
	}
	b.WriteString(joinAnd(parts))
	if s.Reparadas == 1 {
		b.WriteString(". 1 tiene un arreglo que pasó los mismos ataques.")
	} else if s.Reparadas > 1 {
		fmt.Fprintf(&b, ". %d tienen un arreglo que pasó los mismos ataques.", s.Reparadas)
	} else {
		b.WriteString(".")
	}
	return b.String()
}

// countPhrase writes "1 cumple" or "N cumplen" with the right singular or plural.
func countPhrase(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// joinAnd joins the parts with commas and a final "y".
func joinAnd(parts []string) string {
	if len(parts) == 1 {
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " y " + parts[len(parts)-1]
}

// figures builds the large figures shown at the top of the page from the pipeline summary.
func figures(s pipeline.Summary) []figure {
	return []figure{
		{Label: "defensas probadas", Value: formatInt(s.DefensasProbadas)},
		{Label: "cumplen", Value: formatInt(s.Cumplen)},
		{Label: "cumplen a medias", Value: formatInt(s.Parciales)},
		{Label: "no cumplen", Value: formatInt(s.Fallan)},
		{Label: "usadas donde no sirven", Value: formatInt(s.MalUsadas)},
		{Label: "con arreglo comprobado", Value: formatInt(s.Reparadas)},
		{Label: "ataques por defensa", Value: formatInt(s.AtaquesPorDefensa)},
	}
}

// formatInt renders a number with dots as thousand separators, in Spanish style.
func formatInt(n int) string {
	if n == 0 {
		return "0"
	}
	digits := strconv.Itoa(n)
	var parts []string
	for len(digits) > 3 {
		parts = append([]string{digits[len(digits)-3:]}, parts...)
		digits = digits[:len(digits)-3]
	}
	parts = append([]string{digits}, parts...)
	return strings.Join(parts, ".")
}

// buildBrokenCard turns one outcome into a card for the page. When the status
// is broken it shows the broken used places as before; otherwise it shows the
// purpose verdict that failed, and when the place of use is unknown it says so.
func buildBrokenCard(o pipeline.Outcome, pr pipeline.PurposeResult) brokenCard {
	card := brokenCard{
		Name:  o.Function,
		Path:  o.Path,
		Lines: fmt.Sprintf("%d–%d", o.StartLine, o.EndLine),
	}
	switch pr.Purpose {
	case "fails":
		card.Label = "no cumple"
	case "partial":
		card.Label = "cumple a medias"
	case "misused", "holds":
		card.Label = "se usa donde no sirve"
	}
	if o.Status == pipeline.StatusUnplaced {
		card.UnknownPlace = true
	} else if o.Status == "broken" {
		fillBrokenPlaces(&card, o)
	} else {
		// The function resists where the project uses it but fails what it
		// was written for: show the purpose verdict that broke.
		v := pr.Verdict
		card.Verdict = &placeBlock{
			Label:   placeLabels[v.Place],
			Broke:   true,
			Summary: fmt.Sprintf("de %s entradas, %s la rompen", formatInt(v.Inputs), formatInt(v.Broken)),
			Attack:  v.BrokenBy,
			Output:  v.Output,
			Danger:  dangerSentence(v.Place),
		}
	}
	if pipeline.WrongUse(o) {
		for _, p := range o.Places {
			if p.Used && !p.Resists && p.Place != "unknown" {
				card.Advice = append(card.Advice, placeLabels[p.Place]+": "+pipeline.Advice(p.Place))
			}
		}
	}
	if o.Fix != nil && o.Fix.Accepted {
		card.Fix = &fixView{
			Source:   strings.TrimSpace(o.Fix.Source),
			Accepted: true,
			Changes:  fixChangesSentence(o.Fix),
		}
	}
	return card
}

// fillBrokenPlaces fills the card with one block per used place of a broken outcome.
func fillBrokenPlaces(card *brokenCard, o pipeline.Outcome) {
	var elsewhere []string
	for _, p := range o.Places {
		if p.Place == "unknown" {
			continue
		}
		if !p.Used {
			if !p.Resists {
				elsewhere = append(elsewhere, placeLabels[p.Place])
			}
			continue
		}
		block := placeBlock{Label: placeLabels[p.Place]}
		if p.Resists {
			block.Broke = false
			block.Summary = fmt.Sprintf("resiste las %d entradas de prueba", p.Inputs)
		} else {
			block.Broke = true
			block.Summary = fmt.Sprintf("de %s entradas, %s la rompen", formatInt(p.Inputs), formatInt(p.Broken))
			block.Attack = p.BrokenBy
			block.Output = p.Output
			block.Danger = dangerSentence(p.Place)
		}
		card.Places = append(card.Places, block)
	}
	card.Elsewhere = elsewhere
}

// dangerSentence returns the plain sentence for one place, saying so when the
// place is not one of the known ones.
func dangerSentence(place string) string {
	if s, ok := dangerSentences[place]; ok {
		return "Con esta salida, el texto podría " + s + "."
	}
	return "Con esta salida, el texto podría romper ese lugar de la página."
}

// fixChangesSentence describes what the fix does to normal texts, from the
// data of the fix; it invents nothing when there is no data.
func fixChangesSentence(f *pipeline.Fix) string {
	if f == nil {
		return ""
	}
	visible, invisible := 0, 0
	for _, ch := range f.Changes {
		if ch.Visible {
			visible++
		} else {
			invisible++
		}
	}
	var parts []string
	if visible == 1 {
		parts = append(parts, "1 texto normal se vería distinto con el arreglo")
	} else if visible > 1 {
		parts = append(parts, fmt.Sprintf("%d textos normales se verían distintos con el arreglo", visible))
	}
	if invisible == 1 {
		parts = append(parts, "1 texto normal se escribiría distinto pero se vería igual")
	} else if invisible > 1 {
		parts = append(parts, fmt.Sprintf("%d textos normales se escribirían distinto pero se verían igual", invisible))
	}
	if len(parts) == 0 {
		return "Ninguno de los textos normales probados cambia con el arreglo."
	}
	return strings.ToUpper(parts[0][:1]) + parts[0][1:] + combineParts(parts[1:]) + "."
}

// combineParts joins the remaining parts with commas and a final "y".
func combineParts(rest []string) string {
	if len(rest) == 0 {
		return ""
	}
	return ", y " + strings.Join(rest, ", ")
}

// buildResistRow turns one resisting outcome into a table row.
func buildResistRow(o pipeline.Outcome) resistRow {
	row := resistRow{
		Name:  o.Function,
		Path:  o.Path,
		Lines: fmt.Sprintf("%d–%d", o.StartLine, o.EndLine),
	}
	inputs := 0
	for _, p := range o.Places {
		if p.Place == "unknown" {
			continue
		}
		if p.Inputs > inputs {
			inputs = p.Inputs
		}
		if !p.Used {
			continue
		}
		row.Chips = append(row.Chips, placeChip{
			Label:  placeLabels[p.Place],
			Broken: !p.Resists,
		})
	}
	row.Inputs = formatInt(inputs)
	return row
}

// untestedReason returns the plain Spanish reason why an outcome was not
// tested or not concluded, preferring the machine-readable reason code.
func untestedReason(o pipeline.Outcome) string {
	if text, ok := reasonTexts[o.ReasonCode]; ok {
		return text
	}
	if text, ok := reasonTexts[o.Status]; ok {
		return text
	}
	if o.Reason != "" {
		return o.Reason
	}
	return "no se pudo probar"
}
