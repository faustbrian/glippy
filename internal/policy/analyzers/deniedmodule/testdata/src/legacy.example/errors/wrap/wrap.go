package wrap

import "legacy.example/errors"

func Wrap(err error) error { return errors.New("wrapped") }
