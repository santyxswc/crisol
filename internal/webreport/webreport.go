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

// brokenCard is one broken defence shown as a card.
type brokenCard struct {
	Name      string
	Path      string
	Lines     string
	Places    []placeBlock
	Fix       *fixView // nil when no accepted fix
	Elsewhere []string // places where it would also break but the project does not use it
}

// resistRow is one row of the resisting defences table.
type resistRow struct {
	Name   string
	Path   string
	Lines  string
	Chips  []placeChip
	Inputs string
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
	"handler-double": "manejador de eventos con comillas dobles",
	"handler-single": "manejador de eventos con comillas simples",
	"unknown":        "desconocido",
}

// reasonTexts maps reason codes to short plain Spanish reasons.
var reasonTexts = map[string]string{
	"method":             "es un método que aún no se prueba",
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
	var resistCount, brokenCount, unplacedCount, fixCount int
	var brokenCards []brokenCard
	var resistRows []resistRow
	groups := map[string][]string{}
	var groupOrder []string

	for _, o := range res.Outcomes {
		switch o.Status {
		case "resists":
			resistCount++
			resistRows = append(resistRows, buildResistRow(o))
		case "broken":
			brokenCount++
			if o.Fix != nil && o.Fix.Accepted {
				fixCount++
			}
			brokenCards = append(brokenCards, buildBrokenCard(o))
		default:
			if o.Status == pipeline.StatusUnplaced {
				unplacedCount++
			}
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

	// Only the functions that were really run count as put to the test.
	tested := resistCount + brokenCount + unplacedCount
	data := pageData{
		Project:     project,
		When:        when.Format("2006-01-02 15:04"),
		Sentence:    summarySentence(tested, resistCount, brokenCount, unplacedCount, fixCount),
		Figures:     figures(tested, resistCount, brokenCount, fixCount, res.Outcomes),
		Broken:      brokenCards,
		Resists:     resistRows,
		HasResists:  len(resistRows) > 0,
		HasUntested: len(untested) > 0,
	}
	return data
}

// summarySentence writes the one-sentence outcome with correct singular and plural.
func summarySentence(tested, resistCount, brokenCount, unplacedCount, fixCount int) string {
	if tested == 0 {
		return "No se puso a prueba ninguna defensa del proyecto, así que este informe no dice nada sobre ellas."
	}
	var b strings.Builder
	defs := "defensas"
	if tested == 1 {
		defs = "defensa"
	}
	projectOf := "propias"
	if tested == 1 {
		projectOf = "propia"
	}
	fmt.Fprintf(&b, "Se pusieron a prueba %d %s %s del proyecto: ", tested, defs, projectOf)
	if resistCount == 1 {
		b.WriteString("1 resiste")
	} else {
		fmt.Fprintf(&b, "%d resisten", resistCount)
	}
	if brokenCount == 1 {
		b.WriteString(", 1 se rompe")
	} else {
		fmt.Fprintf(&b, ", %d se rompen", brokenCount)
	}
	if unplacedCount == 1 {
		b.WriteString(", de 1 no se sabe en qué lugar de la página se escribe su resultado")
	} else if unplacedCount > 1 {
		fmt.Fprintf(&b, ", de %d no se sabe en qué lugar de la página se escribe su resultado", unplacedCount)
	}
	if fixCount == 1 {
		b.WriteString(" y 1 tiene un arreglo comprobado que pasó las mismas pruebas de ataque.")
	} else if fixCount > 1 {
		fmt.Fprintf(&b, " y %d tienen un arreglo comprobado que pasó las mismas pruebas de ataque.", fixCount)
	} else {
		b.WriteString(" y ninguna tiene un arreglo comprobado.")
	}
	return b.String()
}

// figures builds the large figures shown at the top of the page.
func figures(tested, resistCount, brokenCount, fixCount int, outcomes []pipeline.Outcome) []figure {
	attacks := maxInputs(outcomes)
	return []figure{
		{Label: "defensas probadas", Value: formatInt(tested)},
		{Label: "resisten", Value: formatInt(resistCount)},
		{Label: "rotas", Value: formatInt(brokenCount)},
		{Label: "con arreglo comprobado", Value: formatInt(fixCount)},
		{Label: "ataques por función", Value: formatInt(attacks)},
	}
}

// maxInputs returns the largest number of inputs run for any verdict.
func maxInputs(outcomes []pipeline.Outcome) int {
	max := 0
	for _, o := range outcomes {
		for _, p := range o.Places {
			if p.Inputs > max {
				max = p.Inputs
			}
		}
	}
	return max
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

// buildBrokenCard turns one broken outcome into a card for the page.
func buildBrokenCard(o pipeline.Outcome) brokenCard {
	card := brokenCard{
		Name:  o.Function,
		Path:  o.Path,
		Lines: fmt.Sprintf("%d–%d", o.StartLine, o.EndLine),
	}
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
	if o.Fix != nil && o.Fix.Accepted {
		card.Fix = &fixView{
			Source:   strings.TrimSpace(o.Fix.Source),
			Accepted: true,
			Changes:  fixChangesSentence(o.Fix),
		}
	}
	return card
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
