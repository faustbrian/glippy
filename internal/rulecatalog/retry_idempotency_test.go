package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
)

const idempotencyPreamble = `package sample

import (
	"bytes"
	"context"
	"crypto/rand"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const keyHeader = "X-Idempotency-Key"

type ids struct{}

func (ids) NewUUID() string { return "id" }

func token() string {
	value := make([]byte, 8)
	_, _ = rand.Read(value)
	return string(value)
}

var _ = []any{bytes.NewReader, url.Values{}, strconv.Itoa, time.Now, context.Background}
`

func TestNonIdempotentRetryReportsKeylessPostsAndPatches(t *testing.T) {
	t.Parallel()

	input := idempotencyPreamble +
		`
func posted(ctx context.Context, client *http.Client, endpoint string, body []byte) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		request, requestErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if requestErr != nil {
			return requestErr
		}
		request.Header.Set("Content-Type", "application/json")
		if _, err = client.Do(request); err == nil {
			return nil
		}
	}
	return err
}

func patched(client *http.Client, endpoint string) error {
	request, err := http.NewRequest("PATCH", endpoint, nil)
	if err != nil {
		return err
	}
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err != nil {
			continue
		}
		return response.Body.Close()
	}
	return nil
}

func clientPost(client *http.Client, endpoint string, values url.Values) error {
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := client.Post(endpoint, "text/plain", nil); err == nil {
			return nil
		}
		if _, err := client.PostForm(endpoint, values); err == nil {
			return nil
		}
	}
	return nil
}

func form(endpoint string, values url.Values) error {
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := http.PostForm(endpoint, values); err == nil {
			return nil
		}
	}
	return nil
}
`
	result := runRetryLoopFiles(
		t,
		"non-idempotent-retry",
		map[string]string{
			"sample.go": input,
			"sample_test.go": `package sample

import (
	"net/http"
	"testing"
)

func TestPost(t *testing.T) {
	for {
		if _, err := http.Post("https://example.com", "text/plain", nil); err == nil {
			return
		}
	}
}
`,
		},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"non-idempotent-retry",
		"non-idempotent-retry",
		[]string{
			"client.Do(request)",
			"client.Do(request)",
			`client.Post(endpoint, "text/plain", nil)`,
			"http.PostForm(endpoint, values)",
		},
	)
	if result.Files[0].Diagnostics[1].Message !=
		"client.Do retries a PATCH request without an idempotency key, so a retry after a timeout can apply it twice" {
		t.Fatalf("non-idempotent-retry message = %#v", result.Files[0].Diagnostics[1])
	}
}

func TestNonIdempotentRetryAcceptsKeysAndIdempotentMethods(t *testing.T) {
	t.Parallel()

	input := idempotencyPreamble +
		`
func keyed(ctx context.Context, client *http.Client, endpoint, key string) error {
	for attempt := 0; attempt < 3; attempt++ {
		request, _ := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
		request.Header.Set("Idempotency-Key", key)
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func keyedByIndex(client *http.Client, endpoint, key string) error {
	request, _ := http.NewRequest(http.MethodPost, endpoint, nil)
	request.Header[keyHeader] = []string{key}
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func put(client *http.Client, endpoint string) error {
	request, _ := http.NewRequest(http.MethodPut, endpoint, nil)
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func variableMethod(client *http.Client, method, endpoint string) error {
	request, _ := http.NewRequest(method, endpoint, nil)
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func fromHelper(client *http.Client, build func() *http.Request) error {
	request := build()
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func otherCall(client *http.Client, endpoint string) error {
	request, _ := http.NewRequest(http.MethodPost, endpoint, nil)
	_ = request
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := client.Get(endpoint); err == nil {
			return nil
		}
	}
	return nil
}

func derivedRequest(ctx context.Context, client *http.Client, template *http.Request) error {
	request := template.WithContext(ctx)
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func inlineRequest(ctx context.Context, client *http.Client, template *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := client.Do(template.WithContext(ctx)); err == nil {
			return nil
		}
	}
	return nil
}

func rangedPost(endpoint string) error {
	for range 3 {
		if _, err := http.Post(endpoint, "text/plain", nil); err == nil {
			return nil
		}
	}
	return nil
}

func get(endpoint string) error {
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := http.Get(endpoint); err == nil {
			return nil
		}
	}
	return nil
}

func literalRequest(client *http.Client, endpoint string) error {
	request := &http.Request{Method: http.MethodPost}
	_ = endpoint
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func posted() error {
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := http.Post("https://example.com", "text/plain", nil); err == nil {
			return nil
		}
	}
	return nil
}
`
	result := runRetryLoopRule(t, "non-idempotent-retry", input)
	// The last function is the only report: http.Post without a key.
	assertRuleRanges(
		t,
		input,
		result,
		"non-idempotent-retry",
		"non-idempotent-retry",
		[]string{`http.Post("https://example.com", "text/plain", nil)`},
	)
}

// uuidStub stands in for github.com/google/uuid.
const uuidStub = `package uuid

type UUID [16]byte

func New() UUID { return UUID{} }

func NewString() string { return "" }

func MustParse(string) UUID { return UUID{} }

func (UUID) String() string { return "" }
`

const perAttemptPreamble = `package sample

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"example.com/retry/ulid/v2"
	"example.com/retry/uuid"
	"example.com/retry/v"
	"example.com/retry/valid"
)

type ids struct{}

func (ids) NewUUID() string { return "id" }

func (ids) GetUUID() string { return "id" }

type keyStore struct{}

func (keyStore) GetOrCreate(_ string, create func() string) string { return create() }

var _ = []any{
	rand.Text,
	strconv.Itoa,
	time.Now,
	uuid.New,
	ulid.Make,
	v.New,
	valid.New,
	cmp.Or[string],
	hex.EncodeToString,
	fmt.Sprint,
	new(sync.Map),
}
`

func runPerAttempt(t *testing.T, input string, test string) analysis.PackageResult {
	t.Helper()
	return runRetryLoopFiles(
		t,
		"idempotency-key-per-attempt",
		map[string]string{
			"sample.go": input,
			"sample_test.go": test,
			"uuid/uuid.go": uuidStub,
			"ulid/v2/ulid.go": "package ulid\n\ntype ULID [16]byte\n\nfunc Make() ULID { return ULID{} }\n\nfunc (ULID) String() string { return \"\" }\n",
			"v/v.go": "package v\n\nfunc New() string { return \"\" }\n",
			"valid/valid.go": "package valid\n\nfunc New() string { return \"\" }\n",
		},
	)
}

const perAttemptTestFile = `package sample

import (
	"net/http"
	"testing"

	"example.com/retry/uuid"
)

func TestKeys(t *testing.T) {
	var client *http.Client
	request, _ := http.NewRequest(http.MethodPost, "https://example.com", nil)
	for {
		request.Header.Set("Idempotency-Key", uuid.NewString())
		if _, err := client.Do(request); err == nil {
			return
		}
	}
}
`

func TestIdempotencyKeyPerAttemptReportsKeysGeneratedInTheLoop(t *testing.T) {
	t.Parallel()

	input := perAttemptPreamble +
		`
func direct(client *http.Client, request *http.Request, generator ids) error {
	for attempt := 0; attempt < 3; attempt++ {
		request.Header.Set("Idempotency-Key", generator.NewUUID())
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func throughLocal(client *http.Client, request *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
		key := rand.Text()
		request.Header.Add("X-Idempotency-Key", key)
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func clocked(client *http.Client, request *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
		{
			stamp := time.Now().UnixNano()
			request.Header["Idempotency-Key"] = []string{strconv.FormatInt(stamp, 10)}
		}
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func literal(client *http.Client, request *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
	labeled:
		request.Header = http.Header{"Content-Type": {"text/plain"}, "Idempotency-Key": {uuid.NewString()}}
		_ = attempt
		if false {
			goto labeled
		}
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func formatted(client *http.Client, request *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
		request.Header.Set("Idempotency-Key", fmt.Sprintf("op-%s", hex.EncodeToString([]byte(uuid.NewString()))))
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func versioned(client *http.Client, request *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
		request.Header.Set("Idempotency-Key", ulid.Make().String())
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}
`
	result := runPerAttempt(t, input, perAttemptTestFile)
	assertRuleRanges(
		t,
		input,
		result,
		"idempotency-key-per-attempt",
		"idempotency-key-per-attempt",
		[]string{
			`request.Header.Set("Idempotency-Key", generator.NewUUID())`,
			`request.Header.Add("X-Idempotency-Key", key)`,
			`request.Header["Idempotency-Key"] = []string{strconv.FormatInt(stamp, 10)}`,
			`"Idempotency-Key": {uuid.NewString()}`,
			`request.Header.Set("Idempotency-Key", fmt.Sprintf("op-%s", hex.EncodeToString([]byte(uuid.NewString()))))`,
			`request.Header.Set("Idempotency-Key", ulid.Make().String())`,
		},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"the idempotency key is generated again on every attempt, so the server sees each retry of client.Do as a new request" {
		t.Fatalf(
			"idempotency-key-per-attempt message = %#v",
			result.Files[0].Diagnostics[0],
		)
	}
}

func TestIdempotencyKeyPerAttemptAcceptsKeysCreatedOnce(t *testing.T) {
	t.Parallel()

	input := perAttemptPreamble +
		`
func before(client *http.Client, request *http.Request) error {
	key := uuid.New()
	for attempt := 0; attempt < 3; attempt++ {
		request.Header.Set("Idempotency-Key", key.String())
		request.Header.Set("Idempotency-Key", uuid.MustParse("x").String())
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func firstAttempt(client *http.Client, request *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
		if attempt == 0 {
			request.Header.Set("Idempotency-Key", uuid.NewString())
		}
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func lazy(client *http.Client, request *http.Request, stored *string) error {
	for attempt := 0; attempt < 3; attempt++ {
		key := *stored
		if key == "" {
			key = uuid.NewString()
			*stored = key
		}
		request.Header.Set("Idempotency-Key", key)
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func getOrCreate(client *http.Client, request *http.Request, keys keyStore) error {
	for attempt := 0; attempt < 3; attempt++ {
		request.Header.Set("Idempotency-Key", keys.GetOrCreate("op", func() string { return uuid.NewString() }))
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func lookedUp(client *http.Client, request *http.Request, generator ids) error {
	for attempt := 0; attempt < 3; attempt++ {
		request.Header.Set("Idempotency-Key", generator.GetUUID())
		request.Header.Set("Idempotency", uuid.NewString())
		request.Header.Set("X-Request-Id", uuid.NewString())
		request.Header.Set("Idempotency-Key", valid.New()+v.New())
		request.Header.Set(http.CanonicalHeaderKey("Idempotency-Key"), "fixed")
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func goroutine(client *http.Client, request *http.Request, body []byte) error {
	for attempt := 0; attempt < 3; attempt++ {
		go func() {
			request.Header.Set("Idempotency-Key", uuid.NewString())
		}()
		var key string
		key = "fixed"
		request.Header.Set("Idempotency-Key", key)
		request.Header.Set("Idempotency-Key", strconv.Itoa(len(body)))
		request.Header = http.Header{"Idempotency-Key": {"fixed"}}
		_ = http.Header{}
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func rangedKey(client *http.Client, request *http.Request) error {
	for range 3 {
		request.Header.Set("Idempotency-Key", uuid.NewString())
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func eager(client *http.Client, request *http.Request, keys *sync.Map) error {
	for attempt := 0; attempt < 3; attempt++ {
		request.Header.Set("Idempotency-Key", cmp.Or(request.Header.Get("Idempotency-Key"), uuid.NewString()))
		actual, _ := keys.LoadOrStore("op", uuid.NewString())
		request.Header.Set("Idempotency-Key", actual.(string))
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func notRetry(client *http.Client, request *http.Request) {
	for {
		request.Header.Set("Idempotency-Key", uuid.NewString())
		_, _ = client.Do(request)
	}
}
`
	assertNoRetryDiagnostics(
		t,
		"idempotency-key-per-attempt",
		input,
		runPerAttempt(t, input, perAttemptTestFile),
	)
}
