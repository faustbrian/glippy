// Package assert stubs the signatures of gotest.tools/assert at v2.2.0+incompatible that the gotest.tools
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
