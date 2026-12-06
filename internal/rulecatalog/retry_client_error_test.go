package rulecatalog_test

import "testing"

const clientErrorPreamble = `package sample

import (
	"context"
	"errors"
	"net/http"
	"time"
)

type sender struct{}

func (sender) send() (int, error) { return 200, nil }

func (sender) sendCode() (statusCode int, attempts int, err error) { return 200, 1, nil }

func retryableStatus(int) bool { return true }

func (sender) run() (exitCode int, err error) { return 0, nil }

func shouldRetry(*http.Response) bool { return false }

var retryableStatuses = map[int]bool{503: true}

type decoder struct{}

func (decoder) Decode(any) error { return nil }

var _ = []any{context.Background, time.Sleep, errors.Is}
`

func TestRetryOnClientErrorReportsRetried4xxResponses(t *testing.T) {
	t.Parallel()

	input := clientErrorPreamble +
		`
func successBelow400(client *http.Client, request *http.Request) (*http.Response, error) {
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err == nil && response.StatusCode < 400 {
			return response, nil
		}
		time.Sleep(time.Second)
	}
	return nil, nil
}

func continueOn4xx(client *http.Client, request *http.Request) (*http.Response, error) {
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err != nil {
			continue
		}
		if response.StatusCode >= 400 {
			continue
		}
		return response, nil
	}
	return nil, nil
}

func helperStatus(c sender) error {
	for attempt := 0; attempt < 3; attempt++ {
		status, err := c.send()
		if err == nil && status == http.StatusOK {
			return nil
		}
		if attempt >= 2 {
			return err
		}
	}
	return nil
}

func tagSwitch(client *http.Client, request *http.Request) error {
retry:
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err != nil {
			continue
		}
		switch response.StatusCode {
		case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			continue retry
		case http.StatusOK:
		default:
			continue
		}
		return nil
	}
	return nil
}

func derived(client *http.Client, request *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err != nil {
			continue
		}
		code := response.StatusCode
		if code/100 != 2 && !(code <= 299) && code > 299 && code+1 > 0 {
			continue
		}
		return nil
	}
	return nil
}

func cancellable(ctx context.Context, client *http.Client, request *http.Request) error {
	for {
		response, err := client.Do(request)
		if err == nil && response.StatusCode-200 < 100 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func named(c sender) error {
	for attempt := 0; attempt < 3; attempt++ {
		statusCode, _, err := c.sendCode()
		if err == nil && (statusCode == 200 || statusCode == 201) {
			return nil
		}
	}
	return nil
}

func conflict(client *http.Client, request *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err == nil &&
			(response.StatusCode < 400 || response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusNotFound) {
			return nil
		}
	}
	return nil
}

func cancelChecked(ctx context.Context, client *http.Client, request *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err == nil && response.StatusCode < 400 {
			return nil
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, ctx.Err()) {
			return err
		}
	}
	return nil
}
`
	result := runRetryLoopRule(t, "retry-on-client-error", input)
	assertRuleRanges(
		t,
		input,
		result,
		"retry-on-client-error",
		"retry-on-client-error",
		[]string{
			"client.Do(request)",
			"client.Do(request)",
			"c.send()",
			"client.Do(request)",
			"client.Do(request)",
			"client.Do(request)",
			"c.sendCode()",
			"client.Do(request)",
			"client.Do(request)",
		},
	)
	want := map[int]string{
		0: "client.Do is retried after a 400 response, which fails the same way again",
		7: "client.Do is retried after a 422 response, which fails the same way again",
	}
	for index, message := range want {
		if result.Files[0].Diagnostics[index].Message != message {
			t.Fatalf(
				"retry-on-client-error diagnostic[%d] = %#v",
				index,
				result.Files[0].Diagnostics[index],
			)
		}
	}
}

func TestRetryOnClientErrorAcceptsTransientOnlyRetries(t *testing.T) {
	t.Parallel()

	input := clientErrorPreamble +
		`
func transientOnly(client *http.Client, request *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err == nil && response.StatusCode < 500 && response.StatusCode != http.StatusTooManyRequests {
			return nil
		}
	}
	return nil
}

func rateLimitOnly(c sender) error {
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		status, err := c.send()
		if err == nil && status < 400 {
			return nil
		}
		if err == nil {
			lastErr = nil
		} else {
			lastErr = err
		}
		if err == nil && status != http.StatusTooManyRequests {
			return lastErr
		}
	}
	return lastErr
}

func classified(client *http.Client, request *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err == nil && response.StatusCode < 400 {
			return nil
		}
		if err == nil && !retryableStatus(response.StatusCode) {
			return nil
		}
	}
	return nil
}

func tagless(client *http.Client, request *http.Request) (*http.Response, error) {
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err != nil {
			continue
		}
		switch {
		case response.StatusCode >= 500:
			continue
		case response.StatusCode == http.StatusTooManyRequests:
			continue
		}
		return response, nil
	}
	return nil, nil
}

func switchBreak(client *http.Client, request *http.Request) (*http.Response, error) {
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err != nil {
			continue
		}
		switch response.StatusCode {
		case http.StatusServiceUnavailable:
			continue
		default:
			break
		}
		return response, nil
	}
	return nil, nil
}

func unknownCase(client *http.Client, request *http.Request, retryOn int) (*http.Response, error) {
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err != nil {
			continue
		}
		switch response.StatusCode {
		case retryableStatusCode(response):
			continue
		}
		_ = retryOn
		return response, nil
	}
	return nil, nil
}

func retryableStatusCode(*http.Response) int { return 503 }

func rangedStatus(client *http.Client, request *http.Request) error {
	for range 3 {
		response, err := client.Do(request)
		if err == nil && response.StatusCode < 400 {
			return nil
		}
	}
	return nil
}

func transientNil(client *http.Client, request *http.Request) (*http.Response, error) {
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err != nil {
			continue
		}
		if response == nil {
			continue
		}
		if response.StatusCode >= 500 || response.StatusCode == http.StatusTooManyRequests {
			continue
		}
		return response, nil
	}
	return nil, nil
}

func lookupTable(client *http.Client, request *http.Request) (*http.Response, error) {
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err != nil {
			continue
		}
		if retryableStatuses[response.StatusCode] {
			continue
		}
		return response, nil
	}
	return nil, nil
}

func helperDecision(client *http.Client, request *http.Request) (*http.Response, error) {
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err != nil {
			continue
		}
		retry := shouldRetry(response)
		if !retry {
			return response, nil
		}
	}
	return nil, nil
}

func earlierCheck(client *http.Client, request *http.Request, body decoder) error {
	for attempt := 0; attempt < 3; attempt++ {
		response, _ := client.Do(request)
		if response.StatusCode >= 400 && response.StatusCode < 500 {
			return nil
		}
		if err := body.Decode(response); err == nil && response.StatusCode == http.StatusOK {
			return nil
		}
	}
	return nil
}

func exitCodes(c sender) error {
	for attempt := 0; attempt < 3; attempt++ {
		exitCode, err := c.run()
		if err == nil && exitCode == 0 {
			return nil
		}
	}
	return nil
}

func plainError(client *http.Client, request *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := client.Do(request); err == nil {
			return nil
		}
	}
	return nil
}

func reassigned(client *http.Client, request *http.Request) error {
	for attempt := 0; attempt < 3; attempt++ {
		response, err := client.Do(request)
		if err == nil && response.StatusCode < 400 {
			return nil
		}
		response = nil
		_ = response
	}
	return nil
}

func reassignedInit(c sender) error {
	for attempt := 0; attempt < 3; attempt++ {
		status, err := c.send()
		if err == nil && status < 400 {
			return nil
		}
		if status, err = c.send(); err == nil {
			return nil
		}
		_ = status
	}
	return nil
}

func counted(c sender) error {
	for attempt := 0; attempt < 3; attempt++ {
		status, err := c.send()
		if err == nil && status < 400 {
			return nil
		}
		status++
	}
	return nil
}

func innerLoop(c sender, items []int) error {
	for attempt := 0; attempt < 3; attempt++ {
		status, err := c.send()
		if err == nil && status < 400 {
			return nil
		}
		for range items {
		}
	}
	return nil
}

func jumped(c sender) error {
	for attempt := 0; attempt < 3; attempt++ {
		status, err := c.send()
		if err == nil && status < 400 {
			return nil
		}
		goto done
	}
done:
	return nil
}

func statusBound(c sender) error {
	var status int
	var err error
	for status < 400 {
		status, err = c.send()
		if err == nil && status == 200 {
			return nil
		}
	}
	return err
}

func exitsOn4xx(c sender) error {
	for attempt := 0; attempt < 3; attempt++ {
		status, err := c.send()
		if err == nil && status < 400 {
			return nil
		}
	labeled:
		{
			if status >= 400 && status < 500 {
				panic("client error")
			}
		}
		goto labeled
	}
	return nil
}

func breaks(c sender) error {
	for attempt := 0; attempt < 3; attempt++ {
		status, err := c.send()
		if err == nil && status < 400 {
			return nil
		}
		if status >= 400 {
			break
		}
	}
	return nil
}

func switched(c sender, limit int, name string) error {
	for attempt := 0; attempt < 3; attempt++ {
		var status, err = c.send()
		if err == nil && status < 400 {
			return nil
		}
		if name == "x" {
			_ = name
		}
		switch {
		case limit > 3:
			return err
		case attempt > limit:
			return err
		case status >= 400:
			return err
		}
	}
	return nil
}

func defaulted(c sender, limit int) error {
	for attempt := 0; attempt < 3; attempt++ {
		status, err := c.send()
		if err == nil && status < 400 {
			return nil
		}
		if err != nil {
			continue
		} else if false || status >= 400 {
			switch {
			case limit > 3:
				return err
			default:
				return err
			}
		}
	}
	return nil
}

func remainder(c sender) error {
	for attempt := 0; attempt < 3; attempt++ {
		status, err := c.send()
		if err == nil && status < 400 {
			return nil
		}
		if status%100 == 7 {
			_ = status
		}
	}
	return nil
}

func exact(c sender) error {
	for attempt := 0; attempt < 3; attempt++ {
		status, err := c.send()
		if err == nil && status < 400 {
			return nil
		}
		switch status {
		case 400, 404, 409, 422:
			return err
		}
	}
	return nil
}

func switchInit(c sender) error {
	for attempt := 0; attempt < 3; attempt++ {
		status, err := c.send()
		if err == nil && status < 400 {
			return nil
		}
		switch status, err = c.send(); status {
		}
	}
	return nil
}

func branching(c sender) error {
	for attempt := 0; attempt < 3; attempt++ {
		status, err := c.send()
		if err == nil && status < 400 {
			return nil
		}
		if attempt == 0 {
		}
		if attempt == 1 {
		}
		if attempt == 2 {
		}
		if attempt == 3 {
		}
		if attempt == 4 {
		}
		if attempt == 5 {
		}
		if attempt == 6 {
		}
		if attempt == 7 {
		}
		if attempt == 8 {
		}
		if status != 0 {
			return err
		}
	}
	return nil
}
`
	assertNoRetryDiagnostics(
		t,
		"retry-on-client-error",
		input,
		runRetryLoopRule(t, "retry-on-client-error", input),
	)
}
