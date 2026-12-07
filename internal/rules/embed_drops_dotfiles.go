package rules

import (
	"fmt"
	"go/ast"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
)

const embedDropsDotfilesID = "embed-drops-dotfiles"

// embedIgnoredNames are files that tools leave in directories and that a
// pattern leaves out on purpose.
var embedIgnoredNames = []string{".gitkeep", ".keep", ".gitignore", ".DS_Store"}

type embedDropsDotfilesRule struct{}

// NewEmbedDropsDotfilesRule constructs the rule for //go:embed directory
// patterns that leave out files whose names begin with . or _.
func NewEmbedDropsDotfilesRule() Rule {
	return embedDropsDotfilesRule{}
}

func (embedDropsDotfilesRule) Metadata() Metadata {
	return Metadata{
		ID: embedDropsDotfilesID,
		Summary: "detects //go:embed directory patterns that leave out files whose names begin with . or _",
		Documentation: "A //go:embed pattern that names a directory, directly or through a glob, embeds the files below it except those whose names begin with . or _, and the directories that do, unless the pattern starts with all:. A .well-known file, a _partial.html template or an _assets directory is then missing from the binary, which shows up only when the program asks for it in production. The rule reads the package directory the way the go command does and reports a pattern without all: that leaves out such a file or directory, other than .gitkeep, .keep, .gitignore and .DS_Store.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresPackageBuild: true,
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"The files left out by a pattern are reported even when another pattern for the same variable, such as all:static next to static, embeds them.",
			"Some dotfiles are left out on purpose, such as editor or linter configuration inside an assets directory; .gitkeep, .keep, .gitignore and .DS_Store are not reported, and any other one is. This is why the rule is opt-in.",
			"Directories that hold another module are not read, as the go command does not embed them.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Embed dotfiles and underscore files too",
				Incorrect: "//go:embed static\nvar static embed.FS",
				Correct: "//go:embed all:static\nvar static embed.FS",
			},
		},
	}
}

func (embedDropsDotfilesRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Package() == nil {
		return nil, fmt.Errorf("%s requires a package", embedDropsDotfilesID)
	}
	excluded := make(map[string][]string)
	for _, exclusion := range ctx.Build().EmbedExclusions {
		if !slices.Contains(embedIgnoredNames, path.Base(exclusion.Path)) {
			excluded[exclusion.Pattern] = append(
				excluded[exclusion.Pattern],
				exclusion.Path,
			)
		}
	}
	findings := make([]PackageFinding, 0)
	for _, file := range ctx.Files() {
		if !file.Target() ||
			file.Syntax() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		for _, group := range file.Syntax().Comments {
			for _, comment := range group.List {
				for _, pattern := range embedPatterns(comment) {
					paths := excluded[pattern.text]
					if len(paths) == 0 {
						continue
					}
					commentRange, err := file.PositionRange(
						comment.Slash,
						comment.Slash,
					)
					if err != nil {
						return nil, err
					}
					input := file.Source().Bytes()
					range_ := source.Range{
						Start: lineCommentOffset(
							input,
							commentRange.Start,
							pattern.start,
							true,
						),
						End: lineCommentOffset(
							input,
							commentRange.Start,
							pattern.end,
							false,
						),
					}
					findings = append(
						findings,
						PackageFinding{
							File: file,
							Finding: Finding{
								MessageKey: embedDropsDotfilesID,
								Message: embedDroppedMessage(
									pattern.text,
									paths,
								),
								Range: range_,
								Help: "prefix the pattern with all: to embed them, or name the files explicitly",
							},
						},
					)
				}
			}
		}
	}
	return findings, nil
}

func embedDroppedMessage(pattern string, paths []string) string {
	message := fmt.Sprintf("//go:embed %s leaves out %s", pattern, paths[0])
	if len(paths) > 1 {
		message += fmt.Sprintf(" and %d more", len(paths) - 1)
	}
	return message + ", whose names begin with . or _"
}

type embedPattern struct {
	text string
	// start and end are byte offsets in the comment's text.
	start int
	end int
}

// embedPatterns splits a //go:embed directive into its patterns, unquoting
// quoted ones, with the position of each in the comment.
func embedPatterns(comment *ast.Comment) []embedPattern {
	const prefix = "//go:embed"
	rest, found := strings.CutPrefix(comment.Text, prefix)
	if !found || rest == "" || rest[0] != ' ' && rest[0] != '\t' {
		return nil
	}
	patterns := make([]embedPattern, 0)
	offset := len(prefix)
	for offset < len(comment.Text) {
		character := comment.Text[offset]
		if character == ' ' || character == '\t' {
			offset++
			continue
		}
		end := offset
		text := ""
		if character == '"' || character == '`' {
			closing := strings.IndexByte(comment.Text[offset + 1:], character)
			if closing < 0 {
				return patterns
			}
			end = offset + closing + 2
			unquoted, err := strconv.Unquote(comment.Text[offset:end])
			if err != nil {
				return patterns
			}
			text = unquoted
		} else {
			for end < len(comment.Text) &&
				comment.Text[end] != ' ' &&
				comment.Text[end] != '\t' {
				end++
			}
			text = comment.Text[offset:end]
		}
		patterns = append(patterns, embedPattern{text: text, start: offset, end: end})
		offset = end
	}
	return patterns
}
