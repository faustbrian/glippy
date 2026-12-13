package config

import (
	"os"
	"reflect"
)

// FileConfigType exposes the decoded configuration schema to the external
// tests.
func FileConfigType() reflect.Type {
	return reflect.TypeFor[fileConfig]()
}

// ReplaceWorkspaceInspection replaces the workspace marker inspection until
// the returned restore function runs.
func ReplaceWorkspaceInspection(inspect func(string) (os.FileInfo, error)) func() {
	previous := inspectWorkspacePath
	inspectWorkspacePath = inspect
	return func() {
		inspectWorkspacePath = previous
	}
}
