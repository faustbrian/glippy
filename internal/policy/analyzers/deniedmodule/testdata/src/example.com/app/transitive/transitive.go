package transitive

import (
	"legacy.example/errors/wrap" // want `architecture/module-dependency-deny: legacy.example/errors/wrap belongs to denied module legacy.example/errors: use the standard errors package$`
	"retired.example/log/adapter" // want `retired.example/log/adapter belongs to denied module retired.example/log: use log/slog$` `retired.example/log/adapter brings in denied module legacy.example/errors through retired.example/log/adapter -> legacy.example/errors:`
	"vendor.example/clean"
	"vendor.example/client" // want `architecture/module-dependency-deny: vendor.example/client brings in denied module legacy.example/errors through vendor.example/client -> legacy.example/errors/wrap: use the standard errors package`
	"vendor.example/deep" // want `vendor.example/deep brings in denied module legacy.example/errors through vendor.example/deep -> vendor.example/client -> legacy.example/errors/wrap:` `vendor.example/deep brings in denied module retired.example/log through vendor.example/deep -> vendor.example/logging -> retired.example/log: use log/slog`
	"vendor.example/major"
	"vendor.example/usesv2"
)

func Run() {
	_, _, _, _, _ = clean.Call(), client.Call(), deep.Call(), major.Call(), adapter.Print()
	_ = wrap.Wrap(nil)
	usesv2.Call()
}
