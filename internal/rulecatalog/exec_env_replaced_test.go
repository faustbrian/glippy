package rulecatalog_test

import "testing"

func TestExecEnvReplacedReportsFreshEnvironments(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"os"
	"os/exec"
)

type runner struct{ command *exec.Cmd }

func literal() {
	command := exec.Command("make")
	command.Env = []string{"GOFLAGS=-mod=mod"}
	_ = command.Run()
}

func appended() {
	command := exec.Command("make")
	command.Env = append([]string{}, "LANG=C")
	_ = command.Run()
}

func appendedNil() {
	command := exec.Command("make")
	command.Env = append([]string(nil), "LANG=C", "PATH="+os.Getenv("PATH"))
	_ = command.Run()
}

func appendedMake() {
	command := exec.Command("make")
	command.Env = append(make([]string, 0, 2), "LANG=C")
	_ = command.Run()
}

func appendedLiteral() {
	command := exec.Command("make")
	command.Env = append([]string{"A=1"}, "B=2")
	_ = command.Run()
}

func composite() {
	command := &exec.Cmd{Path: "/usr/bin/make", Env: []string{"HOME=/tmp"}}
	_ = command.Run()
}

func field(r runner) {
	r.command.Env = []string{"TZ=UTC"}
}

func spreadLiteral() {
	command := exec.Command("make")
	command.Env = append([]string(nil), []string{"A=1"}...)
	command.Env = append([]string{"B=1"}, []string{}...)
}

func value() {
	var command exec.Cmd
	command.Env, command.Dir = ([]string{"X=1"}), "/"
}
`
	result := runOnePedanticRule(t, "exec-env-replaced", input)
	assertRuleRanges(
		t,
		input,
		result,
		"exec-env-replaced",
		"env-replaced",
		[]string{
			`[]string{"GOFLAGS=-mod=mod"}`,
			`append([]string{}, "LANG=C")`,
			`append([]string(nil), "LANG=C", "PATH="+os.Getenv("PATH"))`,
			`append(make([]string, 0, 2), "LANG=C")`,
			`append([]string{"A=1"}, "B=2")`,
			`[]string{"HOME=/tmp"}`,
			`[]string{"TZ=UTC"}`,
			`append([]string(nil), []string{"A=1"}...)`,
			`append([]string{"B=1"}, []string{}...)`,
			`([]string{"X=1"})`,
		},
	)
}

func TestExecEnvReplacedIgnoresInheritedEnvironments(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"os"
	"os/exec"
)

type config struct{ Env []string }

func environ() {
	command := exec.Command("make")
	command.Env = os.Environ()
	command.Env = append(os.Environ(), "LANG=C")
	command.Env = append(command.Environ(), "LANG=C")
	command.Env = nil
	command.Env = []string{}
	command.Env = make([]string, 0)
	command.Env = append([]string{})
	_ = command.Run()
}

func variable(extra []string) {
	command := exec.Command("make")
	env := []string{"LANG=C"}
	command.Env = env
	command.Env = append(extra, "LANG=C")
	command.Env = append(env, extra...)
	command.Env = append(copyEnv(nil), "LANG=C")
	command.Env = append(extra[:0], "LANG=C")
}

func multiple() (string, error) {
	command := exec.Command("make")
	command.Dir, _ = os.Getwd()
	output, err := command.Output()
	return string(output), err
}

func other() {
	var settings config
	settings.Env = []string{"LANG=C"}
	values := []string{"a"}
	values[0] = "b"
	_ = struct{ Env []string }{Env: []string{"LANG=C"}}
	_ = &exec.Cmd{Path: "/usr/bin/make", Env: os.Environ()}
	_ = exec.Cmd{Env: []string{}}
	_ = []string{"LANG=C"}
}

func notAppend() {
	command := exec.Command("make")
	command.Env = copyEnv([]string{}, "LANG=C")
}

func spread(command *exec.Cmd, n int) {
	command.Env = append([]string(nil), os.Environ()...)
	command.Env = append([]string{"LANG=C"}, command.Environ()...)
	command.Env = append(make([]string, 0, n), copyEnv(nil)...)
	command.Env = append([]string(nil), []string{}...)
	command.Env = append(os.Environ(), []string{"A=1"}...)
	command.Env = append(command.Environ(), []string{"A=1"}...)
	command.Env = append(append(os.Environ(), "X=1"), []string{"A=1"}...)
}

func copyEnv(base []string, values ...string) []string { return append(base, values...) }
`
	result := runOnePedanticRule(t, "exec-env-replaced", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("exec-env-replaced result = %#v", result.Files)
	}
}
