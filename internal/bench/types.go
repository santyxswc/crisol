/*
 * @file types.go
 * @brief Core types for the bench package.
 * @author Santiago Caicedo
 */

package bench

import "context"

// Job describes a single benchmark run.
type Job struct {
	// Prelude is PHP code without the opening tag, run first: the code of
	// the project that the function under test needs. Nothing in it is made up.
	Prelude string
	// Source is the PHP source of the function under test, without the opening tag.
	Source string
	// Call is a PHP expression that uses $x, for example clean_input($x).
	Call string
	// Inputs are the strings to pass to the call.
	Inputs []string
}

// Output represents the result of one call.
type Output struct {
	// Value is the base64-decoded result string when the call returned.
	Value string
	// Err is the message of the exception or error; empty when the call returned.
	Err string
}

// Result aggregates the outputs of a job.
type Result struct {
	// Outputs contains one entry per input, in order.
	Outputs []Output
	// Fatal is set when the run did not finish: the script died, or its
	// output stops short.
	Fatal string
}

// Runner executes a job and returns a result.
type Runner interface {
	Run(ctx context.Context, job Job) (Result, error)
}
