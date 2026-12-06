package consumer

import "money"

// A listed type that governs nothing is reported once per package.
func second() money.Free { return money.Free{} }
