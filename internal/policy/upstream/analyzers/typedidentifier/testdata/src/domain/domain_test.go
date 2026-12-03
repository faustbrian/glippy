package domain

// Test helpers may use raw identifiers.
type Fixture struct {
	FixtureID string
}

func NewFixture(fixtureID string) Fixture { return Fixture{FixtureID: fixtureID} }
