package analysis

import (
	"bytes"
	"context"
	"encoding/gob"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/cache"
)

func TestPackageFactClosureUnchangedSeesEditsAnywhereInTheClosure(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	leaf := filepath.Join(directory, "leaf.go")
	importer := filepath.Join(directory, "importer.go")
	sum := filepath.Join(directory, "go.sum")
	for _, path := range []string{leaf, importer} {
		if err := os.WriteFile(path, []byte("package p\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stamp := func(path string) packageFactSourceStamp {
		t.Helper()
		result, err := stampPackageFactSource(path)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	metadata := packageFactMetadata{
		imports: map[string][]string{"example.com/importer": {"example.com/leaf", "C"}},
		stamps: map[string][]packageFactSourceStamp{
			"example.com/leaf": {stamp(leaf)},
			"example.com/importer": {stamp(importer), stamp(directory)},
		},
		moduleStamps: []packageFactSourceStamp{{path: sum, missing: true}},
	}
	if !metadata.closureUnchanged("example.com/importer", map[string]bool{}) {
		t.Fatal("closureUnchanged() = false before any edit")
	}
	// An edit to an import makes its importer's closure stale.
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(leaf, later, later); err != nil {
		t.Fatal(err)
	}
	if metadata.closureUnchanged("example.com/importer", map[string]bool{}) {
		t.Fatal("closureUnchanged() = true after the import changed")
	}
	metadata.stamps["example.com/leaf"] = []packageFactSourceStamp{stamp(leaf)}
	// A module file that appears during the run changes every closure.
	if err := os.WriteFile(sum, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if metadata.closureUnchanged("example.com/leaf", map[string]bool{}) {
		t.Fatal("closureUnchanged() = true after go.sum appeared")
	}
}

func TestRacyPackageFactStampMarksRecentAndFutureModifications(t *testing.T) {
	t.Parallel()

	listed := time.Now()
	for _, test := range
		[]struct {
			modified time.Time
			missing bool
			want bool
		}{
			{modified: listed.Add(-time.Hour), want: false},
			{modified: listed.Add(-time.Second), want: true},
			{modified: listed.Add(time.Hour), want: true},
			{missing: true, want: false},
		} {
		stamp := packageFactSourceStamp{modified: test.modified, missing: test.missing}
		if got := racyPackageFactStamp(stamp, listed); got != test.want {
			t.Errorf(
				"racyPackageFactStamp(%v, missing=%t) = %t, want %t",
				test.modified,
				test.missing,
				got,
				test.want,
			)
		}
	}
}

func TestStoreDependencyFactsComparesFactsOnAWriteConflict(t *testing.T) {
	t.Parallel()

	rule, analyzer := packageAnalyzerCacheTestRule()
	const path = "example.com/dep"
	empty, err := encodeEmptyPackageFactSnapshot(analyzer, path)
	if err != nil {
		t.Fatal(err)
	}
	identities, err := declaredFactTypeIdentities(analyzer)
	if err != nil {
		t.Fatal(err)
	}
	var identity factTypeIdentity
	for found := range identities {
		identity = found
	}
	value, err := encodeFact(&snapshotFact{Value: "different"})
	if err != nil {
		t.Fatal(err)
	}
	different, err := json.Marshal(
		packageFactSnapshot{
			Version: factSnapshotVersion,
			Analyzer: analyzer.Name,
			PackagePath: path,
			PackageFacts: []persistedFact{{Type: identity, Value: value}},
			ObjectFacts: []persistedObjectFact{},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	entry := func(packageID string, snapshots ...[]byte) []byte {
		t.Helper()
		encoded, err := json.Marshal(
			dependencyFactCacheEntry{
				Version: dependencyFactCacheVersion,
				RuleID: rule.metadata.ID,
				PackageID: packageID,
				PackagePath: path,
				Snapshots: snapshots,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	for _, test := range
		[]struct {
			name string
			existing []byte
			wantErr bool
			// wantReplaced reports whether the store ends up holding the
			// computed entry instead of the existing one.
			wantReplaced bool
		}{
			// Same facts in different bytes, as another process may write.
			{name: "equal facts", existing: append(entry(path, empty), '\n')},
			{name: "undecodable entry", existing: entry(path), wantReplaced: true},
			{
				name: "stale identity",
				existing: entry("other-id", empty),
				wantReplaced: true,
			},
			{name: "different facts", existing: entry(path, different), wantErr: true},
		} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(
					func() {
						if err := store.Close(); err != nil {
							t.Error(err)
						}
					},
				)
				key := cache.Key(cache.DigestOf([]byte(test.name)))
				if err := store.Put(context.Background(), key, test.existing);
					err != nil {
					t.Fatal(err)
				}
				retained := newRetainedPackageFactStore()
				if err := retained.put(
					&retainedPackageFact{
						id: path,
						path: path,
						snapshots: [][]byte{empty},
					},
				);
					err != nil {
					t.Fatal(err)
				}
				err = rule.storeDependencyFacts(
					context.Background(),
					&packageCachePlan{
						options: PackageCacheOptions{Store: store},
					},
					key,
					path,
					retained,
				)
				if (err != nil) != test.wantErr {
					t.Fatalf(
						"storeDependencyFacts() error = %v, want error %t",
						err,
						test.wantErr,
					)
				}
				stored, found, err := store.Get(context.Background(), key)
				if err != nil || !found {
					t.Fatalf("Get() = %t, %v", found, err)
				}
				if replaced := !bytes.Equal(stored, test.existing);
					replaced != test.wantReplaced {
					t.Fatalf(
						"entry replaced = %t, want %t",
						replaced,
						test.wantReplaced,
					)
				}
				if test.wantReplaced && !bytes.Equal(stored, entry(path, empty)) {
					t.Fatalf(
						"replaced entry = %s, want the computed one",
						stored,
					)
				}
			},
		)
	}
}

// factCacheGobWarmup takes the lowest gob type IDs in this test process, so
// snapshotFact never gets the IDs a fresh process gives it.
var factCacheGobWarmup = func() error {
	type warmup struct {
		A, B int
	}
	return gob.NewEncoder(io.Discard).Encode(warmup{})
}()

func TestDependencyFactCacheAcceptsFactsEncodedByAnotherProcess(t *testing.T) {
	t.Parallel()

	if factCacheGobWarmup != nil {
		t.Fatal(factCacheGobWarmup)
	}
	rule, analyzer := packageAnalyzerCacheTestRule()
	const path = "example.com/dep"
	// snapshotFact{Value: "same"} as a process that used gob for nothing
	// else encodes it.
	foreign := []byte{
		0x23,
		0x7f,
		0x3,
		0x1,
		0x1,
		0xc,
		0x73,
		0x6e,
		0x61,
		0x70,
		0x73,
		0x68,
		0x6f,
		0x74,
		0x46,
		0x61,
		0x63,
		0x74,
		0x1,
		0xff,
		0x80,
		0x0,
		0x1,
		0x1,
		0x1,
		0x5,
		0x56,
		0x61,
		0x6c,
		0x75,
		0x65,
		0x1,
		0xc,
		0x0,
		0x0,
		0x0,
		0x9,
		0xff,
		0x80,
		0x1,
		0x4,
		0x73,
		0x61,
		0x6d,
		0x65,
		0x0,
	}
	local, err := encodeFact(&snapshotFact{Value: "same"})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(foreign, local) {
		t.Fatal(
			"this process encodes snapshotFact like a fresh process; the test needs different bytes",
		)
	}
	identities, err := declaredFactTypeIdentities(analyzer)
	if err != nil {
		t.Fatal(err)
	}
	var identity factTypeIdentity
	for found := range identities {
		identity = found
	}
	snapshot := func(value []byte) []byte {
		t.Helper()
		encoded, err := json.Marshal(
			packageFactSnapshot{
				Version: factSnapshotVersion,
				Analyzer: analyzer.Name,
				PackagePath: path,
				PackageFacts: []persistedFact{{Type: identity, Value: value}},
				ObjectFacts: []persistedObjectFact{},
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	canonical, err := canonicalDependencyFactSnapshot(analyzer, path, snapshot(foreign))
	if err != nil || !bytes.Equal(canonical, snapshot(local)) {
		t.Fatalf(
			"canonicalDependencyFactSnapshot() = %q, %v; want this process's encoding",
			canonical,
			err,
		)
	}
	// A write that meets the other process's entry for the same facts
	// keeps it and succeeds.
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	existing, err := json.Marshal(
		dependencyFactCacheEntry{
			Version: dependencyFactCacheVersion,
			RuleID: rule.metadata.ID,
			PackageID: path,
			PackagePath: path,
			Snapshots: [][]byte{snapshot(foreign)},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	key := cache.Key(cache.DigestOf([]byte("foreign")))
	if err := store.Put(context.Background(), key, existing); err != nil {
		t.Fatal(err)
	}
	retained := newRetainedPackageFactStore()
	if err := retained.put(
		&retainedPackageFact{id: path, path: path, snapshots: [][]byte{snapshot(local)}},
	);
		err != nil {
		t.Fatal(err)
	}
	if err := rule.storeDependencyFacts(
		context.Background(),
		&packageCachePlan{options: PackageCacheOptions{Store: store}},
		key,
		path,
		retained,
	);
		err != nil {
		t.Fatalf(
			"storeDependencyFacts() = %v, want the other process's equal facts kept",
			err,
		)
	}
}
