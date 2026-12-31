/*
 * @file fake.go
 * @brief In-process fake runner for testing.
 * @author Santiago Caicedo
 */

package bench

import (
	"context"
	"fmt"
)

// Fake runs jobs by calling a Go function for each input.
// It is intended for tests of other packages.
type Fake struct {
	// Func is called with each input string and should return the result string.
	// If it panics, the panic value is used as the error message.
	Func func(string) string
}

// Run executes the job using the provided function.
func (f *Fake) Run(ctx context.Context, job Job) (Result, error) {
	if f.Func == nil {
		return Result{}, nil
	}
	var result Result
	result.Outputs = make([]Output, len(job.Inputs))
	for i, input := range job.Inputs {
		func() {
			defer func() {
				if r := recover(); r != nil {
					result.Outputs[i] = Output{Err: fmtPanic(r)}
				}
			}()
			result.Outputs[i] = Output{Value: f.Func(input)}
		}()
	}
	return result, nil
}

func fmtPanic(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case error:
		return x.Error()
	default:
		return fmt.Sprintf("%v", v)
	}
}
