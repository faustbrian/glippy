//go:build go1.1

package domain

type BuildTagged struct {
	TaggedID string // want `domain/typed-identifier: field TaggedID has bare type string`
}
