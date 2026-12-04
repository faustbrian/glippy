// Package users owns user accounts.
package users

import "fmt"

func Print() { fmt.Println("users") } // want `architecture/package-layout: users.go must not contain "fmt.Println"`

var legacy = "legacy_users" // want `users.go must not contain "legacy.users"`
