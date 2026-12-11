// Package assert stubs the signatures of gotest.tools/v3/assert at v3.5.2 that the gotest.tools
// model names.
package assert

type TestingT interface {
	FailNow()
	Fail()
	Log(args ...interface{})
}

type BoolOrComparison interface{}

func Assert(t TestingT, comparison BoolOrComparison, msgAndArgs ...interface{}) {}

func Check(t TestingT, comparison BoolOrComparison, msgAndArgs ...interface{}) bool { return true }

func NilError(t TestingT, err error, msgAndArgs ...interface{}) {}

func Error(t TestingT, err error, expected string, msgAndArgs ...interface{}) {}

func ErrorContains(t TestingT, err error, substring string, msgAndArgs ...interface{}) {}
