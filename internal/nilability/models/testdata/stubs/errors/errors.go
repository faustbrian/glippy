// Package errors stubs the signatures of github.com/cockroachdb/errors at
// v1.14.0 that the cockroach model names.
package errors

func New(msg string) error { return nil }

func Newf(format string, args ...interface{}) error { return nil }

func Join(errs ...error) error { return nil }

func As(err error, target interface{}) bool { return false }
