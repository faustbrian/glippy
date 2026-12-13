package lsp_test

import (
	"path/filepath"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/lsp"
	"github.com/faustbrian/glippy/internal/source"
)

func TestServePublishesUTF16DiagnosticsAndVersionedCodeActions(t *testing.T) {
	t.Parallel()

	text := "package sample\nfunc run() { _ = \"😀\" }\n"
	emoji := strings.Index(text, "😀")
	backend := &testBackend{
		analysis: lsp.Analysis{
			Diagnostics: []lsp.Diagnostic{
				{
					Range: source.Range{Start: emoji, End: emoji + len("😀")},
					Severity: lsp.SeverityWarning,
					Code: "emoji-rule",
					Message: "review emoji",
					WithheldFixes: []lsp.WithheldFix{
						{
							Name: "replace-commented-emoji",
							Reason: "comments",
							Message: "replacing the emoji would remove comments",
						},
					},
				},
			},
		},
		actions: []lsp.CodeAction{
			{
				Title: "emoji-rule: replace emoji",
				Kind: "quickfix",
				Preferred: true,
				DiagnosticCode: "emoji-rule",
				DiagnosticRange: source.Range{Start: emoji, End: emoji + len("😀")},
				DiagnosticSeverity: lsp.SeverityWarning,
				DiagnosticMessage: "review emoji",
				DiagnosticWithheldFixes: []lsp.WithheldFix{
					{
						Name: "replace-commented-emoji",
						Reason: "comments",
						Message: "replacing the emoji would remove comments",
					},
				},
				NewText: []byte("package sample\nfunc run() {}\n"),
			},
		},
		formatted: []byte("package sample\n\nfunc run() { _ = \"😀\" }\n"),
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{
			"jsonrpc": "2.0",
			"id": 1,
			"method": "initialize",
			"params": map[string]any{},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"languageId": "go",
					"version": 7,
					"text": text,
				},
			},
		},
	)
	if !output.waitContains(ctx, []byte("emoji-rule")) ||
		!output.waitContains(ctx, []byte(`"version":7`)) {
		t.Fatalf("initial diagnostics were not published: %s", output.bytes())
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{
			"jsonrpc": "2.0",
			"id": 2,
			"method": "textDocument/codeAction",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
				"range": map[string]any{
					"start": map[string]any{"line": 1, "character": 0},
					"end": map[string]any{"line": 2, "character": 0},
				},
				"context": map[string]any{"diagnostics": []any{}},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"id": 3,
			"method": "textDocument/formatting",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
				"options": map[string]any{"tabSize": 8, "insertSpaces": false},
			},
		},
		map[string]any{"jsonrpc": "2.0", "id": 4, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
	messages := decodeFrames(t, output.bytes())
	if len(messages) != 5 {
		t.Fatalf("Serve() emitted %d messages:\n%s", len(messages), output.bytes())
	}

	initialize := messages[0]
	capabilities := initialize["result"].(map[string]any)["capabilities"].(map[string]any)
	if capabilities["textDocumentSync"] != float64(1) ||
		capabilities["codeActionProvider"] != true ||
		capabilities["documentFormattingProvider"] != true {
		t.Fatalf("initialize capabilities = %#v", capabilities)
	}
	published := messages[1]
	params := published["params"].(map[string]any)
	diagnostics := params["diagnostics"].([]any)
	if params["version"] != float64(7) || len(diagnostics) != 1 {
		t.Fatalf("publishDiagnostics params = %#v", params)
	}
	range_ := diagnostics[0].(map[string]any)["range"].(map[string]any)
	start := range_["start"].(map[string]any)
	end := range_["end"].(map[string]any)
	if start["line"] != float64(1) ||
		start["character"] != float64(18) ||
		end["line"] != float64(1) ||
		end["character"] != float64(20) {
		t.Fatalf("UTF-16 diagnostic range = %#v", range_)
	}
	data := diagnostics[0].(map[string]any)["data"].(map[string]any)
	withheld := data["withheld_fixes"].([]any)
	if len(withheld) != 1 ||
		withheld[0].(map[string]any)["name"] != "replace-commented-emoji" ||
		withheld[0].(map[string]any)["reason"] != "comments" ||
		withheld[0].(map[string]any)["message"] !=
			"replacing the emoji would remove comments" {
		t.Fatalf("withheld fix diagnostic data = %#v", data)
	}

	actions := messages[2]["result"].([]any)
	if len(actions) != 1 {
		t.Fatalf("code actions = %#v", actions)
	}
	action := actions[0].(map[string]any)
	actionDiagnostic := action["diagnostics"].([]any)[0].(map[string]any)
	if _, found := actionDiagnostic["data"]; !found {
		t.Fatalf("code action diagnostic omitted withheld fix data: %#v", actionDiagnostic)
	}
	changes := action["edit"].(map[string]any)["documentChanges"].([]any)
	documentEdit := changes[0].(map[string]any)
	versioned := documentEdit["textDocument"].(map[string]any)
	if versioned["version"] != float64(7) || versioned["uri"] != "file:///project/source.go" {
		t.Fatalf("versioned code action = %#v", documentEdit)
	}

	formatEdits := messages[3]["result"].([]any)
	if len(formatEdits) != 1 ||
		formatEdits[0].(map[string]any)["newText"] != string(backend.formatted) {
		t.Fatalf("format edits = %#v", formatEdits)
	}
	shutdownResult, present := messages[4]["result"]
	if !present || shutdownResult != nil {
		t.Fatalf("shutdown response = %#v", messages[4])
	}
}

func TestServeReanalyzesFullDocumentChangesAndClearsClosedDiagnostics(t *testing.T) {
	t.Parallel()

	backend := &testBackend{
		analysisFor: func(document lsp.Document) lsp.Analysis {
			start := strings.Index(string(document.Text), "changed")
			if start < 0 {
				return lsp.Analysis{}
			}
			return lsp.Analysis{
				Diagnostics: []lsp.Diagnostic{
					{
						Range: source.Range{
							Start: start,
							End: start + len("changed"),
						},
						Severity: lsp.SeverityWarning,
						Code: "changed-package",
						Message: "changed package name",
					},
				},
			}
		},
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 1,
					"text": "package sample\n",
				},
			},
		},
	)
	if !output.waitContains(ctx, []byte(`"version":1`)) {
		t.Fatalf("opened diagnostics were not published: %s", output.bytes())
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didChange",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 2,
				},
				"contentChanges": []any{
					map[string]any{"text": "package changed\n"},
				},
			},
		},
	)
	if !output.waitContains(ctx, []byte(`"version":2`)) ||
		!output.waitContains(ctx, []byte("changed-package")) {
		t.Fatalf("changed diagnostics were not published: %s", output.bytes())
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didClose",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
			},
		},
		map[string]any{"jsonrpc": "2.0", "id": 3, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
	messages := decodeFrames(t, output.bytes())
	if len(messages) != 5 {
		t.Fatalf("Serve() emitted %d messages:\n%s", len(messages), output.bytes())
	}
	changed := messages[2]["params"].(map[string]any)
	if changed["version"] != float64(2) || len(changed["diagnostics"].([]any)) != 1 {
		t.Fatalf("changed diagnostics = %#v", changed)
	}
	closed := messages[3]["params"].(map[string]any)
	if _, present := closed["version"]; present || len(closed["diagnostics"].([]any)) != 0 {
		t.Fatalf("closed diagnostics = %#v", closed)
	}
}

func TestServeRejectsIncrementalDocumentChanges(t *testing.T) {
	t.Parallel()

	backend := &testBackend{}
	input := framedMessages(
		t,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 1,
					"text": "package sample\n",
				},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didChange",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 2,
				},
				"contentChanges": []any{
					map[string]any{
						"range": map[string]any{},
						"text": "package changed\n",
					},
				},
			},
		},
	)
	var output bytes.Buffer
	err := lsp.Serve(context.Background(), bytes.NewReader(input), &output, backend)
	if err == nil || !strings.Contains(err.Error(), "full document") {
		t.Fatalf("Serve() error = %v", err)
	}
}

func TestServeRejectsStaleDocumentVersions(t *testing.T) {
	t.Parallel()

	input := framedMessages(
		t,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 4,
					"text": "package sample\n",
				},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didChange",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 4,
				},
				"contentChanges": []any{map[string]any{"text": "package stale\n"}},
			},
		},
	)
	var output bytes.Buffer
	err := lsp.Serve(context.Background(), bytes.NewReader(input), &output, &testBackend{})
	if err == nil || !strings.Contains(err.Error(), "newer document version") {
		t.Fatalf("Serve() error = %v", err)
	}
}

func TestServeRejectsAmbiguousAndOversizedHeaders(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		input string
		want string
	}{
		{
			name: "duplicate content length",
			input: "Content-Length: 2\r\nContent-Length: 2\r\n\r\n{}",
			want: "duplicate Content-Length",
		},
		{
			name: "oversized header",
			input: strings.Repeat("X", 5000) + ": value\r\n\r\n",
			want: "header line exceeds",
		},
	}
	for _, test := range tests {
		test := test
		t.Run(
			test.name,
			func(t *testing.T) {
				var output bytes.Buffer
				err := lsp.Serve(
					context.Background(),
					strings.NewReader(test.input),
					&output,
					&testBackend{},
				)
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf("Serve() error = %v, want %q", err, test.want)
				}
			},
		)
	}
}

func TestServeDoesNotPublishAnalysisCompletedAfterCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	backend := &testBackend{
		cancel: cancel,
		analysis: lsp.Analysis{
			Diagnostics: []lsp.Diagnostic{
				{
					Range: source.Range{},
					Severity: lsp.SeverityWarning,
					Code: "late-result",
					Message: "must not publish",
				},
			},
		},
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	var output bytes.Buffer
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- lsp.Serve(ctx, reader, &output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 1,
					"text": "package sample\n",
				},
			},
		},
	)
	err := <-serveDone
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Serve() error = %v", err)
	}
	if strings.Contains(output.String(), "publishDiagnostics") ||
		strings.Contains(output.String(), "late-result") {
		t.Fatalf("Serve() published canceled analysis: %s", output.Bytes())
	}
}

func TestServeCancelsSupersededAnalysisAndPublishesOnlyNewestVersion(t *testing.T) {
	t.Parallel()

	backend := &supersededAnalysisBackend{
		started: make(chan int, 4),
		canceled: make(chan int, 4),
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 1,
					"text": "package first\n",
				},
			},
		},
	)
	if version := receiveVersion(t, backend.started); version != 1 {
		t.Fatalf("first analysis version = %d, want 1", version)
	}
	writeLSPMessages(
		t,
		writer,
		changedDocumentMessage(2, "package second\n"),
		changedDocumentMessage(3, "package newest\n"),
	)
	if version := receiveVersion(t, backend.canceled); version != 1 {
		t.Fatalf("canceled analysis version = %d, want 1", version)
	}
	if version := receiveVersion(t, backend.started); version != 3 {
		t.Fatalf("next analysis version = %d, want debounced version 3", version)
	}
	if !output.waitContains(ctx, []byte(`"version":3`)) ||
		!output.waitContains(ctx, []byte("newest-version")) {
		t.Fatalf("newest diagnostics were not published: %s", output.bytes())
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 4, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
	for _, message := range decodeFrames(t, output.bytes()) {
		if message["method"] != "textDocument/publishDiagnostics" {
			continue
		}
		params := message["params"].(map[string]any)
		if params["version"] != float64(3) {
			t.Fatalf("published superseded diagnostics: %#v", params)
		}
	}
}

func TestServeBoundsNonCooperativeSupersededAnalysis(t *testing.T) {
	t.Parallel()

	backend := &nonCooperativeAnalysisBackend{
		started: make(chan int, 8),
		release: make(chan struct{}, 8),
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 1,
					"text": "package first\n",
				},
			},
		},
	)
	if version := receiveVersion(t, backend.started); version != 1 {
		t.Fatalf("first analysis version = %d, want 1", version)
	}
	for version := 2; version <= 4; version++ {
		writeLSPMessages(
			t,
			writer,
			changedDocumentMessage(
				version,
				fmt.Sprintf("package version%d\n", version),
			),
		)
		barrierID := version + 10
		writeLSPMessages(
			t,
			writer,
			map[string]any{
				"jsonrpc": "2.0",
				"id": barrierID,
				"method": "textDocument/formatting",
				"params": map[string]any{
					"textDocument": map[string]any{
						"uri": "file:///project/source.go",
					},
				},
			},
		)
		if !output.waitContains(ctx, []byte(fmt.Sprintf(`"id":%d`, barrierID))) {
			t.Fatalf("formatting barrier response missing: %s", output.bytes())
		}
	}
	select {
	case version := <-backend.started:
		t.Fatalf(
			"superseded analysis version %d started before the active backend returned",
			version,
		)
	default:
	}
	backend.release <- struct{}{}
	if version := receiveVersion(t, backend.started); version != 4 {
		t.Fatalf("next analysis version = %d, want latest version 4", version)
	}
	backend.release <- struct{}{}
	if !output.waitContains(ctx, []byte(`"version":4`)) {
		t.Fatalf("latest diagnostics were not published: %s", output.bytes())
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 5, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
}

func TestServeStandaloneBackendRefreshesEveryOpenDocumentAfterSupersession(t *testing.T) {
	t.Parallel()

	backend := &supersededStandaloneBackend{
		firstStarted: make(chan struct{}),
		analyzed: make(chan string, 4),
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		openDocumentMessage("file:///project/a.go", 1, "package sample\n"),
	)
	select {
	case <-backend.firstStarted:
	case <-ctx.Done():
		t.Fatal("timed out waiting for first standalone analysis")
	}
	writeLSPMessages(
		t,
		writer,
		openDocumentMessage("file:///project/b.go", 1, "package sample\n"),
	)
	for _, path := range []string{"/project/a.go", "/project/b.go"} {
		select {
		case got := <-backend.analyzed:
			if got != path {
				t.Fatalf("standalone analysis path = %q, want %q", got, path)
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for standalone analysis of %q", path)
		}
	}
	if !output.waitContains(ctx, []byte(`"uri":"file:///project/a.go"`)) ||
		!output.waitContains(ctx, []byte(`"uri":"file:///project/b.go"`)) {
		t.Fatalf("standalone diagnostics omitted an open document: %s", output.bytes())
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
}

func TestServeStandaloneBackendRefreshesRemainingDocumentAfterClose(t *testing.T) {
	t.Parallel()

	backend := &closeStandaloneBackend{
		started: make(chan int, 4),
		analyzed: make(chan string, 1),
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		openDocumentMessage("file:///project/a.go", 1, "package sample\n"),
	)
	if call := receiveVersion(t, backend.started); call != 1 {
		t.Fatalf("first standalone analysis call = %d, want 1", call)
	}
	writeLSPMessages(
		t,
		writer,
		openDocumentMessage("file:///project/b.go", 1, "package sample\n"),
	)
	if call := receiveVersion(t, backend.started); call != 2 {
		t.Fatalf("multi-document analysis call = %d, want 2", call)
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didClose",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/b.go"},
			},
		},
	)
	if call := receiveVersion(t, backend.started); call != 3 {
		t.Fatalf("remaining-document analysis call = %d, want 3", call)
	}
	select {
	case path := <-backend.analyzed:
		if path != "/project/a.go" {
			t.Fatalf("remaining standalone analysis path = %q", path)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for remaining standalone analysis")
	}
	if !output.waitContains(ctx, []byte(`"uri":"file:///project/a.go"`)) ||
		!output.waitContains(ctx, []byte("standalone-close-refresh")) {
		t.Fatalf("remaining document diagnostics were not published: %s", output.bytes())
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
}

func TestServeSerializesWatchedInvalidationAfterActiveAnalysis(t *testing.T) {
	t.Parallel()

	backend := &serialWatchedWorkspaceBackend{
		started: make(chan struct{}),
		release: make(chan struct{}),
		returned: make(chan struct{}),
		changed: make(chan struct{}, 1),
		refreshed: make(chan struct{}, 1),
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		openDocumentMessage("file:///project/source.go", 1, "package sample\n"),
	)
	select {
	case <-backend.started:
	case <-ctx.Done():
		t.Fatal("timed out waiting for active workspace analysis")
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{
			"jsonrpc": "2.0",
			"method": "workspace/didChangeWatchedFiles",
			"params": map[string]any{
				"changes": []any{
					map[string]any{
						"uri": "file:///project/helper.go",
						"type": 2,
					},
				},
			},
		},
	)
	overlapped := false
	select {
	case <-backend.changed:
		overlapped = true
	case <-time.After(100 * time.Millisecond):
	}
	close(backend.release)
	select {
	case <-backend.returned:
	case <-ctx.Done():
		t.Fatal("timed out waiting for canceled analysis to return")
	}
	select {
	case <-backend.changed:
	case <-ctx.Done():
		t.Fatal("timed out waiting for serialized watched invalidation")
	}
	select {
	case <-backend.refreshed:
	case <-ctx.Done():
		t.Fatal("timed out waiting for refreshed workspace analysis")
	}
	if overlapped {
		t.Fatal("watched invalidation overlapped active analysis")
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
}

func TestServeDiscardsPendingAnalysisBeforeShutdownCompletes(t *testing.T) {
	t.Parallel()

	backend := &nonCooperativeAnalysisBackend{
		started: make(chan int, 4),
		release: make(chan struct{}, 4),
	}
	defer close(backend.release)
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 1,
					"text": "package first\n",
				},
			},
		},
	)
	if version := receiveVersion(t, backend.started); version != 1 {
		t.Fatalf("first analysis version = %d, want 1", version)
	}
	writeLSPMessages(
		t,
		writer,
		changedDocumentMessage(2, "package second\n"),
		map[string]any{
			"jsonrpc": "2.0",
			"id": 2,
			"method": "textDocument/formatting",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
			},
		},
	)
	if !output.waitContains(ctx, []byte(`"id":2`)) {
		t.Fatalf("formatting barrier response missing: %s", output.bytes())
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 3, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	select {
	case version := <-backend.started:
		t.Fatalf("pending analysis version %d started during shutdown", version)
	case err := <-serveDone:
		if err != nil {
			t.Fatal(err)
		}
		if !output.waitContains(ctx, []byte(`"id":3`)) {
			t.Fatalf("shutdown response missing: %s", output.bytes())
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("shutdown waited for the non-cooperative analysis")
	}
}

func TestServeRejectsQueuedCodeActionWhenAnalysisIsSuperseded(t *testing.T) {
	t.Parallel()

	backend := &supersededAnalysisBackend{
		started: make(chan int, 4),
		canceled: make(chan int, 4),
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 1,
					"text": "package first\n",
				},
			},
		},
	)
	if version := receiveVersion(t, backend.started); version != 1 {
		t.Fatalf("first analysis version = %d, want 1", version)
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{
			"jsonrpc": "2.0",
			"id": 2,
			"method": "textDocument/codeAction",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
				"range": map[string]any{
					"start": map[string]any{"line": 0, "character": 0},
					"end": map[string]any{"line": 0, "character": 0},
				},
			},
		},
		changedDocumentMessage(3, "package newest\n"),
	)
	if !output.waitContains(ctx, []byte(`"code":-32801`)) {
		t.Fatalf("queued action was not rejected as content-modified: %s", output.bytes())
	}
	if version := receiveVersion(t, backend.canceled); version != 1 {
		t.Fatalf("canceled analysis version = %d, want 1", version)
	}
	if version := receiveVersion(t, backend.started); version != 3 {
		t.Fatalf("next analysis version = %d, want 3", version)
	}
	if !output.waitContains(ctx, []byte(`"version":3`)) {
		t.Fatalf("newest diagnostics were not published: %s", output.bytes())
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 4, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
	found := false
	for _, message := range decodeFrames(t, output.bytes()) {
		if message["id"] != float64(2) {
			continue
		}
		error_, _ := message["error"].(map[string]any)
		if error_["code"] == float64(-32801) {
			found = true
		}
	}
	if !found {
		t.Fatalf("content-modified response missing: %s", output.bytes())
	}
}

func TestServeHonorsQueuedCodeActionCancellationBeforeSupersession(t *testing.T) {
	t.Parallel()

	backend := &supersededAnalysisBackend{
		started: make(chan int, 4),
		canceled: make(chan int, 4),
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 1,
					"text": "package first\n",
				},
			},
		},
	)
	if version := receiveVersion(t, backend.started); version != 1 {
		t.Fatalf("first analysis version = %d, want 1", version)
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{
			"jsonrpc": "2.0",
			"id": 2,
			"method": "textDocument/codeAction",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
				"range": map[string]any{
					"start": map[string]any{"line": 0, "character": 0},
					"end": map[string]any{"line": 0, "character": 0},
				},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "$/cancelRequest",
			"params": map[string]any{"id": 2},
		},
		changedDocumentMessage(3, "package newest\n"),
	)
	if !output.waitContains(ctx, []byte(`"code":-32800`)) {
		t.Fatalf("queued action cancellation was not honored: %s", output.bytes())
	}
	if version := receiveVersion(t, backend.canceled); version != 1 {
		t.Fatalf("canceled analysis version = %d, want 1", version)
	}
	if version := receiveVersion(t, backend.started); version != 3 {
		t.Fatalf("next analysis version = %d, want 3", version)
	}
	if !output.waitContains(ctx, []byte(`"version":3`)) {
		t.Fatalf("newest diagnostics were not published: %s", output.bytes())
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 4, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
	for _, message := range decodeFrames(t, output.bytes()) {
		if message["id"] != float64(2) {
			continue
		}
		error_, _ := message["error"].(map[string]any)
		if error_["code"] != float64(-32800) {
			t.Fatalf("queued action response = %#v, want request canceled", message)
		}
	}
}

func TestServeRejectsQueuedCodeActionWhenFinalDocumentCloses(t *testing.T) {
	t.Parallel()

	backend := &supersededAnalysisBackend{
		started: make(chan int, 4),
		canceled: make(chan int, 4),
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 1,
					"text": "package first\n",
				},
			},
		},
	)
	if version := receiveVersion(t, backend.started); version != 1 {
		t.Fatalf("first analysis version = %d, want 1", version)
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{
			"jsonrpc": "2.0",
			"id": 2,
			"method": "textDocument/codeAction",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
				"range": map[string]any{
					"start": map[string]any{"line": 0, "character": 0},
					"end": map[string]any{"line": 0, "character": 0},
				},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didClose",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
			},
		},
	)
	if version := receiveVersion(t, backend.canceled); version != 1 {
		t.Fatalf("canceled analysis version = %d, want 1", version)
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 3, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}

	foundClear := false
	foundContentModified := false
	for _, message := range decodeFrames(t, output.bytes()) {
		if message["method"] == "textDocument/publishDiagnostics" {
			params := message["params"].(map[string]any)
			if params["uri"] == "file:///project/source.go" &&
				len(params["diagnostics"].([]any)) == 0 {
				foundClear = true
			}
		}
		if message["id"] == float64(2) {
			error_, _ := message["error"].(map[string]any)
			if error_["code"] == float64(-32801) {
				foundContentModified = true
			}
		}
	}
	if !foundClear {
		t.Fatalf("closed document diagnostics were not cleared: %s", output.bytes())
	}
	if !foundContentModified {
		t.Fatalf("queued action was not rejected as content-modified: %s", output.bytes())
	}
}

func TestServeDrainsShutdownWhenAnalysisSnapshotIsStale(t *testing.T) {
	t.Parallel()

	backend := &staleWorkspaceBackend{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 1,
					"text": "package current\n",
				},
			},
		},
	)
	select {
	case <-backend.started:
	case <-ctx.Done():
		t.Fatal("timed out waiting for workspace analysis")
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{
			"jsonrpc": "2.0",
			"id": 2,
			"method": "textDocument/codeAction",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
				"range": map[string]any{
					"start": map[string]any{"line": 0, "character": 0},
					"end": map[string]any{"line": 0, "character": 0},
				},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"id": 4,
			"method": "textDocument/formatting",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
			},
		},
	)
	if !output.waitContains(ctx, []byte(`"id":4`)) {
		t.Fatalf("formatting barrier response missing: %s", output.bytes())
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 3, "method": "shutdown"},
		map[string]any{
			"jsonrpc": "2.0",
			"id": 5,
			"method": "textDocument/formatting",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
			},
		},
	)
	if !output.waitContains(ctx, []byte(`"id":5`)) ||
		!output.waitContains(ctx, []byte(`"code":-32002`)) {
		t.Fatalf("shutdown barrier response missing: %s", output.bytes())
	}
	writeLSPMessages(t, writer, map[string]any{"jsonrpc": "2.0", "method": "exit"})
	close(backend.release)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}

	foundContentModified := false
	foundShutdown := false
	for _, message := range decodeFrames(t, output.bytes()) {
		if message["id"] == float64(2) {
			error_, _ := message["error"].(map[string]any)
			if error_["code"] == float64(-32801) {
				foundContentModified = true
			}
		}
		if message["id"] == float64(3) {
			_, foundShutdown = message["result"]
		}
	}
	if !foundContentModified {
		t.Fatalf("stale action was not rejected as content-modified: %s", output.bytes())
	}
	if !foundShutdown {
		t.Fatalf("shutdown response missing after stale analysis: %s", output.bytes())
	}
}

func TestServeDoesNotReplacePendingShutdownRequest(t *testing.T) {
	t.Parallel()

	backend := &delayedAnalysisBackend{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 1,
					"text": "package current\n",
				},
			},
		},
	)
	select {
	case <-backend.started:
	case <-ctx.Done():
		t.Fatal("timed out waiting for document analysis")
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "id": 3, "method": "shutdown"},
	)
	if !output.waitContains(ctx, []byte(`"id":3`)) ||
		!output.waitContains(ctx, []byte(`"code":-32002`)) {
		t.Fatalf("repeated shutdown response missing: %s", output.bytes())
	}
	writeLSPMessages(t, writer, map[string]any{"jsonrpc": "2.0", "method": "exit"})
	close(backend.release)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}

	foundFirstShutdown := false
	foundSecondError := false
	for _, message := range decodeFrames(t, output.bytes()) {
		if message["id"] == float64(2) {
			_, foundFirstShutdown = message["result"]
		}
		if message["id"] == float64(3) {
			error_, _ := message["error"].(map[string]any)
			foundSecondError = error_["code"] == float64(-32002)
		}
	}
	if !foundFirstShutdown {
		t.Fatalf("first shutdown response missing: %s", output.bytes())
	}
	if !foundSecondError {
		t.Fatalf("repeated shutdown was not rejected: %s", output.bytes())
	}
}

func TestServePropagatesQueuedActionRejectionWriteFailure(t *testing.T) {
	t.Parallel()

	backend := &supersededAnalysisBackend{
		started: make(chan int, 4),
		canceled: make(chan int, 4),
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	writeErr := errors.New("write failed")
	output := &failAfterWriter{remaining: 2, err: writeErr}
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 1,
					"text": "package current\n",
				},
			},
		},
	)
	if version := receiveVersion(t, backend.started); version != 1 {
		t.Fatalf("first analysis version = %d, want 1", version)
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{
			"jsonrpc": "2.0",
			"id": 2,
			"method": "textDocument/codeAction",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
				"range": map[string]any{
					"start": map[string]any{"line": 0, "character": 0},
					"end": map[string]any{"line": 0, "character": 0},
				},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didClose",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
			},
		},
	)
	if err := <-serveDone; !errors.Is(err, writeErr) {
		t.Fatalf("Serve() error = %v, want output failure", err)
	}
}

func TestServeCancelsAnActiveRequestWithoutEndingTheSession(t *testing.T) {
	t.Parallel()

	started := make(chan struct{})
	backend := &testBackend{actionStarted: started}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 2 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	first := framedMessages(
		t,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 1,
					"text": "package sample\n",
				},
			},
		},
	)
	request := framedMessages(
		t,
		map[string]any{
			"jsonrpc": "2.0",
			"id": 2,
			"method": "textDocument/codeAction",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
				"range": map[string]any{
					"start": map[string]any{"line": 0, "character": 0},
					"end": map[string]any{"line": 0, "character": 0},
				},
			},
		},
	)
	remaining := framedMessages(
		t,
		map[string]any{
			"jsonrpc": "2.0",
			"method": "$/cancelRequest",
			"params": map[string]any{"id": 2},
		},
		map[string]any{"jsonrpc": "2.0", "id": 3, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	go func() {
		if _, err := writer.Write(first); err != nil {
			return
		}
		if !output.waitContains(ctx, []byte(`"version":1`)) {
			return
		}
		if _, err := writer.Write(request); err != nil {
			return
		}
		<-started
		_, _ = writer.Write(remaining)
		_ = writer.Close()
	}()
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve() error = %v", err)
	}
	messages := decodeFrames(t, output.bytes())
	foundCancellation := false
	for _, message := range messages {
		if message["id"] != float64(2) {
			continue
		}
		if _, present := message["result"]; present {
			t.Fatalf("canceled response contains both result and error: %#v", message)
		}
		error_, _ := message["error"].(map[string]any)
		if error_["code"] == float64(-32800) {
			foundCancellation = true
		}
	}
	if !foundCancellation {
		t.Fatalf("Serve() did not return request-canceled response: %#v", messages)
	}
}

func TestServeReanalyzesOpenWorkspaceAfterWatchedFilesChange(t *testing.T) {
	t.Parallel()

	backend := &watchedWorkspaceBackend{
		analyses: make(chan int, 2),
		changes: make(chan lsp.WorkspaceFileChanges, 1),
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/source.go",
					"version": 1,
					"text": "package sample\n",
				},
			},
		},
	)
	if count := receiveVersion(t, backend.analyses); count != 1 {
		t.Fatalf("initial workspace analysis = %d, want 1", count)
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{
			"jsonrpc": "2.0",
			"method": "workspace/didChangeWatchedFiles",
			"params": map[string]any{
				"changes": []any{
					map[string]any{"uri": "file:///project/z.go", "type": 1},
					map[string]any{
						"uri": "file:///project/helper.go",
						"type": 2,
					},
					map[string]any{
						"uri": "file:///project/removed.go",
						"type": 3,
					},
					map[string]any{
						"uri": "file:///project/helper.go",
						"type": 2,
					},
				},
			},
		},
	)
	select {
	case changes := <-backend.changes:
		want := []string{"/project/helper.go", "/project/removed.go", "/project/z.go"}
		if changes.InvalidateAll || !slices.Equal(changes.Paths, want) {
			t.Fatalf("watched changes = %#v", changes)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for watched-file invalidation")
	}
	if count := receiveVersion(t, backend.analyses); count != 2 {
		t.Fatalf("refreshed workspace analysis = %d, want 2", count)
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
}

func TestServeRegistersWorkspaceFileWatching(t *testing.T) {
	t.Parallel()

	input := framedMessages(
		t,
		map[string]any{
			"jsonrpc": "2.0",
			"id": 1,
			"method": "initialize",
			"params": map[string]any{
				"capabilities": map[string]any{
					"workspace": map[string]any{
						"didChangeWatchedFiles": map[string]any{
							"dynamicRegistration": true,
						},
					},
				},
			},
		},
		map[string]any{"jsonrpc": "2.0", "method": "initialized"},
		map[string]any{"jsonrpc": "2.0", "id": "glippy-watch-files", "result": nil},
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	var output bytes.Buffer
	if err := lsp.Serve(context.Background(), bytes.NewReader(input), &output, &testBackend{});
		err != nil {
		t.Fatal(err)
	}
	messages := decodeFrames(t, output.Bytes())
	registered := false
	for _, message := range messages {
		if message["id"] != "glippy-watch-files" ||
			message["method"] != "client/registerCapability" {
			continue
		}
		params := message["params"].(map[string]any)
		registrations := params["registrations"].([]any)
		if len(registrations) != 1 {
			t.Fatalf("registrations = %#v", registrations)
		}
		registration := registrations[0].(map[string]any)
		if registration["method"] != "workspace/didChangeWatchedFiles" {
			t.Fatalf("file watch registration = %#v", registration)
		}
		registered = true
	}
	if !registered {
		t.Fatalf("workspace file watching was not registered: %#v", messages)
	}
}

func TestServeDoesNotRegisterUnsupportedWorkspaceFileWatching(t *testing.T) {
	t.Parallel()

	input := framedMessages(
		t,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{"jsonrpc": "2.0", "method": "initialized"},
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	var output bytes.Buffer
	if err := lsp.Serve(context.Background(), bytes.NewReader(input), &output, &testBackend{});
		err != nil {
		t.Fatal(err)
	}
	for _, message := range decodeFrames(t, output.Bytes()) {
		if message["method"] == "client/registerCapability" {
			t.Fatalf("unsupported workspace file watching was registered: %#v", message)
		}
	}
}

type testBackend struct {
	analysis lsp.Analysis
	analysisFor func(lsp.Document) lsp.Analysis
	actions []lsp.CodeAction
	formatted []byte
	cancel context.CancelFunc
	actionStarted chan struct{}
}

type supersededAnalysisBackend struct {
	started chan int
	canceled chan int
}

type nonCooperativeAnalysisBackend struct {
	started chan int
	release chan struct{}
}

type supersededStandaloneBackend struct {
	firstStarted chan struct{}
	analyzed chan string
	once sync.Once
}

type closeStandaloneBackend struct {
	mu sync.Mutex
	calls int
	started chan int
	analyzed chan string
}

func (b *closeStandaloneBackend) Analyze(
	ctx context.Context,
	document lsp.Document,
) (lsp.Analysis, error) {
	b.mu.Lock()
	b.calls++
	call := b.calls
	b.mu.Unlock()
	b.started <- call
	if call < 3 {
		<-ctx.Done()
		return lsp.Analysis{}, ctx.Err()
	}
	b.analyzed <- document.Path
	file, err := source.Load(document.Path, document.Text)
	if err != nil {
		return lsp.Analysis{}, err
	}
	return lsp.Analysis{
		File: file,
		Diagnostics: []lsp.Diagnostic{
			{
				Severity: lsp.SeverityWarning,
				Code: "standalone-close-refresh",
				Message: "standalone-close-refresh",
			},
		},
	}, nil
}

func (*closeStandaloneBackend) CodeActions(
	context.Context,
	lsp.Document,
	lsp.Analysis,
	source.Range,
) ([]lsp.CodeAction, error) {
	return nil, nil
}

func (*closeStandaloneBackend) Format(context.Context, lsp.Document) ([]byte, error) {
	return nil, nil
}

func (b *supersededStandaloneBackend) Analyze(
	ctx context.Context,
	document lsp.Document,
) (lsp.Analysis, error) {
	first := false
	b.once.Do(
		func() {
			first = true
			close(b.firstStarted)
		},
	)
	if first {
		<-ctx.Done()
		return lsp.Analysis{}, ctx.Err()
	}
	b.analyzed <- document.Path
	file, err := source.Load(document.Path, document.Text)
	if err != nil {
		return lsp.Analysis{}, err
	}
	return lsp.Analysis{
		File: file,
		Diagnostics: []lsp.Diagnostic{
			{
				Severity: lsp.SeverityWarning,
				Code: "standalone-refresh",
				Message: "standalone-refresh",
			},
		},
	}, nil
}

func (*supersededStandaloneBackend) CodeActions(
	context.Context,
	lsp.Document,
	lsp.Analysis,
	source.Range,
) ([]lsp.CodeAction, error) {
	return nil, nil
}

func (*supersededStandaloneBackend) Format(context.Context, lsp.Document) ([]byte, error) {
	return nil, nil
}

func (b *nonCooperativeAnalysisBackend) Analyze(
	_ context.Context,
	document lsp.Document,
) (lsp.Analysis, error) {
	b.started <- document.Version
	<-b.release
	file, err := source.Load(document.Path, document.Text)
	if err != nil {
		return lsp.Analysis{}, err
	}
	return lsp.Analysis{File: file}, nil
}

func (*nonCooperativeAnalysisBackend) CodeActions(
	context.Context,
	lsp.Document,
	lsp.Analysis,
	source.Range,
) ([]lsp.CodeAction, error) {
	return nil, nil
}

func (*nonCooperativeAnalysisBackend) Format(context.Context, lsp.Document) ([]byte, error) {
	return nil, errors.New("unexpected format")
}

type staleWorkspaceBackend struct {
	started chan struct{}
	release chan struct{}
}

type delayedAnalysisBackend struct {
	started chan struct{}
	release chan struct{}
}

type watchedWorkspaceBackend struct {
	analyses chan int
	changes chan lsp.WorkspaceFileChanges
	count int
}

type serialWatchedWorkspaceBackend struct {
	started chan struct{}
	release chan struct{}
	returned chan struct{}
	changed chan struct{}
	refreshed chan struct{}
	mu sync.Mutex
	analyses int
}

func (*serialWatchedWorkspaceBackend) Analyze(context.Context, lsp.Document) (lsp.Analysis, error) {
	return lsp.Analysis{}, errors.New("unexpected single-document analysis")
}

func (b *serialWatchedWorkspaceBackend) AnalyzeWorkspace(
	ctx context.Context,
	documents []lsp.Document,
) ([]lsp.WorkspaceAnalysis, error) {
	b.mu.Lock()
	b.analyses++
	analysis := b.analyses
	b.mu.Unlock()
	if analysis == 1 {
		close(b.started)
		<-b.release
		close(b.returned)
		return nil, ctx.Err()
	}
	results := make([]lsp.WorkspaceAnalysis, len(documents))
	for index, document := range documents {
		file, err := source.Load(document.Path, document.Text)
		if err != nil {
			return nil, err
		}
		results[index] = lsp.WorkspaceAnalysis{
			Document: document,
			Analysis: lsp.Analysis{File: file},
		}
	}
	b.refreshed <- struct{}{}
	return results, nil
}

func (b *serialWatchedWorkspaceBackend) WorkspaceFilesChanged(
	context.Context,
	lsp.WorkspaceFileChanges,
) error {
	b.changed <- struct{}{}
	return nil
}

func (*serialWatchedWorkspaceBackend) CodeActions(
	context.Context,
	lsp.Document,
	lsp.Analysis,
	source.Range,
) ([]lsp.CodeAction, error) {
	return nil, nil
}

func (*serialWatchedWorkspaceBackend) Format(context.Context, lsp.Document) ([]byte, error) {
	return nil, nil
}

func (b *supersededAnalysisBackend) Analyze(
	ctx context.Context,
	document lsp.Document,
) (lsp.Analysis, error) {
	b.started <- document.Version
	if document.Version != 3 {
		<-ctx.Done()
		b.canceled <- document.Version
		return lsp.Analysis{}, ctx.Err()
	}
	file, err := source.Load(document.Path, document.Text)
	if err != nil {
		return lsp.Analysis{}, err
	}
	return lsp.Analysis{
		File: file,
		Diagnostics: []lsp.Diagnostic{
			{
				Range: source.Range{},
				Severity: lsp.SeverityWarning,
				Code: "newest-version",
				Message: "newest-version",
			},
		},
	}, nil
}

func (*supersededAnalysisBackend) CodeActions(
	context.Context,
	lsp.Document,
	lsp.Analysis,
	source.Range,
) ([]lsp.CodeAction, error) {
	return nil, nil
}

func (*supersededAnalysisBackend) Format(context.Context, lsp.Document) ([]byte, error) {
	return nil, nil
}

func (*staleWorkspaceBackend) Analyze(context.Context, lsp.Document) (lsp.Analysis, error) {
	return lsp.Analysis{}, errors.New("unexpected single-document analysis")
}

func (b *staleWorkspaceBackend) AnalyzeWorkspace(
	_ context.Context,
	documents []lsp.Document,
) ([]lsp.WorkspaceAnalysis, error) {
	close(b.started)
	<-b.release
	documents[0].Text = []byte("package stale\n")
	file, err := source.Load(documents[0].Path, documents[0].Text)
	if err != nil {
		return nil, err
	}
	return []lsp.WorkspaceAnalysis{
		{Document: documents[0], Analysis: lsp.Analysis{File: file}},
	}, nil
}

func (*staleWorkspaceBackend) CodeActions(
	context.Context,
	lsp.Document,
	lsp.Analysis,
	source.Range,
) ([]lsp.CodeAction, error) {
	return nil, nil
}

func (*staleWorkspaceBackend) Format(context.Context, lsp.Document) ([]byte, error) {
	return nil, nil
}

func (b *delayedAnalysisBackend) Analyze(
	ctx context.Context,
	document lsp.Document,
) (lsp.Analysis, error) {
	close(b.started)
	select {
	case <-ctx.Done():
		return lsp.Analysis{}, ctx.Err()
	case <-b.release:
	}
	file, err := source.Load(document.Path, document.Text)
	if err != nil {
		return lsp.Analysis{}, err
	}
	return lsp.Analysis{File: file}, nil
}

func (*delayedAnalysisBackend) CodeActions(
	context.Context,
	lsp.Document,
	lsp.Analysis,
	source.Range,
) ([]lsp.CodeAction, error) {
	return nil, nil
}

func (*delayedAnalysisBackend) Format(context.Context, lsp.Document) ([]byte, error) {
	return nil, nil
}

func (*watchedWorkspaceBackend) Analyze(context.Context, lsp.Document) (lsp.Analysis, error) {
	return lsp.Analysis{}, errors.New("unexpected single-document analysis")
}

func (b *watchedWorkspaceBackend) AnalyzeWorkspace(
	_ context.Context,
	documents []lsp.Document,
) ([]lsp.WorkspaceAnalysis, error) {
	b.count++
	results := make([]lsp.WorkspaceAnalysis, len(documents))
	for index, document := range documents {
		file, err := source.Load(document.Path, document.Text)
		if err != nil {
			return nil, err
		}
		results[index] = lsp.WorkspaceAnalysis{
			Document: document,
			Analysis: lsp.Analysis{File: file},
		}
	}
	b.analyses <- b.count
	return results, nil
}

func (b *watchedWorkspaceBackend) WorkspaceFilesChanged(
	_ context.Context,
	changes lsp.WorkspaceFileChanges,
) error {
	changes.Paths = append([]string(nil), changes.Paths...)
	b.changes <- changes
	return nil
}

func (*watchedWorkspaceBackend) CodeActions(
	context.Context,
	lsp.Document,
	lsp.Analysis,
	source.Range,
) ([]lsp.CodeAction, error) {
	return nil, nil
}

func (*watchedWorkspaceBackend) Format(context.Context, lsp.Document) ([]byte, error) {
	return nil, nil
}

type waitBuffer struct {
	mu sync.Mutex
	changed chan struct{}
	data bytes.Buffer
}

type failAfterWriter struct {
	remaining int
	err error
}

func (w *failAfterWriter) Write(input []byte) (int, error) {
	if w.remaining == 0 {
		return 0, w.err
	}
	w.remaining--
	return len(input), nil
}

func newWaitBuffer() *waitBuffer {
	return &waitBuffer{changed: make(chan struct{}, 1)}
}

func (b *waitBuffer) Write(input []byte) (int, error) {
	b.mu.Lock()
	written, err := b.data.Write(input)
	b.mu.Unlock()
	select {
	case b.changed <- struct{}{}:
	default:
	}
	return written, err
}

func (b *waitBuffer) waitContains(ctx context.Context, value []byte) bool {
	for {
		b.mu.Lock()
		found := bytes.Contains(b.data.Bytes(), value)
		b.mu.Unlock()
		if found {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-b.changed:
		}
	}
}

func (b *waitBuffer) bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return bytes.Clone(b.data.Bytes())
}

func changedDocumentMessage(version int, text string) map[string]any {
	return map[string]any{
		"jsonrpc": "2.0",
		"method": "textDocument/didChange",
		"params": map[string]any{
			"textDocument": map[string]any{
				"uri": "file:///project/source.go",
				"version": version,
			},
			"contentChanges": []any{map[string]any{"text": text}},
		},
	}
}

func openDocumentMessage(uri string, version int, text string) map[string]any {
	return map[string]any{
		"jsonrpc": "2.0",
		"method": "textDocument/didOpen",
		"params": map[string]any{
			"textDocument": map[string]any{
				"uri": uri,
				"version": version,
				"text": text,
			},
		},
	}
}

func writeLSPMessages(t *testing.T, writer io.Writer, messages ...map[string]any) {
	t.Helper()
	if _, err := writer.Write(framedMessages(t, messages...)); err != nil {
		t.Fatal(err)
	}
}

func receiveVersion(t *testing.T, versions <-chan int) int {
	t.Helper()
	select {
	case version := <-versions:
		return version
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for analysis version")
		return 0
	}
}

func (b *testBackend) Analyze(_ context.Context, document lsp.Document) (lsp.Analysis, error) {
	file, err := source.Load(document.Path, document.Text)
	if err != nil {
		return lsp.Analysis{}, err
	}
	result := b.analysis
	if b.analysisFor != nil {
		result = b.analysisFor(document)
	}
	if b.cancel != nil {
		b.cancel()
	}
	result.File = file
	return result, nil
}

func (*testBackend) WorkspaceFilesChanged(context.Context, lsp.WorkspaceFileChanges) error {
	return nil
}

func (b *testBackend) CodeActions(
	ctx context.Context,
	_ lsp.Document,
	_ lsp.Analysis,
	_ source.Range,
) ([]lsp.CodeAction, error) {
	if b.actionStarted != nil {
		close(b.actionStarted)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return append([]lsp.CodeAction(nil), b.actions...), nil
}

func (b *testBackend) Format(_ context.Context, _ lsp.Document) ([]byte, error) {
	return append([]byte(nil), b.formatted...), nil
}

func framedMessages(t *testing.T, messages ...map[string]any) []byte {
	t.Helper()
	var result bytes.Buffer
	for _, message := range messages {
		encoded, err := json.Marshal(message)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&result, "Content-Length: %d\r\n\r\n", len(encoded))
		result.Write(encoded)
	}
	return result.Bytes()
}

func decodeFrames(t *testing.T, input []byte) []map[string]any {
	t.Helper()
	reader := bufio.NewReader(bytes.NewReader(input))
	result := make([]map[string]any, 0)
	for {
		length := 0
		for {
			line, err := reader.ReadString('\n')
			if err == io.EOF && line == "" {
				return result
			}
			if err != nil {
				t.Fatal(err)
			}
			line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			if line == "" {
				break
			}
			name, value, found := strings.Cut(line, ":")
			if found && strings.EqualFold(name, "Content-Length") {
				length, err = strconv.Atoi(strings.TrimSpace(value))
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(reader, payload); err != nil {
			t.Fatal(err)
		}
		var message map[string]any
		if err := json.Unmarshal(payload, &message); err != nil {
			t.Fatal(err)
		}
		result = append(result, message)
	}
}

type workspaceFoldersBackend struct {
	testBackend
	folders chan []string
}

func (b *workspaceFoldersBackend) SetWorkspaceFolders(folders []string) {
	b.folders <- folders
}

// TestServeHandsWorkspaceFoldersToBackend covers the local folders the server
// passes on: the folder list wins over the root URI, the root URI stands in
// for a missing list, neither means no folder, a folder without a local file
// URI is skipped, and a folder change replaces the folders.
func TestServeHandsWorkspaceFoldersToBackend(t *testing.T) {
	t.Parallel()

	folder := func(uri string) map[string]any {
		return map[string]any{"uri": uri, "name": uri}
	}
	tests := []struct {
		name string
		params map[string]any
		change any
		want []string
		wantErr string
	}{
		{name: "no folder", params: map[string]any{"rootUri": nil}, want: []string{}},
		{
			name: "root URI",
			params: map[string]any{"rootUri": "file:///project"},
			want: []string{"/project"},
		},
		{
			name: "folder list",
			params: map[string]any{
				"rootUri": "file:///project",
				"workspaceFolders": []any{
					folder("file:///project/a"),
					folder("https://example.com/project"),
					folder("file:///project/b/"),
				},
			},
			want: []string{"/project/a", "/project/b"},
		},
		{
			name: "folder change",
			params: map[string]any{
				"workspaceFolders": []any{
					folder("file:///project/a"),
					folder("file:///project/b"),
				},
			},
			change: map[string]any{
				"added": []any{
					folder("file:///project/c"),
					folder("file:///project/b"),
					folder("https://example.com/project"),
				},
				"removed": []any{folder("file:///project/a")},
			},
			want: []string{"/project/b", "/project/c"},
		},
		{
			name: "invalid folder change",
			params: map[string]any{"rootUri": "file:///project"},
			change: "broken",
			want: []string{"/project"},
			wantErr: "decode request parameters",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				backend := &workspaceFoldersBackend{folders: make(chan []string, 2)}
				reader, writer := io.Pipe()
				defer reader.Close()
				output := newWaitBuffer()
				serveDone := make(chan error, 1)
				ctx, cancel := context.WithTimeout(
					context.Background(),
					5 * time.Second,
				)
				defer cancel()
				go func() {
					serveDone <- lsp.Serve(ctx, reader, output, backend)
				}()
				messages := []map[string]any{
					{
						"jsonrpc": "2.0",
						"id": 1,
						"method": "initialize",
						"params": test.params,
					},
				}
				if test.change != nil {
					messages = append(
						messages,
						map[string]any{
							"jsonrpc": "2.0",
							"method": "workspace/didChangeWorkspaceFolders",
							"params": map[string]any{
								"event": test.change,
							},
						},
					)
				}
				writeLSPMessages(t, writer, messages...)
				if !output.waitContains(ctx, []byte(`"changeNotifications":true`)) {
					t.Fatalf(
						"initialize did not advertise folder changes: %s",
						output.bytes(),
					)
				}
				if err := writer.Close(); err != nil {
					t.Fatal(err)
				}
				if err := <-serveDone;
					(err == nil) != (test.wantErr == "") ||
						(err != nil &&
							!strings.Contains(
								err.Error(),
								test.wantErr,
							)) {
					t.Fatalf("Serve() error = %v, want %q", err, test.wantErr)
				}
				var got []string
				for len(backend.folders) > 0 {
					got = <-backend.folders
				}
				if got == nil || !slices.Equal(got, test.want) {
					t.Fatalf(
						"workspace folders = %#v, want %#v",
						got,
						test.want,
					)
				}
			},
		)
	}
}

type foldersWatchedWorkspaceBackend struct {
	watchedWorkspaceBackend
}

func (*foldersWatchedWorkspaceBackend) SetWorkspaceFolders([]string) {}

func (b *foldersWatchedWorkspaceBackend) AnalyzeWorkspace(
	_ context.Context,
	documents []lsp.Document,
) ([]lsp.WorkspaceAnalysis, error) {
	b.count++
	results := make([]lsp.WorkspaceAnalysis, len(documents))
	for index, document := range documents {
		file, err := source.LoadModuleFile(document.Path, document.Text, nil)
		if err != nil {
			return nil, err
		}
		results[index] = lsp.WorkspaceAnalysis{
			Document: document,
			Analysis: lsp.Analysis{File: file},
		}
	}
	b.analyses <- b.count
	return results, nil
}

// TestServeReanalyzesOpenGoModAfterWorkspaceFoldersChange covers a folder
// change: whether check reaches an open go.mod follows the folders, so the
// server analyzes again, without reporting a changed file.
func TestServeReanalyzesOpenGoModAfterWorkspaceFoldersChange(t *testing.T) {
	t.Parallel()

	backend := &foldersWatchedWorkspaceBackend{
		watchedWorkspaceBackend{
			analyses: make(chan int, 2),
			changes: make(chan lsp.WorkspaceFileChanges, 1),
		},
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": "file:///project/go.mod",
					"version": 1,
					"text": "module example.com/project\n",
				},
			},
		},
	)
	if count := receiveVersion(t, backend.analyses); count != 1 {
		t.Fatalf("initial workspace analysis = %d, want 1", count)
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{
			"jsonrpc": "2.0",
			"method": "workspace/didChangeWorkspaceFolders",
			"params": map[string]any{
				"event": map[string]any{
					"added": []any{
						map[string]any{
							"uri": "file:///project",
							"name": "project",
						},
					},
					"removed": []any{},
				},
			},
		},
	)
	if count := receiveVersion(t, backend.analyses); count != 2 {
		t.Fatalf("workspace analysis after the folder change = %d, want 2", count)
	}
	// The folders decide only which go.mod files check reaches, so no
	// file is reported as changed and the typed caches stay.
	if len(backend.changes) != 0 {
		t.Fatalf("folder change reported file changes %#v", <-backend.changes)
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
}

// slowModuleBackend blocks the analysis of go.mod documents until released.
type slowModuleBackend struct {
	testBackend
	moduleStarted chan struct{}
	started sync.Once
	release chan struct{}
	mu sync.Mutex
	goAnalyses int
	changes []lsp.WorkspaceFileChanges
}

func (b *slowModuleBackend) WorkspaceFilesChanged(
	_ context.Context,
	changes lsp.WorkspaceFileChanges,
) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.changes = append(b.changes, changes)
	return nil
}

func (b *slowModuleBackend) counts() (int, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.goAnalyses, len(b.changes)
}

func (b *slowModuleBackend) AnalyzeWorkspace(
	ctx context.Context,
	documents []lsp.Document,
) ([]lsp.WorkspaceAnalysis, error) {
	results := make([]lsp.WorkspaceAnalysis, len(documents))
	for index, document := range documents {
		load := source.Load
		if filepath.Base(document.Path) != "go.mod" {
			b.mu.Lock()
			b.goAnalyses++
			b.mu.Unlock()
		} else {
			b.started.Do(
				func() {
					close(b.moduleStarted)
				},
			)
			select {
			case <-b.release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			load = func(path string, input []byte) (*source.File, error) {
				return source.LoadModuleFile(path, input, nil)
			}
		}
		file, err := load(document.Path, document.Text)
		if err != nil {
			return nil, err
		}
		results[index] = lsp.WorkspaceAnalysis{
			Document: document,
			Analysis: lsp.Analysis{File: file},
		}
	}
	return results, nil
}

// TestServePublishesGoDiagnosticsBeforeASlowGoModAnalysis opens a go.mod and
// a Go document. The go.mod analysis blocks, as a cold module listing does;
// the Go document's diagnostics still publish, and the go.mod's follow once
// its analysis finishes.
func TestServePublishesGoDiagnosticsBeforeASlowGoModAnalysis(t *testing.T) {
	t.Parallel()

	backend := &slowModuleBackend{
		moduleStarted: make(chan struct{}),
		release: make(chan struct{}),
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	open := func(uri, text string) map[string]any {
		return map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": uri,
					"version": 1,
					"text": text,
				},
			},
		}
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		open("file:///project/go.mod", "module example.com/project\n"),
		open("file:///project/source.go", "package sample\n"),
	)
	select {
	case <-backend.moduleStarted:
	case <-ctx.Done():
		t.Fatal("the go.mod analysis did not start")
	}
	if !output.waitContains(ctx, []byte(`"uri":"file:///project/source.go"`)) {
		t.Fatalf("Go diagnostics waited for the go.mod analysis: %s", output.bytes())
	}
	if bytes.Contains(output.bytes(), []byte(`"uri":"file:///project/go.mod"`)) {
		t.Fatalf(
			"go.mod diagnostics published before its analysis finished: %s",
			output.bytes(),
		)
	}
	close(backend.release)
	if !output.waitContains(ctx, []byte(`"uri":"file:///project/go.mod"`)) {
		t.Fatalf("go.mod diagnostics did not publish: %s", output.bytes())
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
}

// startSlowModuleSession opens a go.mod and a Go document and waits until
// the Go document's diagnostics publish while the go.mod analysis blocks.
func startSlowModuleSession(
	t *testing.T,
) (*slowModuleBackend, *io.PipeWriter, *waitBuffer, chan error, context.Context) {
	t.Helper()
	backend := &slowModuleBackend{
		moduleStarted: make(chan struct{}),
		release: make(chan struct{}),
	}
	reader, writer := io.Pipe()
	t.Cleanup(
		func() {
			reader.Close()
		},
	)
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	t.Cleanup(cancel)
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	open := func(uri, text string) map[string]any {
		return map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": uri,
					"version": 1,
					"text": text,
				},
			},
		}
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		open("file:///project/go.mod", "module example.com/project\n"),
		open("file:///project/source.go", "package sample\n"),
	)
	select {
	case <-backend.moduleStarted:
	case <-ctx.Done():
		t.Fatal("the go.mod analysis did not start")
	}
	if !output.waitContains(ctx, []byte(`"uri":"file:///project/source.go"`)) {
		t.Fatalf("Go diagnostics did not publish: %s", output.bytes())
	}
	return backend, writer, output, serveDone, ctx
}

// TestServeAppliesAWatchedChangeBetweenAnalysisParts changes a watched file
// after the Go part published but before the go.mod part finished. The
// server tells the backend once and analyzes once more.
func TestServeAppliesAWatchedChangeBetweenAnalysisParts(t *testing.T) {
	t.Parallel()

	backend, writer, output, serveDone, ctx := startSlowModuleSession(t)
	writeLSPMessages(
		t,
		writer,
		map[string]any{
			"jsonrpc": "2.0",
			"method": "workspace/didChangeWatchedFiles",
			"params": map[string]any{
				"changes": []any{
					map[string]any{
						"uri": "file:///project/helper.go",
						"type": 2,
					},
				},
			},
		},
	)
	for {
		analyses, changes := backend.counts()
		if analyses == 2 && changes == 1 {
			break
		}
		if analyses > 2 || changes > 1 {
			t.Fatalf(
				"Go analyses %d and file changes %d, want 2 and 1",
				analyses,
				changes,
			)
		}
		select {
		case <-ctx.Done():
			t.Fatalf(
				"Go analyses %d and file changes %d, want 2 and 1",
				analyses,
				changes,
			)
		case <-time.After(10 * time.Millisecond):
		}
	}
	close(backend.release)
	if !output.waitContains(ctx, []byte(`"uri":"file:///project/go.mod"`)) {
		t.Fatalf("go.mod diagnostics did not publish: %s", output.bytes())
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
	if analyses, changes := backend.counts(); analyses != 2 || changes != 1 {
		t.Fatalf("Go analyses %d and file changes %d, want 2 and 1", analyses, changes)
	}
}

// TestServeExitsBetweenAnalysisParts shuts down and exits while the go.mod
// part still runs; the session ends cleanly.
func TestServeExitsBetweenAnalysisParts(t *testing.T) {
	t.Parallel()

	_, writer, _, serveDone, ctx := startSlowModuleSession(t)
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("Serve() = %v", err)
		}
	case <-ctx.Done():
		t.Fatal("Serve() did not return after exit")
	}
}

// TestServeAnswersGoCodeActionsBeforeASlowGoModAnalysis asks for a Go
// document's code actions after its diagnostics published while the go.mod
// analysis still runs; the answer does not wait for the go.mod.
func TestServeAnswersGoCodeActionsBeforeASlowGoModAnalysis(t *testing.T) {
	t.Parallel()

	backend, writer, output, serveDone, ctx := startSlowModuleSession(t)
	writeLSPMessages(
		t,
		writer,
		map[string]any{
			"jsonrpc": "2.0",
			"id": 7,
			"method": "textDocument/codeAction",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
				"range": map[string]any{
					"start": map[string]any{"line": 0, "character": 0},
					"end": map[string]any{"line": 0, "character": 0},
				},
			},
		},
	)
	if !output.waitContains(ctx, []byte(`"id":7,"result"`)) {
		t.Fatalf("the Go code action waited for the go.mod analysis: %s", output.bytes())
	}
	close(backend.release)
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
}

// TestServeAnswersQueuedGoCodeActionsWhenTheGoPartPublishes queues a Go
// document's code action before any analysis finished; it is answered once
// the Go part publishes, while the go.mod part still runs.
func TestServeAnswersQueuedGoCodeActionsWhenTheGoPartPublishes(t *testing.T) {
	t.Parallel()

	backend := &slowModuleBackend{
		moduleStarted: make(chan struct{}),
		release: make(chan struct{}),
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	output := newWaitBuffer()
	serveDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
	defer cancel()
	go func() {
		serveDone <- lsp.Serve(ctx, reader, output, backend)
	}()
	open := func(uri, text string) map[string]any {
		return map[string]any{
			"jsonrpc": "2.0",
			"method": "textDocument/didOpen",
			"params": map[string]any{
				"textDocument": map[string]any{
					"uri": uri,
					"version": 1,
					"text": text,
				},
			},
		}
	}
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
		open("file:///project/go.mod", "module example.com/project\n"),
		open("file:///project/source.go", "package sample\n"),
		map[string]any{
			"jsonrpc": "2.0",
			"id": 8,
			"method": "textDocument/codeAction",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/source.go"},
				"range": map[string]any{
					"start": map[string]any{"line": 0, "character": 0},
					"end": map[string]any{"line": 0, "character": 0},
				},
			},
		},
	)
	if !output.waitContains(ctx, []byte(`"id":8,"result"`)) {
		t.Fatalf(
			"the queued Go code action waited for the go.mod analysis: %s",
			output.bytes(),
		)
	}
	close(backend.release)
	writeLSPMessages(
		t,
		writer,
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "shutdown"},
		map[string]any{"jsonrpc": "2.0", "method": "exit"},
	)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
}
