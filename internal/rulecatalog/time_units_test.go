package rulecatalog_test

import (
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// durationcheckFixture is the durationcheck linter's fixture package a,
// importing its package b; each "// want" line must be reported.
const durationcheckFixture = "package a\n\nimport (\n\t\"example.com/annotated/b\"\n\t\"time\"\n)\n\nconst (\n\ttimeout = 10 * time.Second\n\tfoo     = 10\n)\n\ntype myStruct struct {\n\tfieldA int\n\tfieldB time.Duration\n\tfieldC *int\n}\n\nfunc validCases() {\n\ty := 10\n\tms := myStruct{fieldA: 10, fieldB: 10 * time.Second, fieldC: func(v int) *int { return &v }(10)}\n\tintArr := []int{1}\n\n\t_ = time.Second * 30\n\n\t_ = time.Duration(10) * time.Second\n\n\t_ = time.Second * time.Duration(10)\n\n\t_ = time.Duration(10+20*5) * time.Second\n\n\t_ = time.Second * time.Duration(10+20*5)\n\n\t_ = time.Duration((foo + 20)) * time.Second\n\n\t_ = time.Second * time.Duration((foo + 20))\n\n\t_ = 2 * 24 * time.Hour\n\n\t_ = time.Hour * 2 * 24\n\n\t_ = -1 * time.Hour\n\n\t_ = time.Hour * -1\n\n\t_ = time.Duration(y) * time.Second\n\n\t_ = time.Second * time.Duration(y)\n\n\t_ = time.Duration(someDurationMillis()) * time.Millisecond\n\n\t_ = time.Millisecond * time.Duration(someDurationMillis())\n\n\t_ = time.Duration(*somePointerDurationMillis()) * time.Millisecond\n\n\t_ = time.Millisecond * time.Duration(*somePointerDurationMillis())\n\n\t_ = timeout / time.Millisecond\n\n\t_ = foo * time.Second\n\n\t_ = time.Second * foo\n\n\t_ = time.Duration(ms.fieldA) * time.Second\n\n\t_ = time.Second * time.Duration(ms.fieldA)\n\n\t_ = time.Duration(*ms.fieldC) * time.Second\n\n\t_ = time.Second * time.Duration(*ms.fieldC)\n\n\t_ = b.SomeInt * time.Second\n\n\t_ = time.Second * b.SomeInt\n\n\t_ = time.Duration(intArr[0]) * time.Second\n\n\t_ = time.Duration(y) * 24 * time.Hour\n\n\tx := time.Second\n\tx *= time.Duration(5)\n}\n\nfunc invalidCases() {\n\tx := 30 * time.Second\n\tms := myStruct{fieldA: 10, fieldB: 10 * time.Second}\n\ttdArr := []time.Duration{1}\n\n\t_ = x * time.Second // want `Multiplication of durations`\n\n\t_ = time.Second * x // want `Multiplication of durations`\n\n\t_ = timeout * time.Millisecond // want `Multiplication of durations`\n\n\t_ = someDuration() * time.Second // want `Multiplication of durations`\n\n\t_ = time.Millisecond * someDuration() // want `Multiplication of durations`\n\n\t_ = *somePointerDuration() * time.Second // want `Multiplication of durations`\n\n\t_ = time.Millisecond * *somePointerDuration() // want `Multiplication of durations`\n\n\t_ = (30 * time.Second) * time.Millisecond // want `Multiplication of durations`\n\n\t_ = time.Millisecond * (30 * time.Second) // want `Multiplication of durations`\n\n\t_ = time.Millisecond * time.Second * 1 // want `Multiplication of durations`\n\n\t_ = 1 * time.Second * (time.Second) // want `Multiplication of durations`\n\n\t_ = ms.fieldB * time.Second // want `Multiplication of durations`\n\n\t_ = time.Second * ms.fieldB // want `Multiplication of durations`\n\n\t_ = b.SomeDuration * time.Second // want `Multiplication of durations`\n\n\t_ = time.Second * b.SomeDuration // want `Multiplication of durations`\n\n\t_ = time.Duration(tdArr[0]) * time.Second // want `Multiplication of durations`\n\n\tx *= time.Second // want `Multiplication of durations`\n\n\tx *= time.Duration(5) * time.Second // want `Multiplication of durations`\n}\n\nfunc someDuration() time.Duration {\n\treturn 10 * time.Second\n}\n\nfunc someDurationMillis() int {\n\treturn 10\n}\n\nfunc somePointerDuration() *time.Duration {\n\tv := 10 * time.Second\n\treturn &v\n}\n\nfunc somePointerDurationMillis() *int {\n\tv := 10\n\treturn &v\n}\n"

const durationcheckFixtureLibrary = "package b\n\nimport \"time\"\n\nconst (\n\tSomeInt      = 10\n\tSomeDuration = 1 * time.Second\n)\n"

func TestDurationTimesDurationMatchesDurationcheckFixture(t *testing.T) {
	t.Parallel()

	got, want, messages := runAnnotatedRule(
		t,
		"duration-times-duration",
		map[string]string{
			"a/a.go": strings.ReplaceAll(durationcheckFixture, "// want", "//@ diag"),
			"b/b.go": durationcheckFixtureLibrary,
		},
	)
	if len(want) != 18 || !reflect.DeepEqual(got, want) {
		t.Fatalf("duration-times-duration lines = %v, want %v (%v)", got, want, messages)
	}
	if message := messages["a/a.go:89"];
		message !=
			"x * time.Second multiplies two time.Duration values, so the result is in nanoseconds squared | x * time.Second" {
		t.Fatalf("binary message = %q", message)
	}
	if message := messages["a/a.go:121"];
		message !=
			"x * time.Second multiplies two time.Duration values, so the result is in nanoseconds squared | x *= time.Second" {
		t.Fatalf("assignment message = %q", message)
	}
}

func TestDurationTimesDurationNearMisses(t *testing.T) {
	t.Parallel()

	input := `package pkg

import (
	clock "time"
)

type seconds = clock.Duration

type config struct {
	Timeout clock.Duration
	Retries int
	TimeoutSeconds clock.Duration
	Timeout_secs clock.Duration
	RetryMin clock.Duration
	RetryMins clock.Duration
	PollSec clock.Duration
	SentMicroSec clock.Duration
}

const timeoutSeconds = 2 * clock.Second

const retries clock.Duration = 3

func use(c config, d clock.Duration, s seconds, values []clock.Duration, boxed any) {
	_ = c.Timeout * clock.Second //@ diag
	_ = clock.Duration(c.Timeout) * clock.Second //@ diag conversion of a duration
	_ = s * d //@ diag alias
	_ = clock.Duration(c.Retries) * clock.Second
	_ = clock.Duration(float64(c.Retries) * 1.5) * clock.Second
	_ = d * 2
	_ = d / clock.Second
	_ = (d + clock.Second - 1) / clock.Second * clock.Second // rounds up to whole seconds
	_ = d / 2 * clock.Second //@ diag halving keeps the unit
	_ = d + clock.Second
	_ = values[0] * clock.Second //@ diag index
	_ = boxed.(clock.Duration) * clock.Second //@ diag assertion
	_ = clock.Duration(len(values)) * d
	_ = c.Retries * 2
	var n int64 = 3
	n *= 2
	d *= 2
	a, b := d, d
	a, b = a*2, b*2
	_ = []clock.Duration{a, b}
	for _, milliseconds := range values {
		_ = milliseconds * clock.Millisecond // named count of the unit
		_ = clock.Second * milliseconds //@ diag the name gives another unit
	}
	_ = c.TimeoutSeconds * clock.Second
	_ = c.Timeout_secs * clock.Second
	_ = c.TimeoutSeconds * d //@ diag not a unit constant
	_ = c.TimeoutSeconds * clock.Minute //@ diag
	_ = retries * clock.Second
	_ = retries * d
	_ = clock.Duration(999) * d
	_ = clock.Microsecond * d //@ diag one microsecond is a duration
	_ = d * c.TimeoutSeconds.Abs() //@ diag a call
	_ = d * clock.Duration(1).Abs() //@ diag a call result
	_ = -clock.Duration(c.Retries) * clock.Second
	_ = -d * clock.Second //@ diag
	_ = timeoutSeconds * clock.Second //@ diag a constant is not a named count
	_ = clock.Second * clock.Second //@ diag
	var waitMilliSeconds, budgetPerSecond, ratePerMilliSeconds, timeoutSec, waitNanoSec clock.Duration
	_ = waitMilliSeconds * clock.Second //@ diag the name gives milliseconds
	_ = waitMilliSeconds * clock.Millisecond
	_ = budgetPerSecond * clock.Second //@ diag a rate
	_ = ratePerMilliSeconds * clock.Millisecond //@ diag a rate
	_ = c.RetryMin * clock.Minute //@ diag min is a minimum
	_ = timeoutSec * clock.Second
	_ = c.PollSec * clock.Second
	_ = c.RetryMins * clock.Minute
	_ = c.SentMicroSec * clock.Microsecond
	_ = c.SentMicroSec * clock.Second //@ diag microseconds
	_ = waitNanoSec * clock.Second //@ diag nanoseconds
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"duration-times-duration",
		map[string]string{"pkg.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("duration-times-duration lines = %v, want %v (%v)", got, want, messages)
	}
}

func TestUnixTimeUnitMismatchReportsUnitMismatches(t *testing.T) {
	t.Parallel()

	input := `package pkg

import (
	"math"
	"os"
	"time"
)

type event struct {
	TimestampMs int64
	SentMS int64
	Created int64 ` +
		"`json:\"created_ms\"`" +
		`
	Expires int64 ` +
		"`json:\"expires_seconds,omitempty\"`" +
		`
	Items int64
	Raw int64 ` +
		"`json:\"raw\"`" +
		`
	Unix int64
	ts int64
	SentMilliSeconds int64
	SentMSec int64
	sent_milli_seconds int64
	WaitUsec int64
	WaitNanoseconds int64
	Tagged int64 ` +
		"`json:\"unix\"`" +
		`
	TaggedUnderscore int64 ` +
		"`json:\"created_unix\"`" +
		`
	HTTPServerSec int64
}

type envelope struct {
	*event
}


func use(e event, env envelope, ms, sec, millis, elapsed_secs int64, t time.Time, createdAtUnix, unix int64, d time.Duration, x extra) {
	_ = time.Unix(e.TimestampMs, 0) //@ diag
	_ = time.Unix(e.SentMS, 0) //@ diag upper-case suffix
	_ = time.Unix(e.Created, 0) //@ diag json tag
	_ = time.Unix(env.Created, 0) //@ diag promoted through a pointer
	_ = time.Unix(ms, 0) //@ diag
	_ = time.Unix(millis, 0x0) //@ diag
	_ = time.Unix((t.UnixMilli()), 0) //@ diag
	_ = time.Unix(int64(e.TimestampMs), 0) //@ diag conversion
	_ = time.UnixMilli(e.Expires) //@ diag
	_ = time.UnixMilli(sec) //@ diag
	_ = time.UnixMilli(elapsed_secs) //@ diag snake case
	_ = time.UnixMilli(t.Unix()) //@ diag
	_ = time.UnixMilli(createdAtUnix) //@ diag
	_ = time.Unix(e.SentMilliSeconds, 0) //@ diag split milli and seconds
	_ = time.Unix(e.SentMSec, 0) //@ diag
	_ = time.Unix(e.sent_milli_seconds, 0) //@ diag
	_ = time.UnixMilli(e.SentMilliSeconds)
	_ = time.Unix(e.WaitUsec, 0)
	_ = time.Unix(e.WaitNanoseconds, 0)
	_ = time.UnixMilli(e.Tagged)
	_ = time.UnixMilli(e.TaggedUnderscore)
	_ = time.UnixMilli(e.HTTPServerSec) //@ diag
	_ = time.Unix(e.Items, 0)
	_ = time.Unix(e.Raw, 0)
	_ = time.Unix(e.Unix, 0)
	_ = time.Unix(unix, 0)
	_ = time.Unix(e.ts, 0)
	_ = time.Unix(ms/1000, 0)
	_ = time.Unix(ms, 5)
	_ = time.Unix(ms, sec)
	_ = time.UnixMilli(ms)
	_ = time.Unix(sec, 0)
	_ = time.Unix(t.UnixNano(), 0)
	_ = time.Unix(int64(t.YearDay()), 0)
	_ = time.Unix(int64(d.Seconds()), 0)
	_ = time.Unix(d.Milliseconds(), 0)
	_ = time.UnixMicro(sec)
	_ = time.Now()
	_ = len("ms")
	_ = time.Unix(nowMillis(), 0)
	_ = time.Unix(e.millisAt(1), 0)
	_ = time.Unix(int64(os.Getpid()), 0)
	_ = time.Unix(math.MaxInt32, 0)
	_ = time.UnixMilli(x.SentMicroSec)
	_ = time.Unix(x.SentMicroSec, 0)
	_ = time.UnixMilli(x.SentNanoSec)
	_ = time.UnixMilli(x.wait_micro_secs)
	_ = time.Unix(x.CreatedUnix, 0) //@ diag the tag wins over Unix
	_ = time.UnixMilli(x.CreatedUnix)
	_ = time.UnixMilli(x.ExpiresUnix) //@ diag no tag unit, so Unix means seconds
	_ = time.UnixMilli(x.ExpiresSecUnix) //@ diag
}

type extra struct {
	SentMicroSec int64
	SentNanoSec int64
	wait_micro_secs int64
	CreatedUnix int64 ` +
		"`json:\"created_ms\"`" +
		`
	ExpiresUnix int64 ` +
		"`json:\"expires\"`" +
		`
	ExpiresSecUnix int64
}

func nowMillis() int64 { return 0 }

func (event) millisAt(int) int64 { return 0 }
`
	got, want, messages := runAnnotatedRule(
		t,
		"unix-time-unit-mismatch",
		map[string]string{"pkg.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unix-time-unit-mismatch lines = %v, want %v (%v)", got, want, messages)
	}
	for key, message := range
		map[string]string{
			"pkg.go:34": "time.Unix receives e.TimestampMs, which looks like milliseconds | time.Unix(e.TimestampMs, 0)",
			"pkg.go:42": "time.UnixMilli receives e.Expires, which looks like seconds | time.UnixMilli(e.Expires)",
		} {
		if messages[key] != message {
			t.Fatalf(
				"unix-time-unit-mismatch %s = %q, want %q",
				key,
				messages[key],
				message,
			)
		}
	}
}

func TestUnixTimeUnitMismatchFixesCompile(t *testing.T) {
	t.Parallel()

	input := `package sample

import clock "time"

type event struct {
	SentMs int64
	Expires int64 ` +
		"`json:\"expires_sec\"`" +
		`
}

func use(e event, t clock.Time) []clock.Time {
	return []clock.Time{
		clock.Unix(e.SentMs, 0),
		clock.Unix(t.UnixMilli(), 0),
		clock.UnixMilli(e.Expires),
		clock.UnixMilli(t. /* kept */ Unix()),
		clock.Unix(e.SentMs /* unit */, 0),
		(clock.Unix)(e.SentMs, 0),
	}
}
`
	want := `package sample

import clock "time"

type event struct {
	SentMs int64
	Expires int64 ` +
		"`json:\"expires_sec\"`" +
		`
}

func use(e event, t clock.Time) []clock.Time {
	return []clock.Time{
		clock.UnixMilli(e.SentMs),
		clock.UnixMilli(t.UnixMilli()),
		clock.Unix(e.Expires, 0),
		clock.Unix(t. /* kept */ Unix(), 0),
		clock.Unix(e.SentMs /* unit */, 0),
		clock.UnixMilli(e.SentMs),
	}
}
`
	result := runOnePedanticRule(t, "unix-time-unit-mismatch", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 6 {
		t.Fatalf("unix-time-unit-mismatch result = %#v", result)
	}
	withheld := result.Files[0].Diagnostics[4]
	if len(withheld.Fixes) != 0 ||
		!reflect.DeepEqual(
			withheld.WithheldFixes,
			[]rules.WithheldFix{
				{
					Name: "use-matching-unix-constructor",
					Reason: rules.FixWithheldComments,
					Message: "replacing this call would remove comments",
				},
			},
		) {
		t.Fatalf("withheld diagnostic = %#v", withheld)
	}
	for _, diagnostic := range
		append(result.Files[0].Diagnostics[:4:4], result.Files[0].Diagnostics[5]) {
		if len(diagnostic.Fixes) != 1 || diagnostic.Fixes[0].Safety != rules.FixSuggestion {
			t.Fatalf("unix-time-unit-mismatch fixes = %#v", diagnostic.Fixes)
		}
	}
	fixed := applyRuleFixes(t, input, result, "unix-time-unit-mismatch")
	if fixed != want {
		t.Fatalf("unix-time-unit-mismatch fixed source =\n%s", fixed)
	}
	// The fixed source type-checks; only the withheld call still reports.
	again := runOnePedanticRule(t, "unix-time-unit-mismatch", fixed)
	if len(again.Files) != 1 || len(again.Files[0].Diagnostics) != 1 {
		t.Fatalf("unix-time-unit-mismatch fixed result = %#v", again)
	}
}

func TestTimeUnitRulesMetadataAndContracts(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			id string
			interests []rules.NodeKind
			fixes int
		}{
			{
				id: "duration-times-duration",
				interests: []rules.NodeKind{
					rules.NodeBinaryExpr,
					rules.NodeAssignStmt,
				},
			},
			{
				id: "unix-time-unit-mismatch",
				interests: []rules.NodeKind{rules.NodeCallExpr},
				fixes: 1,
			},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			metadata.DefaultSeverity != rules.SeverityWarn ||
			!reflect.DeepEqual(
				metadata.Presets,
				[]rules.Preset{rules.PresetSuspicious},
			) ||
			metadata.Requirement != rules.RequireTypes ||
			!reflect.DeepEqual(metadata.NodeInterests, test.interests) ||
			metadata.RunOnGenerated ||
			len(metadata.Fixes) != test.fixes {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
	for _, rule := range
		[]rules.Rule{
			rules.NewDurationTimesDurationRule(),
			rules.NewUnixTimeUnitMismatchRule(),
		} {
		typed := rule.(rules.TypesRule)
		if findings, err := typed.RunTypes(nil, nil); err == nil || findings != nil {
			t.Fatalf("%s RunTypes(nil) = %v, %v", rule.Metadata().ID, findings, err)
		}
	}
	ctx := rules.NewTypesContext(
		nil,
		&ast.File{Name: ast.NewIdent("sample")},
		token.NewFileSet(),
		"",
		types.NewPackage("example.com/sample", "sample"),
		&types.Info{Types: map[ast.Expr]types.TypeAndValue{}},
		false,
		rules.OptionSet{},
		nil,
	)
	durationRule := rules.NewDurationTimesDurationRule().(rules.TypesRule)
	findings, err := durationRule.RunTypes(ctx, &ast.Ident{Name: "value"})
	if err == nil ||
		findings != nil ||
		!strings.Contains(err.Error(), "binary expression or assignment") {
		t.Fatalf("duration-times-duration RunTypes(ident) = %v, %v", findings, err)
	}
}

func BenchmarkDurationTimesDurationPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"duration-times-duration",
		"package sample\nimport \"time\"\nfunc Run(d time.Duration) time.Duration { return d * time.Second }\n",
	)
}

func BenchmarkUnixTimeUnitMismatchPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"unix-time-unit-mismatch",
		"package sample\nimport \"time\"\nfunc Run(ms int64) time.Time { return time.Unix(ms, 0) }\n",
	)
}
