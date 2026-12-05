package httptimeout

import (
	httpalias "net/http"
	"time"
)

type clientRef *httpalias.Client

type localElement struct{ Timeout time.Duration }

func elementLiterals(transport httpalias.RoundTripper, timeout time.Duration) {
	_ = []httpalias.Client{{Transport: transport}}       // want `http/client-timeout: http.Client must declare a positive Timeout`
	_ = map[string]httpalias.Client{"a": {}}             // want `http/client-timeout: http.Client must declare a positive Timeout`
	_ = [1]httpalias.Client{{Timeout: 0}}                // want `http/client-timeout: http.Client Timeout must be positive`
	_ = []*httpalias.Client{{}}                          // want `http/client-timeout: http.Client must declare a positive Timeout`
	_ = map[string]*httpalias.Client{"a": {Timeout: -1}} // want `http/client-timeout: http.Client Timeout must be positive`
	_ = []clientRef{{}}                                  // want `http/client-timeout: http.Client must declare a positive Timeout`
	_ = [][]httpalias.Client{{{}}}                       // want `http/client-timeout: http.Client must declare a positive Timeout`
	_ = map[*httpalias.Client]bool{{}: true}             // want `http/client-timeout: http.Client must declare a positive Timeout`
	_ = []httpalias.Client{{Timeout: time.Second}}
	_ = []*httpalias.Client{{Timeout: time.Second}}
	_ = []*httpalias.Client{&httpalias.Client{Timeout: time.Second}}
	_ = map[string]httpalias.Client{"a": {Timeout: time.Second}}
	_ = []httpalias.Client{{Timeout: timeout}}
	_ = []*localElement{{}}
	_ = []httpalias.Client{
		{ // want `http/client-timeout: http.Client must declare a positive Timeout`
		},
	}
}
