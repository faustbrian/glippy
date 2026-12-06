package adapter

import "errors"

func testOnly() error { return errors.New("tests are not analyzed") }
