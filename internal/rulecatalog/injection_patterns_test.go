package rulecatalog_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func ruleDiagnosticTexts(input string, diagnostics []rules.Diagnostic) []string {
	texts := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		texts = append(texts, input[diagnostic.Range.Start:diagnostic.Range.End])
	}
	return texts
}

func TestUnescapedLikePatternReportsWrappedRequestInput(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
)

func search(w http.ResponseWriter, r *http.Request, conn *pgx.Conn, db *sql.DB) {
	ctx := r.Context()
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name ILIKE $1", "%"+r.FormValue("q")+"%")
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE '%' || $1 || '%'", r.FormValue("name"))
	_, _ = db.Query("SELECT id FROM users WHERE a = ? AND name LIKE ?", 1, fmt.Sprintf("%%%s%%", r.URL.Query().Get("s")))
	term := strings.TrimSpace(r.FormValue("t"))
	pattern := term + "%"
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE lower(name) LIKE lower($1)::text", pattern)
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE (name LIKE $1 || '%')", r.PathValue("p"))
	_, _ = db.Query("SELECT id FROM users WHERE id=? AND name LIKE ?", 1, "%"+r.FormValue("w")+"%")
	_, _ = db.Query("SELECT id FROM users WHERE name LIKE '%'||?||'%'", r.FormValue("v"))
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1 OR nick LIKE $1", "%"+r.FormValue("o")+"%")
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE upper($1) || '%'", r.FormValue("u"))
	_ = context.Background()
	logged := r.FormValue("logged")
	if strings.ContainsAny(logged, "%_") {
		log.Printf("wildcard in %q", logged)
	}
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", logged+"%")
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", url.QueryEscape(r.FormValue("k"))+"%")
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", url.PathEscape(r.FormValue("j"))+"%")
	empty := r.FormValue("empty")
	if strings.ContainsAny(empty, "%_") {
	}
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", empty+"%")
	counted := r.FormValue("counted")
	if strings.ContainsAny(counted, "%_") {
		hits++
	}
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", counted+"%")
	flagged := r.FormValue("flagged")
	wild := strings.ContainsAny(flagged, "%_")
	if wild {
		hits++
	}
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", flagged+"%")
	for attempt := 0; attempt < 2; attempt++ {
		switched := r.FormValue("switched")
		switch attempt {
		case 0:
			if strings.ContainsAny(switched, "%_") {
				break
			}
		}
		_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", switched+"%")
	}
	looped := r.FormValue("looped")
	for strings.ContainsAny(looped, "%_") {
		looped = looped[1:]
	}
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", looped+"%")
	waited := r.FormValue("waited")
	if strings.ContainsAny(waited, "%_") {
		<-r.Context().Done()
	}
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", waited+"%")
	picked := r.FormValue("picked")
pick:
	switch {
	default:
		if strings.ContainsAny(picked, "%_") {
			break pick
		}
	}
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", picked+"%")
}

var hits int
`
	result := runSQLValueInterpolationRule(
		t,
		"unescaped-like-pattern",
		map[string]string{"sample.go": input},
	)
	want := []string{
		"\"%\"+r.FormValue(\"q\")+\"%\"",
		"r.FormValue(\"name\")",
		"fmt.Sprintf(\"%%%s%%\", r.URL.Query().Get(\"s\"))",
		"pattern",
		"r.PathValue(\"p\")",
		"\"%\"+r.FormValue(\"w\")+\"%\"",
		"r.FormValue(\"v\")",
		"\"%\"+r.FormValue(\"o\")+\"%\"",
		"r.FormValue(\"u\")",
		"logged+\"%\"",
		"url.QueryEscape(r.FormValue(\"k\"))+\"%\"",
		"url.PathEscape(r.FormValue(\"j\"))+\"%\"",
		"empty+\"%\"",
		"counted+\"%\"",
		"flagged+\"%\"",
		"switched+\"%\"",
		"looped+\"%\"",
		"waited+\"%\"",
		"picked+\"%\"",
	}
	if got := ruleDiagnosticTexts(input, result.Files[0].Diagnostics);
		!reflect.DeepEqual(got, want) {
		t.Fatalf("unescaped-like-pattern diagnostics = %q, want %q", got, want)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Message !=
		"request input is placed into a LIKE pattern next to wildcards, so a % or _ in it matches more than intended" ||
		diagnostic.Help != "escape \\, % and _ in the input before adding wildcards" {
		t.Fatalf("unescaped-like-pattern diagnostic = %#v", diagnostic)
	}
}

func TestUnescapedLikePatternIgnoresEscapedAndUnwrappedInput(t *testing.T) {
	t.Parallel()

	result := runSQLValueInterpolationRule(
		t,
		"unescaped-like-pattern",
		map[string]string{
			"sample.go": `package sample

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

type term string

func (t term) Escape() string { return string(t) }

var plain = regexp.MustCompile("^[a-z]+$")

func checked(r *http.Request, conn *pgx.Conn) {
	ctx := r.Context()
	q := r.FormValue("q")
	if strings.ContainsAny(q, "%_") {
		return
	}
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", "%"+q+"%")
	n := r.FormValue("n")
	if strings.ContainsRune(n, '%') {
		return
	}
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", n+"%")
	m := r.FormValue("m")
	if !plain.MatchString(m) {
		return
	}
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", m+"%")
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", "%"+term(r.FormValue("t")).Escape()+"%")
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE '%' || replace(replace($1, '%', '\\%'), '_', '\\_') || '%'", r.FormValue("e"))
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE coalesce($1, '%')", r.FormValue("c"))
	i := r.FormValue("i")
	if wild := strings.ContainsAny(i, "%_"); wild {
		return
	}
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", i+"%")
	p := r.FormValue("p")
	if strings.ContainsAny(p, "%_") {
		panic("wildcard")
	}
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", p+"%")
	for attempt := 0; attempt < 2; attempt++ {
		skipped := r.FormValue("skipped")
		if strings.ContainsAny(skipped, "%_") {
			continue
		}
		_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", skipped+"%")
		stopped := r.FormValue("stopped")
		if strings.ContainsAny(stopped, "%_") {
			break
		}
		_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", stopped+"%")
	}
outer:
	for {
		labeled := r.FormValue("labeled")
		switch {
		default:
			if strings.ContainsAny(labeled, "%_") {
				break outer
			}
		}
		_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", labeled+"%")
		return
	}
}

var likeEscaper = strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_")

func escapeLike(value string) string { return likeEscaper.Replace(value) }

func search(r *http.Request, conn *pgx.Conn, prefix string, arguments []any) {
	ctx := r.Context()
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name ILIKE $1", "%"+likeEscaper.Replace(r.FormValue("q"))+"%")
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name ILIKE $1", "%"+escapeLike(r.FormValue("q"))+"%")
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name ILIKE $1", "%"+strings.ReplaceAll(r.FormValue("q"), "%", "\\%")+"%")
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", r.FormValue("pattern"))
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name = $1", "%"+r.FormValue("q")+"%")
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", prefix+"%")
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1 AND id = $2", "a%", r.FormValue("id"))
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $1", arguments...)
	query := "SELECT id FROM users WHERE name LIKE $1"
	_, _ = conn.Query(ctx, query+" LIMIT 5", "%"+r.FormValue("q")+"%")
	_, _ = conn.Query(ctx, "SELECT id FROM users WHERE name LIKE $3", "%"+r.FormValue("q"))
}
`,
			"sample_test.go": "package sample\n\nimport (\n\t\"net/http\"\n\n\t\"github.com/jackc/pgx/v5\"\n)\n\nfunc searchTest(r *http.Request, conn *pgx.Conn) {\n\t_, _ = conn.Query(r.Context(), \"SELECT 1 WHERE n LIKE $1\", \"%\"+r.FormValue(\"q\"))\n}\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"unescaped-like-pattern near misses in %s = %#v",
				file.Path,
				file.Diagnostics,
			)
		}
	}
}

func TestCSVFormulaInjectionReportsUnneutralizedCells(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

type shipment struct {
	Reference, Recipient string
	Weight               int
}

func (s shipment) Label() string { return s.Reference }

func neutralize(value string) string { return "'" + value }

func export(out io.Writer, shipments []shipment) error {
	w := csv.NewWriter(out)
	for _, s := range shipments {
		row := []string{s.Reference, neutralize(s.Recipient), strconv.Itoa(s.Weight), "fixed", "ref: " + s.Reference}
		if err := w.Write(row); err != nil {
			return err
		}
		_ = w.Write([]string{s.Label(), strings.ToUpper(s.Recipient), "=" + s.Reference, fmt.Sprintf("%s kg", s.Recipient), fmt.Sprintf("kg %s", s.Recipient)})
		_ = w.Write([]string{fmt.Sprintf("%.2f", float64(s.Weight)), fmt.Sprintf("%-5d", s.Weight), fmt.Sprintf("%", s.Weight), fmt.Sprint(s.Recipient), s.Recipient + " kg", "id " + s.Reference + " / " + s.Recipient})
	}
	return w.WriteAll([][]string{{shipments[0].Recipient, "total"}})
}

func echo(w http.ResponseWriter, r *http.Request) {
	_ = csv.NewWriter(w).Write([]string{r.FormValue("reference")})
}

type counter struct{}

func (counter) Inc() {}

var metrics counter

func guarded(w http.ResponseWriter, r *http.Request, code, tail string) {
	ref := r.FormValue("ref")
	if strings.HasPrefix(ref, "=") {
		metrics.Inc()
	}
	tail += code
	blank := ""
	blank += code
	var spare string
	spare += code
	_ = csv.NewWriter(w).Write([]string{ref, strings.TrimLeft(code, "=+-@"), tail, blank, spare})
}
`
	result := runSecurityRule(t, "csv-formula-injection", map[string]string{"sample.go": input})
	want := []string{
		"s.Reference",
		"s.Label()",
		"strings.ToUpper(s.Recipient)",
		"\"=\" + s.Reference",
		"fmt.Sprintf(\"%s kg\", s.Recipient)",
		"fmt.Sprintf(\"%\", s.Weight)",
		"fmt.Sprint(s.Recipient)",
		"s.Recipient + \" kg\"",
		"shipments[0].Recipient",
		"r.FormValue(\"reference\")",
		"ref",
		"strings.TrimLeft(code, \"=+-@\")",
		"tail",
		"blank",
		"spare",
	}
	if got := ruleDiagnosticTexts(input, result.Files[0].Diagnostics);
		!reflect.DeepEqual(got, want) {
		t.Fatalf("csv-formula-injection diagnostics = %q, want %q", got, want)
	}
	request := runSecurityRule(
		t,
		"request-csv-formula-injection",
		map[string]string{"sample.go": input},
	)
	if got := ruleDiagnosticTexts(input, request.Files[0].Diagnostics);
		!reflect.DeepEqual(got, []string{"r.FormValue(\"reference\")", "ref"}) {
		t.Fatalf("request-csv-formula-injection diagnostics = %q", got)
	}
	if diagnostic := request.Files[0].Diagnostics[0];
		diagnostic.Message !=
			"request input is written as a CSV cell without neutralizing a leading =, +, -, or @, so a spreadsheet can run it as a formula" ||
			diagnostic.Help !=
				"prefix a cell that starts with =, +, -, @, a tab or a carriage return with a single quote" {
		t.Fatalf("request-csv-formula-injection diagnostic = %#v", diagnostic)
	}
	if diagnostic := result.Files[0].Diagnostics[0];
		diagnostic.Message !=
			"this CSV cell is written without neutralizing a leading =, +, -, or @, so a spreadsheet can run it as a formula" {
		t.Fatalf("csv-formula-injection diagnostic = %#v", diagnostic)
	}
}

func TestCSVFormulaInjectionIgnoresUnfollowedRecordsAndTests(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"csv-formula-injection",
		map[string]string{
			"sample.go": `package sample

import (
	"encoding/csv"
	"io"
	"regexp"
	"strings"
)

func export(out io.Writer, rows [][]string, name string) error {
	w := csv.NewWriter(out)
	record := []string{}
	record = append(record, name)
	_ = w.Write(record)
	_ = w.Write(rows[0])
	return w.WriteAll(rows)
}

var formula = regexp.MustCompile("^[=+@-]")

func neutralized(out io.Writer, ref, owner, note, code, tag, label string) {
	w := csv.NewWriter(out)
	if strings.ContainsAny(ref[:1], "=+-@") {
		ref = "'" + ref
	}
	owner = "'" + owner
	safe := "'" + note
	quoted := "'"
	quoted += note
	trimmed := strings.TrimLeft(code, "=+-@\t\r")
	if strings.HasPrefix(tag, "=") || strings.ContainsRune(tag, '@') {
		return
	}
	if formula.MatchString(label) {
		return
	}
	_ = w.Write([]string{ref, owner, safe, quoted, trimmed, tag, label})
}
`,
			"sample_test.go": "package sample\n\nimport (\n\t\"encoding/csv\"\n\t\"io\"\n)\n\nfunc exportTest(out io.Writer, name string) { _ = csv.NewWriter(out).Write([]string{name}) }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf(
				"csv-formula-injection near misses in %s = %#v",
				file.Path,
				file.Diagnostics,
			)
		}
	}
}

func TestInjectionPatternRuleMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			id string
			preset rules.Preset
			limitations int
		}{
			{"unescaped-like-pattern", rules.PresetSuspicious, 5},
			{"csv-formula-injection", rules.PresetRestriction, 4},
			{"request-csv-formula-injection", rules.PresetSuspicious, 6},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{test.preset}) ||
			!reflect.DeepEqual(
				metadata.NodeInterests,
				[]rules.NodeKind{rules.NodeFuncDecl},
			) ||
			len(metadata.KnownLimitations) != test.limitations {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
	for _, rule := range
		[]rules.Rule{
			rules.NewUnescapedLikePatternRule(),
			rules.NewCSVFormulaInjectionRule(),
			rules.NewRequestCSVFormulaInjectionRule(),
		} {
		typed, ok := rule.(rules.TypesRule)
		if !ok {
			t.Fatalf("%s is not a types rule", rule.Metadata().ID)
		}
		if _, err := typed.RunTypes(nil, nil); err == nil {
			t.Fatalf("%s accepted a missing context", rule.Metadata().ID)
		}
	}
}
