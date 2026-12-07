package rules

import "slices"

// PackageBuild holds facts about how the go command builds a package that
// its syntax and types do not show: what its //go:embed patterns leave out,
// and which of its imports come from a module replaced by a local
// directory.
type PackageBuild struct {
	// Module is the path of the module the package belongs to, or empty.
	Module string
	// EmbedExclusions lists, for each //go:embed pattern of the package
	// without the all: prefix, the files and directories below a directory
	// the pattern matches that the go command leaves out because their
	// names begin with . or _.
	EmbedExclusions []EmbedExclusion
	// LocalReplacements lists the imports of the package whose module the
	// build replaces with a local directory.
	LocalReplacements []LocalReplacement
	// IgnoredFiles lists the absolute paths of the package directory's .go
	// files that the build's constraints exclude, test files included.
	IgnoredFiles []string
}

// EmbedExclusion is one file or directory that a //go:embed pattern leaves
// out. Path is relative to the package directory and uses forward slashes.
type EmbedExclusion struct {
	Pattern string
	Path string
}

// LocalReplacement is an import whose module a replace directive points at
// a local directory, such as ../go-x.
type LocalReplacement struct {
	ImportPath string
	Module string
	Directory string
}

// WithBuild returns a copy of the context that carries the package's build
// facts.
func (c *PackageContext) WithBuild(build PackageBuild) *PackageContext {
	if c == nil {
		return nil
	}
	copied := *c
	copied.build = PackageBuild{
		Module: build.Module,
		EmbedExclusions: slices.Clone(build.EmbedExclusions),
		LocalReplacements: slices.Clone(build.LocalReplacements),
		IgnoredFiles: slices.Clone(build.IgnoredFiles),
	}
	return &copied
}

// Build returns the package's build facts, which are empty unless the
// analysis supplied them.
func (c *PackageContext) Build() PackageBuild {
	if c == nil {
		return PackageBuild{}
	}
	return PackageBuild{
		Module: c.build.Module,
		EmbedExclusions: slices.Clone(c.build.EmbedExclusions),
		LocalReplacements: slices.Clone(c.build.LocalReplacements),
		IgnoredFiles: slices.Clone(c.build.IgnoredFiles),
	}
}
