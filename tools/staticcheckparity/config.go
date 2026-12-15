package main

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/pelletier/go-toml/v2"
)

// staticcheckConfig is one staticcheck.conf file.
type staticcheckConfig struct {
	Checks []string `toml:"checks"`
	Initialisms []string `toml:"initialisms"`
	DotImportWhitelist []string `toml:"dot_import_whitelist"`
	HTTPStatusCodeWhitelist []string `toml:"http_status_code_whitelist"`
}

// defaultStaticcheckConfig is Staticcheck's default configuration as
// cmd/staticcheck applies it: every check except the non-default ones, and
// the default lists of config.DefaultConfig.
var defaultStaticcheckConfig = staticcheckConfig{
	Checks: []string{
		"all",
		"-SA9003",
		"-ST1000",
		"-ST1003",
		"-ST1016",
		"-ST1020",
		"-ST1021",
		"-ST1022",
		"-ST1023",
	},
	Initialisms: []string{
		"ACL",
		"API",
		"ASCII",
		"CPU",
		"CSS",
		"DNS",
		"EOF",
		"GUID",
		"HTML",
		"HTTP",
		"HTTPS",
		"ID",
		"IP",
		"JSON",
		"QPS",
		"RAM",
		"RPC",
		"SLA",
		"SMTP",
		"SQL",
		"SSH",
		"TCP",
		"TLS",
		"TTL",
		"UDP",
		"UI",
		"GID",
		"UID",
		"UUID",
		"URI",
		"URL",
		"UTF8",
		"VM",
		"XML",
		"XMPP",
		"XSRF",
		"XSS",
		"SIP",
		"RTP",
		"AMQP",
		"DB",
		"TS",
	},
	DotImportWhitelist: []string{
		"simd/archsimd",
		"github.com/mmcloughlin/avo/build",
		"github.com/mmcloughlin/avo/operand",
		"github.com/mmcloughlin/avo/reg",
	},
	HTTPStatusCodeWhitelist: []string{"200", "400", "404", "500"},
}

// listOption maps one Staticcheck list setting to the Glippy rule option
// that replaces it.
type listOption struct {
	key string
	rule string
	option string
	values func(staticcheckConfig) []string
	// normalize returns the entries Staticcheck can match, sorted and
	// distinct, so two lists compare as sets.
	normalize func([]string) []string
}

var listOptions = []listOption{
	{
		key: "dot_import_whitelist",
		rule: "dot-import",
		option: "allowed-imports",
		values: func(config staticcheckConfig) []string {
			return config.DotImportWhitelist
		},
		normalize: distinctSorted,
	},
	{
		key: "http_status_code_whitelist",
		rule: "http-status-literal",
		option: "allowed-codes",
		values: func(config staticcheckConfig) []string {
			return config.HTTPStatusCodeWhitelist
		},
		normalize: statusCodes,
	},
	{
		key: "initialisms",
		rule: "identifier-naming",
		option: "initialisms",
		values: func(config staticcheckConfig) []string {
			return config.Initialisms
		},
		normalize: distinctSorted,
	},
}

// distinctSorted returns the sorted, distinct entries of a list.
func distinctSorted(list []string) []string {
	result := slices.Clone(list)
	slices.Sort(result)
	return slices.Compact(result)
}

// merge applies a child configuration over its parent, replacing each list
// the child sets, with "inherit" standing for the parent's list.
func (parent staticcheckConfig) merge(child staticcheckConfig) staticcheckConfig {
	inherit := func(parentList, childList []string) []string {
		if childList == nil {
			return parentList
		}
		merged := make([]string, 0, len(parentList) + len(childList))
		for _, entry := range childList {
			if entry == "inherit" {
				merged = append(merged, parentList...)
			} else {
				merged = append(merged, entry)
			}
		}
		return merged
	}
	return staticcheckConfig{
		Checks: inherit(parent.Checks, child.Checks),
		Initialisms: inherit(parent.Initialisms, child.Initialisms),
		DotImportWhitelist: inherit(parent.DotImportWhitelist, child.DotImportWhitelist),
		HTTPStatusCodeWhitelist: inherit(
			parent.HTTPStatusCodeWhitelist,
			child.HTTPStatusCodeWhitelist,
		),
	}
}

// enabledChecks evaluates a checks list over every check ID the way
// Staticcheck does: in order, "all" or "*" sets every check, a trailing "*"
// matches a category such as ST* or a prefix such as SA4*, and a leading "-"
// disables, all case-insensitively.
func enabledChecks(selection []string, ids []string) map[string]bool {
	enabled := make(map[string]bool, len(ids))
	for _, entry := range selection {
		value := true
		entry = strings.ToUpper(entry)
		if len(entry) > 1 && entry[0] == '-' {
			value = false
			entry = entry[1:]
		}
		for _, id := range ids {
			switch {
			case entry == "*" || entry == "ALL":
				enabled[id] = value
			case strings.HasSuffix(entry, "*"):
				prefix := strings.TrimSuffix(entry, "*")
				category := id[:strings.IndexFunc(id, unicode.IsNumber)]
				if strings.IndexFunc(prefix, unicode.IsNumber) == -1 {
					if prefix == category {
						enabled[id] = value
					}
				} else if strings.HasPrefix(id, prefix) {
					enabled[id] = value
				}
			case entry == id:
				enabled[id] = value
			}
		}
	}
	return enabled
}

// ruleStates returns, for each Glippy rule of a covered or partial check,
// whether any of its checks is enabled.
func ruleStates(enabled map[string]bool, mapping []Check) map[string]bool {
	states := make(map[string]bool)
	for _, check := range mapping {
		if check.Status != Covered && check.Status != Partial {
			continue
		}
		for _, rule := range check.Rules {
			states[rule] = states[rule] || enabled[check.ID]
		}
	}
	return states
}

// Migration is the Glippy configuration equivalent to the staticcheck.conf
// files under one directory.
type Migration struct {
	// TOML holds the [lint.rules], rule options, and [[lint.overrides]]
	// tables to add to .glippy.toml.
	TOML string
	// Notes lists settings that need no Glippy equivalent.
	Notes []string
	// Unmigrated lists settings Glippy cannot express.
	Unmigrated []string
}

// MigrateConfig reads every staticcheck.conf at or below root and returns
// the Glippy configuration that selects the same checks. Configuration files
// above root are not read.
func MigrateConfig(root string) (Migration, error) {
	return migrateConfig(root, checks)
}

func migrateConfig(root string, mapping []Check) (Migration, error) {
	_, ids, err := staticcheckTitles()
	if err != nil {
		return Migration{}, err
	}
	var migration Migration
	files := make(map[string]staticcheckConfig)
	err = filepath.WalkDir(
		root,
		func(file string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				if file != root && skippedDirectory(file, entry.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if entry.Name() != "staticcheck.conf" {
				return nil
			}
			directory, err := filepath.Rel(root, filepath.Dir(file))
			if err != nil {
				return err
			}
			directory = filepath.ToSlash(directory)
			parsed, notes, err := readStaticcheckConfig(file, directory)
			if err != nil {
				return err
			}
			migration.Notes = append(migration.Notes, notes...)
			files[directory] = parsed
			return nil
		},
	)
	if err != nil {
		return Migration{}, err
	}
	effective := func(directory string) staticcheckConfig {
		config := defaultStaticcheckConfig
		if root, found := files["."]; found {
			config = config.merge(root)
		}
		if directory == "." {
			return config
		}
		parts := strings.Split(directory, "/")
		for index := range parts {
			if child, found := files[strings.Join(parts[:index + 1], "/")]; found {
				config = config.merge(child)
			}
		}
		return config
	}
	parentDirectory := func(directory string) string {
		for directory != "." {
			directory = path.Dir(directory)
			if _, found := files[directory]; found {
				return directory
			}
		}
		return "."
	}

	directories := sortedKeysOf(files)
	slices.SortStableFunc(
		directories,
		func(left, right string) int {
			return strings.Count(left, "/") - strings.Count(right, "/")
		},
	)
	if !slices.Contains(directories, ".") {
		directories = append([]string{"."}, directories...)
	}
	// Rule options apply to the whole module, so every directory where a
	// list option's rule is on must use the root's list.
	rootLists := make(map[string][]string, len(listOptions))
	for _, list := range listOptions {
		rootLists[list.key] = list.normalize(list.values(effective(".")))
	}
	var overrides strings.Builder
	var rootStates map[string]bool
	enabledAnywhere := make(map[string]bool)
	for _, directory := range directories {
		label := path.Join(directory, "staticcheck.conf")
		config := effective(directory)
		enabled := enabledChecks(config.Checks, ids)
		states := ruleStates(enabled, mapping)
		for rule, on := range states {
			enabledAnywhere[rule] = enabledAnywhere[rule] || on
		}
		var parentMixed map[string]string
		if directory != "." {
			parentMixed = mixedRules(
				enabledChecks(effective(parentDirectory(directory)).Checks, ids),
				mapping,
			)
		}
		mixed := mixedRules(enabled, mapping)
		for _, rule := range sortedKeysOf(mixed) {
			if mixed[rule] != parentMixed[rule] {
				migration.Unmigrated = append(
					migration.Unmigrated,
					fmt.Sprintf("%s: %s %s", label, rule, mixed[rule]),
				)
			}
		}
		if directory == "." {
			rootStates = states
			continue
		}
		parent := effective(parentDirectory(directory))
		for _, list := range listOptions {
			if states[list.rule] &&
				!slices.Equal(
					list.normalize(list.values(config)),
					rootLists[list.key],
				) {
				migration.Unmigrated = append(
					migration.Unmigrated,
					label +
						": " +
						list.key +
						" differs from the module root's, and Glippy rule options apply to the whole module",
				)
			}
		}
		parentStates := ruleStates(enabledChecks(parent.Checks, ids), mapping)
		var changed []string
		for _, rule := range sortedKeysOf(states) {
			if states[rule] != parentStates[rule] {
				changed = append(changed, rule)
			}
		}
		if len(changed) == 0 {
			continue
		}
		if strings.ContainsAny(directory, "*?[]{}\\") {
			migration.Unmigrated = append(
				migration.Unmigrated,
				label +
					": the directory name cannot be written as a Glippy path pattern",
			)
			continue
		}
		fmt.Fprintf(&overrides, "\n[[lint.overrides]]\npaths = [%q]\n\n", directory + "/**")
		overrides.WriteString("[lint.overrides.rules]\n")
		for _, rule := range changed {
			fmt.Fprintf(&overrides, "%q = %s\n", rule, severity(states[rule]))
		}
	}

	var output strings.Builder
	output.WriteString("[lint.rules]\n")
	for _, rule := range sortedKeysOf(rootStates) {
		fmt.Fprintf(&output, "%q = %s\n", rule, severity(rootStates[rule]))
	}
	for _, list := range listOptions {
		root := rootLists[list.key]
		if !slices.Equal(root, list.normalize(list.values(defaultStaticcheckConfig))) {
			fmt.Fprintf(&output, "\n[lint.rule-options.%q]\n", list.rule)
			fmt.Fprintf(&output, "%s = %s\n", list.option, tomlStrings(root))
		}
	}
	for _, rule := range sortedKeysOf(parityOptions) {
		if enabledAnywhere[rule] {
			fmt.Fprintf(
				&output,
				"\n[lint.rule-options.%q]\n%s",
				rule,
				parityOptions[rule],
			)
		}
	}
	output.WriteString(overrides.String())
	slices.Sort(migration.Notes)
	migration.TOML = output.String()
	return migration, nil
}

// parityOptions holds the options that make a rule report what its
// Staticcheck checks report. exported-api-documentation would otherwise also
// report every exported declaration without documentation, from
// internal-docs/research/exported-type-doc-prefix-st1021-2026-12-05.md, and
// nil-context would skip the test files SA1012 checks.
var parityOptions = map[string]string{
	"exported-api-documentation": "require-documentation = false\ninclude-members = false\ninclude-main = true\n",
	"nil-context": "include-tests = true\n",
}

// mixedRules returns, for each rule whose checks are not all enabled or all
// disabled, why Glippy cannot carry over the selection: one rule reports
// every check it covers.
func mixedRules(enabled map[string]bool, mapping []Check) map[string]string {
	on := make(map[string][]string)
	off := make(map[string][]string)
	for _, check := range mapping {
		if check.Status != Covered && check.Status != Partial {
			continue
		}
		for _, rule := range check.Rules {
			if enabled[check.ID] {
				on[rule] = append(on[rule], check.ID)
			} else {
				off[rule] = append(off[rule], check.ID)
			}
		}
	}
	mixed := make(map[string]string)
	for rule, checks := range on {
		if len(off[rule]) != 0 {
			mixed[rule] = "stays on for " +
				strings.Join(checks, ", ") +
				" and also reports the disabled " +
				strings.Join(off[rule], ", ")
		}
	}
	return mixed
}

// statusCodes returns the sorted, distinct entries of a status code list that
// Staticcheck can match: decimal numbers in the form strconv.FormatInt
// writes. Other entries never match a code, so they are dropped.
func statusCodes(list []string) []string {
	codes := make([]string, 0, len(list))
	for _, entry := range list {
		if value, err := strconv.ParseInt(entry, 10, 64);
			err == nil &&
				strconv.FormatInt(value, 10) == entry &&
				!slices.Contains(codes, entry) {
			codes = append(codes, entry)
		}
	}
	slices.Sort(codes)
	return codes
}

// skippedDirectory reports whether the walk leaves out a directory that
// Staticcheck does not lint as part of this module: testdata, vendor, names
// starting with a dot or an underscore, and nested modules.
func skippedDirectory(file, name string) bool {
	if name == "testdata" ||
		name == "vendor" ||
		strings.HasPrefix(name, ".") ||
		strings.HasPrefix(name, "_") {
		return true
	}
	_, err := os.Stat(filepath.Join(file, "go.mod"))
	return err == nil
}

// readStaticcheckConfig decodes one staticcheck.conf and notes keys
// Staticcheck ignores and status codes it can never match.
func readStaticcheckConfig(file, directory string) (staticcheckConfig, []string, error) {
	label := path.Join(directory, "staticcheck.conf")
	contents, err := os.ReadFile(file)
	if err != nil {
		return staticcheckConfig{}, nil, err
	}
	var keys map[string]any
	if err := toml.Unmarshal(contents, &keys); err != nil {
		return staticcheckConfig{}, nil, fmt.Errorf("%s: %w", label, err)
	}
	var parsed staticcheckConfig
	if err := toml.Unmarshal(contents, &parsed); err != nil {
		return staticcheckConfig{}, nil, fmt.Errorf("%s: %w", label, err)
	}
	var notes []string
	for _, key := range sortedKeysOf(keys) {
		switch key {
		case "checks", "dot_import_whitelist", "http_status_code_whitelist", "initialisms":
		default:
			notes = append(
				notes,
				fmt.Sprintf(
					"%s: %s is not a Staticcheck setting and is ignored, as Staticcheck ignores it",
					label,
					key,
				),
			)
		}
	}
	for _, entry := range parsed.HTTPStatusCodeWhitelist {
		if entry != "inherit" && !slices.Contains(statusCodes([]string{entry}), entry) {
			notes = append(
				notes,
				fmt.Sprintf(
					"%s: http_status_code_whitelist entry %q is not a decimal status code and never matches, as in Staticcheck",
					label,
					entry,
				),
			)
		}
	}
	return parsed, notes, nil
}

func severity(enabled bool) string {
	if enabled {
		return `"warn"`
	}
	return `"off"`
}

func tomlStrings(values []string) string {
	quoted := make([]string, 0, len(values))
	for _, value := range values {
		quoted = append(quoted, strconv.Quote(value))
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func sortedKeysOf[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
