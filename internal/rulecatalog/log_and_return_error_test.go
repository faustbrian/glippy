package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestLogAndReturnErrorReportsLoggedAndReturnedErrors(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
)

type Logger interface {
	Errorf(format string, args ...any)
}

func load() error { return errors.New("load") }

func plain() error {
	if err := load(); err != nil {
		log.Printf("load: %v", err)
		return err
	}
	return nil
}

func wrapped(ctx context.Context, logger *slog.Logger) (int, error) {
	err := load()
	if err != nil {
		logger.ErrorContext(ctx, "load failed", slog.Any("error", err))
		return 0, fmt.Errorf("load: %w", err)
	}
	return 1, nil
}

func structured(std *log.Logger) error {
	err := load()
	switch {
	case err != nil:
		slog.Error("load failed", "error", err.Error())
		return errors.Join(errors.New("context"), err)
	}
	select {
	default:
		std.Println(err)
		return err
	}
}

func chained(logger *slog.Logger) error {
	if err := load(); err != nil {
		logger.With("error", err).Error("load failed")
		return err
	}
	return nil
}

func custom(logger Logger) error {
	if err := load(); err != nil {
		logger.Errorf("load: %v", err)
		return fmt.Errorf("load: %v", err)
	}
	return nil
}
`
	result := runOnePedanticRule(t, "log-and-return-error", input)
	assertRuleRanges(
		t,
		input,
		result,
		"log-and-return-error",
		"log-and-return-error",
		[]string{
			`log.Printf("load: %v", err)`,
			`logger.ErrorContext(ctx, "load failed", slog.Any("error", err))`,
			`slog.Error("load failed", "error", err.Error())`,
			`std.Println(err)`,
			`logger.With("error", err).Error("load failed")`,
			`logger.Errorf("load: %v", err)`,
		},
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != "error err is logged and then returned" ||
			diagnostic.Help !=
				"handle the error once: either log it and stop, or return it with context and let the caller log it" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("log-and-return-error diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestLogAndReturnErrorIgnoresSingleHandlingAndOtherShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"fmt"
	"log"
)

var errInvalid = errors.New("invalid")

type recorder struct{}

func (recorder) Printf(format string, args ...any) {}

type Logger struct{}

func (Logger) Record(err error) {}

type wrapper struct{ err error }

func load() error { return errors.New("load") }

func logOnly() {
	if err := load(); err != nil {
		log.Printf("load: %v", err)
		return
	}
}

func returnOnly() error {
	if err := load(); err != nil {
		return fmt.Errorf("load: %w", err)
	}
	return nil
}

func translated() error {
	if err := load(); err != nil {
		log.Printf("load: %v", err)
		return errInvalid
	}
	return nil
}

func otherError() error {
	first, second := load(), load()
	if first != nil {
		log.Printf("first: %v", first)
		return second
	}
	return nil
}

func notLogging(local recorder, logger Logger, w wrapper) error {
	if err := load(); err != nil {
		local.Printf("load: %v", err)
		logger.Record(err)
		fmt.Println(err)
		_ = fmt.Sprintf("%v", w.err)
		return err
	}
	return nil
}

func returnFirst() error {
	if err := load(); err != nil {
		if true {
			return err
		}
		log.Printf("load: %v", err)
	}
	return nil
}

func closure() (func() error, error) {
	err := load()
	log.Print(err)
	return func() error { return err }, nil
}

func fatal() error {
	err := load()
	if err != nil {
		log.Fatalf("load: %v", err)
		return err
	}
	return nil
}

func reassigned() (int, error) {
	value := 0
	if err := load(); err != nil {
		log.Printf("primary: %v", err)
		value, err = 1, load()
		return value, err
	}
	return value, nil
}

func addressed(fill func(*error)) error {
	err := load()
	if err != nil {
		log.Print(err)
		fill(&err)
		return err
	}
	return nil
}

type pair struct{ err error }

func fields(a, b pair) error {
	log.Print(a.err)
	return b.err
}

func message() (string, error) {
	err := load()
	if err != nil {
		log.Print(err)
		return err.Error(), nil
	}
	return "", nil
}
`
	result := runOnePedanticRule(t, "log-and-return-error", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("log-and-return-error negative result = %#v", result)
	}
}

func TestLogAndReturnErrorSameListLogsOfErrorsChangedOutOfSight(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"fmt"
	"io"
	"log"
)

var ErrInvalid = errors.New("invalid")

var errLast error

func load() error { return errors.New("load") }

func ignoreClosed(err *error) {
	if errors.Is(*err, io.ErrClosedPipe) {
		*err = nil
	}
}

func reset() { errLast = nil }

func deferredNamed() (err error) {
	defer ignoreClosed(&err)
	err = load()
	log.Print(err)
	return err
}

func deferredLiteral() (err error) {
	defer func() { err = nil }()
	err = load()
	log.Print(err)
	return err
}

func packageLevel() error {
	errLast = load()
	log.Print(errLast)
	reset()
	return errLast
}

func callInReturn() error {
	log.Print(errLast)
	return errors.Join(errLast, load())
}

func doubleHandled() error {
	err := load()
	log.Println(err)
	return err
}

func namedDoubleHandled() (err error) {
	err = load()
	log.Printf("named: %v", err)
	return err
}

func packageAdjacent() error {
	log.Printf("%v", ErrInvalid)
	return ErrInvalid
}

func packageWrapped() error {
	log.Println("wrapped", errLast)
	return fmt.Errorf("wrapped %d: %w", int64(1), errLast)
}

func literalBetween() error {
	log.Printf("literal: %v", errLast)
	later := func() { reset() }
	_ = later
	return errLast
}

func receiveBetween(ch chan int) error {
	log.Print(errLast)
	<-ch
	return errLast
}

func sendBetween(ch chan int) error {
	log.Print(errLast)
	ch <- 1
	return errLast
}

func selectBetween() error {
	log.Print(errLast)
	select {
	default:
	}
	return errLast
}

func rangeChannelBetween(ch chan int) error {
	log.Print(errLast)
	for range ch {
	}
	return errLast
}

func rangeFunctionBetween(seq func(func() bool)) error {
	log.Print(errLast)
	for range seq {
	}
	return errLast
}

func rangeSliceBetween(values []int) error {
	log.Printf("slice: %v", errLast)
	for range values {
	}
	return errLast
}

func negationBetween() error {
	log.Printf("negated: %v", errLast)
	negated := -1
	_ = negated
	return errLast
}

func addressedAdjacent(fill func(*error)) error {
	err := load()
	fill(&err)
	log.Printf("addressed: %v", err)
	return err
}
`
	result := runOnePedanticRule(t, "log-and-return-error", input)
	assertRuleRanges(
		t,
		input,
		result,
		"log-and-return-error",
		"log-and-return-error",
		[]string{
			`log.Println(err)`,
			`log.Printf("named: %v", err)`,
			`log.Printf("%v", ErrInvalid)`,
			`log.Println("wrapped", errLast)`,
			`log.Printf("literal: %v", errLast)`,
			`log.Printf("slice: %v", errLast)`,
			`log.Printf("negated: %v", errLast)`,
			`log.Printf("addressed: %v", err)`,
		},
	)
}

func TestLogAndReturnErrorSkipsReturnsIntoNamedResultsChangedOutOfSight(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"log"
)

func load() error { return errors.New("load") }

func loadCount() (int, error) { return 0, load() }

func ignoreAll(err *error) { *err = nil }

func literalSameList() (err error) {
	defer func() { err = nil }()
	cerr := load()
	log.Print(cerr)
	return cerr
}

func literalBranch() (err error) {
	defer func() { err = nil }()
	cerr := load()
	if cerr != nil {
		log.Print(cerr)
	}
	return cerr
}

func addressSameList() (err error) {
	defer ignoreAll(&err)
	cerr := load()
	log.Print(cerr)
	return cerr
}

func addressBranch() (err error) {
	defer ignoreAll(&err)
	cerr := load()
	if cerr != nil {
		log.Print(cerr)
	}
	return cerr
}

type store struct{}

func (store) methodSameList() (err error) {
	defer func() { err = nil }()
	cerr := load()
	log.Print(cerr)
	return cerr
}

func nestedLiteral() error {
	return func() (err error) {
		defer func() { err = nil }()
		cerr := load()
		log.Print(cerr)
		return cerr
	}()
}

func secondResult() (count int, err error) {
	defer func() { err = nil }()
	count, cerr := loadCount()
	log.Print(cerr)
	return count, cerr
}

func unnamedSameList() error {
	defer func() {}()
	cerr := load()
	log.Printf("unnamed: %v", cerr)
	return cerr
}

func unnamedBranch() error {
	cerr := load()
	if cerr != nil {
		log.Printf("unnamed branch: %v", cerr)
	}
	return cerr
}

func untouchedSameList() (err error) {
	cerr := load()
	log.Printf("untouched: %v", cerr)
	return cerr
}

func untouchedBranch() (err error) {
	cerr := load()
	if cerr != nil {
		log.Printf("untouched branch: %v", cerr)
	}
	return cerr
}

func otherResultCleared() (count int, err error) {
	defer func() { count = 0 }()
	cerr := load()
	log.Printf("other result: %v", cerr)
	return 1, cerr
}

func genericCleared[T any]() (err error) {
	defer func() { err = nil }()
	cerr := load()
	log.Printf("generic cleared: %v", cerr)
	return cerr
}

func genericUntouched[T any]() (err error) {
	cerr := load()
	log.Printf("generic untouched: %v", cerr)
	return cerr
}

func outerClearedInnerReturn() (err error) {
	defer func() { err = nil }()
	inner := func() error {
		cerr := load()
		log.Printf("inner: %v", cerr)
		return cerr
	}
	return inner()
}
`
	result := runOnePedanticRule(t, "log-and-return-error", input)
	assertRuleRanges(
		t,
		input,
		result,
		"log-and-return-error",
		"log-and-return-error",
		[]string{
			`log.Printf("unnamed: %v", cerr)`,
			`log.Printf("unnamed branch: %v", cerr)`,
			`log.Printf("untouched: %v", cerr)`,
			`log.Printf("untouched branch: %v", cerr)`,
			`log.Printf("other result: %v", cerr)`,
			`log.Printf("generic untouched: %v", cerr)`,
			`log.Printf("inner: %v", cerr)`,
		},
	)
}

func TestLogAndReturnErrorReportsBranchLogsBeforeALaterReturn(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"fmt"
	"log"
	"log/slog"
)

func load() error { return errors.New("load") }

func work() {}

func ifBody() error {
	err := load()
	if err != nil {
		log.Printf("if: %v", err)
	}
	return err
}

func elseBranch(ok bool) error {
	err := load()
	if ok {
		work()
	} else {
		log.Printf("else: %v", err)
	}
	return fmt.Errorf("wrap: %w", err)
}

func elseIf(ok bool) error {
	err := load()
	if ok {
		work()
	} else if err != nil {
		log.Printf("else if: %v", err)
	}
	return err
}

func twoDeep(ok bool) (int, error) {
	err := load()
	count := 0
	if ok {
		if err != nil {
			slog.Error("two deep", "error", err)
			count++
		}
		work()
	}
	work()
	return count, err
}

func switchCase(kind int) error {
	err := load()
	switch kind {
	case 1:
		log.Print("switch ", err)
	default:
		work()
	}
	return err
}

func typeSwitch(value any) error {
	err := load()
	switch value.(type) {
	case string:
		log.Print("type switch ", err)
	}
	return err
}

func selectClause(done chan struct{}) error {
	err := load()
	select {
	case <-done:
		log.Print("select ", err)
	default:
	}
	return err
}

func breaksSwitch(kind int) error {
	err := load()
	switch kind {
	case 1:
		log.Print("break switch ", err)
		break
	}
	return err
}

func breaksSelect(done chan struct{}, stop bool) error {
	err := load()
	select {
	case <-done:
		log.Print("break select ", err)
		if stop {
			break
		}
		work()
	}
	return err
}

func breaksTypeSwitchFromIf(value any, stop bool) error {
	err := load()
	switch value.(type) {
	case string:
		if stop {
			log.Print("break type switch ", err)
			break
		}
		work()
	}
	return err
}

func breaksInnerSwitchBetween(kind int, value any) error {
	err := load()
	if err != nil {
		log.Print("break between ", err)
	}
	switch kind {
	case 1:
		break
	}
	switch value.(type) {
	case string:
		break
	}
	return err
}

func breaksInnerSelectBetween(done chan struct{}) error {
	err := load()
	if err != nil {
		log.Print("break select between ", err)
	}
	select {
	case <-done:
		break
	default:
	}
	return err
}

func breaksSwitchInLoopBody(items []int) error {
	err := load()
	for range items {
		switch {
		case err != nil:
			log.Print("break in loop ", err)
			break
		}
		return err
	}
	return nil
}

func bareBlock() error {
	err := load()
	{
		log.Print("block ", err)
	}
	return err
}

func literalBetween(run func(func() error)) error {
	err := load()
	if err != nil {
		log.Print("literal between ", err)
	}
	run(func() error { return nil })
	return err
}

func otherArmReturns() error {
	err := load()
	if err != nil {
		log.Print("other arm ", err)
	} else {
		return nil
	}
	return err
}
`
	result := runOnePedanticRule(t, "log-and-return-error", input)
	assertRuleRanges(
		t,
		input,
		result,
		"log-and-return-error",
		"log-and-return-error",
		[]string{
			`log.Printf("if: %v", err)`,
			`log.Printf("else: %v", err)`,
			`log.Printf("else if: %v", err)`,
			`slog.Error("two deep", "error", err)`,
			`log.Print("switch ", err)`,
			`log.Print("type switch ", err)`,
			`log.Print("select ", err)`,
			`log.Print("break switch ", err)`,
			`log.Print("break select ", err)`,
			`log.Print("break type switch ", err)`,
			`log.Print("break between ", err)`,
			`log.Print("break select between ", err)`,
			`log.Print("break in loop ", err)`,
			`log.Print("block ", err)`,
			`log.Print("literal between ", err)`,
			`log.Print("other arm ", err)`,
		},
	)
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != "error err is logged and then returned" {
			t.Fatalf("log-and-return-error diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestLogAndReturnErrorIgnoresBranchLogsWithAnotherPath(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
)

func load() error { return errors.New("load") }

func work() {}

func ignoreClosed(errp *error) {
	if errors.Is(*errp, net.ErrClosed) {
		*errp = nil
	}
}

func serve(conn net.Conn) (err error) {
	defer ignoreClosed(&err)
	_, err = io.Copy(io.Discard, conn)
	if err != nil {
		log.Printf("copy: %v", err)
	}
	return err
}

func serveKind(kind int, conn net.Conn) (err error) {
	defer ignoreClosed(&err)
	_, err = io.Copy(io.Discard, conn)
	switch kind {
	case 1:
		log.Print(err)
		break
	}
	return err
}

var lastErr error

func reset() { lastErr = nil }

func step() error {
	if lastErr != nil {
		log.Print(lastErr)
	}
	reset()
	return lastErr
}

func shadowedInArm() error {
	err := load()
	if err != nil {
		err := fmt.Errorf("inner: %w", err)
		log.Print(err)
	}
	return err
}

func initScoped() error {
	err := load()
	if err := load(); err != nil {
		log.Print(err)
	}
	return err
}

func typeSwitchSymbol() error {
	err := load()
	switch typed := err.(type) {
	case interface{ Timeout() bool }:
		work()
	case error:
		log.Print(typed)
	}
	return err
}

func logInInit() error {
	err := load()
	if log.Print(err); err != nil {
		work()
	}
	switch log.Print(err); {
	default:
		work()
	}
	return err
}

func breaksLoop(items []int) error {
	err := load()
	switch {
	case err != nil:
		log.Print(err)
		for range items {
			break
		}
	}
	return err
}

func breaksOutOfLoop(items []int) error {
	err := load()
	for range items {
		if err != nil {
			log.Print(err)
			break
		}
		return err
	}
	return nil
}

func breaksLoopBetween(items []int, stop bool) error {
	err := load()
	for range items {
		if err != nil {
			log.Print(err)
		}
		if stop {
			break
		}
		return err
	}
	return nil
}

func breaksLabeledLoop(items []int) error {
	err := load()
outer:
	for range items {
		switch {
		case err != nil:
			log.Print(err)
			break outer
		}
		return err
	}
	return nil
}

func breaksInnerSwitchInLoop(items []int) error {
	err := load()
	for range items {
		switch {
		case err != nil:
			log.Print(err)
			break
		}
	}
	return err
}

func breaksInnerSwitchInLoopInCase(items []int, ok bool) error {
	err := load()
	switch {
	case ok:
		for range items {
			switch {
			case err != nil:
				log.Print(err)
				break
			}
		}
	}
	return err
}

func continuesLoop(items []int) error {
	err := load()
	for range items {
		switch {
		case err != nil:
			log.Print(err)
			continue
		}
		return err
	}
	return nil
}

func goesTo() error {
	err := load()
	switch {
	case err != nil:
		log.Print(err)
		goto done
	}
	work()
done:
	return err
}

func returnsBeforeBreak(kind int, retry bool, n int) error {
	err := load()
	switch kind {
	case 1:
		log.Print(err)
		if retry {
			if n > 2 {
				return nil
			}
			break
		}
	}
	return err
}

func breaksThenReturnsNil(kind int) error {
	err := load()
	switch kind {
	case 1:
		log.Print(err)
		if kind > 0 {
			break
		}
		return nil
	}
	return err
}

func reassignedAfter() error {
	err := load()
	if err != nil {
		log.Print(err)
	}
	err = fmt.Errorf("wrap: %w", err)
	return err
}

func reassignedInArm() error {
	err := load()
	if err != nil {
		log.Print(err)
		err = nil
	}
	return err
}

func addressedAfter(fill func(*error)) error {
	err := load()
	if err != nil {
		log.Print(err)
	}
	fill(&err)
	return err
}

func closureWrites() error {
	err := load()
	if err != nil {
		log.Print(err)
	}
	func() { err = nil }()
	return err
}

func closureDeclaredEarlier() error {
	err := load()
	reset := func() { err = nil }
	if err != nil {
		log.Print(err)
	}
	reset()
	return err
}

func differentError(other error) error {
	err := load()
	if err != nil {
		log.Print(err)
	}
	return other
}

func nilInArm(retry bool) error {
	err := load()
	if err != nil {
		log.Print(err)
		if retry {
			return nil
		}
	}
	return err
}

func nilBetween(skip bool) error {
	err := load()
	if err != nil {
		log.Print(err)
	}
	if skip {
		return nil
	}
	return err
}

func loopBack(items []int, process func(int) error) error {
	var err error
	for _, item := range items {
		if err != nil {
			log.Print(err)
		}
		err = process(item)
	}
	return err
}

func loopReassignsFirst(items []int, process func(int) error) error {
	var err error
	for _, item := range items {
		err = process(item)
		if err != nil {
			log.Print(err)
		}
	}
	return err
}

func addressedInReturn(fill func(*error) error) error {
	err := load()
	if err != nil {
		log.Print(err)
	}
	return fill(&err)
}

func exits(fatal bool) error {
	err := load()
	if err != nil {
		log.Print(err)
	}
	if fatal {
		os.Exit(1)
	}
	return err
}

func panics() error {
	err := load()
	if err != nil {
		log.Print(err)
		panic(err)
	}
	return err
}

func spins() error {
	err := load()
	if err != nil {
		log.Print(err)
	}
	for {
		work()
	}
	return err
}

func blocks() error {
	err := load()
	if err != nil {
		log.Print(err)
	}
	select {}
	return err
}

func fallsThrough(kind int) error {
	err := load()
	switch kind {
	case 1:
		log.Print(err)
		fallthrough
	default:
		work()
	}
	return err
}

func endsFunction() {
	err := load()
	if err != nil {
		log.Print(err)
	}
	work()
}

func bareReturn() (err error) {
	err = load()
	if err != nil {
		log.Print(err)
	}
	return
}

func deferred() error {
	err := load()
	if err != nil {
		defer log.Print(err)
	}
	return err
}

func otherVariable() error {
	first, second := load(), load()
	if first != nil {
		log.Print(first)
	}
	return second
}

func literal() error {
	err := load()
	if err != nil {
		func() { log.Print(err) }()
	}
	return err
}

func labeled() error {
	err := load()
outer:
	switch {
	case err != nil:
		log.Print(err)
		break outer
	}
	return err
}
`
	result := runOnePedanticRule(t, "log-and-return-error", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("log-and-return-error branch negative result = %#v", result)
	}
}

func TestLogAndReturnErrorHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/logandreturn\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import "log"

func suppressed(err error) error {
	if err != nil {
		//glippy:ignore log-and-return-error -- audit trail must record the rejection here
		log.Print(err)
		return err
	}
	return nil
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import "log"

func generated(err error) error {
	log.Print(err)
	return err
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import "log"

func invalid(err error) error {
	var broken string = 1
	_ = broken
	log.Print(err)
	return err
}
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"log-and-return-error": rules.SeverityError,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("log-and-return-error policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != "log-and-return-error" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed log-and-return-error result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded log-and-return-error result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestLogAndReturnErrorMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"log-and-return-error": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 log-and-return-error selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("log-and-return-error")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{
				rules.NodeBlockStmt,
				rules.NodeCaseClause,
				rules.NodeCommClause,
			},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategorySuspicious, rules.CategoryMaintainability},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("log-and-return-error metadata = %#v, found = %v", metadata, found)
	}
}

func TestLogAndReturnErrorRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewLogAndReturnErrorRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkLogAndReturnErrorPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"log-and-return-error",
		"package sample\nimport \"log\"\nfunc run(err error) error { if err != nil { log.Print(err); return err }; return nil }\n",
	)
}
