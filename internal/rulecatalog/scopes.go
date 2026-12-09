package rulecatalog

import (
	_ "embed"
	"encoding/csv"
	"fmt"
	"strings"

	"github.com/faustbrian/glippy/internal/rules"
)

// scopesCSV declares, for every rule in the catalog, what its findings
// depend on, with the reason. A catalog test requires one for every rule and
// checks it against what the rule's kind and metadata let it read.
//
//go:embed scopes.csv
var scopesCSV string

// ruleScopes parses scopesCSV into scopes by rule ID.
func ruleScopes() (map[string]rules.Scope, error) {
	records, err := csv.NewReader(strings.NewReader(scopesCSV)).ReadAll()
	if err != nil || len(records) == 0 {
		return nil, fmt.Errorf("read rule scopes: %v", err)
	}
	scopes := make(map[string]rules.Scope, len(records) - 1)
	for _, record := range records[1:] {
		if len(record) != 3 || record[2] == "" {
			return nil, fmt.Errorf(
				"rule scopes: record %q needs a rule, scope and reason",
				record,
			)
		}
		if _, duplicate := scopes[record[0]]; duplicate {
			return nil, fmt.Errorf("rule scopes: %q is declared twice", record[0])
		}
		scopes[record[0]] = rules.Scope(record[1])
	}
	return scopes, nil
}
