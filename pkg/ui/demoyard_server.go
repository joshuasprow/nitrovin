//go:build !(js && wasm)

package ui

import _ "embed"

// demoYardCSV is the seed's Demo Yard (docs/vocabularies.md, "The seed"),
// which a server that loaded the seed scores (inventory.go). The browser's
// module leaves it out: the Demo Yard is the server's, and its page too.
//
//go:embed demo/seed/demo-yard.csv
var demoYardCSV []byte
