// N1: errors.Join is from-params over its arguments, so it is nil when every
// argument is, and a nil check refines it. NilAway assumes it never returns
// nil. The test resolver gives join that summary, as the standard library
// model does for errors.Join.
package p

var c bool

type failure struct{}

func (*failure) Error() string { return "failure" }

func join(errs ...error) error { return nil }

func reportedJoinOfNils() string {
	err := join(nil, nil)
	return err.Error()
}

func silentCheckedJoin() string {
	var first error
	if c {
		first = &failure{}
	}
	err := join(first, nil)
	if err == nil {
		return ""
	}
	return err.Error()
}

func reportedUncheckedJoin() string {
	var first error
	if c {
		first = &failure{}
	}
	err := join(first, nil)
	return err.Error()
}
