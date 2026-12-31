/*
 * @file script.go
 * @brief Generates and parses the PHP benchmark script.
 * @author Santiago Caicedo
 */

package bench

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Script returns the complete PHP program for a job.
// The script reads inputs from a base64-encoded JSON literal embedded in the script.
// For each input it starts output buffering, evaluates the call inside try/catch (\Throwable),
// and prints one line "<index>\t<base64 of the result cast to string>\t<base64 of the error message>".
// Anything the function echoes is discarded.
// A result that is an array or an object without __toString is reported as the error "non-string result".
// Warnings and notices do not reach standard output.
// A shutdown function prints "#fatal <index>\t<base64 of the last error message>"
// when the script ends before all inputs are done.
// The last line of a complete run is "#done <count>".
// The prelude and the source run inside namespace CrisolBench;-free global code, exactly as given.
func Script(job Job) string {
	// Each input goes in base64: an attack string need not be valid UTF-8,
	// and JSON would replace the bytes that are not.
	encoded := make([]string, len(job.Inputs))
	for i, in := range job.Inputs {
		encoded[i] = base64.StdEncoding.EncodeToString([]byte(in))
	}
	inputs, _ := json.Marshal(encoded) // a list of strings always encodes
	var b strings.Builder
	b.WriteString("<?php\nerror_reporting(0);\nini_set('display_errors', '0');\n")
	if job.Prelude != "" {
		b.WriteString(job.Prelude + "\n")
	}
	if job.Source != "" {
		b.WriteString(job.Source + "\n")
	}
	b.WriteString(strings.NewReplacer(
		"@INPUTS@", base64.StdEncoding.EncodeToString(inputs),
		"@CALL@", job.Call,
	).Replace(scriptLoop))
	return b.String()
}

// scriptLoop is the part of the program that comes after the code under
// test. Its state is in one global, so that the names of that code are free.
// It writes straight to standard output: whatever the function prints or
// leaves in a buffer is dropped, also when the function ends the program.
const scriptLoop = `
$GLOBALS['__crisol'] = ['in' => array_map('base64_decode', json_decode(base64_decode('@INPUTS@'), true)), 'i' => 0, 'out' => fopen('php://stdout', 'w')];
register_shutdown_function(function () {
    $c = $GLOBALS['__crisol'];
    while (ob_get_level() > 0) { ob_end_clean(); }
    if ($c['i'] < count($c['in'])) {
        $e = error_get_last();
        fwrite($c['out'], "#fatal " . $c['i'] . "\t" . base64_encode($e ? $e['message'] : 'the function ended the program') . "\n");
    }
});
for (; $GLOBALS['__crisol']['i'] < count($GLOBALS['__crisol']['in']); $GLOBALS['__crisol']['i']++) {
    $x = $GLOBALS['__crisol']['in'][$GLOBALS['__crisol']['i']];
    $__crisol_res = '';
    $__crisol_err = '';
    ob_start();
    try {
        $__crisol_res = @CALL@;
        if (is_array($__crisol_res) || (is_object($__crisol_res) && !method_exists($__crisol_res, '__toString'))) {
            $__crisol_res = '';
            $__crisol_err = 'non-string result';
        } else {
            $__crisol_res = (string) $__crisol_res;
        }
    } catch (\Throwable $__crisol_e) {
        $__crisol_res = '';
        $__crisol_err = $__crisol_e->getMessage() === '' ? get_class($__crisol_e) : $__crisol_e->getMessage();
    }
    while (ob_get_level() > 0) { ob_end_clean(); }
    fwrite($GLOBALS['__crisol']['out'], $GLOBALS['__crisol']['i'] . "\t" . base64_encode($__crisol_res) . "\t" . base64_encode($__crisol_err) . "\n");
}
fwrite($GLOBALS['__crisol']['out'], "#done " . count($GLOBALS['__crisol']['in']) . "\n");
`

// Parse parses the stdout produced by Script.
// inputs is the number of inputs that were expected.
func Parse(stdout []byte, inputs int) (Result, error) {
	var result Result
	result.Outputs = make([]Output, inputs)
	// Initialize all outputs with "not run"
	for i := range result.Outputs {
		result.Outputs[i] = Output{Err: "not run"}
	}

	lines := strings.Split(string(stdout), "\n")
	var lastFatalIndex = -1
	var lastFatalMsg string

	for _, line := range lines {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#fatal ") {
			// #fatal <index>\t<base64 error>
			rest := strings.TrimPrefix(line, "#fatal ")
			parts := strings.SplitN(rest, "\t", 2)
			if len(parts) != 2 {
				continue
			}
			idx, err := strconv.Atoi(parts[0])
			if err != nil {
				continue
			}
			msg, err := base64.StdEncoding.DecodeString(parts[1])
			if err != nil {
				continue
			}
			lastFatalIndex = idx
			lastFatalMsg = string(msg)
			if idx >= 0 && idx < inputs {
				result.Outputs[idx] = Output{Err: string(msg)}
			}
			continue
		}
		if strings.HasPrefix(line, "#done ") {
			// #done <count>
			continue
		}
		// Regular line: <index>\t<base64 result>\t<base64 error>
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		idx, err := strconv.Atoi(parts[0])
		if err != nil {
			continue
		}
		if idx < 0 || idx >= inputs {
			continue
		}
		val, err := base64.StdEncoding.DecodeString(parts[1])
		if err != nil {
			continue
		}
		errMsg, err := base64.StdEncoding.DecodeString(parts[2])
		if err != nil {
			continue
		}
		if string(errMsg) == "" {
			result.Outputs[idx] = Output{Value: string(val)}
		} else {
			result.Outputs[idx] = Output{Err: string(errMsg)}
		}
	}

	if lastFatalIndex >= 0 {
		result.Fatal = fmt.Sprintf("script died at input %d: %s", lastFatalIndex, lastFatalMsg)
	}

	return result, nil
}
