// Package dependencies imports a wide standard-library graph so a package
// load with dependency syntax parses several hundred dependency files.
package dependencies

import (
	"encoding/json"
	"net/http"
)

// Handler writes one JSON document.
func Handler(writer http.ResponseWriter, _ *http.Request) {
	_ = json.NewEncoder(writer).Encode(map[string]string{"status": "ok"})
}
