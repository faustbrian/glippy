package service

import (
	"fmt"

	legacy "legacy.example/errors" // want `architecture/module-dependency-deny: legacy.example/errors belongs to denied module legacy.example/errors: use the standard errors package`
	"legacy.example/errors/wrap" // want `legacy.example/errors/wrap belongs to denied module legacy.example/errors`
	"vendor.example/clean"
	"vendor.example/client"
)

func Run() error {
	_ = fmt.Sprint(clean.Call(), client.Call(), wrap.Wrap(nil))
	return legacy.New("x")
}
