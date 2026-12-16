package models

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	htmltemplate "html/template"
	"io"
	"io/fs"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"text/template"
	"time"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/contracts"
)

// stdProbe pins one standard-library entry: the model it must decode to,
// and a call that shows the documented behavior the model encodes.
type stdProbe struct {
	model string
	probe func(t *testing.T)
}

// stdProbes has one probe per entry of data/std.toml.
// TestStandardLibraryModels fails when an entry has no probe or a probe no
// entry.
var stdProbes = map[string]stdProbe{
	"errors.New": {
		"0:non-nil",
		func(t *testing.T) {
			nonNil(t, errors.New(""))
		},
	},
	"fmt.Errorf": {
		"0:non-nil",
		func(t *testing.T) {
			nonNil(t, fmt.Errorf("%w", nil))
		},
	},
	"regexp.MustCompile": {
		"0:non-nil",
		func(t *testing.T) {
			nonNil(t, regexp.MustCompile(""))
		},
	},
	"context.Background": {
		"0:non-nil",
		func(t *testing.T) {
			nonNil(t, context.Background())
		},
	},
	"context.TODO": {
		"0:non-nil",
		func(t *testing.T) {
			nonNil(t, context.TODO())
		},
	},
	"net/http.Request.Context": {
		"0:non-nil",
		func(t *testing.T) {
			nonNil(t, new(http.Request).Context())
		},
	},
	"database/sql.DB.QueryRow": {
		"0:non-nil",
		func(t *testing.T) {
			nonNil(t, probeDB(t).QueryRow("failing query"))
		},
	},
	"database/sql.DB.QueryRowContext": {
		"0:non-nil",
		func(t *testing.T) {
			nonNil(t, probeDB(t).QueryRowContext(canceled(), "failing query"))
		},
	},
	"database/sql.Tx.QueryRow": {
		"0:non-nil",
		func(t *testing.T) {
			tx, err := probeDB(t).Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = tx.Rollback()
			}()
			nonNil(t, tx.QueryRow("failing query"))
		},
	},
	"encoding/json.NewDecoder": {
		"0:non-nil",
		func(t *testing.T) {
			nonNil(t, json.NewDecoder(strings.NewReader("")))
		},
	},
	"encoding/json.NewEncoder": {
		"0:non-nil",
		func(t *testing.T) {
			nonNil(t, json.NewEncoder(io.Discard))
		},
	},
	"bytes.NewBuffer": {
		"0:non-nil",
		func(t *testing.T) {
			nonNil(t, bytes.NewBuffer(nil))
		},
	},
	"strings.NewReader": {
		"0:non-nil",
		func(t *testing.T) {
			nonNil(t, strings.NewReader(""))
		},
	},
	"bufio.NewReader": {
		"0:non-nil",
		func(t *testing.T) {
			nonNil(t, bufio.NewReader(nil))
			panics(
				t,
				func() {
					bufio.NewReader((*bufio.Reader)(nil))
				},
			)
		},
	},
	"net/http.NewServeMux": {
		"0:non-nil",
		func(t *testing.T) {
			nonNil(t, http.NewServeMux())
		},
	},
	"context.WithCancel": {
		"0:non-nil 1:non-nil requires=0",
		func(t *testing.T) {
			panics(
				t,
				func() {
					_, cancel := context.WithCancel(nilContext)
					cancel()
				},
			)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			nonNil(t, ctx, cancel)
		},
	},
	"context.WithCancelCause": {
		"0:non-nil 1:non-nil requires=0",
		func(t *testing.T) {
			panics(
				t,
				func() {
					_, cancel := context.WithCancelCause(nilContext)
					cancel(nil)
				},
			)
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			nonNil(t, ctx, cancel)
		},
	},
	"context.WithTimeout": {
		"0:non-nil 1:non-nil requires=0",
		func(t *testing.T) {
			panics(
				t,
				func() {
					_, cancel := context.WithTimeout(nilContext, time.Hour)
					cancel()
				},
			)
			ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
			defer cancel()
			nonNil(t, ctx, cancel)
		},
	},
	"context.WithDeadline": {
		"0:non-nil 1:non-nil requires=0",
		func(t *testing.T) {
			panics(
				t,
				func() {
					_, cancel := context.WithDeadline(nilContext, time.Now())
					cancel()
				},
			)
			ctx, cancel := context.WithDeadline(context.Background(), time.Now())
			defer cancel()
			nonNil(t, ctx, cancel)
		},
	},
	"context.WithValue": {
		"0:non-nil requires=0,1",
		func(t *testing.T) {
			panics(
				t,
				func() {
					probeSink = context.WithValue(nilContext, probeKey{}, 1)
				},
			)
			panics(
				t,
				func() {
					probeSink = context.WithValue(
						context.Background(),
						nilKey,
						1,
					)
				},
			)
			nonNil(t, context.WithValue(context.Background(), probeKey{}, nil))
		},
	},
	"context.WithoutCancel": {
		"0:non-nil requires=0",
		func(t *testing.T) {
			panics(
				t,
				func() {
					probeSink = context.WithoutCancel(nilContext)
				},
			)
			nonNil(t, context.WithoutCancel(context.Background()))
		},
	},
	// N1: Join is as nil as its arguments; NilAway assumes it is never nil.
	"errors.Join": {
		"0:from-all-params(0)",
		func(t *testing.T) {
			if err := errors.Join(); err != nil {
				t.Errorf("errors.Join() = %v, want nil", err)
			}
			if err := errors.Join(nil, nil); err != nil {
				t.Errorf("errors.Join(nil, nil) = %v, want nil", err)
			}
			nonNil(t, errors.Join(nil, io.EOF))
		},
	},
	"text/template.Must": {
		"0:from-params(0)",
		func(t *testing.T) {
			if template.Must(nil, nil) != nil {
				t.Error("template.Must(nil, nil) is not nil")
			}
			panics(
				t,
				func() {
					template.Must(template.New(""), io.EOF)
				},
			)
		},
	},
	"html/template.Must": {
		"0:from-params(0)",
		func(t *testing.T) {
			if htmltemplate.Must(nil, nil) != nil {
				t.Error("template.Must(nil, nil) is not nil")
			}
			panics(
				t,
				func() {
					htmltemplate.Must(htmltemplate.New(""), io.EOF)
				},
			)
		},
	},
	"reflect.TypeOf": {
		"0:from-params(0)",
		func(t *testing.T) {
			if reflect.TypeOf(nil) != nil {
				t.Error("reflect.TypeOf(nil) is not nil")
			}
			nonNil(t, reflect.TypeOf((*int)(nil)))
		},
	},
	"errors.Unwrap": {
		"0:may-nil",
		func(t *testing.T) {
			if errors.Unwrap(io.EOF) != nil {
				t.Error("errors.Unwrap(io.EOF) is not nil")
			}
		},
	},
	"net/url.Parse": {
		"nil-error=0/1:non-nil/unknown",
		func(t *testing.T) {
			nilWithError(
				t,
				"url.Parse",
				func() (any, error) {
					return url.Parse("http://[::1")
				},
			)
			nilWithError(
				t,
				"url.Parse",
				func() (any, error) {
					return url.Parse("x#%zz")
				},
			)
			nonNilWithoutError(
				t,
				func() (any, error) {
					return url.Parse("")
				},
			)
		},
	},
	"net/url.ParseRequestURI": {
		"nil-error=0/1:non-nil/unknown",
		func(t *testing.T) {
			nilWithError(
				t,
				"url.ParseRequestURI",
				func() (any, error) {
					return url.ParseRequestURI("relative")
				},
			)
			nonNilWithoutError(
				t,
				func() (any, error) {
					return url.ParseRequestURI("/path")
				},
			)
		},
	},
	"net/http.NewRequest": {
		"nil-error=0/1:non-nil/unknown",
		func(t *testing.T) {
			nilWithError(
				t,
				"http.NewRequest",
				func() (any, error) {
					return http.NewRequest("bad method", "/", nil)
				},
			)
			nilWithError(
				t,
				"http.NewRequest",
				func() (any, error) {
					return http.NewRequest("GET", "http://[::1", nil)
				},
			)
			nonNilWithoutError(
				t,
				func() (any, error) {
					return http.NewRequest("GET", "/", nil)
				},
			)
		},
	},
	"net/http.NewRequestWithContext": {
		"nil-error=0/1:non-nil/unknown nil-error-only-if=0:non-nil",
		func(t *testing.T) {
			nilWithError(
				t,
				"http.NewRequestWithContext",
				func() (any, error) {
					return http.NewRequestWithContext(
						nilContext,
						"GET",
						"/",
						nil,
					)
				},
			)
			nonNilWithoutError(
				t,
				func() (any, error) {
					return http.NewRequestWithContext(
						context.Background(),
						"GET",
						"/",
						nil,
					)
				},
			)
		},
	},
	"net/http.Get": {
		"nil-error=0/1:non-nil/unknown",
		func(t *testing.T) {
			nilWithError(
				t,
				"http.Get",
				func() (any, error) {
					return http.Get("unsupported://host")
				},
			)
			server := httptest.NewServer(http.NotFoundHandler())
			defer server.Close()
			nonNilWithoutError(
				t,
				func() (any, error) {
					return closedResponse(http.Get(server.URL))
				},
			)
		},
	},
	"net/http.Client.Do": {
		"nil-error=0/1:non-nil/unknown",
		func(t *testing.T) {
			nilWithError(
				t,
				"Client.Do",
				func() (any, error) {
					return new(http.Client).Do(new(http.Request))
				},
			)
			client := &http.Client{
				Transport: roundTripper(
					func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusOK,
							Body: http.NoBody,
						}, nil
					},
				),
			}
			nonNilWithoutError(
				t,
				func() (any, error) {
					request, err := http.NewRequest(
						http.MethodGet,
						"http://example.invalid/",
						nil,
					)
					if err != nil {
						return nil, err
					}
					return closedResponse(client.Do(request))
				},
			)
		},
	},
	"os.Open": {
		"nil-error=0/1:non-nil/nil",
		func(t *testing.T) {
			missing := t.TempDir() + "/missing/file"
			nilWithError(
				t,
				"os.Open",
				func() (any, error) {
					return os.Open(missing)
				},
			)
			nonNilWithoutError(
				t,
				func() (any, error) {
					return closed(os.Open(os.DevNull))
				},
			)
		},
	},
	"os.Create": {
		"nil-error=0/1:non-nil/nil",
		func(t *testing.T) {
			directory := t.TempDir()
			nilWithError(
				t,
				"os.Create",
				func() (any, error) {
					return os.Create(directory + "/missing/file")
				},
			)
			nonNilWithoutError(
				t,
				func() (any, error) {
					return closed(os.Create(directory + "/file"))
				},
			)
		},
	},
	"os.OpenFile": {
		"nil-error=0/1:non-nil/nil",
		func(t *testing.T) {
			missing := t.TempDir() + "/missing/file"
			nilWithError(
				t,
				"os.OpenFile",
				func() (any, error) {
					return os.OpenFile(missing, os.O_RDONLY, 0)
				},
			)
			nonNilWithoutError(
				t,
				func() (any, error) {
					return closed(os.OpenFile(os.DevNull, os.O_RDONLY, 0))
				},
			)
		},
	},
	"database/sql.Open": {
		"nil-error=0/1:non-nil/unknown",
		func(t *testing.T) {
			nilWithError(
				t,
				"sql.Open",
				func() (any, error) {
					return sql.Open("glippy-unregistered-driver", "")
				},
			)
			nonNilWithoutError(
				t,
				func() (any, error) {
					db, err := sql.Open(probeDriverName, "")
					if err == nil {
						err = db.Close()
					}
					return db, err
				},
			)
		},
	},
	"database/sql.DB.BeginTx": {
		"nil-error=0/1:non-nil/unknown",
		func(t *testing.T) {
			nilWithError(
				t,
				"DB.BeginTx",
				func() (any, error) {
					return probeDB(t).BeginTx(canceled(), nil)
				},
			)
			nonNilWithoutError(
				t,
				func() (any, error) {
					tx, err := probeDB(t).BeginTx(context.Background(), nil)
					if err == nil {
						err = tx.Rollback()
					}
					return tx, err
				},
			)
		},
	},
	"database/sql.DB.QueryContext": {
		"nil-error=0/1:non-nil/unknown",
		func(t *testing.T) {
			nilWithError(
				t,
				"DB.QueryContext",
				func() (any, error) {
					return probeDB(
						t,
					).QueryContext(context.Background(), "failing query")
				},
			)
			nonNilWithoutError(
				t,
				func() (any, error) {
					rows, err := probeDB(
						t,
					).QueryContext(context.Background(), "empty query")
					if err == nil {
						err = rows.Close()
					}
					return rows, err
				},
			)
		},
	},
	"net.Dial": {
		"nil-error=0/1:non-nil/unknown",
		func(t *testing.T) {
			nilWithError(
				t,
				"net.Dial",
				func() (any, error) {
					return net.Dial("unknown-network", "")
				},
			)
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = listener.Close()
			}()
			nonNilWithoutError(
				t,
				func() (any, error) {
					connection, err := net.Dial("tcp", listener.Addr().String())
					if err == nil {
						err = connection.Close()
					}
					return connection, err
				},
			)
		},
	},
	"regexp.Compile": {
		"nil-error=0/1:non-nil/unknown",
		func(t *testing.T) {
			nilWithError(
				t,
				"regexp.Compile",
				func() (any, error) {
					//glippy:ignore invalid-regexp -- the probe needs a pattern Compile rejects
					return regexp.Compile("(")
				},
			)
			nonNilWithoutError(
				t,
				func() (any, error) {
					return regexp.Compile("")
				},
			)
		},
	},
	"sync.Map.Load": {
		"nil-error=0/1:unknown/nil",
		func(t *testing.T) {
			var values sync.Map
			if value, ok := values.Load("missing"); ok || value != nil {
				t.Errorf("Load(missing) = %v, %t, want nil, false", value, ok)
			}
			values.Store("stored nil", nil)
			if value, ok := values.Load("stored nil"); !ok || value != nil {
				t.Errorf("Load(stored nil) = %v, %t, want nil, true", value, ok)
			}
		},
	},
	"sync.Map.LoadAndDelete": {
		"nil-error=0/1:unknown/nil",
		func(t *testing.T) {
			var values sync.Map
			if value, loaded := values.LoadAndDelete("missing");
				loaded || value != nil {
				t.Errorf(
					"LoadAndDelete(missing) = %v, %t, want nil, false",
					value,
					loaded,
				)
			}
		},
	},
	"errors.As": {
		"requires=1 true-only-if=0:non-nil true-only-if=1:pointee-non-nil",
		func(t *testing.T) {
			panics(
				t,
				func() {
					errors.As(io.EOF, nilKey)
				},
			)
			var target *fs.PathError
			if errors.As(io.EOF, &target) || target != nil {
				t.Error("a miss set the target")
			}
			wrapped := fmt.Errorf("wrapped: %w", &fs.PathError{Op: "open"})
			if !errors.As(wrapped, &target) || target == nil {
				t.Error("a match left the target nil")
			}
			if errors.As(nil, &target) {
				t.Error("errors.As matched a nil error")
			}
		},
	},
	"errors.Is": {
		"true-only-if=0:non-nil(when-non-nil=1)",
		func(t *testing.T) {
			if errors.Is(nil, io.EOF) {
				t.Error("a nil error matched a non-nil target")
			}
			if !errors.Is(nil, nil) {
				t.Error("a nil error did not match a nil target")
			}
		},
	},
	"net/http.Handle": {
		"requires=1",
		func(t *testing.T) {
			panics(
				t,
				func() {
					http.Handle("/glippy-nil-handler-probe", nil)
				},
			)
		},
	},
	"net/http.HandleFunc": {
		"requires=1",
		func(t *testing.T) {
			panics(
				t,
				func() {
					http.HandleFunc("/glippy-nil-handler-probe", nil)
				},
			)
		},
	},
	"os/signal.Notify": {
		"requires=0",
		func(t *testing.T) {
			panics(
				t,
				func() {
					signal.Notify(nil, os.Interrupt)
				},
			)
		},
	},
	"encoding/json.Unmarshal": {
		"may-leave-nil=1",
		func(t *testing.T) {
			fields := map[string]int{"kept": 1}
			if err := json.Unmarshal([]byte("null"), &fields);
				err != nil || fields != nil {
				t.Errorf(
					"null left %v, error %v; want a nil map and no error",
					fields,
					err,
				)
			}
			value := new(int)
			if err := json.Unmarshal([]byte("null"), &value);
				err != nil || value != nil {
				t.Errorf(
					"null left %v, error %v; want a nil pointer and no error",
					value,
					err,
				)
			}
		},
	},
	"encoding/json.Decoder.Decode": {
		"may-leave-nil=0",
		func(t *testing.T) {
			fields := map[string]int{"kept": 1}
			err := json.NewDecoder(strings.NewReader("null")).Decode(&fields)
			if err != nil || fields != nil {
				t.Errorf(
					"null left %v, error %v; want a nil map and no error",
					fields,
					err,
				)
			}
		},
	},
	"io.Copy": {
		"requires=0,1",
		func(t *testing.T) {
			panics(
				t,
				func() {
					_, _ = io.Copy(io.Discard, nil)
				},
			)
			panics(
				t,
				func() {
					_, _ = io.Copy(nil, strings.NewReader("data"))
				},
			)
		},
	},
	"os.Exit": {
		"noreturn",
		func(t *testing.T) {
			noReturnInProcess(t, "os.Exit")
		},
	},
	"log.Fatal": {
		"noreturn",
		func(t *testing.T) {
			noReturnInProcess(t, "log.Fatal")
		},
	},
	"log.Fatalf": {
		"noreturn",
		func(t *testing.T) {
			noReturnInProcess(t, "log.Fatalf")
		},
	},
	"runtime.Goexit": {
		"noreturn",
		func(t *testing.T) {
			returned := make(chan bool, 1)
			go func() {
				defer func() {
					returned <- false
				}()
				runtime.Goexit()
				//glippy:ignore unreachable-code -- the probe proves Goexit never returns here
				returned <- true
			}()
			if <-returned {
				t.Error("runtime.Goexit returned")
			}
		},
	},
	"testing.TB.FailNow": {
		"noreturn",
		func(t *testing.T) {
			noReturnInProcess(t, "testing.TB.FailNow")
		},
	},
	"testing.TB.Fatal": {
		"noreturn",
		func(t *testing.T) {
			noReturnInProcess(t, "testing.TB.Fatal")
		},
	},
	"testing.TB.Fatalf": {
		"noreturn",
		func(t *testing.T) {
			noReturnInProcess(t, "testing.TB.Fatalf")
		},
	},
	"testing.TB.SkipNow": {
		"noreturn",
		func(t *testing.T) {
			noReturnInSubtest(
				t,
				func(tb testing.TB) {
					tb.SkipNow()
				},
			)
		},
	},
	"testing.TB.Skip": {
		"noreturn",
		func(t *testing.T) {
			noReturnInSubtest(
				t,
				func(tb testing.TB) {
					tb.Skip("probe")
				},
			)
		},
	},
	"testing.TB.Skipf": {
		"noreturn",
		func(t *testing.T) {
			noReturnInSubtest(
				t,
				func(tb testing.TB) {
					tb.Skipf("probe")
				},
			)
		},
	},
	"os.Stdin": {
		"global:non-nil",
		func(t *testing.T) {
			nonNil(t, os.Stdin)
		},
	},
	"os.Stdout": {
		"global:non-nil",
		func(t *testing.T) {
			nonNil(t, os.Stdout)
		},
	},
	"os.Stderr": {
		"global:non-nil",
		func(t *testing.T) {
			nonNil(t, os.Stderr)
		},
	},
}

// noReturnCalls are the calls a child test process makes; the parent
// checks that the code after each never ran.
var noReturnCalls = map[string]func(
	t *testing.T,
){
	"os.Exit": func(*testing.T) {
		os.Exit(3)
	},
	"log.Fatal": func(*testing.T) {
		log.Fatal("probe")
	},
	"log.Fatalf": func(*testing.T) {
		log.Fatalf("probe")
	},
	"testing.TB.FailNow": func(t *testing.T) {
		testing.TB(t).FailNow()
	},
	"testing.TB.Fatal": func(t *testing.T) {
		testing.TB(t).Fatal("probe")
	},
	"testing.TB.Fatalf": func(t *testing.T) {
		testing.TB(t).Fatalf("probe")
	},
}

const noReturnEnvironment = "GLIPPY_NILABILITY_NORETURN_PROBE"

// TestNoReturnProbeChild runs only inside the child process that
// noReturnInProcess starts.
func TestNoReturnProbeChild(t *testing.T) {
	call, found := noReturnCalls[os.Getenv(noReturnEnvironment)]
	if !found {
		t.Skip("runs only as a no-return probe child")
	}
	call(t)
	fmt.Println("probe call returned")
}

func noReturnInProcess(t *testing.T, symbol string) {
	t.Helper()
	command := exec.Command(os.Args[0], "-test.run=^TestNoReturnProbeChild$", "-test.count=1")
	command.Env = append(os.Environ(), noReturnEnvironment + "=" + symbol)
	output, err := command.CombinedOutput()
	if err == nil {
		t.Errorf("%s child exited successfully:\n%s", symbol, output)
	}
	if bytes.Contains(output, []byte("probe call returned")) {
		t.Errorf("%s returned:\n%s", symbol, output)
	}
}

// TestStandardLibraryModels pins every standard-library entry to its
// decoded model and runs its probe.
func TestStandardLibraryModels(t *testing.T) {
	t.Parallel()

	library, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	file := standardLibraryFile(t, library)
	models := make(map[string]string)
	for _, function := range file.Functions {
		models[function.Symbol] = describe(function)
	}
	for _, global := range file.Globals {
		models[global.Symbol] = "global:" + global.State.String()
	}
	for _, symbol := range slices.Sorted(maps.Keys(models)) {
		if _, found := stdProbes[symbol]; !found {
			t.Errorf("std entry %s has no probe", symbol)
		}
	}
	for _, symbol := range slices.Sorted(maps.Keys(stdProbes)) {
		probe := stdProbes[symbol]
		model, found := models[symbol]
		if !found {
			t.Errorf("probe %s names no std entry", symbol)
			continue
		}
		t.Run(
			symbol,
			func(t *testing.T) {
				if model != probe.model {
					t.Errorf("model = %q, want %q", model, probe.model)
				}
				probe.probe(t)
			},
		)
	}
}

// TestStandardLibraryModelsResolve resolves every entry against the
// standard library of the Go version running the test, so an entry whose
// symbol is gone or whose indexes no longer fit fails here instead of being
// skipped in a run.
func TestStandardLibraryModelsResolve(t *testing.T) {
	t.Parallel()

	library, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	file := standardLibraryFile(t, library)
	if !file.Range.Contains(runtime.Version()) {
		t.Fatalf("std file range %s excludes the running %s", file.Range, runtime.Version())
	}
	paths := make(map[string]bool)
	for _, symbol := range file.symbols() {
		paths[symbolPackage(symbol)] = true
	}
	loaded, err := packages.Load(
		&packages.Config{
			Mode: packages.NeedName | packages.NeedTypes | packages.NeedModule,
		},
		slices.Sorted(maps.Keys(paths))...,
	)
	if err != nil {
		t.Fatal(err)
	}
	environment := Environment{GoVersion: runtime.Version()}
	for _, package_ := range loaded {
		if len(package_.Errors) != 0 || package_.Module != nil {
			t.Fatalf(
				"package %s: errors %v, module %v",
				package_.PkgPath,
				package_.Errors,
				package_.Module,
			)
		}
		environment.Packages = append(
			environment.Packages,
			Package{Types: package_.Types, Standard: true},
		)
	}
	resolved := library.Resolve(environment)
	if statistics := resolved.Statistics(); statistics != (Statistics{}) {
		t.Fatalf("Resolve() statistics = %+v, want every entry resolved", statistics)
	}
	if want := len(file.Functions) + len(file.Globals); resolved.Len() != want {
		t.Fatalf("Resolve() bound %d entries, want %d", resolved.Len(), want)
	}
	count := len(file.Functions) + len(file.Globals)
	if count < 40 || count > 70 {
		t.Fatalf("std file has %d entries, want 40 to 70", count)
	}
}

// symbolPackage returns the standard-library package of a symbol, whose
// path elements hold no dots.
func symbolPackage(symbol string) string {
	slash := strings.LastIndexByte(symbol, '/')
	dot := strings.IndexByte(symbol[slash + 1:], '.')
	return symbol[:slash + 1 + dot]
}

func standardLibraryFile(t *testing.T, library *Library) File {
	t.Helper()
	for _, file := range library.Files() {
		if file.Module == StandardLibrary {
			return file
		}
	}
	t.Fatal("no standard-library model file")
	return File{}
}

// describe renders the nilability fields of one entry compactly.
func describe(function contracts.Function) string {
	var parts []string
	for _, result := range function.NilResults {
		part := strconv.Itoa(result.Result) + ":" + result.State.String()
		if len(result.Params) != 0 {
			part += "(" + joinInts(result.Params) + ")"
		}
		parts = append(parts, part)
	}
	for _, relation := range function.NilError {
		parts = append(
			parts,
			fmt.Sprintf(
				"nil-error=%d/%d:%s/%s",
				relation.Value,
				relation.Error,
				nilState(relation.WhenErrorNil),
				nilState(relation.WhenErrorNonNil),
			),
		)
	}
	if len(function.RequiresNonNil) != 0 {
		parts = append(parts, "requires=" + joinInts(function.RequiresNonNil))
	}
	if function.ReceiverRequiresNonNil {
		parts = append(parts, "receiver-requires")
	}
	if len(function.MayLeaveNil) != 0 {
		parts = append(parts, "may-leave-nil=" + joinInts(function.MayLeaveNil))
	}
	if function.NoReturn {
		parts = append(parts, "noreturn")
	}
	for _, conditions := range
		[]struct {
			name string
			values []contracts.ParamCondition
		}{
			{"returns-only-if", function.ReturnsOnlyIf},
			{"true-only-if", function.TrueOnlyIf},
			{"nil-error-only-if", function.NilErrorOnlyIf},
			{"assumes-only-if", function.AssumesOnlyIf},
		} {
		for _, condition := range conditions.values {
			parts = append(
				parts,
				fmt.Sprintf(
					"%s=%d:%s",
					conditions.name,
					condition.Param,
					condition.State,
				),
			)
			if condition.WhenNonNil != nil {
				parts[len(parts) - 1] += fmt.Sprintf(
					"(when-non-nil=%d)",
					*condition.WhenNonNil,
				)
			}
			if condition.Other != nil {
				parts[len(parts) - 1] += fmt.Sprintf("(other=%d)", *condition.Other)
			}
			if condition.When != "" {
				parts[len(parts) - 1] += fmt.Sprintf("(when=%s)", condition.When)
			}
		}
	}
	if function.WritesNothing {
		parts = append(parts, "writes-nothing")
	}
	return strings.Join(parts, " ")
}

func joinInts(values []int) string {
	text := make([]string, len(values))
	for index, value := range values {
		text[index] = strconv.Itoa(value)
	}
	return strings.Join(text, ",")
}

func nilState(state contracts.NilState) string {
	switch state {
	case contracts.NilStateNil:
		return "nil"
	case contracts.NilStateNonNil:
		return "non-nil"
	default:
		return "unknown"
	}
}

func nonNil(t *testing.T, values ...any) {
	t.Helper()
	for index, value := range values {
		if value == nil ||
			reflect.ValueOf(value).Kind() != reflect.Struct &&
				reflect.ValueOf(value).IsNil() {
			t.Errorf("value %d is nil", index)
		}
	}
}

func panics(t *testing.T, call func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Error("call did not panic")
		}
	}()
	call()
}

// nilWithError checks that a failing call returns a nil value with its error.
func nilWithError(t *testing.T, name string, call func() (any, error)) {
	t.Helper()
	value, err := call()
	if err == nil {
		t.Errorf("%s did not fail", name)
		return
	}
	if value != nil && !reflect.ValueOf(value).IsNil() {
		t.Errorf("%s returned non-nil %v with error %v", name, value, err)
	}
}

// nonNilWithoutError checks that a successful call returns a non-nil value.
func nonNilWithoutError(t *testing.T, call func() (any, error)) {
	t.Helper()
	value, err := call()
	if err != nil {
		t.Errorf("call failed: %v", err)
		return
	}
	nonNil(t, value)
}

func closed(file *os.File, err error) (any, error) {
	if err == nil {
		err = file.Close()
	}
	return file, err
}

func closedResponse(response *http.Response, err error) (any, error) {
	if err == nil {
		err = response.Body.Close()
	}
	return response, err
}

type roundTripper func(*http.Request) (*http.Response, error)

func (r roundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return r(request)
}

// noReturnInSubtest checks that a call which skips a subtest stops it.
func noReturnInSubtest(t *testing.T, call func(testing.TB)) {
	t.Helper()
	returned := false
	t.Run(
		"probe",
		func(t *testing.T) {
			call(t)
			returned = true
		},
	)
	if returned {
		t.Error("call returned")
	}
}

func canceled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

type probeKey struct{}

// nilContext and nilKey hold nil where a literal nil would draw a vet
// report, and probeSink keeps results a probe discards.
var (
	nilContext context.Context
	nilKey any
	probeSink any
)

// probeDB opens a database whose connections begin transactions, answer
// "empty query" with no rows, and fail every other query.
func probeDB(t *testing.T) *sql.DB {
	t.Helper()
	db := sql.OpenDB(probeConnector{})
	t.Cleanup(
		func() {
			_ = db.Close()
		},
	)
	return db
}

type probeConnector struct{}

func (probeConnector) Connect(context.Context) (driver.Conn, error) {
	return probeConn{}, nil
}

func (probeConnector) Driver() driver.Driver {
	return probeDriver{}
}

type probeDriver struct{}

func (probeDriver) Open(string) (driver.Conn, error) {
	return probeConn{}, nil
}

type probeConn struct{}

const probeDriverName = "glippy-nilability-probe"

func init() {
	sql.Register(probeDriverName, probeDriver{})
}

// QueryContext answers "empty query" with no rows and leaves every other
// query to Prepare, which fails.
func (probeConn) QueryContext(
	_ context.Context,
	query string,
	_ []driver.NamedValue,
) (driver.Rows, error) {
	if query == "empty query" {
		return probeRows{}, nil
	}
	return nil, driver.ErrSkip
}

type probeRows struct{}

func (probeRows) Columns() []string {
	return nil
}

func (probeRows) Close() error {
	return nil
}

func (probeRows) Next([]driver.Value) error {
	return io.EOF
}

var errProbeQuery = errors.New("probe query fails")

func (probeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errProbeQuery
}

func (probeConn) Close() error {
	return nil
}

func (probeConn) Begin() (driver.Tx, error) {
	return probeTx{}, nil
}

type probeTx struct{}

func (probeTx) Commit() error {
	return nil
}

func (probeTx) Rollback() error {
	return nil
}
