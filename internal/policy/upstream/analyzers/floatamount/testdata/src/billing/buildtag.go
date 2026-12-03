//go:build go1.1

package billing

type BuildTagged struct {
	Fee float64 // want `money/no-float-amount: field Fee has floating-point type float64`
}
