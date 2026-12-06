package rules

const databaseSQLPackagePath = "database/sql"

type uncheckedRowsErrorRule struct{}

var uncheckedRowsErrorSpecs = []iterationErrorSpec{
	{
		packagePath: pgxPackagePath,
		typeName: "Rows",
		iterationMethod: "Next",
		errorMethod: "Err",
		exemptBorrowedParameters: true,
		requireCloseBeforeError: true,
	},
	{
		packagePath: databaseSQLPackagePath,
		typeName: "Rows",
		iterationMethod: "Next",
		errorMethod: "Err",
		exemptBorrowedParameters: true,
	},
}

// NewUncheckedRowsErrorRule constructs the database row-iteration lifecycle
// rule for product registry composition.
func NewUncheckedRowsErrorRule() Rule {
	return uncheckedRowsErrorRule{}
}

func (uncheckedRowsErrorRule) Metadata() Metadata {
	return Metadata{
		ID: "unchecked-rows-error",
		Summary: "detects database row iteration without a checked terminal error",
		Documentation: "pgx v5 Rows.Next and database/sql Rows.Next return false both when iteration is complete and when iteration stops because of an error. Code that returns normally after the loop must observe Rows.Err or it can silently accept a partial result set. This rule follows the shared control-flow graph from each direct Rows.Next loop and reports when any normally returning path can bypass observation of the matching Rows.Err result.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		RequiresEffectFacts: true,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"A rows value received as a parameter is borrowed when the function never calls Close on it, and its loop is not reported because the owner that closes the rows is expected to check Err; a helper that iterates borrowed rows and is the only place able to check Err is therefore missed.",
			"The contract recognizes direct identifier-backed pgx v5 Rows and database/sql Rows Next and Err calls, including methods promoted through an embedded Rows; pgx.CollectRows, pgx.ForEachRow, and other helpers that check the error themselves have no loop to report; aliases stored in fields, containers, or other variables are not tracked.",
			"Returning the rows, or passing them to a call whose effect summary does not prove a borrow, hands them off after the loop, and the receiver of the hand-off is expected to check Err.",
			"For pgx rows where any acquisition that reaches the loop on the control-flow graph has a constant query with a RETURNING clause, where the query is the query argument of a recognized pgx or database/sql call or wrapper, or otherwise the string parameter directly before a final variadic parameter, when the loop can exit through a break that is not directly preceded by rows.Close(), an Err check counts only after a direct rows.Close() on that path; pgx stores the error of an abandoned stream in Close, so Err before Close can miss a failed write. A SELECT page abandoned early keeps the earlier contract, because its unread rows carry no effect, and so do database/sql rows. RETURNING is read from the scanned query, so the word in a comment, string literal or dollar-quoted body does not count, and a non-constant query is not held to Close first.",
			"A loop variable initialized from a borrowed parameter, as in for r := rows; r.Next(); {}, is treated as owned because the rule does not follow aliases; such a loop reports.",
			"A direct assignment to the rows variable invalidates later checks against a replacement value; writes through range targets and indirect aliases are not modeled.",
			"Passing Rows.Err to another call counts as observing the result; the rule does not inspect the callee's behavior.",
			"The shared CFG propagates no-return behavior through selected local-source modules. Third-party helpers outside those modules remain conservatively returning unless they match an exact standard-library terminal API.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Check the terminal iteration error",
				Incorrect: "for rows.Next() { scan(rows) }\nreturn nil",
				Correct: "for rows.Next() { scan(rows) }\nreturn rows.Err()",
			},
		},
	}
}

func (uncheckedRowsErrorRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	return runUncheckedIterationError(
		ctx,
		"unchecked-rows-error",
		uncheckedRowsErrorSpecs,
		"rows-error-not-checked",
		"rows.Err is not checked on every normally returning path after iteration",
		"call rows.Close(); return rows.Err() after the loop before returning the accumulated results",
	)
}
