package analysis

import (
	"context"
	"maps"
	"reflect"
	"sync"

	"github.com/faustbrian/glippy/internal/cache"
)

// DirectoryReadsResult is implemented by the result of an adapted package
// analyzer whose findings depend on directory listings outside the loaded
// package sources. DirectoryReads returns every directory the analyzer
// listed for one package, with a digest of what it read there, in a form
// the analyzer itself defines and can recompute; a caller that keeps a
// result across file system changes revalidates it with that analyzer's
// own listing. A digest no listing produces marks a directory the analyzer
// read inconsistently, so the result is never current. [PackageResult.DirectoryReads] collects them by rule.
//
// Only the adapted analyzer itself may return this result; a prerequisite
// that does is refused at adaptation. An analyzer with facts in any step may
// not return it either, because fact-bearing adapted analyzers use the
// persistent package cache, which neither stores nor revalidates directory
// reads. Adapted analyzers without facts are cached for a whole run and
// for each root, keyed by the current listing of every directory read.
// Only package-layout's listings can be listed again; any other analyzer
// with this result must be run-scoped.
type DirectoryReadsResult interface {
	DirectoryReads() map[string]cache.Digest
}

var directoryReadsResultType = reflect.TypeFor[DirectoryReadsResult]()

// recordsDirectoryReads reports whether an analyzer result type carries
// directory reads.
func recordsDirectoryReads(resultType reflect.Type) bool {
	return resultType != nil && resultType.Implements(directoryReadsResultType)
}

type directoryReadsContextKey struct{}

// directoryReadsRecorder collects the directory reads of one package run,
// by rule and by the package whose pass read them.
type directoryReadsRecorder struct {
	mu sync.Mutex
	reads map[string]map[string]cache.Digest
	byPackage map[string]map[string]map[string]cache.Digest
}

func withDirectoryReads(ctx context.Context, recorder *directoryReadsRecorder) context.Context {
	return context.WithValue(ctx, directoryReadsContextKey{}, recorder)
}

// recordDirectoryReads adds a final analyzer result's directory reads to the
// run's recorder, when the result carries them and a run records them.
func recordDirectoryReads(ctx context.Context, ruleID, packageID string, result any) {
	carrier, carries := result.(DirectoryReadsResult)
	if !carries {
		return
	}
	recorder, _ := ctx.Value(directoryReadsContextKey{}).(*directoryReadsRecorder)
	if recorder == nil {
		return
	}
	reads := carrier.DirectoryReads()
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if recorder.reads == nil {
		recorder.reads = make(map[string]map[string]cache.Digest)
	}
	if recorder.reads[ruleID] == nil {
		recorder.reads[ruleID] = make(map[string]cache.Digest)
	}
	maps.Copy(recorder.reads[ruleID], reads)
	// A package that read no directory keeps no entry, so its root's result
	// is stored at its key alone.
	if len(reads) == 0 {
		return
	}
	if recorder.byPackage == nil {
		recorder.byPackage = make(map[string]map[string]map[string]cache.Digest)
	}
	if recorder.byPackage[packageID] == nil {
		recorder.byPackage[packageID] = make(map[string]map[string]cache.Digest)
	}
	if recorder.byPackage[packageID][ruleID] == nil {
		recorder.byPackage[packageID][ruleID] = make(map[string]cache.Digest)
	}
	maps.Copy(recorder.byPackage[packageID][ruleID], reads)
}

// packageSnapshot returns the reads recorded so far, by package and rule.
func (r *directoryReadsRecorder) packageSnapshot() map[string]map[string]map[string]cache.Digest {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make(map[string]map[string]map[string]cache.Digest, len(r.byPackage))
	for packageID, byRule := range r.byPackage {
		result[packageID] = make(map[string]map[string]cache.Digest, len(byRule))
		for ruleID, reads := range byRule {
			result[packageID][ruleID] = maps.Clone(reads)
		}
	}
	return result
}

// snapshot returns the reads recorded so far, by rule.
func (r *directoryReadsRecorder) snapshot() map[string]map[string]cache.Digest {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make(map[string]map[string]cache.Digest, len(r.reads))
	for ruleID, reads := range r.reads {
		result[ruleID] = maps.Clone(reads)
	}
	return result
}
