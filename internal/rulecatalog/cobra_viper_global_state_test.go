package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const cobraViperFixtureModule = "module example.com/cli\n\ngo 1.25.0\n\nrequire (\n\tgithub.com/spf13/cobra v1.0.0\n\tgithub.com/spf13/viper v1.0.0\n)\n\nreplace github.com/spf13/cobra => ./cobra\n\nreplace github.com/spf13/viper => ./viper\n"

func cobraViperFixtureFiles() map[string]string {
	return map[string]string{
		"go.mod": cobraViperFixtureModule,
		"cobra/go.mod": "module github.com/spf13/cobra\n\ngo 1.25.0\n",
		"cobra/cobra.go": `package cobra

type Command struct {
	Use string
	RunE func(*Command, []string) error
}

func (c *Command) AddCommand(children ...*Command) {}
`,
		"viper/go.mod": "module github.com/spf13/viper\n\ngo 1.25.0\n",
		"viper/viper.go": `package viper

type Viper struct{}

type Option interface{ apply(*Viper) }

type delimiter string

func (delimiter) apply(*Viper) {}

var global = New()

func New() *Viper { return &Viper{} }

func NewWithOptions(options ...Option) *Viper { return &Viper{} }

func KeyDelimiter(value string) Option { return delimiter(value) }

func GetViper() *Viper { return global }

func Reset() { global = New() }

func GetString(key string) string { return global.GetString(key) }

func Set(key string, value any) { global.Set(key, value) }

func (*Viper) GetString(key string) string { return key }

func (*Viper) Set(key string, value any) {}
`,
	}
}

func TestPackageLevelCobraCommandReportsSharedCommands(t *testing.T) {
	t.Parallel()

	files := cobraViperFixtureFiles()
	files["cmd/root.go"] = `package cmd

import "github.com/spf13/cobra"

var rootCmd = &cobra.Command{Use: "app"} //@ diag

var (
	serveCmd = &cobra.Command{Use: "serve"} //@ diag
	count int
)

var plain cobra.Command //@ diag

var _ = &cobra.Command{}

var build = NewRootCommand

func NewRootCommand() *cobra.Command {
	command := &cobra.Command{Use: "app"}
	command.AddCommand(&cobra.Command{Use: "serve"})
	return command
}

func init() {
	rootCmd.AddCommand(serveCmd)
	_, _, _ = plain, count, build
}
`
	findings := runToolingFixture(t, "package-level-cobra-command", files)
	requireToolingFinding(
		t,
		findings,
		"cmd/root.go:5",
		"package-level cobra.Command rootCmd is shared by every execution and test; build commands in a constructor function",
		"rootCmd",
	)
}

func TestViperGlobalInstanceReportsSingletonCalls(t *testing.T) {
	t.Parallel()

	files := cobraViperFixtureFiles()
	files["config/config.go"] = `package config

import "github.com/spf13/viper"

func Load() string {
	viper.Set("a", 1) //@ diag
	_ = viper.GetViper() //@ diag
	instance := viper.NewWithOptions(viper.KeyDelimiter("::"))
	instance.Set("a", 1)
	read := viper.GetString //@ diag
	_ = read
	viper.Reset() //@ diag
	return viper.GetString("a") //@ diag
}
`
	findings := runToolingFixture(t, "viper-global-instance", files)
	requireToolingFinding(
		t,
		findings,
		"config/config.go:6",
		"viper.Set uses Viper's global instance; pass a *viper.Viper built with viper.New",
		"viper.Set",
	)
}

func TestViperGlobalInstanceNeedsTheViperType(t *testing.T) {
	t.Parallel()

	runToolingFixture(
		t,
		"viper-global-instance",
		map[string]string{
			"go.mod": cobraViperFixtureModule,
			"cobra/go.mod": "module github.com/spf13/cobra\n\ngo 1.25.0\n",
			"cobra/cobra.go": "package cobra\n",
			"viper/go.mod": "module github.com/spf13/viper\n\ngo 1.25.0\n",
			"viper/viper.go": "package viper\n\nfunc GetString(key string) string { return key }\n",
			"config/config.go": "package config\n\nimport \"github.com/spf13/viper\"\n\nvar _ = viper.GetString(\"a\")\n",
		},
	)
}

func TestCobraViperRulesRejectUnexpectedInput(t *testing.T) {
	t.Parallel()

	for _, rule := range
		[]rules.TypesRule{
			rules.NewPackageLevelCobraCommandRule().(rules.TypesRule),
			rules.NewViperGlobalInstanceRule().(rules.TypesRule),
		} {
		if _, err := rule.RunTypes(nil, nil); err == nil {
			t.Fatalf("%s accepted a missing context", rule.Metadata().ID)
		}
	}
}
