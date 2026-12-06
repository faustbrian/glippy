package outside

import "errors"

// Book is outside the governed packages and is not checked.
func Book() error { return errors.New("not governed") }
