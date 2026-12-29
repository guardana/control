// Writes every configuration key this release reads, a JSON object a line, in
// the order of its own tables. Run inside an export of v0.24.0, as
// ../README.md says.
package main

import (
	"encoding/json"
	"log"
	"os"
	"strings"

	"github.com/guardana/control/internal/gatewayconfig"
)

type key struct {
	Path   string   `json:"path"`
	Kind   string   `json:"kind"`
	Values []string `json:"values,omitempty"`
}

func main() {
	var keys []key
	for _, f := range gatewayconfig.Fields() {
		keys = append(keys, key{f.Path, f.Kind, f.Values})
	}
	for _, c := range gatewayconfig.Collections() {
		kind := "list"
		if strings.HasSuffix(c.Path, gatewayconfig.NamePlaceholder) {
			kind = "map"
		}
		keys = append(keys, key{Path: c.Path, Kind: kind})
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	for _, k := range keys {
		if err := enc.Encode(k); err != nil {
			log.Fatal(err)
		}
	}
}
