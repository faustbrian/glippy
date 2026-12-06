package dep

import (
	"errors"

	"github.com/faustbrian/go-retry/v3/outcome"
)

// Fetch is classified, but callers in other packages cannot see that
// without analysis facts, which policy rules do not use.
func Fetch() (string, error) {
	return "", outcome.Classify(errors.New("down"), outcome.Unknown)
}

// Raw returns an unclassified error.
func Raw() error {
	return errors.New("raw") // want `resilience/classified-adapter-error: Raw returns an error without an outcome class`
}
