/*
 * @file waits_test.go
 * @brief Makes the tests of this package wait no time between attempts.
 * @author Santiago Caicedo
 */

package llm

import "time"

// init leaves one new attempt and no wait, so that a test of a failing
// endpoint ends at once.
func init() {
	defaultWaits = []time.Duration{0}
}
