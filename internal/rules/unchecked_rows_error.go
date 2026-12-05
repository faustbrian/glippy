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
		"check rows.Err after the loop before returning the accumulated results",
	)
}
