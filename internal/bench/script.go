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

const (
	// maxResult is the longest result, in bytes, that the script reports.
	maxResult = 1 << 20
	// inputSeconds is the time limit of the call for one input.
	inputSeconds = 10
	// MissingPrefix starts the error of an input whose call read something
	// that the program of the test does not have. The message of PHP follows.
	MissingPrefix = "missing: "
	// fatalUnfinished is the Fatal of a run whose output ends without the
	// line that says that it finished, or the line that says why it did not.
	fatalUnfinished = "the run ended without finishing"
)

// Script returns the complete PHP program for a job.
// The script reads inputs from a base64-encoded JSON literal embedded in the script.
// For each input it starts output buffering, evaluates the call inside try/catch (\Throwable),
// and prints one line "<index>\t<base64 of the result cast to string>\t<base64 of the error message>".
// Anything the function echoes is discarded.
// A result that is an array or an object without __toString is reported as the error "non-string result",
// and one longer than 1 MiB as the error "result too long". Each call has a time limit of 10 seconds.
// Warnings and notices do not reach standard output. The ones that say that the code read something that
// is not there (a variable, a key, a property, a constant, a class) become the error of that input, which
// starts with MissingPrefix: the program of the project may have it, and then the function would behave
// in another way there.
// A shutdown function prints "#fatal <index>\t<base64 of the last error message>"
// when the script ends before all inputs are done.
// The last line of a complete run is "#done <count>".
// The prelude and the source run as global code, exactly as given.
//
// The container that runs the script protects the host from the code under test. It does not protect
// the results from that code: the harness runs in the same PHP process, so code that sets out to forge
// its own results can do it.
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
		"@MAXRESULT@", strconv.Itoa(maxResult),
		"@SECONDS@", strconv.Itoa(inputSeconds),
		"@MISSING@", MissingPrefix,
	).Replace(scriptLoop))
	return b.String()
}

// scriptLoop is the part of the program that comes after the code under
// test. Its state is in one global, so that the names of that code are free.
// It writes straight to standard output: whatever the function prints or
// leaves in a buffer is dropped, also when the function ends the program.
const scriptLoop = `
$GLOBALS['__crisol'] = ['in' => array_map('base64_decode', json_decode(base64_decode('@INPUTS@'), true)), 'i' => 0, 'out' => fopen('php://stdout', 'w'), 'missing' => ''];
set_error_handler(function ($no, $message) {
    if ($GLOBALS['__crisol']['missing'] === '' && preg_match('/(^|: )(Undefined (variable|array key|index|offset|global variable|property|constant)\\b|Use of undefined constant |(Class|Trait|Interface) ["\'][^"\']*["\'] not found)/i', $message)) {
        $GLOBALS['__crisol']['missing'] = '@MISSING@' . $message;
    }
    // An error that the program asks to be fatal stays fatal.
    return $no !== E_USER_ERROR && $no !== E_RECOVERABLE_ERROR;
});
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
    $GLOBALS['__crisol']['missing'] = '';
    set_time_limit(@SECONDS@);
    ob_start();
    try {
        $__crisol_res = @CALL@;
        if (is_array($__crisol_res) || (is_object($__crisol_res) && !method_exists($__crisol_res, '__toString'))) {
            $__crisol_res = '';
            $__crisol_err = 'non-string result';
        } else {
            $__crisol_res = (string) $__crisol_res;
            if (strlen($__crisol_res) > @MAXRESULT@) {
                $__crisol_res = '';
                $__crisol_err = 'result too long';
            }
        }
    } catch (\Throwable $__crisol_e) {
        $__crisol_res = '';
        $__crisol_err = $__crisol_e->getMessage() === '' ? get_class($__crisol_e) : $__crisol_e->getMessage();
        // PHP 8 throws for an undefined constant instead of warning. The
        // ones of a class have "::" and are told apart by their message.
        if ($__crisol_e instanceof \Error && strpos($__crisol_err, 'Undefined constant ') === 0 && strpos($__crisol_err, '::') === false) {
            $__crisol_err = '@MISSING@' . $__crisol_err;
        }
    }
    // What was read and is not there weighs more than what came out of it,
    // also when the function caught its own errors.
    if ($GLOBALS['__crisol']['missing'] !== '') {
        $__crisol_res = '';
        $__crisol_err = $GLOBALS['__crisol']['missing'];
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
	finished := false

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
			finished = true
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

	switch {
	case lastFatalIndex >= 0:
		result.Fatal = fmt.Sprintf("script died at input %d: %s", lastFatalIndex, lastFatalMsg)
	case !finished:
		result.Fatal = fatalUnfinished
	}

	return result, nil
}
