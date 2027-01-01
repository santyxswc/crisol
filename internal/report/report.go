/*
 * @file report.go
 * @brief Generates a Spanish Markdown report for the pipeline results.
 * @author Santiago Caicedo
 */

package report

import (
	"bytes"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/santyxswc/crisol/internal/pipeline"
)

// ReasonCodeSpanish maps reason codes to Spanish explanations.
var ReasonCodeSpanish = map[string]string{
	"method":             "método abstracto o que no se puede ejecutar solo",
	"object":             "datos en el objeto de un método no se prueban aún",
	"needs-model":        "se necesita un modelo para rellenar los otros argumentos",
	"constant-output":    "el resultado es el mismo para toda entrada, la prueba no dice nada",
	"undefined-function": "función no definida en el proyecto",
	"needs-class":        "necesita una clase, una constante de clase o una propiedad que la prueba no tiene",
	"needs-state":        "lee una variable, una clave, una propiedad o una constante que la prueba no tiene",
	"errors":             "errores durante la ejecución",
	"unknown-place":      "lugar de uso desconocido",
	"not-html":           "solo se prueban contextos HTML por ahora",
	"resists":            "resiste en todos los lugares probados",
	"broken":             "rota en al menos un lugar",
	"insufficient":       "información insuficiente para clasificar",
	"not-a-defence":      "el modelo dice que no es una defensa",
	"not-run":            "no se pudo ejecutar",
	"writes-markup":      "escribe etiquetas o comillas propias alrededor del dato, esta prueba no la puede juzgar",
	"builtin-name":       "tiene el nombre de una función que PHP ya trae",
}

// ClassSpanish maps description classes to Spanish descriptions of what the function was written for.
var ClassSpanish = map[string]string{
	"html-escaper":  "escrita para escapar HTML",
	"js-escaper":    "escrita para escapar JavaScript",
	"sql-escaper":   "escrita para consultas SQL",
	"shell-escaper": "escrita para comandos shell",
	"path-check":    "escrita para nombres de archivo o rutas",
	"url-check":     "escrita para validar URLs",
	"number":        "escrita para números",
	"untold":        "probada sin modelo",
	"none":          "no es una defensa",
	"insufficient":  "información insuficiente",
}

// tested says in a paragraph how the tested defences did against what they were
// written for, or nothing when none was tested.
func tested(s pipeline.Summary) string {
	if s.DefensasProbadas == 0 {
		return ""
	}
	attacks := strconv.Itoa(s.AtaquesPorDefensa)
	if s.AtaquesPorDefensa >= 1000 {
		attacks = fmt.Sprintf("%d.%03d", s.AtaquesPorDefensa/1000, s.AtaquesPorDefensa%1000)
	}
	line := fmt.Sprintf("\n\nSe pusieron a prueba %d defensas con %s ataques cada una: ", s.DefensasProbadas, attacks)
	if s.DefensasProbadas == 1 {
		line = fmt.Sprintf("\n\nSe puso a prueba 1 defensa con %s ataques: ", attacks)
	}
	var parts []string
	for _, part := range []struct {
		n         int
		one, many string
	}{
		{s.Cumplen, "cumple", "cumplen"},
		{s.Parciales, "cumple a medias", "cumplen a medias"},
		{s.Fallan, "no cumple", "no cumplen"},
		{s.MalUsadas, "se usa donde no sirve", "se usan donde no sirven"},
		{s.OtroProposito, "fue escrita para otra cosa", "fueron escritas para otra cosa"},
		{s.Dudosas, "tiene un propósito dudoso", "tienen un propósito dudoso"},
	} {
		if part.n == 1 {
			parts = append(parts, "1 "+part.one)
		} else if part.n > 1 {
			parts = append(parts, fmt.Sprintf("%d %s", part.n, part.many))
		}
	}
	line += strings.Join(parts, ", ") + "."
	if s.Reparadas == 1 {
		line += " 1 tiene un arreglo propuesto que pasó los mismos ataques."
	} else if s.Reparadas > 1 {
		line += fmt.Sprintf(" %d tienen un arreglo propuesto que pasó los mismos ataques.", s.Reparadas)
	}
	if s.Reparadas == 1 && s.SinCambios == 1 {
		line += " El arreglo no cambia lo que se ve de ningún texto normal."
	} else if s.SinCambios == 1 {
		line += " Uno de esos arreglos no cambia lo que se ve de ningún texto normal."
	} else if s.SinCambios > 1 {
		line += fmt.Sprintf(" De esos arreglos, %d no cambian lo que se ve de ningún texto normal.", s.SinCambios)
	}
	return line + "\n\n"
}

// fixResult says whether a fix passed the attacks and how many normal texts it
// changes.
func fixResult(fix *pipeline.Fix) string {
	switch n := fix.VisibleChanges(); {
	case !fix.Accepted:
		return "no"
	case n == 1:
		return "sí, cambia 1 texto normal"
	case n > 1:
		return fmt.Sprintf("sí, cambia %d textos normales", n)
	}
	return "sí"
}

// Markdown generates a one-page Spanish report for the application owner.
func Markdown(res pipeline.Result, project string, when time.Time) []byte {
	var buf bytes.Buffer

	// Title
	buf.WriteString(fmt.Sprintf("# Informe de defensas — %s\n\n", project))
	buf.WriteString(fmt.Sprintf("Generado: %s\n\n", when.Format("2006-01-02 15:04:05")))

	// Counts for summary
	var resistCount, brokenCount, notRunCount int
	var brokenOutcomes, resistOutcomes, notRunOutcomes, untoldOutcomes, notDefenceOutcomes, unplacedOutcomes []pipeline.Outcome
	var stateOutcomes, auditedOutcomes []pipeline.Outcome
	unplacedCount := 0

	// First, separate untold outcomes (ClassUntold) regardless of status
	var nonUntoldOutcomes []pipeline.Outcome
	for _, o := range res.Outcomes {
		if o.Audited {
			// Audited functions get their own section: no alarm goes through
			// them, so nothing is concluded about a page.
			auditedOutcomes = append(auditedOutcomes, o)
			continue
		}
		if o.Description.Class == pipeline.ClassUntold {
			untoldOutcomes = append(untoldOutcomes, o)
			// Still count for summary based on status
			switch o.Status {
			case "resists":
				resistCount++
			case "broken":
				brokenCount++
			case pipeline.StatusUnplaced:
				unplacedCount++
			case "not-a-defence", "insufficient", "not-run", pipeline.StatusWritesMarkup:
				notRunCount++
			}
		} else {
			nonUntoldOutcomes = append(nonUntoldOutcomes, o)
		}
	}

	// Then categorize non-untold outcomes by status
	var doubtful []pipeline.Outcome
	for _, o := range nonUntoldOutcomes {
		switch o.Status {
		case "resists":
			resistCount++
			resistOutcomes = append(resistOutcomes, o)
		case "broken":
			brokenCount++
			brokenOutcomes = append(brokenOutcomes, o)
		case pipeline.StatusUnplaced:
			unplacedCount++
			unplacedOutcomes = append(unplacedOutcomes, o)
		case pipeline.StatusNeedsState:
			stateOutcomes = append(stateOutcomes, o)
		case "not-a-defence":
			notRunCount++
			notDefenceOutcomes = append(notDefenceOutcomes, o)
		case "insufficient", "not-run", pipeline.StatusWritesMarkup:
			notRunCount++
			notRunOutcomes = append(notRunOutcomes, o)
		}
		if pipeline.Purpose(o).Purpose == "unclear" {
			doubtful = append(doubtful, o)
		}
	}

	// Summary in sentences with correct singular/plural
	buf.WriteString("## Resumen\n\n")
	buf.WriteString(fmt.Sprintf("El analizador levantó %d alarmas; tras aplicar las defensas que resisten quedan %d. ", res.Before, res.After))

	buf.WriteString(tested(pipeline.Summarize(res)))

	resistStr := "resisten"
	if resistCount == 1 {
		resistStr = "resiste"
	}
	brokenStr := "están rotas"
	if brokenCount == 1 {
		brokenStr = "está rota"
	}
	buf.WriteString(fmt.Sprintf("En total se revisaron %d funciones del proyecto: %d %s en los lugares donde se usan y %d %s en alguno. ",
		len(res.Outcomes), resistCount, resistStr, brokenCount, brokenStr))
	if len(untoldOutcomes) > 0 {
		buf.WriteString(fmt.Sprintf("Además, %d funciones se probaron sin modelo (no se sabe si son defensas). ", len(untoldOutcomes)))
	}
	if n := unplacedCount; n == 1 {
		buf.WriteString("De 1 función no se pudo determinar dónde se escribe su resultado. ")
	} else if n > 1 {
		buf.WriteString(fmt.Sprintf("De %d funciones no se pudo determinar dónde se escribe su resultado. ", n))
	}
	if n := len(notDefenceOutcomes); n == 1 {
		buf.WriteString("1 función no fue escrita como defensa. ")
	} else if n > 1 {
		buf.WriteString(fmt.Sprintf("%d funciones no fueron escritas como defensa. ", n))
	}
	if n := len(stateOutcomes); n == 1 {
		buf.WriteString("1 función depende del estado del programa y no se ejecutó. ")
	} else if n > 1 {
		buf.WriteString(fmt.Sprintf("%d funciones dependen del estado del programa y no se ejecutaron. ", n))
	}
	if n := len(notRunOutcomes); n == 1 {
		buf.WriteString("1 función no se pudo probar. ")
	} else if n > 1 {
		buf.WriteString(fmt.Sprintf("%d funciones no se pudieron probar. ", n))
	}
	if res.Silenced == 1 {
		buf.WriteString("La alarma que dejó de salir se revisó en su lugar: la función por la que pasa resiste ahí.")
	} else if res.Silenced > 1 {
		buf.WriteString(fmt.Sprintf("Las %d alarmas que dejaron de salir se revisaron una por una: la función por la que pasa cada una resiste en el lugar donde se escribe.", res.Silenced))
	}
	buf.WriteString("\n\n")

	// Qué tan buenas son las defensas
	buf.WriteString(defenceQualitySection(res))

	buf.WriteString(misplacedSection(res))

	buf.WriteString(doubtfulSection(doubtful))

	// Defensas rotas
	if len(brokenOutcomes) > 0 {
		buf.WriteString("## Defensas rotas\n\n")
		buf.WriteString("Estas funciones no logran hacer inofensivas todas las entradas de prueba en al menos un lugar donde se usa su resultado.\n\n")
		for _, o := range brokenOutcomes {
			buf.WriteString(formatBrokenDefence(o))
		}
	}

	buf.WriteString(hardeningSection(res))

	// Defensas que resisten
	if len(resistOutcomes) > 0 {
		buf.WriteString("## Defensas que resisten\n\n")
		buf.WriteString("Estas funciones hacen inofensivas todas las entradas de prueba en todos los lugares conocidos donde se usa su resultado.\n\n")
		// Add column for whether alarms were silenced (Rule)
		buf.WriteString("| Función | Archivo | Líneas | Parámetro | Lugares | Entradas probadas | Alarmas | Silenciadas |\n")
		buf.WriteString("|---------|---------|--------|-----------|---------|-------------------|---------|------------|\n")
		for _, o := range resistOutcomes {
			places := make([]string, 0)
			for _, p := range o.Places {
				if p.Used {
					places = append(places, placeLabel(p.Place))
				}
			}
			paramStr := paramLabel(o.Param)
			silenced := "no"
			if o.Rule {
				silenced = "sí"
			}
			if o.Withdrawn != "" {
				silenced = "retirada"
			}
			classDesc := classSpanish(o.Description.Class)
			buf.WriteString(fmt.Sprintf("| %s (%s) | %s | %d-%d | %s | %s | %d | %d | %s |\n",
				o.Function, classDesc, o.Path, o.StartLine, o.EndLine, paramStr, strings.Join(places, ", "), o.Places[0].Inputs, o.Findings, silenced))
		}
		buf.WriteString("\n")
		for _, o := range resistOutcomes {
			if o.Withdrawn != "" {
				buf.WriteString(fmt.Sprintf("`%s`: regla retirada. Silenciaba, sola o junto con otras, una alarma en %s. Sus alarmas se mantienen.\n\n", o.Function, withdrawnPlace(o.Withdrawn)))
			} else if !o.Rule && o.DeclConflict != "" {
				buf.WriteString(fmt.Sprintf("`%s` %s.\n\n", o.Function, o.DeclConflict))
			} else if !o.Rule && o.ObjectMethod {
				fmt.Fprintf(&buf, "`%s` es un método de objeto: otra clase puede reemplazarlo, así que no se escribe una regla y sus alarmas se mantienen.\n\n", o.Function)
			} else if !o.Rule && o.NoRule != "" {
				buf.WriteString(fmt.Sprintf("`%s` resiste donde se usa hoy, pero no en %s. Una regla la silenciaría en todo el proyecto, así que no se escribe y sus alarmas se mantienen.\n\n", o.Function, placeLabels(o.NoRule)))
			}
		}
	}

	// Audited functions: functions that look like defences although no alarm
	// names them.
	if len(auditedOutcomes) > 0 {
		buf.WriteString("## Defensas que el analizador no revisó\n\n")
		buf.WriteString("Ninguna alarma pasa por estas funciones, así que no se sabe dónde se escribe su resultado: solo se juzga si cumplen lo para lo que fueron escritas. No se concluye nada sobre las páginas y no se escribe ninguna regla por ellas.\n\n")
		var rows strings.Builder
		unjudged := 0
		for _, o := range auditedOutcomes {
			purpose := pipeline.Purpose(o).Purpose
			if purpose == "unclear" {
				continue // it has a section of its own
			}
			if purpose == "" {
				unjudged++
				continue
			}
			fix := "—"
			if o.Fix != nil {
				fix = fixResult(o.Fix)
			}
			fmt.Fprintf(&rows, "| %s | %s:%d-%d | %s | %s | %s |\n",
				o.Function, o.Path, o.StartLine, o.EndLine, classSpanish(o.Description.Class), purposeResultSpanish(purpose), fix)
		}
		if rows.Len() > 0 {
			buf.WriteString("| Función | Archivo | Para qué fue escrita | Resultado | Arreglo comprobado |\n")
			buf.WriteString("|---|---|---|---|---|\n")
			buf.WriteString(rows.String() + "\n")
		}
		if unjudged == 1 {
			buf.WriteString("Otra función que parecía una defensa no lo es o no se pudo juzgar.\n\n")
		} else if unjudged > 1 {
			fmt.Fprintf(&buf, "Otras %d funciones que parecían defensas no lo son o no se pudieron juzgar.\n\n", unjudged)
		}
	}

	// Functions with a use in a place that could not be determined.
	if len(unplacedOutcomes) > 0 {
		buf.WriteString("## Funciones con un uso en lugar no determinado\n\n")
		buf.WriteString("El proyecto escribe el resultado de estas funciones en algún punto donde no se pudo determinar el lugar de la página (por ejemplo, HTML armado dentro de cadenas de PHP o en una plantilla). Resisten en los lugares de uso que sí se conocen, pero ese punto puede ser uno que ninguna prueba cubre, como el comienzo de una dirección o el código de un script, así que no se concluye nada y sus alarmas se mantienen.\n\n")
		buf.WriteString("| Función | Archivo | Parámetro | Alarmas | Resiste en | Se rompería en |\n")
		buf.WriteString("|---------|---------|-----------|---------|------------|----------------|\n")
		for _, o := range unplacedOutcomes {
			var holds, breaks []string
			for _, p := range o.Places {
				if p.Place == "unknown" {
					continue
				}
				if p.Resists {
					holds = append(holds, placeLabel(p.Place))
				} else {
					breaks = append(breaks, placeLabel(p.Place))
				}
			}
			buf.WriteString(fmt.Sprintf("| %s (%s) | %s:%d-%d | %s | %d | %s | %s |\n",
				o.Function, classSpanish(o.Description.Class), o.Path, o.StartLine, o.EndLine, paramLabel(o.Param), o.Findings, joinOrNone(holds), joinOrNone(breaks)))
		}
		buf.WriteString("\n")
	}

	// Funciones que no son defensas (not-a-defence)
	if len(notDefenceOutcomes) > 0 {
		buf.WriteString("## Funciones que no son defensas\n\n")
		buf.WriteString("Un modelo de lenguaje juzgó que estas funciones no fueron escritas para limpiar datos; no se concluye nada sobre ellas y sus alarmas permanecen.\n\n")
		for _, o := range notDefenceOutcomes {
			classDesc := classSpanish(o.Description.Class)
			buf.WriteString(fmt.Sprintf("### %s (%s) (%s:%d-%d)\n\n", o.Function, classDesc, o.Path, o.StartLine, o.EndLine))
			buf.WriteString(fmt.Sprintf("- **Parámetro:** %s\n", paramLabel(o.Param)))
			buf.WriteString(fmt.Sprintf("- **Razón del modelo:** %q\n\n", o.Description.Reason))
		}
	}

	// Funciones probadas sin modelo (ClassUntold)
	if len(untoldOutcomes) > 0 {
		buf.WriteString("## Funciones probadas sin modelo\n\n")
		buf.WriteString("Estas funciones se ejecutaron contra la batería de ataques sin que nada indicara que son defensas; en este modo no se silencia ninguna alarma.\n\n")
		var letThrough, blocked []pipeline.Outcome
		for _, o := range untoldOutcomes {
			allResist := true
			for _, p := range o.Places {
				if !p.Resists && p.Place != "unknown" {
					allResist = false
					break
				}
			}
			if allResist {
				blocked = append(blocked, o)
			} else {
				letThrough = append(letThrough, o)
			}
		}
		if len(letThrough) > 0 {
			buf.WriteString("**Dejan pasar entradas de ataque:**\n\n")
			for _, o := range letThrough {
				classDesc := classSpanish(o.Description.Class)
				buf.WriteString(fmt.Sprintf("- %s (%s) (%s:%d-%d, %s)\n", o.Function, classDesc, o.Path, o.StartLine, o.EndLine, paramLabel(o.Param)))
			}
			buf.WriteString("\n")
		}
		if len(blocked) > 0 {
			buf.WriteString("**Bloquean todas las entradas de prueba:**\n\n")
			for _, o := range blocked {
				classDesc := classSpanish(o.Description.Class)
				buf.WriteString(fmt.Sprintf("- %s (%s) (%s:%d-%d, %s)\n", o.Function, classDesc, o.Path, o.StartLine, o.EndLine, paramLabel(o.Param)))
			}
			buf.WriteString("\n")
		}
		buf.WriteString("En este modo no se silencia ninguna alarma.\n\n")
	}

	// Functions that read values of the program on their own.
	if len(stateOutcomes) > 0 {
		buf.WriteString("## Funciones que dependen del estado del programa\n\n")
		buf.WriteString("Estas funciones leen por su cuenta la configuración del programa o los datos de la petición, así que ejecutarlas solas probaría otra cosa: no se concluye nada y sus alarmas se mantienen.\n\n")
		buf.WriteString("| Función | Archivo | Parámetro | Alarmas | Lee |\n")
		buf.WriteString("|---------|---------|-----------|---------|-----|\n")
		for _, o := range stateOutcomes {
			reads := make([]string, len(o.State))
			for i, r := range o.State {
				reads[i] = "`" + r.What + "`"
				if r.In != "" {
					reads[i] += " (en `" + r.In + "`)"
				}
			}
			buf.WriteString(fmt.Sprintf("| %s | %s:%d-%d | %s | %d | %s |\n",
				o.Function, o.Path, o.StartLine, o.EndLine, paramLabel(o.Param), o.Findings, strings.Join(reads, ", ")))
		}
		buf.WriteString("\n")
	}

	// Lo que no se pudo probar (drop Estado column)
	if len(notRunOutcomes) > 0 {
		buf.WriteString("## Lo que no se pudo probar\n\n")
		buf.WriteString("| Función | Archivo | Líneas | Parámetro | Motivo |\n")
		buf.WriteString("|---------|---------|--------|-----------|--------|\n")
		for _, o := range notRunOutcomes {
			reason := o.Reason
			if reason == "" {
				reason = o.Status
			}
			if o.ReasonCode != "" {
				if spanish, ok := ReasonCodeSpanish[o.ReasonCode]; ok {
					reason = spanish
				} else {
					reason = "no se pudo ejecutar: " + o.ReasonCode
				}
			}
			paramStr := paramLabel(o.Param)
			classDesc := classSpanish(o.Description.Class)
			buf.WriteString(fmt.Sprintf("| %s (%s) | %s | %d-%d | %s | %s |\n",
				o.Function, classDesc, o.Path, o.StartLine, o.EndLine, paramStr, escapePipe(reason)))
		}
		buf.WriteString("\n")
	}

	// Closing note
	buf.WriteString("---\n\n")
	buf.WriteString("> **Nota:** Una defensa que resiste lo hizo frente a estas entradas de prueba en estos lugares; ")
	buf.WriteString("no significa que resista cualquier entrada. Un arreglo propuesto es una sugerencia que una persona debe revisar ")
	buf.WriteString("y aplicar; que pase las pruebas no garantiza que sea correcto para todos los casos reales.")
	if res.FragmentsInBody {
		buf.WriteString(" Se supuso que los archivos que no empiezan la página se incluyen en el texto de la página.")
	}
	buf.WriteString("\n")

	return buf.Bytes()
}

// purposeResultSpanish names in Spanish how a defence fares against what it
// was written for.
func purposeResultSpanish(purpose string) string {
	switch purpose {
	case "holds":
		return "cumple"
	case "partial":
		return "cumple a medias"
	case "fails":
		return "no cumple"
	case "misused":
		return "se usa donde no sirve"
	case "other":
		return "otro propósito"
	}
	return purpose
}

// shortenCell shortens a text to at most 80 characters and marks the cut.
func shortenCell(s string) string {
	runes := []rune(s)
	if len(runes) <= 80 {
		return s
	}
	return string(runes[:80]) + "…"
}

// escapeCell makes a text safe inside a Markdown code span in a table cell:
// it shortens it, escapes the backticks and the pipes, and shows the line
// breaks, which would end the row.
func escapeCell(s string) string {
	return lineBreaks.Replace(escapePipe(escapeBackticks(shortenCell(s))))
}

// lineBreaks shows a line break as a sign.
var lineBreaks = strings.NewReplacer("\r\n", "↵", "\n", "↵", "\r", "↵")

// defenceQualitySection judges each tested defence against what it was
// written for. A function that fails its purpose does not prove that a page
// is vulnerable: that depends on where its result is written. The section is
// left out when there is no tested defence.
func defenceQualitySection(res pipeline.Result) string {
	var rows []string
	for _, o := range res.Outcomes {
		pr := pipeline.Purpose(o)
		if pr.Purpose == "" || pr.Purpose == "unclear" {
			continue
		}
		attack, output := "—", "—"
		if pr.Verdict.BrokenBy != "" || pr.Verdict.Output != "" {
			attack = "`" + escapeCell(pr.Verdict.BrokenBy) + "`"
			output = "`" + escapeCell(pr.Verdict.Output) + "`"
		}
		fix := "no se intentó"
		if o.Fix != nil {
			fix = fixResult(o.Fix)
		}
		rows = append(rows, fmt.Sprintf("| %s (%s) | %s | %s | %s | %s | %s |\n",
			o.Function, paramLabel(o.Param), classSpanish(o.Description.Class),
			purposeResultSpanish(pr.Purpose), attack, output, fix))
	}
	if len(rows) == 0 {
		return ""
	}
	var buf bytes.Buffer
	buf.WriteString("## Qué tan buenas son las defensas\n\n")
	buf.WriteString("| Función | Para qué fue escrita | Resultado | Ataque que la rompe | Lo que devolvió | Arreglo comprobado |\n")
	buf.WriteString("|---|---|---|---|---|---|\n")
	for _, row := range rows {
		buf.WriteString(row)
	}
	buf.WriteString("\n")
	buf.WriteString("Que una función no cumpla su propósito no prueba que una página sea vulnerable: eso depende del lugar donde el proyecto escribe su resultado.\n\n")
	return buf.String()
}

// formatBrokenDefence formats a single broken defence outcome.
func formatBrokenDefence(o pipeline.Outcome) string {
	var buf bytes.Buffer
	classDesc := classSpanish(o.Description.Class)
	buf.WriteString(fmt.Sprintf("### %s (%s) (%s:%d-%d)\n\n", o.Function, classDesc, o.Path, o.StartLine, o.EndLine))
	buf.WriteString(fmt.Sprintf("- **Parámetro:** %s\n", paramLabel(o.Param)))
	buf.WriteString(fmt.Sprintf("- **Alarmas que pasan por ella:** %d\n\n", o.Findings))

	var elsewhere []string
	for _, p := range o.Places {
		if !p.Used && p.Place != "unknown" {
			// A place where the project does not write the result today
			// gets one line at the end, not a block of its own.
			if !p.Resists {
				elsewhere = append(elsewhere, placeLabel(p.Place))
			}
			continue
		}
		if p.Place == "unknown" {
			buf.WriteString("- **Lugar en la página:** desconocido (no se pudo determinar el contexto); sobre ese uso no se concluye nada\n")
			continue
		} else {
			buf.WriteString(fmt.Sprintf("- **Lugar en la página:** %s\n", placeLabel(p.Place)))
		}
		if p.Resists {
			buf.WriteString(fmt.Sprintf("  - **Resultado:** resiste %d entradas\n", p.Inputs))
		} else {
			buf.WriteString(fmt.Sprintf("  - **Resultado:** se rompe: de %d entradas, %d la rompen\n", p.Inputs, p.Broken))
			if p.BrokenBy != "" {
				buf.WriteString(fmt.Sprintf("  - **Entrada que la rompe:** `%s`\n", escapeBackticks(p.BrokenBy)))
				buf.WriteString(fmt.Sprintf("  - **Lo que devuelve:** `%s`\n", escapeBackticks(p.Output)))
			}
		}
	}
	if len(elsewhere) > 0 {
		buf.WriteString(fmt.Sprintf("\nEn lugares donde el proyecto no la usa hoy también se rompería: %s.\n", strings.Join(elsewhere, ", ")))
	}
	buf.WriteString("\n")

	// Added functions
	if len(o.Added) > 0 {
		buf.WriteString("**Funciones añadidas para ejecutar:**\n\n")
		for _, fn := range o.Added {
			buf.WriteString(fmt.Sprintf("- %s\n", fn))
		}
		buf.WriteString("\n")
	}

	if o.Fix != nil && o.Fix.Accepted {
		buf.WriteString(formatFix(o.Fix))
	} else if o.Fix != nil {
		buf.WriteString(fmt.Sprintf("*Se intentó arreglar %d veces y ningún arreglo pasó las pruebas.*\n\n", o.Fix.Round))
	} else if pipeline.WrongUse(o) {
		buf.WriteString("**Qué hacer:** lo que hay que cambiar es el uso y no la función. En cada lugar donde se rompe:\n\n")
		for _, p := range o.Places {
			if p.Used && !p.Resists && p.Place != "unknown" {
				fmt.Fprintf(&buf, "- %s: %s.\n", placeLabel(p.Place), pipeline.Advice(p.Place))
			}
		}
		buf.WriteString("\n")
	} else {
		buf.WriteString("*No se intentó arreglo (ejecute con -repair para proponer uno).*\n\n")
	}

	return buf.String()
}

// formatFix writes a fix that passed the tests and what it changes for the
// normal texts.
func formatFix(fix *pipeline.Fix) string {
	var buf strings.Builder
	buf.WriteString("**Arreglo propuesto:**\n\n")
	buf.WriteString("```php\n")
	buf.WriteString(strings.TrimSpace(fix.Source))
	buf.WriteString("\n```\n\n")
	buf.WriteString(fmt.Sprintf("*Aceptado en ronda %d.*\n\n", fix.Round))

	// Count visible and invisible changes
	visibleChanges := make([]pipeline.Change, 0)
	invisibleCount := 0
	for _, ch := range fix.Changes {
		if ch.Visible {
			visibleChanges = append(visibleChanges, ch)
		} else {
			invisibleCount++
		}
	}

	if len(visibleChanges) > 0 {
		buf.WriteString("**Entradas legítimas cuyo resultado se ve diferente con el arreglo:**\n\n")
		maxShow := 15
		for i, ch := range visibleChanges {
			if i >= maxShow {
				break
			}
			buf.WriteString(fmt.Sprintf("- Se veía `%s`, se verá `%s`\n",
				escapeBackticks(html.UnescapeString(ch.Before)),
				escapeBackticks(html.UnescapeString(ch.After))))
		}
		if len(visibleChanges) > maxShow {
			buf.WriteString(fmt.Sprintf("\n... y %d más.\n", len(visibleChanges)-maxShow))
		}
		buf.WriteString("\n")
	}

	if invisibleCount > 0 {
		buf.WriteString(fmt.Sprintf("%d entradas legítimas se escriben distinto pero se ven igual.\n\n", invisibleCount))
	}

	if len(visibleChanges) == 0 && invisibleCount == 0 {
		buf.WriteString("Ninguna de las entradas legítimas probadas cambia su resultado con el arreglo.\n\n")
	}
	return buf.String()
}

// hardeningSection lists the fixes of the functions that do not break where
// they are used, or whose use could not be placed, but that do not hold all
// that they were written for.
func hardeningSection(res pipeline.Result) string {
	var b strings.Builder
	for _, o := range res.Outcomes {
		if o.Status == "broken" || o.Fix == nil || !o.Fix.Accepted {
			continue
		}
		fmt.Fprintf(&b, "### %s (%s) (%s:%d-%d)\n\n", o.Function, classSpanish(o.Description.Class), o.Path, o.StartLine, o.EndLine)
		if v := pipeline.Purpose(o).Verdict; v.BrokenBy != "" {
			fmt.Fprintf(&b, "Se rompe en este lugar: %s. Con `%s` devuelve `%s`.\n\n", placeLabel(v.Place), escapeBackticks(v.BrokenBy), escapeBackticks(v.Output))
		}
		b.WriteString(formatFix(o.Fix))
	}
	if b.Len() == 0 {
		return ""
	}
	return "## Arreglos para reforzar otras defensas\n\n" +
		"No está comprobado que estas funciones se rompan donde el proyecto las usa hoy, pero no cumplen del todo aquello para lo que fueron escritas. " +
		"Cada arreglo pasó los mismos ataques que la función original.\n\n" + b.String()
}

// paramLabel returns a human-readable Spanish label for a parameter index.
func paramLabel(param int) string {
	switch param {
	case -1:
		return "receptor"
	case 0:
		return "primer parámetro"
	case 1:
		return "segundo parámetro"
	case 2:
		return "tercer parámetro"
	case 3:
		return "cuarto parámetro"
	default:
		return fmt.Sprintf("parámetro %d", param+1)
	}
}

// placeLabel returns a human-readable Spanish label for a place.
func placeLabel(p string) string {
	switch p {
	case "html-body":
		return "cuerpo HTML"
	case "attr-double":
		return "atributo con comillas dobles"
	case "attr-single":
		return "atributo con comillas simples"
	case "attr-unquoted":
		return "atributo sin comillas"
	case "script-double":
		return "cadena JS con comillas dobles en <script>"
	case "script-single":
		return "cadena JS con comillas simples en <script>"
	case "script-value":
		return "valor completo en <script>"
	case "handler-double":
		return "manejador de eventos con comillas dobles"
	case "handler-single":
		return "manejador de eventos con comillas simples"
	case "unknown":
		return "desconocido"
	default:
		return p
	}
}

// escapeBackticks replaces backticks in a string for safe Markdown code spans,
// and writes the bytes that are not valid UTF-8 as \xff, so that the report is a
// text that any program opens.
func escapeBackticks(s string) string {
	s = strings.ReplaceAll(s, "`", "\\`")
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		if r == utf8.RuneError && size == 1 {
			fmt.Fprintf(&b, `\x%02x`, s[0])
		} else {
			b.WriteString(s[:size])
		}
		s = s[size:]
	}
	return b.String()
}

// escapePipe replaces pipes in a string for safe Markdown table cells.
func escapePipe(s string) string {
	return strings.ReplaceAll(s, "|", "\\|")
}

// classSpanish returns the Spanish description for a class.
func classSpanish(class string) string {
	if spanish, ok := ClassSpanish[class]; ok {
		return spanish
	}
	return class
}

// placeLabels turns a list of place codes separated by commas into their
// Spanish names.
func placeLabels(codes string) string {
	parts := strings.Split(codes, ",")
	for i, part := range parts {
		parts[i] = placeLabel(strings.TrimSpace(part))
	}
	return strings.Join(parts, ", ")
}

// withdrawnPlace names the place where a rule that was withdrawn silenced an
// alarm, and why it must not silence it there.
func withdrawnPlace(code string) string {
	if code == "unknown" {
		return "un lugar que no se pudo determinar, donde no se concluye nada"
	}
	return placeLabel(code) + ", donde la función no resiste"
}

// joinOrNone joins the names of a table cell, which says so when there are
// none.
func joinOrNone(names []string) string {
	if len(names) == 0 {
		return "ninguno de los probados"
	}
	return strings.Join(names, ", ")
}

// misplacedSection lists the points that trust a defence in a place where the
// test broke it.
func misplacedSection(res pipeline.Result) string {
	rows := pipeline.MisplacedRows(res)
	if len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Defensas usadas donde no sirven\n\n")
	b.WriteString("Estos puntos del proyecto escriben lo que devuelve una función en un lugar donde la prueba la rompió. Un analizador que confía en la función no avisa de ellos. No se sabe si un visitante controla el dato que llega ahí: son puntos para revisar, no fallas demostradas.\n\n")
	b.WriteString("| Dónde | Función | Lugar | Ataque que pasa | Lo que se escribe | Qué hacer |\n|---|---|---|---|---|---|\n")
	for _, r := range rows {
		lines := make([]string, len(r.Lines))
		for i, n := range r.Lines {
			lines[i] = strconv.Itoa(n)
		}
		fmt.Fprintf(&b, "| %s:%s | %s | %s | %s | %s | %s |\n", r.Path, strings.Join(lines, ", "), r.Function,
			placeLabel(r.Place), "`"+escapeCell(r.BrokenBy)+"`", "`"+escapeCell(r.Output)+"`", pipeline.Advice(r.Place))
	}
	b.WriteString("\n")
	return b.String()
}

// doubtfulSection lists the functions that one reading of the model calls a
// defence and the other does not, or nothing when there is none.
func doubtfulSection(outcomes []pipeline.Outcome) string {
	if len(outcomes) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Funciones de propósito dudoso\n\n")
	b.WriteString("El modelo dijo primero que eran defensas y, al preguntarle de otra forma, no lo confirmó. No se cuentan como defensas ni como rotas: una persona debe decidir.\n\n")
	b.WriteString("| Función | Archivo | Segunda lectura |\n|---|---|---|\n")
	for _, o := range outcomes {
		doubt := o.Doubt
		if doubt == "the second question had no answer" {
			doubt = "no hubo respuesta a la segunda pregunta"
		}
		fmt.Fprintf(&b, "| %s | %s:%d-%d | %s |\n", o.Function, o.Path, o.StartLine, o.EndLine, strings.ReplaceAll(strings.Join(strings.Fields(doubt), " "), "|", "\\|"))
	}
	b.WriteString("\n")
	return b.String()
}
