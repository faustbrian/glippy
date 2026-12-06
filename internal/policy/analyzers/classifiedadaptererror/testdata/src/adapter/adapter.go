package adapter

import (
	"context"
	"errors"
	"fmt"
	"time"

	"adapter/dep"

	"github.com/faustbrian/go-retry/v3/outcome"
)

var errShared = errors.New("shared")

type Client struct{}

type caller interface{ Call() error }

type record struct{ message string }

func (record record) Error() string { return record.message }

func Direct() error {
	return errors.New("refused") // want `Direct returns an error without an outcome class`
}

func Classified() error {
	return outcome.Classify(errors.New("refused"), outcome.Rejected)
}

func Limited() error {
	return outcome.RateLimitedAfter(errors.New("slow down"), time.Second)
}

func Nil() error {
	return nil
}

func Wrapped(status int) error {
	err := outcome.Classify(fmt.Errorf("status %d", status), outcome.FromHTTPStatus(status))
	return fmt.Errorf("book %d%%: %w", status, err)
}

func WrappedUnclassified() error {
	return fmt.Errorf("book: %w", errShared) // want `WrappedUnclassified returns an error without an outcome class`
}

func Unwrapped() error {
	err := Classified()
	return fmt.Errorf("book: %v", err) // want `Unwrapped returns an error without an outcome class`
}

func IndexedFormat() error {
	return fmt.Errorf("book: %[1]w", Classified()) // want `IndexedFormat returns an error without an outcome class`
}

func DynamicFormat(format string) error {
	return fmt.Errorf(format, Classified()) // want `DynamicFormat returns an error without an outcome class`
}

func ShortFormat() error {
	return fmt.Errorf("book: %w") // want `ShortFormat returns an error without an outcome class`
}

func Joined() error {
	return errors.Join(Classified(), Limited())
}

func JoinedUnclassified() error {
	return errors.Join(Classified(), errShared) // want `JoinedUnclassified returns an error without an outcome class`
}

func JoinedSpread(errs []error) error {
	return errors.Join(errs...) // want `JoinedSpread returns an error without an outcome class`
}

func JoinedEmpty() error {
	return errors.Join() // want `JoinedEmpty returns an error without an outcome class`
}

func Variable() error {
	err := Classified()
	if err != nil {
		err = fmt.Errorf("retry: %w", err)
	}
	return err
}

func VariableUnclassified() error {
	err := Classified()
	if err != nil {
		err = errShared
	}
	return err // want `VariableUnclassified returns an error without an outcome class`
}

func Declared() error {
	var err error
	var other error = Classified()
	if other != nil {
		return other
	}
	return err
}

func IfInit() error {
	if err := Classified(); err != nil {
		return err
	}
	return nil
}

func Parameter(err error) error {
	return err // want `Parameter returns an error without an outcome class`
}

func Package() error {
	return errShared // want `Package returns an error without an outcome class`
}

func Interface(client caller) error {
	return client.Call() // want `Interface returns an error without an outcome class`
}

func Record() error {
	return record{message: "x"} // want `Record returns an error without an outcome class`
}

func Converted() error {
	return error(Classified())
}

func Imported() error {
	_, err := dep.Fetch()
	return err // want `Imported returns an error without an outcome class`
}

func ImportedUnclassified() error {
	return dep.Raw() // want `ImportedUnclassified returns an error without an outcome class`
}

func Forwarded() (string, error) {
	return dep.Fetch() // want `Forwarded returns an error without an outcome class`
}

func ForwardedUnclassified() (string, error) {
	return rawPair() // want `ForwardedUnclassified returns an error without an outcome class`
}

func ForwardedNotCall() (string, error) {
	return "", nil
}

func Helper() error {
	return classifiedHelper()
}

func HelperUnclassified() error {
	return unclassifiedHelper() // want `HelperUnclassified returns an error without an outcome class`
}

func Recursive(depth int) error {
	return even(depth)
}

func Named() (err error) {
	err = Classified()
	return
}

func NamedUnclassified() (value string, err error) {
	value, err = rawPair()
	return // want `NamedUnclassified returns an error without an outcome class`
}

func NamedPair() (value string, err error) {
	value, err = classifiedPair()
	return
}

func ForwardedLocal() (string, error) {
	return classifiedPair()
}

func Ranged(errs []error) (err error) {
	for _, err = range errs {
	}
	return err // want `Ranged returns an error without an outcome class`
}

func Closure() error {
	run := func() error { return errShared }
	_ = run
	return Classified()
}

func Marked() error {
	//analysis:classified the caller wraps this sentinel itself
	return errShared
}

func MarkedTab() error {
	//analysis:classified	the caller wraps this sentinel itself
	return errShared
}

func NotAMarker() error {
	//analysis:classifiedness is a different directive
	return errShared // want `NotAMarker returns an error without an outcome class`
}

func MarkedEmpty() error {
	/* want `an //analysis:classified marker needs a reason` */ //analysis:classified
	return errShared
}

func markedEmptyHelper() error {
	/* want `an //analysis:classified marker needs a reason` */ //analysis:classified
	return errShared
}

func Addressed() error {
	err := Classified()
	fill(&err)
	return err // want `Addressed returns an error without an outcome class`
}

func AsTarget() error {
	var target error
	if errors.As(Classified(), &target) {
		return target // want `AsTarget returns an error without an outcome class`
	}
	return nil
}

func Switched() error {
	switch failure := Classified().(type) {
	case nil:
		return nil
	case error:
		return failure // want `Switched returns an error without an outcome class`
	}
	return nil
}

type Box[T any] struct{ value T }

func (Box[T]) fetch() error {
	return Classified()
}

func Generic() error {
	return Box[int]{}.fetch()
}

func TypedNil() error {
	return (*record)(nil) // want `TypedNil returns an error without an outcome class`
}

func TypedVariable() error {
	var failure *record
	return failure // want `TypedVariable returns an error without an outcome class`
}

func NewSession(ctx context.Context) (*Client, error) {
	_ = ctx
	return nil, errShared // want `NewSession returns an error without an outcome class`
}

func TwoErrors() (first, second error) {
	first = errShared
	second = errShared
	return // want `TwoErrors returns an error without an outcome class`
}

func fill(target *error) {
	*target = errShared
}

func Trailing() error {
	return errShared // want `Trailing returns an error without an outcome class`
	//analysis:classified a trailing marker does not count
}

func Multiple() (int, error, error) {
	return 0, Classified(), errShared // want `Multiple returns an error without an outcome class`
}

func (Client) Book() error {
	return errShared // want `Book returns an error without an outcome class`
}

func (*Client) Cancel() error {
	return Classified()
}

func (Client) unexported() error {
	return errShared
}

type hidden struct{}

func (hidden) Book() error {
	return errShared
}

func TypeAsserted(value any) error {
	err, ok := value.(error)
	if !ok {
		return nil
	}
	return err // want `TypeAsserted returns an error without an outcome class`
}

func SpreadFormat(arguments []any) error {
	return fmt.Errorf("%w", arguments...) // want `SpreadFormat returns an error without an outcome class`
}

func New() (*Client, error) {
	return nil, errShared
}

func NewClient() (*Client, error) {
	return nil, errShared
}

func Newsletter() error {
	return errShared // want `Newsletter returns an error without an outcome class`
}

func NoError() int {
	return 1
}

func classifiedHelper() error {
	return outcome.Classify(errShared, outcome.Unknown)
}

func unclassifiedHelper() error {
	return errShared
}

func classifiedPair() (string, error) {
	return "", Classified()
}

func rawPair() (string, error) {
	return "", errShared
}

func even(depth int) error {
	if depth == 0 {
		return Classified()
	}
	return odd(depth - 1)
}

func odd(depth int) error {
	return even(depth - 1)
}
