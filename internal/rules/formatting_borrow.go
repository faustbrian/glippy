package rules

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

// FormattingBorrow reports whether passing argument index of call only
// lends the value to a formatting function. Every parameter of a fmt
// function is only read while formatting, including the writer of the
// Fprint family and the reader of the Fscan family. In log and log/slog
// only parameters of type any, such as the variadic arguments of
// log.Printf and slog.Info or the value of slog.Any, are formatting
// operands; a writer or handler passed to log.New or slog.New is kept.
func FormattingBorrow(info *types.Info, call *ast.CallExpr, index int) bool {
	if info == nil || call == nil {
		return false
	}
	callee := typeutil.StaticCallee(info, call)
	if callee == nil || callee.Pkg() == nil {
		return false
	}
	path := callee.Pkg().Path()
	if path != "fmt" && path != "log" && path != "log/slog" {
		return false
	}
	parameter, valid := StaticCallParameter(info, call, callee, index)
	if !valid {
		return false
	}
	if path == "fmt" {
		return true
	}
	signature := callee.Type().(*types.Signature)
	parameterType := signature.Params().At(parameter).Type()
	if signature.Variadic() && parameter == signature.Params().Len() - 1 {
		parameterType = parameterType.(*types.Slice).Elem()
	}
	empty, _ := parameterType.Underlying().(*types.Interface)
	return empty != nil && empty.Empty()
}
