package httpdefaults

import (
	"fmt"
	"io"
	"log"
	httpalias "net/http"
)

func CheckedClone() (*httpalias.Transport, error) {
	defaultTransport, ok := httpalias.DefaultTransport.(*httpalias.Transport)
	if !ok {
		return nil, fmt.Errorf("http.DefaultTransport is %T", httpalias.DefaultTransport)
	}
	return defaultTransport.Clone(), nil
}

func DeclaredClone() *httpalias.Transport {
	var defaultTransport = httpalias.DefaultTransport.(*httpalias.Transport)
	return defaultTransport.Clone()
}

func TypeOnlyFormatting(writer io.Writer) {
	_ = fmt.Sprintf("%d %T %%", 1, httpalias.DefaultClient)
	fmt.Fprintf(writer, "%*d %T", 2, 3, httpalias.DefaultTransport)
}

func CheckedNearMisses(writer io.Writer) *httpalias.Transport {
	shared, ok := httpalias.DefaultTransport.(*httpalias.Transport) // want `http/no-default-client: http.DefaultTransport has shared implicit lifecycle and timeout policy`
	if !ok {
		return nil
	}
	_ = shared.Clone()
	_ = fmt.Sprintf("%v", httpalias.DefaultTransport)    // want `http/no-default-client: http.DefaultTransport has shared implicit lifecycle and timeout policy`
	_ = fmt.Sprintf("%[1]T", httpalias.DefaultTransport) // want `http/no-default-client: http.DefaultTransport has shared implicit lifecycle and timeout policy`
	format := "%T"
	fmt.Fprintf(writer, format, httpalias.DefaultClient) // want `http/no-default-client: http.DefaultClient has shared implicit lifecycle and timeout policy`
	unused, _ := httpalias.DefaultTransport.(*httpalias.Transport) // want `http/no-default-client: http.DefaultTransport has shared implicit lifecycle and timeout policy`
	_ = unused
	return shared
}

func UseNearMisses(arguments []any) {
	mutated, ok := httpalias.DefaultTransport.(*httpalias.Transport) // want `http/no-default-client: http.DefaultTransport has shared implicit lifecycle and timeout policy`
	if ok {
		mutated.MaxIdleConns = 0
		_ = mutated.Clone()
	}
	method := httpalias.DefaultTransport.(*httpalias.Transport) // want `http/no-default-client: http.DefaultTransport has shared implicit lifecycle and timeout policy`
	cloneLater := method.Clone
	_ = cloneLater()
	_ = fmt.Sprintf("%T", arguments...)
	_ = fmt.Sprintf("%T", httpalias.DefaultTransport, httpalias.DefaultClient) // want `http/no-default-client: http.DefaultClient has shared implicit lifecycle and timeout policy`
	_ = fmt.Sprintf("%5-T", httpalias.DefaultTransport)                        // want `http/no-default-client: http.DefaultTransport has shared implicit lifecycle and timeout policy`
	_ = fmt.Sprintf("%**T", 1, 2, httpalias.DefaultClient)                     // want `http/no-default-client: http.DefaultClient has shared implicit lifecycle and timeout policy`
	_ = fmt.Sprintf("%-08.*T", 3, httpalias.DefaultClient)
	_ = fmt.Appendf(nil, "%T", httpalias.DefaultClient)
	log.Printf("%T", httpalias.DefaultTransport) // want `http/no-default-client: http.DefaultTransport has shared implicit lifecycle and timeout policy`
}
