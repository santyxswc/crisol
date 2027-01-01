/*
 * @file render.go
 * @brief Renders the comparison report as Spanish Markdown and as JSON.
 * @author Santiago Caicedo
 */

package compare

import (
	"encoding/json"
	"fmt"
	"strings"
)

// JSON renders the report as indented JSON with a trailing newline.
func JSON(r Report) ([]byte, error) {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("compare: encode report: %w", err)
	}
	return append(data, '\n'), nil
}

// Markdown renders the report as a Spanish Markdown document.
func Markdown(r Report) []byte {
	var b strings.Builder
	fmt.Fprintln(&b, "# Comparación del modelo con la ejecución")
	fmt.Fprintln(&b)
	if r.Model != "" {
		fmt.Fprintf(&b, "Modelo: `%s`. ", r.Model)
	}
	fmt.Fprintf(&b, "El modelo respondió por %d %s.\n", r.Functions, pluralFuncion(r.Functions))
	fmt.Fprintln(&b)
	if r.Functions == 0 {
		fmt.Fprintln(&b, "No hay funciones para comparar.")
		return []byte(b.String())
	}
	fmt.Fprintln(&b, "| Lugar | Acuerdo seguro | Acuerdo roto | Falso seguro | Falsa alarma |")
	fmt.Fprintln(&b, "|---|---|---|---|---|")
	for _, place := range Places {
		c := r.Places[place]
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d |\n", place, c.AgreeSafe, c.AgreeBroken, c.FalseSafe, c.FalseAlarm)
	}
	fmt.Fprintf(&b, "| Los tres lugares básicos | %d | %d | %d | %d |\n", r.Basic.AgreeSafe, r.Basic.AgreeBroken, r.Basic.FalseSafe, r.Basic.FalseAlarm)
	fmt.Fprintf(&b, "| Total | %d | %d | %d | %d |\n", r.Total.AgreeSafe, r.Total.AgreeBroken, r.Total.FalseSafe, r.Total.FalseAlarm)
	fmt.Fprintln(&b)
	fsStr := "funciones tienen al menos un falso seguro"
	if r.FalseSafeFunctions == 1 {
		fsStr = "función tiene al menos un falso seguro"
	}
	fmt.Fprintf(&b, "%d %s.\n", r.FalseSafeFunctions, fsStr)
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "## Falsos seguros")
	fmt.Fprintln(&b)
	if len(r.FalseSafes) == 0 {
		fmt.Fprintln(&b, "Ninguno: nunca el modelo dijo seguro donde un ataque rompió.")
	} else {
		fmt.Fprintln(&b, "| Función | Lugar | Ataque | Salida |")
		fmt.Fprintln(&b, "|---|---|---|---|")
		for _, fs := range r.FalseSafes {
			fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", fs.Function, fs.Place, codeSpan(fs.Attack), codeSpan(fs.Output))
		}
	}
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "Nota sobre las falsas alarmas: «resiste» solo significa que ningún ataque de la batería rompió el lugar. Una falsa alarma puede ser que el modelo tenga razón y la batería no tenga el ataque que rompe la función.")
	if len(r.Errors) > 0 {
		fmt.Fprintln(&b)
		fmt.Fprintf(&b, "El modelo no dio una respuesta válida para %s: %s.\n", pluralEstas(len(r.Errors)), strings.Join(quotedList(r.Errors), ", "))
	}
	return []byte(b.String())
}

// pluralFuncion says "función" or "funciones".
func pluralFuncion(n int) string {
	if n == 1 {
		return "función"
	}
	return "funciones"
}

// pluralEstas says "esta función" or "estas funciones".
func pluralEstas(n int) string {
	if n == 1 {
		return "esta función"
	}
	return "estas funciones"
}

// quotedList quotes each name for the report text.
func quotedList(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "`" + n + "`"
	}
	return out
}

// maxAttack is how many characters of an attack or an output are shown.
const maxAttack = 80

// codeSpan renders s as a Markdown code span, shortened to maxAttack
// characters, with the table pipe and the backticks handled.
func codeSpan(s string) string {
	runes := []rune(s)
	if len(runes) > maxAttack {
		s = string(runes[:maxAttack]) + "…"
	}
	s = strings.NewReplacer("|", "\\|", "\n", "␊", "\r", "␍").Replace(s)
	if strings.Contains(s, "`") {
		return "`` " + s + " ``"
	}
	return "`" + s + "`"
}
