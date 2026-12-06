package txconsumer

import (
	"errors"
	"runtime"
	"unsafe"

	api "txapi"
)

var errTxDone = errors.New("done")

func ignore(error) {}

func ClosureBare() error {
	tx, err := api.Begin()
	if err != nil {
		return err
	}
	defer func() { tx.Rollback() }()
	return tx.Commit()
}

func ClosureBlankAssign() error {
	tx, err := api.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	return tx.Commit()
}

func ClosureIgnoringHelper() error {
	tx, err := api.Begin()
	if err != nil {
		return err
	}
	defer func() { ignore(tx.Rollback()) }()
	return tx.Commit()
}

func ClosureContextRollback(ctx any) error {
	tx, err := api.BeginCtx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	return tx.Commit(ctx)
}

func ClosureIfInit() (result error) {
	tx, err := api.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, errTxDone) {
			result = errors.Join(result, rollbackErr)
		}
	}()
	return tx.Commit()
}

func ClosureAfterWork() error {
	tx, err := api.Begin()
	if err != nil {
		return err
	}
	defer func() {
		ignore(nil)
		_ = tx.Rollback()
	}()
	return tx.Commit()
}

func ClosureParenthesized() {
	tx, _ := api.Begin()
	defer (func() { _ = (tx.Rollback()) })()
}

func ClosureConditional() error {
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	return tx.Commit()
}

func ClosureIfBody() error {
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
		}
	}()
	return tx.Commit()
}

func ClosureLoop() error {
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() {
		for range 1 {
			_ = tx.Rollback()
		}
	}()
	return tx.Commit()
}

func ClosureSwitchBody() error {
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() {
		switch {
		case err != nil:
			_ = tx.Rollback()
		}
	}()
	return tx.Commit()
}

func ClosureEarlyReturn(done bool) error {
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() {
		if done {
			return
		}
		_ = tx.Rollback()
	}()
	return tx.Commit()
}

func ClosureEarlyPanic() error {
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() {
		panic("stop")
		_ = tx.Rollback()
	}()
	return tx.Commit()
}

func ClosureShortCircuit(skip bool) error {
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() { _ = skip || tx.Rollback() != nil }()
	return tx.Commit()
}

func ClosureOtherTransaction() error {
	other, _ := api.Begin()
	defer other.Rollback()
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() { _ = other.Rollback() }()
	return tx.Commit()
}

func ClosureNotDeferred() error {
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	go func() { _ = tx.Rollback() }()
	return tx.Commit()
}

func ClosureCalledLater() error {
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func(rollback func() error) { _ = rollback }(tx.Rollback)
	return tx.Commit()
}

func ClosureNestedLiteral() error {
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() {
		_ = func() error { return tx.Rollback() }
	}()
	return tx.Commit()
}

func ClosureWrongMethod() error {
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() { _ = tx.Commit() }()
	return nil
}

func ClosureNegated() bool {
	ok := false
	tx, _ := api.Begin()
	defer func() { ok = !(tx.Rollback() == nil) }()
	return ok
}

func ClosureRightOperand() {
	tx, _ := api.Begin()
	defer func() { _ = nil == tx.Rollback() }()
}

func ClosureEarlyGoto(done bool) error {
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() {
		if done {
			goto end
		}
		_ = tx.Rollback()
	end:
	}()
	return tx.Commit()
}

func ClosureReassignedInside() error {
	other, _ := api.Begin()
	defer other.Rollback()
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() {
		tx = other
		_ = tx.Rollback()
	}()
	return tx.Commit()
}

func ClosureReassignedLater() error {
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.Commit(); err != nil {
		return err
	}
	tx, err = api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	return tx.Commit()
}

func ClosureNamedResult() (tx *api.Tx, err error) {
	tx, err = api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	return nil, errTxDone
}

func keep(*api.Tx) {}

func ClosureAddressTaken() error {
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	keepAddress(&tx)
	return tx.Commit()
}

func keepAddress(**api.Tx) {}

func ClosureRangedInto() error {
	tx, err := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, tx = range []*api.Tx{} {
		keep(tx)
	}
	return nil
}

func ClosureIncremented() error {
	tx, err := api.BeginCounter() // want `lifecycle/transaction-rollback: transaction from txapi.BeginCounter must immediately establish deferred Rollback ownership`
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	tx++
	return nil
}

func ClosureCounterKept() error {
	tx, err := api.BeginCounter()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	return nil
}

func ClosureConstantArgument() {
	tx, _ := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	defer func() { _ = unsafe.Sizeof(tx.Rollback()) }()
}

func ClosureRightOfAnd(skip bool) {
	tx, _ := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	defer func() { _ = skip && tx.Rollback() == nil }()
}

func ClosureIfCondition() {
	tx, _ := api.Begin()
	defer func() {
		if tx.Rollback() != nil {
			ignore(nil)
		}
	}()
}

func ClosureLeftOfOr(skip bool) {
	tx, _ := api.Begin()
	defer func() { _ = tx.Rollback() != nil || skip }()
}

func ClosureNestedPanic(done bool) {
	tx, _ := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	defer func() {
		if done {
			panic("stop")
		}
		_ = tx.Rollback()
	}()
}

func ClosureLocalPanic() {
	tx, _ := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	defer func() {
		panic := func(string) {}
		panic("not the builtin")
		_ = tx.Rollback()
	}()
}

func ClosureGoexit(done bool) {
	tx, _ := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	defer func() {
		if done {
			runtime.Goexit()
		}
		_ = tx.Rollback()
	}()
}

func ClosureNestedReturn() {
	tx, _ := api.Begin()
	defer func() {
		_ = func() error { return nil }
		_ = tx.Rollback()
	}()
}

func ClosureShadowed() {
	other, _ := api.Begin()
	defer other.Rollback()
	tx, _ := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	defer func() {
		tx := other
		_ = tx.Rollback()
	}()
	keep(tx)
}

func ClosureSwitchInit() {
	tx, _ := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	defer func() {
		switch err := tx.Rollback(); err {
		}
	}()
}

func ClosureVarDeclaration() {
	tx, _ := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	defer func() {
		var err = tx.Rollback()
		_ = err
	}()
}

func ClosureLabelled() {
	tx, _ := api.Begin() // want `lifecycle/transaction-rollback: transaction from txapi.Begin must immediately establish deferred Rollback ownership`
	defer func() {
	rollback:
		_ = tx.Rollback()
		goto done
	done:
		_ = 0
		_ = 0
		goto rollback
	}()
}
