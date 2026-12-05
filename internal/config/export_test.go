package config

import "reflect"

// FileConfigType exposes the decoded configuration schema to the external
// tests.
func FileConfigType() reflect.Type {
	return reflect.TypeFor[fileConfig]()
}
