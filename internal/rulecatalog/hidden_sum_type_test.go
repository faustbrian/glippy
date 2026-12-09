package rulecatalog_test

import (
	"path/filepath"
	"reflect"
	"testing"
)

const hiddenSumTypeModel = `package model

type Status string

const (
	Pending   Status = "pending"
	Completed Status = "completed"
	Failed    Status = "failed"
	Sent      Status = "sent"
	Cancelled Status = "cancelled"
)

type Payment struct {
	ID            string
	Status        Status
	TransactionID *string
	Error         *string
}

type Transfer struct {
	State     string
	Reference string
	Reason    string
	Attempts  int
}

func (t *Transfer) Settle(reference string) {
	t.State = "settled"
	t.Reference = reference
	t.Reason = ""
	t.Attempts++
}

func (t *Transfer) Reject(reason string) {
	t.State = "rejected"
	t.Reason = reason
	t.Reference = ""
}

type Code int

const (
	OK Code = iota
	NotFound
)

type Reply struct {
	Code    Code
	Body    []byte
	Missing string
	Meta    struct{ Hops [2]int }
}

func Build(found bool, body []byte, key string) Reply {
	var reply Reply
	if !found {
		reply.Code = NotFound
		reply.Missing = key
		return reply
	}
	reply.Code = OK
	reply.Body = body
	reply.Meta.Hops[0] = 1
	return reply
}

type Order struct {
	Status    Status
	SentAt *int
	Cancelled *int
}

func NewOrder() *Order { return &Order{Status: Pending} }

func (o *Order) Send(at int) {
	o.Status = Sent
	o.SentAt = &at
}

func (o *Order) Cancel(at int) {
	o.Status = Cancelled
	o.Cancelled = &at
}

type Shared struct {
	Status Status
	A      *int
	B      *int
}

type Single struct {
	Status Status
	Value  *int
}

type Pair struct {
	Status Status
	A      *int
	B      *int
}

type (
	Addressed  Pair
	Pointed    Pair
	Methods    Pair
	Reassigned Pair
	Switched   Pair
	Overlap    Pair
	Looping    Pair
	Looped     Pair
	Many       Pair
)

func (s Status) Valid() bool { return s != "" }

func (m *Methods) Reload() {}

func (m Methods) Valid() bool { return m.A != nil }

type Base struct{ Err *int }

type Result struct {
	Base
	Status Status
	Value  *int
}

type Log struct{ N int }

func (l *Log) Add(n int) { l.N += n }

type Logged struct {
	Status Status
	Log    Log
	Value  *int
}

type Built struct {
	Status Status
	A      *int
	B      *int
}

type Guarded struct {
	Status Status
	A      *int
	B      *int
}

type Branched struct {
	Status Status
	A      *int
	B      *int
}

type Flags struct {
	Status Status
	Retry  bool
	Count  int
	Window struct{ Size int }
	Tags   []string
}

type Sequenced struct {
	Status Status
	A      *int
	B      *int
}

type Label string

const OnlyLabel Label = "only"

type Near struct {
	Name  string
	Label Label
	Count int
	A     *int
	B     *int
}

type TestOnly struct {
	Status Status
	A      *int
	B      *int
}
`

const hiddenSumTypeService = `package service

import (
	"strings"

	"example.com/app/model"
)

var defaultPayment = model.Payment{Status: model.Pending, Error: nil}

var names = []string{"pending"}

func Start(id string) string {
	var builder strings.Builder
	builder.WriteString(id)
	type local struct {
		Status model.Status
		A, B   *int
	}
	_ = []local{{Status: model.Completed, A: new(int)}, {Status: model.Failed, B: new(int)}}
	item := local{}
	status := model.Completed
	_ = item.A != nil && status.Valid()
	return builder.String()
}

func Flagged() []model.Flags {
	return []model.Flags{
		{Status: model.Failed, Retry: true, Count: 0, Tags: []string{}},
		{Status: model.Completed, Retry: false, Count: 3, Window: struct{ Size int }{}, Tags: []string{}},
	}
}

func Nears(x, y int) []model.Near {
	return []model.Near{
		{Name: "second", Label: model.OnlyLabel, Count: 2, A: &x},
		{Name: "third", Label: "other", Count: 3, B: &y},
		{Name: "fourth", Label: "other", Count: 4, B: &y},
	}
}

func Manys(x, y int) []model.Many {
	return []model.Many{
		{Status: model.Pending, A: &x},
		{Status: model.Completed, A: &x},
		{Status: model.Failed, A: &x},
		{Status: model.Sent, A: &x},
		{Status: model.Cancelled, B: &y},
	}
}

func Overlaps(x, y int) []model.Overlap {
	return []model.Overlap{
		{Status: model.Pending, A: &x, B: &y},
		{Status: model.Completed, A: &x},
		{Status: model.Failed, B: &y},
	}
}

func Summarize(kinds []int, at int) model.Looping {
	var summary model.Looping
	for _, kind := range kinds {
		switch kind {
		case 1:
			summary.Status = model.Completed
			summary.A = &at
		default:
			summary.Status = model.Failed
			summary.B = &at
		}
	}
	return summary
}

func Items(kinds []int, at int) []model.Looped {
	items := []model.Looped{}
	for _, kind := range kinds {
		var item model.Looped
		if kind == 1 {
			item.Status = model.Completed
			item.A = &at
		} else {
			item.Status = model.Failed
			item.B = &at
		}
		items = append(items, item)
	}
	return items
}

func Results(v, w int) []model.Result {
	first := model.Result{Status: model.Completed, Value: &v}
	first.Err = &w
	second := model.Logged{Status: model.Completed, Value: &v}
	second.Log.Add(1)
	_ = []model.Logged{second, {Status: model.Failed, Log: model.Log{N: 1}}}
	return []model.Result{first, {Status: model.Failed, Base: model.Base{Err: &w}}}
}

func Sequence(x, y int) model.Sequenced {
	var value model.Sequenced
	value.Status = model.Completed
	value.A = &x
	value.Status = model.Failed
	value.B = &y
	return value
}

func Complete(id, tx string) model.Payment {
	return model.Payment{ID: id, Status: model.Completed, TransactionID: &tx}
}

func Fail(id, message string) *model.Payment {
	return &model.Payment{ID: id, Status: model.Failed, Error: &message}
}

func Shares(x, y int) []model.Shared {
	return []model.Shared{
		{Status: model.Completed, A: &x},
		{model.Failed, &x, &y},
	}
}

func Singles(x int) []model.Single {
	return []model.Single{{Status: model.Completed, Value: &x}, {Status: model.Failed}}
}

func Escapes(fill func(*model.Addressed), x, y int) []any {
	first := model.Addressed{Status: model.Completed}
	first.A = &x
	fill(&first)
	second := &model.Pointed{Status: model.Completed}
	second.A = &x
	keep(second)
	third := model.Methods{Status: model.Completed}
	third.A = &x
	third.Reload()
	_ = third.Valid()
	var fourth model.Reassigned
	fourth = reload()
	fourth.Status = model.Completed
	fourth.A = &x
	return []any{
		first,
		model.Addressed{Status: model.Failed, B: &y},
		second,
		model.Pointed{Status: model.Failed, B: &y},
		third,
		model.Methods{Status: model.Failed, B: &y},
		fourth,
		model.Reassigned{Status: model.Failed, B: &y},
	}
}

func keep(*model.Pointed) {}

func reload() model.Reassigned { return model.Reassigned{} }

func Builds(x, y int) (model.Built, model.Built) {
	var first = model.Built{Status: model.Completed}
	first.A = &x
	second := model.Built{}
	second.Status = model.Failed
	second.B = &y
	return first, second
}

func Guards(x, y int) ([]model.Guarded, []model.Switched) {
	return []model.Guarded{
			{Status: model.Completed, A: &x},
			{Status: model.Failed, B: &y},
		},
		[]model.Switched{
			{Status: model.Completed, A: &x},
			{Status: model.Failed, B: &y},
		}
}

func Describe(value model.Guarded, status model.Status) int {
	if value.Status == status {
		return 1
	}
	if value.Status == model.Completed && value.B != nil {
		return *value.B
	}
	return 0
}

func Switch(value model.Switched) int {
	switch value.Status {
	case model.Failed:
		return *value.A
	}
	return 0
}

func Branches(ok bool, x, y int) model.Branched {
	value := model.Branched{}
	if ok {
		value.Status = model.Completed
		value.A = &x
	} else {
		value.Status = model.Failed
		value.B = &y
	}
	return value
}

func Switches(kind int, x, y int) model.Branched {
	var value model.Branched
	switch kind {
	case 1:
		value.Status = model.Completed
		value.A = &x
		return value
	}
	value.Status = model.Failed
	value.B = &y
	return value
}

func Kinds(kind int, x, y int) model.Branched {
	var value model.Branched
	switch kind {
	case 1:
		value.Status = model.Completed
		value.A = &x
	default:
		value.Status = model.Failed
		value.B = &y
	}
	return value
}

func Selects(done <-chan struct{}, x, y int) model.Branched {
	var value model.Branched
	select {
	case <-done:
		value.Status = model.Failed
		value.B = &y
		return value
	default:
	}
	value.Status = model.Completed
	value.A = &x
	return value
}
`

func TestHiddenSumTypeReportsStatusDependentFields(t *testing.T) {
	t.Parallel()

	result := runModuleRuleFixture(
		t,
		"hidden-sum-type",
		map[string]string{
			"model/model.go": hiddenSumTypeModel,
			"service/service.go": hiddenSumTypeService,
			"service/service_test.go": "package service\n\nimport \"example.com/app/model\"\n\nvar fixtures = []model.TestOnly{{Status: model.Completed, A: new(int)}, {Status: model.Failed, B: new(int)}}\n",
		},
	)
	got := moduleRuleDiagnostics(t, result, "hidden-sum-type", hiddenSumTypeModel)
	want := []string{
		"model.go: Branched: Branched's Status decides which fields are set: A for Completed but not Failed; B for Failed but not Completed",
		"model.go: Built: Built's Status decides which fields are set: A for Completed but not Failed; B for Failed but not Completed",
		"model.go: Flags: Flags's Status decides which fields are set: Retry for Failed but not Completed; Count for Completed but not Failed",
		"model.go: Looped: Looped's Status decides which fields are set: A for Completed but not Failed; B for Failed but not Completed",
		"model.go: Many: Many's Status decides which fields are set: A for Completed or Failed or Pending or 1 more but not Cancelled; B for Cancelled but not Completed or Failed or Pending or 1 more",
		"model.go: Payment: Payment's Status decides which fields are set: TransactionID for Completed but not Failed or Pending; Error for Failed but not Completed or Pending",
		"model.go: Reply: Reply's Code decides which fields are set: Body for OK but not NotFound; Missing for NotFound but not OK; Meta for OK but not NotFound",
		"model.go: Transfer: Transfer's State decides which fields are set: Reference for \"settled\" but not \"rejected\"; Reason for \"rejected\" but not \"settled\"",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hidden-sum-type diagnostics =\n%q\nwant\n%q", got, want)
	}
}

func TestHiddenSumTypeSkipsIllTypedModules(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for name, content := range
		map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.25.0\n",
			"model/model.go": hiddenSumTypeModel,
			"service/service.go": hiddenSumTypeService,
			"broken/broken.go": "package broken\n\nimport \"example.com/app/model\"\n\nfunc Broken() model.Payment {\n\tvar payment model.Payment\n\tpayment.Error = missing\n\treturn model.Payment{Error: missing}\n}\n",
		} {
		writeFixture(t, filepath.Join(root, filepath.FromSlash(name)), content)
	}
	result := runModuleRuleIn(t, "hidden-sum-type", root, []string{"./..."}, false)
	if got := moduleRuleDiagnostics(t, result, "hidden-sum-type", hiddenSumTypeModel);
		len(got) != 0 {
		t.Fatalf("hidden-sum-type ill-typed diagnostics = %q", got)
	}
}

func TestHiddenSumTypeSkipsFileQueries(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for name, content := range
		map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.25.0\n",
			"model/model.go": hiddenSumTypeModel,
			"service/service.go": hiddenSumTypeService,
		} {
		writeFixture(t, filepath.Join(root, filepath.FromSlash(name)), content)
	}
	query := []string{"file=" + filepath.Join(root, "model", "model.go")}
	result := runModuleRuleIn(t, "hidden-sum-type", root, query, true)
	if got := moduleRuleDiagnostics(t, result, "hidden-sum-type", hiddenSumTypeModel);
		len(got) != 0 {
		t.Fatalf("hidden-sum-type file query diagnostics = %q", got)
	}
}
