package httptimeout

import (
	"net/http"
	"time"
)

type clientValue interface{ http.Client }

type clientPointer interface{ *http.Client }

type nestedClient interface{ clientValue }

type clientOrElement interface{ http.Client | localElement }

type clientCopy http.Client

type clientOrCopy interface{ http.Client | clientCopy }

type clientUnion interface{ clientValue | nestedClient }

func genericValueElements[T clientValue](timeout time.Duration) {
	_ = []T{{}}               // want `http/client-timeout: http.Client must declare a positive Timeout`
	_ = map[string]T{"k": {}} // want `http/client-timeout: http.Client must declare a positive Timeout`
	_ = [1]T{{Timeout: 0}}    // want `http/client-timeout: http.Client Timeout must be positive`
	_ = []T{{Timeout: time.Second}}
	_ = map[string]T{"k": {Timeout: timeout}}
	_ = T{} // want `http/client-timeout: http.Client must declare a positive Timeout`
	_ = T{Timeout: time.Second}
}

func genericPointerElements[T clientPointer]() {
	_ = []T{{}}                          // want `http/client-timeout: http.Client must declare a positive Timeout`
	_ = map[string]T{"k": {Timeout: -1}} // want `http/client-timeout: http.Client Timeout must be positive`
	_ = []T{{Timeout: time.Second}}
}

func genericInlineConstraint[T interface{ http.Client }]() {
	_ = []T{{}} // want `http/client-timeout: http.Client must declare a positive Timeout`
}

func genericNestedConstraint[T nestedClient]() {
	_ = []T{{}} // want `http/client-timeout: http.Client must declare a positive Timeout`
}

func genericPointerToValueElements[T clientValue]() {
	_ = []*T{{}} // want `http/client-timeout: http.Client must declare a positive Timeout`
	_ = map[string]*T{"k": {Timeout: time.Second}}
}

func genericPointerParameterElements[X clientValue, P interface{ *X }]() {
	_ = []P{{}} // want `http/client-timeout: http.Client must declare a positive Timeout`
	_ = []P{{Timeout: time.Second}}
}

func genericUnionOfConstraints[T clientUnion]() {
	_ = []T{{}} // want `http/client-timeout: http.Client must declare a positive Timeout`
}

// A type set that admits another type, even one sharing http.Client's
// underlying struct, is not an http.Client.
func genericNearMisses[T any, U clientOrElement, V ~struct{ Timeout time.Duration }, W clientOrCopy]() {
	_ = []T{}
	_ = []U{}
	_ = []V{{}}
	_ = []W{{}}
	_ = W{}
}
