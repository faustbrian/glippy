package main

import (
	"bytes"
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
// cmd/staticcheck applies it: every check except the non-default ones.
// Initialisms and dot_import_whitelist keep their defaults only as markers;
// they configure ST1003 and ST1001, which Glippy leaves out of scope.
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
	HTTPStatusCodeWhitelist: []string{"200", "400", "404", "500"},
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
	files := make(map[string]staticcheckConfig)
	err = filepath.WalkDir(
		root,
		func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() || entry.Name() != "staticcheck.conf" {
				return nil
			}
			contents, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			var parsed staticcheckConfig
			decoder := toml.NewDecoder(bytes.NewReader(contents))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&parsed); err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			directory, err := filepath.Rel(root, filepath.Dir(path))
			if err != nil {
				return err
			}
			files[filepath.ToSlash(directory)] = parsed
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
			directory = filepath.ToSlash(filepath.Dir(directory))
			if _, found := files[directory]; found {
				return directory
			}
		}
		return "."
	}

	var output strings.Builder
	var migration Migration
	rootConfig := effective(".")
	rootStates := ruleStates(enabledChecks(rootConfig.Checks, ids), mapping)
	output.WriteString("[lint.rules]\n")
	for _, rule := range sortedKeysOf(rootStates) {
		fmt.Fprintf(&output, "%q = %s\n", rule, severity(rootStates[rule]))
	}
	if !slices.Equal(
		rootConfig.HTTPStatusCodeWhitelist,
		defaultStaticcheckConfig.HTTPStatusCodeWhitelist,
	) {
		output.WriteString("\n[lint.rule-options.\"http-status-literal\"]\n")
		fmt.Fprintf(
			&output,
			"allowed-codes = %s\n",
			tomlStrings(rootConfig.HTTPStatusCodeWhitelist),
		)
	}

	directories := sortedKeysOf(files)
	slices.SortStableFunc(
		directories,
		func(left, right string) int {
			return strings.Count(left, "/") - strings.Count(right, "/")
		},
	)
	for _, directory := range directories {
		config := effective(directory)
		for _, setting := range
			[]struct {
				name string
				values []string
			}{
				{"initialisms", files[directory].Initialisms},
				{"dot_import_whitelist", files[directory].DotImportWhitelist},
			} {
			if setting.values != nil {
				migration.Notes = append(
					migration.Notes,
					fmt.Sprintf(
						"%s: %s configures a check Glippy leaves out of scope and has no effect",
						path.Join(directory, "staticcheck.conf"),
						setting.name,
					),
				)
			}
		}
		for _, code := range config.HTTPStatusCodeWhitelist {
			if _, err := strconv.ParseInt(code, 10, 64); err != nil {
				return Migration{}, fmt.Errorf(
					"%s: http_status_code_whitelist entry %q is not a decimal status code",
					path.Join(directory, "staticcheck.conf"),
					code,
				)
			}
		}
		if directory == "." {
			continue
		}
		parent := effective(parentDirectory(directory))
		if !slices.Equal(config.HTTPStatusCodeWhitelist, parent.HTTPStatusCodeWhitelist) {
			migration.Unmigrated = append(
				migration.Unmigrated,
				fmt.Sprintf(
					"%s: http_status_code_whitelist differs from its parent, and Glippy rule options apply to the whole module",
					path.Join(directory, "staticcheck.conf"),
				),
			)
		}
		states := ruleStates(enabledChecks(config.Checks, ids), mapping)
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
		fmt.Fprintf(&output, "\n[[lint.overrides]]\npaths = [%q]\n\n", directory + "/**")
		output.WriteString("[lint.overrides.rules]\n")
		for _, rule := range changed {
			fmt.Fprintf(&output, "%q = %s\n", rule, severity(states[rule]))
		}
	}
	migration.TOML = output.String()
	return migration, nil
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
