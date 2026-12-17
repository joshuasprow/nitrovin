//go:build js && wasm

package ui

// demoYardCSV is nil in the browser's module: the Demo Yard is the
// server's, and worker.js sends its page there (demoyard_server.go).
var demoYardCSV []byte
