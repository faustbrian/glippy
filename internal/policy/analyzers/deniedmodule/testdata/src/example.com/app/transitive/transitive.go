package transitive

import (
	"legacy.example/errors/wrap" // want `architecture/module-dependency-deny: legacy.example/errors/wrap belongs to denied module legacy.example/errors: use the standard errors package$`
	"vendor.example/clean"
	"vendor.example/client" // want `architecture/module-dependency-deny: vendor.example/client brings in denied module legacy.example/errors through vendor.example/client -> legacy.example/errors/wrap: use the standard errors package`
	"vendor.example/deep" // want `vendor.example/deep brings in denied module legacy.example/errors through vendor.example/deep -> vendor.example/client -> legacy.example/errors/wrap:`
	"vendor.example/major"
	"vendor.example/usesv2"
)

func Run() {
	_, _, _, _ = clean.Call(), client.Call(), deep.Call(), major.Call()
	_ = wrap.Wrap(nil)
	usesv2.Call()
}
