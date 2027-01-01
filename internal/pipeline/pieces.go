/*
 * @file pieces.go
 * @brief Tells which errors of a run mean that the test lacks a piece, and
 *        adds the pieces that the project has.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/deps"
)

// maxAdded limits how many project functions and methods are added to run
// one candidate.
const maxAdded = 25

// missingKind says what a run lacked.
type missingKind int

const (
	// missingNothing marks an error of the function itself.
	missingNothing missingKind = iota
	// missingFunction is a call to a function that the test does not have.
	missingFunction
	// missingMethod is a call to a method that a class of the test lacks.
	missingMethod
	// missingClass is the use of a class that the test does not have.
	missingClass
	// missingClassConstant is a class constant that the test does not have.
	missingClassConstant
	// missingStaticProperty is a static property that the test does not have.
	missingStaticProperty
	// missingValue is a variable, key, property or constant that was read
	// and is not there, as the script of the bench reports it.
	missingValue
)

var (
	// undefinedFunction matches the message of PHP for a missing function.
	undefinedFunction = regexp.MustCompile(`Call to undefined function ([^\s(]+)\(\)`)
	// undefinedMethod matches the message of PHP for a missing method.
	undefinedMethod = regexp.MustCompile(`Call to undefined method ([^\s(:]+)::([^\s(]+)\(\)`)
	// classNotFound matches the message of PHP for a missing class.
	classNotFound = regexp.MustCompile(`(?:Class|Interface|Trait|Enum) ["'][^"']+["'] not found`)
	// undefinedClassConstant matches the two ways PHP names a missing class
	// constant.
	undefinedClassConstant = regexp.MustCompile(`Undefined class constant|Undefined constant [^\s"':]+::`)
	// undeclaredProperty matches the message of PHP for a static property.
	undeclaredProperty = regexp.MustCompile(`Access to undeclared static property`)
)

// missingPiece is what one error says that the test lacks.
type missingPiece struct {
	kind missingKind
	// class is the class of a missing method.
	class string
	// name is the name of a missing function or method.
	name string
	// message is the message of PHP.
	message string
}

// classifyError reads the error text of an output, or of a run that died.
// Such an error says nothing about the function: in the real program the
// piece is there. Every other error is the function's own.
func classifyError(text string) missingPiece {
	piece := missingPiece{message: strings.TrimSpace(strings.TrimPrefix(text, bench.MissingPrefix))}
	if m := undefinedFunction.FindStringSubmatch(text); m != nil {
		piece.kind, piece.name = missingFunction, m[1]
	} else if m := undefinedMethod.FindStringSubmatch(text); m != nil {
		piece.kind, piece.class, piece.name = missingMethod, m[1], m[2]
	} else if classNotFound.MatchString(text) {
		piece.kind = missingClass
	} else if undefinedClassConstant.MatchString(text) {
		piece.kind = missingClassConstant
	} else if undeclaredProperty.MatchString(text) {
		piece.kind = missingStaticProperty
	} else if strings.HasPrefix(text, bench.MissingPrefix) {
		piece.kind = missingValue
	}
	return piece
}

// undefinedConstantMsg is the message of PHP for a constant that does not
// exist. The one of a class constant has no quotes and does not match.
var undefinedConstantMsg = regexp.MustCompile(`^Undefined constant "(.+)"$`)

// undefinedConstantName takes the name of a bare constant out of the message
// of PHP for one that is not defined.
func undefinedConstantName(message string) (string, bool) {
	m := undefinedConstantMsg.FindStringSubmatch(message)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// firstMissing returns the first missing piece that the outputs of a run, or
// the way it died, speak of.
func firstMissing(result bench.Result) missingPiece {
	for _, o := range result.Outputs {
		if piece := classifyError(o.Err); piece.kind != missingNothing {
			return piece
		}
	}
	return classifyError(result.Fatal)
}

// halt says why a candidate ends without a verdict.
type halt struct {
	status string
	code   string
	reason string
	state  []StateRead
}

// apply writes the reason of the halt into the outcome.
func (h *halt) apply(o *Outcome) {
	o.Status, o.ReasonCode, o.Reason, o.State = h.status, h.code, h.reason, h.state
}

// notRun returns the halt of a candidate that could not be run.
func notRun(code, reason string) *halt {
	return &halt{status: "not-run", code: code, reason: reason}
}

// runFailed returns the halt of a run that ended before any input was tried.
func runFailed(err error) *halt {
	if strings.Contains(err.Error(), "Cannot redeclare") {
		return notRun("builtin-name", "PHP already has a function with this name, so the one of the project cannot be loaded")
	}
	return notRun("errors", fmt.Sprintf("bench run error: %v", err))
}

// clone returns a copy of the subject that pieces can be added to without
// changing the original.
func (s subject) clone() subject {
	s.added = slices.Clone(s.added)
	s.methods = slices.Clone(s.methods)
	return s
}

// add loads from the project the piece that a run lacked. Only a function,
// or a static method of the class under test, that the project declares
// exactly once can be loaded; anything else ends the candidate.
func (s *subject) add(piece missingPiece, idx *deps.Idx) *halt {
	var name, source string
	switch piece.kind {
	case missingFunction:
		name = piece.name
		if decls := idx.Find(name); len(decls) == 1 {
			source = decls[0].Source
		}
	case missingMethod:
		class := piece.class[strings.LastIndex(piece.class, `\`)+1:]
		if s.wrapped && strings.EqualFold(class, s.class) {
			name = s.class + "::" + piece.name
			if s.object {
				// Both static and non-static methods of the class may be
				// added. The index keeps only the static flag, so the copy
				// of a private or protected method is made public.
				decls := idx.FindMethods(s.class, piece.name)
				if len(decls) == 1 {
					source = decorateMethod(decls[0])
				}
			} else if decl, err := idx.FindStaticMethod(s.class, piece.name); err == nil {
				source = decl.Source
			}
		}
	case missingValue:
		// A constant of the project that PHP does not find is given its
		// literal value, when the project gives it one everywhere.
		if name, ok := undefinedConstantName(piece.message); ok {
			if konst, ok := idx.Constant(name); ok {
				if !slices.Contains(s.added, "const "+name) && len(s.added) < maxAdded {
					s.added = append(s.added, "const "+name)
					if s.prelude != "" {
						s.prelude += "\n"
					}
					s.prelude += konst.Code
					return nil
				}
			}
		}
		return notRun("needs-state", piece.message)
	default:
		return notRun("needs-class", piece.message)
	}
	// A piece that was added and is still missing will not appear by being
	// added again.
	again := slices.ContainsFunc(s.added, func(a string) bool { return strings.EqualFold(a, name) })
	if source == "" || again {
		return notRun("undefined-function", piece.message)
	}
	if len(s.added) >= maxAdded {
		return notRun("undefined-function",
			fmt.Sprintf("the function needs more than %d other functions/methods of the project: %s", maxAdded, piece.message))
	}
	if reads := stateReads(source, name); len(reads) > 0 {
		return needsState(reads)
	}
	s.added = append(s.added, name)
	if piece.kind == missingMethod {
		s.methods = append(s.methods, source)
		s.code = insertMethod(s.code, source)
		return nil
	}
	if s.prelude != "" {
		s.prelude += "\n"
	}
	s.prelude += source
	return nil
}

// objectCall translates the call of the description for a non-static method:
// a leading "Short::method(" becomes "(new Short)->method(".
func objectCall(call, class string) string {
	re := regexp.MustCompile(`((?:[A-Za-z_]\w*\\)*)` + regexp.QuoteMeta(class) + `::`)
	loc := re.FindStringSubmatchIndex(call)
	if loc == nil {
		return call
	}
	return call[:loc[0]] + "(new " + class + ")->" + call[loc[1]:]
}

// decorateMethod returns the source of a method declaration with a visibility
// that the test can call and its real static flag; the index does not keep the
// original visibility, so the copy of the method is made public.
func decorateMethod(decl deps.MethodDecl) string {
	modifier := "public"
	if decl.Static {
		modifier += " static"
	}
	return modifier + " " + decl.Source
}

// runWithPieces runs the call of the subject on the inputs. While an output
// says that a piece is missing and the project has it, the piece is added to
// the subject and the run repeated, so that the result returned lacks
// nothing: a missing piece is never one of the errors that are tolerated.
func runWithPieces(
	ctx context.Context,
	cfg Config,
	idx *deps.Idx,
	subj *subject,
	call string,
	inputs []string,
) (bench.Result, *halt, error) {
	if subj.object {
		call = objectCall(call, subj.class)
	}
	for {
		result, err := cfg.Runner.Run(ctx, bench.Job{
			Prelude: subj.prelude,
			Source:  subj.code,
			Call:    call,
			Inputs:  inputs,
		})
		if err != nil {
			return bench.Result{}, nil, err
		}
		piece := firstMissing(result)
		if piece.kind == missingNothing {
			return result, nil, nil
		}
		if stop := subj.add(piece, idx); stop != nil {
			return bench.Result{}, stop, nil
		}
	}
}
