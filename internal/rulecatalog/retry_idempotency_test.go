package rulecatalog_test

import "testing"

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

func form(endpoint string, values url.Values) error {
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := http.PostForm(endpoint, values); err == nil {
			return nil
		}
	}
	return nil
}
`
	result := runRetryLoopRule(t, "non-idempotent-retry", input)
	assertRuleRanges(
		t,
		input,
		result,
		"non-idempotent-retry",
		"non-idempotent-retry",
		[]string{
			"client.Do(request)",
			"client.Do(request)",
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

func TestIdempotencyKeyPerAttemptReportsKeysGeneratedInTheLoop(t *testing.T) {
	t.Parallel()

	input := idempotencyPreamble +
		`
func direct(ctx context.Context, client *http.Client, request *http.Request, generator ids) error {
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
		request.Header.Add(keyHeader, key)
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func clocked(client *http.Client, request *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
		stamp := time.Now().UnixNano()
		request.Header["Idempotency-Key"] = []string{strconv.FormatInt(stamp, 10)}
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}
`
	result := runRetryLoopRule(t, "idempotency-key-per-attempt", input)
	assertRuleRanges(
		t,
		input,
		result,
		"idempotency-key-per-attempt",
		"idempotency-key-per-attempt",
		[]string{
			`request.Header.Set("Idempotency-Key", generator.NewUUID())`,
			`request.Header.Add(keyHeader, key)`,
			`request.Header["Idempotency-Key"] = []string{strconv.FormatInt(stamp, 10)}`,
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

	input := idempotencyPreamble +
		`
func before(client *http.Client, request *http.Request, generator ids) error {
	key := generator.NewUUID()
	for attempt := 0; attempt < 3; attempt++ {
		request.Header.Set("Idempotency-Key", key)
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func otherHeader(client *http.Client, request *http.Request, generator ids) error {
	for attempt := 0; attempt < 3; attempt++ {
		request.Header.Set("X-Request-Id", generator.NewUUID())
		request.Header.Set(http.CanonicalHeaderKey("Idempotency-Key"), "fixed")
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func literal(client *http.Client, request *http.Request, generator ids) error {
	for attempt := 0; attempt < 3; attempt++ {
		go func() {
			request.Header.Set("Idempotency-Key", generator.NewUUID())
		}()
		values := url.Values{}
		values.Set("idempotency", generator.NewUUID())
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func derivedKey(client *http.Client, request *http.Request, body []byte) error {
	for attempt := 0; attempt < 3; attempt++ {
		var key string
		key = "fixed"
		request.Header.Set("Idempotency-Key", key)
		request.Header.Set("Idempotency-Key", strconv.Itoa(len(body)))
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func notRetry(client *http.Client, request *http.Request, generator ids) {
	for {
		request.Header.Set("Idempotency-Key", generator.NewUUID())
		_, _ = client.Do(request)
	}
}
`
	assertNoRetryDiagnostics(
		t,
		"idempotency-key-per-attempt",
		input,
		runRetryLoopRule(t, "idempotency-key-per-attempt", input),
	)
}
