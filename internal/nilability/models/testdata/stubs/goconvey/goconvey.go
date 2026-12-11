// Package convey stubs the signatures of
// github.com/smartystreets/goconvey/convey at v1.8.1 that the goconvey
// model names. The Should* variables hold plain functions, as the real
// package re-exports them from github.com/smarty/assertions.
package convey

type Assertion func(actual any, expected ...any) string

func shouldBeNil(actual any, expected ...any) string { return "" }

var (
	ShouldBeNil = shouldBeNil
	ShouldNotBeNil = shouldBeNil
	ShouldBeTrue = shouldBeNil
	ShouldBeFalse = shouldBeNil
)

func So(actual any, assert Assertion, expected ...any) {}
