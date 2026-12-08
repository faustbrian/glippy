package parity

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/faustbrian/glippy/internal/nilability"
)

// classRules map the text of a want pattern to the class of the finding it
// expects. A NilAway diagnostic describes a nil flow step by step and is
// reported where the last step panics; a pattern that names that panic gives
// its class. The first rule whose expression matches the pattern wins.
var classRules = []struct {
	consumer *regexp.Regexp
	class nilability.Class
}{
	{regexp.MustCompile(`annotated`), nilability.AnnotationContract},
	{regexp.MustCompile(`sliced into`), nilability.SliceIndex},
	{regexp.MustCompile(`written to at an index`), nilability.MapWrite},
	{regexp.MustCompile(`accessed field`), nilability.FieldAccess},
	{regexp.MustCompile(`\bcalled\b`), nilability.MethodCall},
	{regexp.MustCompile(`dereferenced`), nilability.Dereference},
}

// ruleClass returns the class the rules give a want pattern. A pattern that
// names only the nil source or an earlier step of the flow, such as
// "returned from `f` in position 0", gets Dereference, the class of most such
// expectations; the override file lists the ones that differ.
func ruleClass(pattern string) nilability.Class {
	for _, rule := range classRules {
		if rule.consumer.MatchString(pattern) {
			return rule.class
		}
	}
	return nilability.Dereference
}

// ReadOverrides parses the class override file. Each entry is one line,
// "<file>:<line>#<index> <class>", for an expectation whose class differs from
// what the rules give its pattern. Blank lines and lines starting with # are
// skipped.
func ReadOverrides(reader io.Reader) (map[string]nilability.Class, error) {
	overrides := map[string]nilability.Class{}
	lines := bufio.NewScanner(reader)
	for number := 1; lines.Scan(); number++ {
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf(
				"override line %d: want \"<file>:<line>#<index> <class>\"",
				number,
			)
		}
		class := nilability.Class(fields[1])
		if !slices.Contains(nilability.Classes(), class) {
			return nil, fmt.Errorf("override line %d: unknown class %q", number, class)
		}
		if _, duplicate := overrides[fields[0]]; duplicate {
			return nil, fmt.Errorf(
				"override line %d: %s is listed twice",
				number,
				fields[0],
			)
		}
		overrides[fields[0]] = class
	}
	return overrides, lines.Err()
}

// Classify gives each expectation its class, from its override when it has
// one and otherwise from the rules. It fails for an override that names no
// expectation and for one that repeats what the rules already decide.
func Classify(
	expectations []Expectation,
	overrides map[string]nilability.Class,
) ([]Classified, error) {
	classified := make([]Classified, 0, len(expectations))
	used := map[string]bool{}
	var problems []string
	for _, expectation := range expectations {
		key := expectation.Key()
		class := ruleClass(expectation.Pattern)
		override, overridden := overrides[key]
		used[key] = overridden
		if overridden {
			if override == class {
				problems = append(
					problems,
					fmt.Sprintf(
						"override %s repeats the rule's class %s",
						key,
						class,
					),
				)
			}
			class = override
		}
		classified = append(classified, Classified{expectation, class})
	}
	for key := range overrides {
		if !used[key] {
			problems = append(
				problems,
				fmt.Sprintf("override %s names no expectation", key),
			)
		}
	}
	if len(problems) > 0 {
		slices.Sort(problems)
		return nil, fmt.Errorf(
			"classifying expectations:\n%s",
			strings.Join(problems, "\n"),
		)
	}
	return classified, nil
}
