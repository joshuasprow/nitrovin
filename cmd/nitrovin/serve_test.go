package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// The HTTP contract test drives every route and status openapi.yaml
// declares, and validates every response body against the schema the
// served openapi.json declares for that route and status. The built binary
// answers every case but the 500s, which need a fault injected into the
// in-process API. Without NITROVIN_ARTIFACT, TestServeRefusals runs the
// cases that need no data in-process.
//
//	NITROVIN_ARTIFACT=$PWD/nitrovin.artifact go test ./cmd/nitrovin -run TestServe

var updateOpenAPI = flag.Bool("update-openapi", false, "rewrite openapi.json from docs/api/openapi.yaml and decode.schema.json")

// TestOpenAPIBundle: the served openapi.json is docs/api/openapi.yaml
// bundled with decode.schema.json.
func TestOpenAPIBundle(t *testing.T) {
	spec, err := os.ReadFile("../../docs/api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	schema, err := os.ReadFile("../../docs/api/decode.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	got, err := bundleOpenAPI(spec, schema)
	if err != nil {
		t.Fatal(err)
	}
	if *updateOpenAPI {
		if err := os.WriteFile("openapi.json", got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if !bytes.Equal(got, openAPI) {
		t.Fatal("openapi.json is not docs/api/openapi.yaml bundled with decode.schema.json; rewrite it: go test ./cmd/nitrovin -run TestOpenAPIBundle -update-openapi")
	}
}

// bundleOpenAPI is the OpenAPI document spec (YAML) as indented JSON in its
// own key order, with schema's (decode.schema.json's) $defs added as
// components.schemas and every reference into them rewritten to point
// there, so the document is self-contained.
func bundleOpenAPI(spec, schema []byte) ([]byte, error) {
	var doc, defs yaml.Node
	if err := yaml.Unmarshal(spec, &doc); err != nil {
		return nil, fmt.Errorf("openapi.yaml: %w", err)
	}
	if err := yaml.Unmarshal(schema, &defs); err != nil { // JSON is YAML
		return nil, fmt.Errorf("decode.schema.json: %w", err)
	}
	components := member(doc.Content[0], "components")
	schemas := member(defs.Content[0], "$defs")
	switch {
	case components == nil:
		return nil, errors.New("openapi.yaml has no components")
	case member(components, "schemas") != nil:
		return nil, errors.New("openapi.yaml has its own components.schemas")
	case schemas == nil:
		return nil, errors.New("decode.schema.json has no $defs")
	}
	components.Content = append(components.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "schemas"}, schemas)

	var compact, out bytes.Buffer
	if err := writeJSON(&compact, &doc); err != nil {
		return nil, err
	}
	if err := json.Indent(&out, compact.Bytes(), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// member is the value of key in the mapping n, nil when absent.
func member(n *yaml.Node, key string) *yaml.Node {
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// bundledRef points ref, a $ref into decode.schema.json from openapi.yaml or
// from within the schema, at the definition's place in components.schemas.
func bundledRef(ref string) (string, error) {
	for _, prefix := range []string{"decode.schema.json#/$defs/", "#/$defs/"} {
		if rest, ok := strings.CutPrefix(ref, prefix); ok {
			return "#/components/schemas/" + rest, nil
		}
	}
	if strings.HasPrefix(ref, "#/components/") {
		return ref, nil
	}
	return "", fmt.Errorf("$ref %q points outside the bundle", ref)
}

// writeJSON writes n as compact JSON, rewriting every $ref with bundledRef.
func writeJSON(b *bytes.Buffer, n *yaml.Node) error {
	switch n.Kind {
	case yaml.DocumentNode:
		return writeJSON(b, n.Content[0])
	case yaml.AliasNode:
		return writeJSON(b, n.Alias)
	case yaml.SequenceNode:
		b.WriteByte('[')
		for i, c := range n.Content {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeJSON(b, c); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case yaml.MappingNode:
		b.WriteByte('{')
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Kind != yaml.ScalarNode || k.ShortTag() == "!!merge" {
				return fmt.Errorf("line %d: a key JSON cannot hold", k.Line)
			}
			if i > 0 {
				b.WriteByte(',')
			}
			writeString(b, k.Value)
			b.WriteByte(':')
			if k.Value == "$ref" && v.Kind == yaml.ScalarNode {
				ref, err := bundledRef(v.Value)
				if err != nil {
					return fmt.Errorf("line %d: %w", v.Line, err)
				}
				writeString(b, ref)
				continue
			}
			if err := writeJSON(b, v); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!str":
			writeString(b, n.Value)
		case "!!null":
			b.WriteString("null")
		case "!!bool", "!!int", "!!float":
			var v any
			if err := n.Decode(&v); err != nil {
				return err
			}
			j, err := json.Marshal(v)
			if err != nil {
				return fmt.Errorf("line %d: %w", n.Line, err)
			}
			b.Write(j)
		default:
			return fmt.Errorf("line %d: no JSON for a %s", n.Line, n.ShortTag())
		}
	}
	return nil
}

// writeString writes s as a JSON string, leaving <, > and & as they are.
func writeString(b *bytes.Buffer, s string) {
	e := json.NewEncoder(b)
	e.SetEscapeHTML(false)
	e.Encode(s) // a string always encodes
	b.Truncate(b.Len() - 1)
}

func TestListenAddr(t *testing.T) {
	for _, tc := range []struct {
		addr, port, want string
	}{
		{"0.0.0.0:9000", "7000", "0.0.0.0:9000"},
		{"", "7000", ":7000"},
		{"", "", "127.0.0.1:8080"},
	} {
		getenv := func(k string) string {
			if k == "PORT" {
				return tc.port
			}
			return ""
		}
		if got := listenAddr(tc.addr, getenv); got != tc.want {
			t.Errorf("--addr %q, PORT %q: %q; want %q", tc.addr, tc.port, got, tc.want)
		}
	}
}

// apiSpec is the served openapi.json, its schemas compiled from it.
type apiSpec struct {
	doc      any
	compiler *jsonschema.Compiler
}

const specURL = "https://nitrovin.test/v1/openapi.json"

func loadSpec(t *testing.T) *apiSpec {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(openAPI))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	if err := c.AddResource(specURL, doc); err != nil {
		t.Fatal(err)
	}
	return &apiSpec{doc: doc, compiler: c}
}

// at is the value at JSON Pointer ptr, nil when there is none.
func (s *apiSpec) at(ptr string) map[string]any {
	v := s.doc
	for _, tok := range strings.Split(ptr, "/")[1:] {
		tok = strings.ReplaceAll(strings.ReplaceAll(tok, "~1", "/"), "~0", "~")
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[tok]
	}
	m, _ := v.(map[string]any)
	return m
}

func escapeToken(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

// operations is every "METHOD path status" the document declares.
func (s *apiSpec) operations() []string {
	var ops []string
	for path, item := range s.at("/paths") {
		for method, op := range item.(map[string]any) {
			for status := range op.(map[string]any)["responses"].(map[string]any) {
				ops = append(ops, fmt.Sprintf("%s %s %s", strings.ToUpper(method), path, status))
			}
		}
	}
	slices.Sort(ops)
	return ops
}

// allow is the Allow header a 405 on path must carry: its methods.
func (s *apiSpec) allow(path string) string {
	var methods []string
	for m := range s.at("/paths/" + escapeToken(path)) {
		methods = append(methods, strings.ToUpper(m))
	}
	slices.Sort(methods)
	return strings.Join(methods, ", ")
}

// response is the declared response of op ("GET /healthz") with status: its
// location in the document, following a $ref, and the object.
func (s *apiSpec) response(t *testing.T, op string, status int) (string, map[string]any) {
	t.Helper()
	method, path, _ := strings.Cut(op, " ")
	ptr := fmt.Sprintf("/paths/%s/%s/responses/%d", escapeToken(path), strings.ToLower(method), status)
	r := s.at(ptr)
	if ref, ok := r["$ref"].(string); ok {
		ptr = strings.TrimPrefix(ref, "#")
		r = s.at(ptr)
	}
	if r == nil {
		t.Fatalf("openapi.json declares no %d for %s", status, op)
	}
	return ptr, r
}

// apiCase is one request and the response openapi.yaml says it gets.
type apiCase struct {
	// op is the operation whose declared response this checks:
	// "GET /v1/decode/{vin}". A 404 or 405 is the path's, whatever the
	// target.
	op      string
	method  string
	target  string
	header  http.Header
	body    string
	chunked bool // send the body without a Content-Length
	status  int
	// problem and pointer are a refusal's type and pointer.
	problem contract.ProblemType
	pointer string
	// want is the whole body, when the case knows it.
	want []byte
	// check inspects the body further.
	check func(t *testing.T, body []byte)
}

func (c apiCase) name() string { return c.method + " " + c.target }

// run sends c to base and checks the response against c and the document.
func (s *apiSpec) run(t *testing.T, client *http.Client, base string, c apiCase) {
	t.Helper()
	var body io.Reader
	if c.body != "" {
		body = strings.NewReader(c.body)
		if c.chunked {
			body = io.MultiReader(body)
		}
	}
	req, err := http.NewRequest(c.method, base+c.target, body)
	if err != nil {
		t.Fatalf("%s: %v", c.name(), err)
	}
	for k, vs := range c.header {
		req.Header[k] = vs
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s: %v", c.name(), err)
	}
	got, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("%s: %v", c.name(), err)
	}
	if resp.StatusCode != c.status {
		t.Errorf("%s: %d %s; want %d", c.name(), resp.StatusCode, got, c.status)
		return
	}

	ptr, declared := s.response(t, c.op, c.status)
	content, _ := declared["content"].(map[string]any)
	switch len(content) {
	case 0: // a response without a body: 202
		if len(got) != 0 {
			t.Errorf("%s: body %q; %s declares none", c.name(), got, ptr)
		}
	case 1:
		var mediaType string
		for mediaType = range content {
		}
		if ct := resp.Header.Get("Content-Type"); ct != mediaType {
			t.Errorf("%s: Content-Type %q; %s declares %q", c.name(), ct, ptr, mediaType)
		}
		sch, err := s.compiler.Compile(specURL + "#" + ptr + "/content/" + escapeToken(mediaType) + "/schema")
		if err != nil {
			t.Fatal(err)
		}
		if v, err := jsonschema.UnmarshalJSON(bytes.NewReader(got)); err != nil {
			t.Errorf("%s: body is not JSON: %v: %s", c.name(), err, got)
		} else if err := sch.Validate(v); err != nil {
			t.Errorf("%s: body breaks %s's schema: %v\n%s", c.name(), ptr, err, got)
		}
	default:
		t.Fatalf("%s: %s declares %d media types; the test expects one at most", c.name(), ptr, len(content))
	}

	headers, _ := declared["headers"].(map[string]any)
	if headers["Allow"] != nil {
		_, path, _ := strings.Cut(c.op, " ")
		if allow, want := resp.Header.Get("Allow"), s.allow(path); allow != want {
			t.Errorf("%s: Allow %q; want %q", c.name(), allow, want)
		}
	}
	if headers["Retry-After"] != nil {
		var p contract.Problem
		json.Unmarshal(got, &p)
		if ra := resp.Header.Get("Retry-After"); ra == "" || ra != strconv.Itoa(p.RetryAfter) {
			t.Errorf("%s: Retry-After %q; want the problem's retry_after, %d", c.name(), ra, p.RetryAfter)
		}
	}
	for k := range resp.Header {
		if strings.HasPrefix(k, "Access-Control-") {
			t.Errorf("%s: CORS header %s", c.name(), k)
		}
	}
	if c.problem != "" {
		var p contract.Problem
		if err := json.Unmarshal(got, &p); err != nil {
			t.Fatalf("%s: %v", c.name(), err)
		}
		if p.Type != c.problem || p.Status != c.status || p.Title != c.problem.Title() || p.Pointer != c.pointer {
			t.Errorf("%s: problem %+v; want type %s, status %d, pointer %q", c.name(), p, c.problem, c.status, c.pointer)
		}
	}
	if c.want != nil && !bytes.Equal(got, c.want) {
		t.Errorf("%s: body\n%s\nwant\n%s", c.name(), got, c.want)
	}
	if c.check != nil {
		c.check(t, got)
	}
}

const (
	opDecodeOne      = "GET /v1/decode/{vin}"
	opDecodeBatch    = "POST /v1/decode"
	opTranslateOne   = "GET /v1/translate"
	opTranslateBatch = "POST /v1/translate"
	opFitOne         = "GET /v1/fit"
	opFitBatch       = "POST /v1/fit"
	opStocked        = "GET /v1/stocked"
	opAcceptance     = "POST /v1/acceptance"
	opCatalog        = "GET /v1/vocabularies"
	opEntries        = "GET /v1/vocabularies/{name}/entries"
	opInfo           = "GET /v1/info"
	opOpenAPI        = "GET /v1/openapi.json"
	opHealth         = "GET /healthz"
	opMCP            = "POST /mcp"
)

// batchOf is a batch body of n copies of item.
func batchOf(n int, item string) string {
	return "[" + strings.TrimSuffix(strings.Repeat(item+",", n), ",") + "]"
}

// mcpHeader is what a Streamable HTTP POST carries.
var mcpHeader = http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json, text/event-stream"}}

// refusalCases need no data: every refusal, /healthz, /v1/openapi.json
// and the MCP transport, whose tools/list reads no data.
func refusalCases() []apiCase {
	const vin = "1HGCM82633A004352"
	bad := func(target, pointer string) apiCase {
		return apiCase{op: opDecodeOne, method: "GET", target: target, status: 400, problem: contract.InvalidRequest, pointer: pointer}
	}
	post := func(body string, status int, problem contract.ProblemType, pointer string) apiCase {
		return apiCase{op: opDecodeBatch, method: "POST", target: "/v1/decode", body: body, status: status, problem: problem, pointer: pointer}
	}
	notFound := func(op, method, target string) apiCase {
		return apiCase{op: op, method: method, target: target, status: 404, problem: contract.NotFound}
	}
	notAllowed := func(op, method, target string) apiCase {
		return apiCase{op: op, method: method, target: target, status: 405, problem: contract.MethodNotAllowed}
	}
	// A body one byte over the limit, otherwise a valid batch.
	item := `{"vin":"` + vin + `"}`
	overlong := "[" + item + strings.Repeat(" ", contract.MaxBody-len(item)-1) + "]"

	translateGET := func(query, pointer string) apiCase {
		return apiCase{op: opTranslateOne, method: "GET", target: "/v1/translate" + query, status: 400, problem: contract.InvalidRequest, pointer: pointer}
	}
	translatePOST := func(body string, status int, problem contract.ProblemType, pointer string) apiCase {
		return apiCase{op: opTranslateBatch, method: "POST", target: "/v1/translate", body: body, status: status, problem: problem, pointer: pointer}
	}
	list := func(op, target, pointer string) apiCase {
		return apiCase{op: op, method: "GET", target: target, status: 400, problem: contract.InvalidRequest, pointer: pointer}
	}
	fitGET := func(query, pointer string) apiCase {
		return apiCase{op: opFitOne, method: "GET", target: "/v1/fit" + query, status: 400, problem: contract.InvalidRequest, pointer: pointer}
	}
	fitPOST := func(body string, status int, problem contract.ProblemType, pointer string) apiCase {
		return apiCase{op: opFitBatch, method: "POST", target: "/v1/fit", body: body, status: status, problem: problem, pointer: pointer}
	}
	fitItem := `{"from":{"model":1938},"part":{"spine":"part-types","id":"mirror"}}`
	fitOverlong := "[" + fitItem + strings.Repeat(" ", contract.MaxBody-len(fitItem)-1) + "]"
	translateItem := `{"from":{"make":476}}`
	translateOverlong := "[" + translateItem + strings.Repeat(" ", contract.MaxBody-len(translateItem)-1) + "]"
	preflight := notAllowed(opDecodeBatch, "OPTIONS", "/v1/decode")
	preflight.header = http.Header{"Origin": {"https://example.com"}, "Access-Control-Request-Method": {"POST"}}
	chunked := post(overlong, 413, contract.TooLarge, "")
	chunked.chunked = true
	return []apiCase{
		{op: opHealth, method: "GET", target: "/healthz", status: 200, want: []byte(`{"status":"ok"}` + "\n")},
		{op: opOpenAPI, method: "GET", target: "/v1/openapi.json", status: 200, want: openAPI},

		bad("/v1/decode/"+vin+"1", "/vin"),
		bad("/v1/decode/%20%20", "/vin"),
		bad("/v1/decode/", "/vin"),
		bad("/v1/decode/"+vin+"?model_year=2003.5", "/model_year"),
		bad("/v1/decode/"+vin+"?model_year=2147483648", "/model_year"),
		bad("/v1/decode/"+vin+"?full=1", "/full"),
		bad("/v1/decode/"+vin+"?shape=flat", "/shape"),
		bad("/v1/decode/"+vin+"?now=yesterday", "/now"),
		bad("/v1/decode/"+vin+"?now=2026-11-01&now=2026-11-02", "/now"),
		bad("/v1/decode/"+vin+"?modelyear=2003", "/modelyear"),
		bad("/v1/decode/"+vin+"?model_year=%zz", ""),
		post(`[{"vin":`, 400, contract.MalformedJSON, ""),
		post(``, 400, contract.MalformedJSON, ""),
		post(item, 400, contract.InvalidRequest, ""),
		post(`[]`, 400, contract.InvalidRequest, ""),
		post(`[{"vin":"A"},{"vin":"B"},{"vin":"C"},{"vin":"`+vin+`1"}]`, 400, contract.InvalidRequest, "/3/vin"),
		post(`[{"vin":"`+vin+`","modelYear":2003}]`, 400, contract.InvalidRequest, "/0/modelYear"),
		post(`[{"vin":"`+vin+`","model_year":"2003"}]`, 400, contract.InvalidRequest, "/0/model_year"),
		{op: opDecodeBatch, method: "POST", target: "/v1/decode?shape=nitrovin", body: `[` + item + `]`, status: 400, problem: contract.InvalidRequest},

		post(batchOf(contract.MaxBatch+1, `{"vin":"A"}`), 413, contract.TooLarge, ""),
		post(overlong, 413, contract.TooLarge, ""),
		chunked,

		notFound(opDecodeOne, "GET", "/index.html"),
		notFound(opDecodeOne, "GET", "/v1/decode/"+vin+"/extra"),
		notFound(opDecodeOne, "GET", "/v1/info/"),
		notFound(opDecodeOne, "GET", "/v2/decode/"+vin),
		notFound(opDecodeBatch, "POST", "/v1/decode/a/b"),

		notAllowed(opDecodeOne, "POST", "/v1/decode/"+vin),
		notAllowed(opDecodeBatch, "GET", "/v1/decode"),
		preflight,
		notAllowed(opInfo, "PUT", "/v1/info"),
		notAllowed(opOpenAPI, "DELETE", "/v1/openapi.json"),
		notAllowed(opHealth, "POST", "/healthz"),

		{op: opMCP, method: "POST", target: "/mcp", header: mcpHeader, body: `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, status: 200,
			check: func(t *testing.T, body []byte) {
				_, want, err := parseTools(mcpTools)
				if err != nil {
					t.Fatal(err)
				}
				var res struct {
					Result struct{ Tools json.RawMessage }
				}
				if err := json.Unmarshal(body, &res); err != nil || !bytes.Equal(res.Result.Tools, want) {
					t.Errorf("POST /mcp tools/list: %s; want mcp-tools.json's tools %s", body, want)
				}
			}},
		{op: opMCP, method: "POST", target: "/mcp", header: mcpHeader, body: `{"jsonrpc":"2.0","method":"notifications/initialized"}`, status: 202},
		notAllowed(opMCP, "GET", "/mcp"),
		notAllowed(opMCP, "DELETE", "/mcp"),

		translateGET("", "/from"),
		translateGET("?to=fleet", "/from"),
		translateGET("?from.vin=", "/from"),
		translateGET("?from.vin="+vin+"1", "/from"),
		translateGET("?from.vin="+vin+"&from.make=476", "/from"),
		translateGET("?from.vin="+vin+"&vin="+vin, "/vin"),
		translateGET("?from.make=476&from.model=1938", "/from"),
		translateGET("?from.make=Dodge", "/from/make"),
		translateGET("?from.make=0", "/from/make"),
		translateGET("?from.model=1938.5", "/from/model"),
		translateGET("?from.ext=classics/corvair", "/from/ext"),
		translateGET("?from.spine=parts", "/from/id"),
		translateGET("?from.vocabulary=fleet", "/from/entry"),
		translateGET("?from.entry.make=Dodge", "/from/vocabulary"),
		translateGET("?from.vocabulary=fleet&from.entry.make=Dodge&from.make=476", "/from/make"),
		translateGET("?from.make=476&to=fleet&to=", "/to/1"),
		translateGET("?from.make=476&model_year=2010.5", "/model_year"),
		translateGET("?from.make=476&model_year=2147483648", "/model_year"),
		translateGET("?from.make=476&now=yesterday", "/now"),
		translateGET("?from.make=476&now=2026-11-01&now=2026-11-02", "/now"),
		translateGET("?from.make=476&from.mke=1", "/from/mke"),
		translateGET("?from.make=476&shape=vpic", "/shape"),
		translateGET("?from.make=%zz", ""),
		translatePOST(`[{"from":`, 400, contract.MalformedJSON, ""),
		translatePOST(translateItem, 400, contract.InvalidRequest, ""),
		translatePOST(`[]`, 400, contract.InvalidRequest, ""),
		translatePOST(`[`+translateItem+`,{"from":{"make":476},"to":"fleet"}]`, 400, contract.InvalidRequest, "/1/to"),
		translatePOST(`[`+translateItem+`,{"from":"`+vin+`","vin":"`+vin+`"}]`, 400, contract.InvalidRequest, "/1/vin"),
		{op: opTranslateBatch, method: "POST", target: "/v1/translate?to=fleet", body: `[` + translateItem + `]`, status: 400, problem: contract.InvalidRequest},
		translatePOST(batchOf(contract.MaxBatch+1, translateItem), 413, contract.TooLarge, ""),
		translatePOST(translateOverlong, 413, contract.TooLarge, ""),
		fitGET("", "/from"),
		fitGET("?from.fitment.type=mirror", "/from/fitment/number"),
		fitGET("?from.fitment.number=MR-1001", "/from/fitment/type"),
		fitGET("?from.fitment.type=mirror&from.fitment.number=MR-1001&part.spine=part-types&part.id=mirror", "/part"),
		fitGET("?from.fitment.type=mirror&from.fitment.number=MR-1001&related=true", "/related"),
		fitGET("?from.fitment.type=mirror&from.fitment.number=MR-1001&from.fitment.side=front", "/from/fitment/side"),
		fitGET("?from.model=1938&side=front", "/side"),
		fitGET("?from.model=1938&related=yes", "/related"),
		fitGET("?from.model=1938&limit=1001", "/limit"),
		fitGET("?from.spine=part-types&from.id=mirror", "/from/id"),
		fitGET("?from.model=1938&part.spine=part-types", "/part/id"),
		fitGET("?from.model=1938&vin=1D7RV1GT5AS123456", "/vin"),
		fitGET("?from.model=1850&related=true&stock=shelf", "/stock"),
		fitGET("?from.model=1850&stock=yard", "/stock"),
		fitGET("?from.fitment.type=mirror&from.fitment.number=MR-1001&location=north", "/location"),
		fitGET("?from.fitment.type=mirror&from.fitment.number=MR-1001&stock_fields=vin", "/stock_fields"),
		fitGET("?from.fitment.type=mirror&from.fitment.number=MR-1001&stock=yard&stock_rows=once", "/stock_rows"),
		fitPOST(`[{"from":`, 400, contract.MalformedJSON, ""),
		fitPOST(fitItem, 400, contract.InvalidRequest, ""),
		fitPOST(`[]`, 400, contract.InvalidRequest, ""),
		fitPOST(`[`+fitItem+`,{"from":{"fitment":{"type":"mirror"}}}]`, 400, contract.InvalidRequest, "/1/from/fitment/number"),
		{op: opFitBatch, method: "POST", target: "/v1/fit?side=left", body: `[` + fitItem + `]`, status: 400, problem: contract.InvalidRequest},
		{op: opFitBatch, method: "POST", target: "/v1/fit?stock_rows=twice", body: `[` + fitItem + `]`, status: 400, problem: contract.InvalidRequest},
		{op: opFitBatch, method: "POST", target: "/v1/fit?stock_rows=once", body: `[{"from":{"model":1938},"stock_rows":"once"}]`, status: 400, problem: contract.InvalidRequest, pointer: "/0/stock_rows"},
		fitPOST(batchOf(contract.MaxBatch+1, fitItem), 413, contract.TooLarge, ""),
		fitPOST(fitOverlong, 413, contract.TooLarge, ""),
		notAllowed(opFitOne, "PUT", "/v1/fit"),
		notAllowed(opFitBatch, "DELETE", "/v1/fit"),
		{op: opStocked, method: "GET", target: "/v1/stocked?limit=0", status: 400, problem: contract.InvalidRequest, pointer: "/limit"},
		{op: opStocked, method: "GET", target: "/v1/stocked?limit=2&limit=3", status: 400, problem: contract.InvalidRequest, pointer: "/limit"},
		{op: opStocked, method: "GET", target: "/v1/stocked?location=", status: 400, problem: contract.InvalidRequest, pointer: "/location/0"},
		{op: opStocked, method: "GET", target: "/v1/stocked?stock=yard", status: 400, problem: contract.InvalidRequest, pointer: "/stock"},
		notAllowed(opStocked, "POST", "/v1/stocked"),
		{op: opAcceptance, method: "POST", target: "/v1/acceptance", body: `{}`, status: 400, problem: contract.InvalidRequest},
		{op: opAcceptance, method: "POST", target: "/v1/acceptance", body: `{"rows":[{"color":"red"}]}`, status: 400, problem: contract.InvalidRequest, pointer: "/rows/0/color"},
		{op: opAcceptance, method: "POST", target: "/v1/acceptance?limit=1", body: `{"rows":[]}`, status: 400, problem: contract.InvalidRequest},
		{op: opAcceptance, method: "POST", target: "/v1/acceptance", body: `{"rows":[` + strings.Repeat(" ", contract.MaxBody) + `]}`, status: 413, problem: contract.TooLarge},
		{op: opAcceptance, method: "POST", target: "/v1/acceptance", body: `[`, status: 400, problem: contract.MalformedJSON},
		notAllowed(opAcceptance, "GET", "/v1/acceptance"),
		list(opCatalog, "/v1/vocabularies?of=fleet", "/of"),
		list(opCatalog, "/v1/vocabularies?limit=5&limit=6", "/limit"),
		list(opEntries, "/v1/vocabularies/fleet/entries?limit=0", "/limit"),
		list(opEntries, "/v1/vocabularies/fleet/entries?limit=1001", "/limit"),
		list(opEntries, "/v1/vocabularies/fleet/entries?limit=ten", "/limit"),
		list(opEntries, "/v1/vocabularies/fleet/entries?after=", "/after"),
		list(opEntries, "/v1/vocabularies/fleet/entries?where.make=Dodge&where.make=Ram", "/where/make"),
		list(opEntries, "/v1/vocabularies/fleet/entries?page=2", "/page"),
		notFound(opEntries, "GET", "/v1/vocabularies/fleet"),
		notFound(opEntries, "GET", "/v1/vocabularies//entries"),
		notFound(opEntries, "GET", "/v1/vocabularies/fleet/entries/1"),
		notFound(opEntries, "GET", "/v1/vocabularies/a/b/entries"),
		notAllowed(opTranslateOne, "PUT", "/v1/translate"),
		notAllowed(opTranslateBatch, "DELETE", "/v1/translate"),
		notAllowed(opCatalog, "POST", "/v1/vocabularies"),
		notAllowed(opEntries, "POST", "/v1/vocabularies/fleet/entries"),
	}
}

// wantBody is what the API answers with v: its JSON, as the Go module
// marshals it, and a newline.
func wantBody(t *testing.T, v any, err error) []byte {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

// decodeCases need data; their bodies are the Go module's bytes for the
// same requests.
func decodeCases(t *testing.T, d decodeService) []apiCase {
	clock, err := contract.ParseNow(now)
	if err != nil {
		t.Fatal(err)
	}
	marshal := func(v any, err error) []byte {
		t.Helper()
		return wantBody(t, v, err)
	}
	one := func(target string, req contract.Request) apiCase {
		return apiCase{op: opDecodeOne, method: "GET", target: target, status: 200, want: marshal(d.Decode(req))}
	}
	batch := func(body string, reqs []contract.Request) apiCase {
		return apiCase{op: opDecodeBatch, method: "POST", target: "/v1/decode", body: body, status: 200, want: marshal(decodeAll(d, reqs))}
	}
	hinted, err := contract.ParseNow("2026-11-08T12:30:45.999+02:00")
	if err != nil {
		t.Fatal(err)
	}
	return []apiCase{
		{op: opInfo, method: "GET", target: "/v1/info", status: 200, want: marshal(d.Info(), nil)},
		one("/v1/decode/1HGCM82633A004352?now="+now, contract.Request{VIN: "1HGCM82633A004352", Now: clock}),
		one("/v1/decode/1HGCM82633A004352?model_year=2010&full=true&shape=nitrovin&now=2026-11-08T12:30:45.999%2B02:00",
			contract.Request{VIN: "1HGCM82633A004352", ModelYear: contract.Value[int32](2010), Full: true, Shape: contract.ShapeNitrovin, Now: hinted}),
		one("/v1/decode/%20%205yj3e1ea2jf000316%20?full=false&shape=vpic&now=2026-09-01",
			contract.Request{VIN: "  5yj3e1ea2jf000316 ", Now: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)}),
		one("/v1/decode/1HG%2FCM8?now="+now, contract.Request{VIN: "1HG/CM8", Now: clock}),
		{op: opDecodeOne, method: "GET", target: "/v1/decode/1HGCM82633A004352", status: 200, check: func(t *testing.T, body []byte) {
			var dec struct{ Now string }
			if json.Unmarshal(body, &dec) != nil || dec.Now == now {
				t.Errorf("a decode without now: now %q; want the wall clock", dec.Now)
			}
		}},
		batch(`[{"vin":"1HGCM82633A004352","now":"`+now+`"},`+
			`{"vin":"1HGCM82633A004352","model_year":2010,"shape":"nitrovin","now":"`+now+`"},`+
			`{"vin":"5YJ3E1EA2JF000316","full":true,"now":"2026-09-01"}]`,
			[]contract.Request{
				{VIN: "1HGCM82633A004352", Now: clock},
				{VIN: "1HGCM82633A004352", ModelYear: contract.Value[int32](2010), Shape: contract.ShapeNitrovin, Now: clock},
				{VIN: "5YJ3E1EA2JF000316", Full: true, Now: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)},
			}),
		// The wall clock is read once for the whole batch.
		{op: opDecodeBatch, method: "POST", target: "/v1/decode", body: batchOf(contract.MaxBatch, `{"vin":"1HGCM82633A004352"}`), status: 200, check: func(t *testing.T, body []byte) {
			var decs []struct{ Now string }
			if err := json.Unmarshal(body, &decs); err != nil {
				t.Fatal(err)
			}
			if len(decs) != contract.MaxBatch {
				t.Fatalf("%d decodes; want %d", len(decs), contract.MaxBatch)
			}
			for i, dec := range decs {
				if dec.Now != decs[0].Now {
					t.Fatalf("decode %d: now %q; decode 0: %q; want one clock reading", i, dec.Now, decs[0].Now)
				}
			}
		}},
	}
}

// decodeAll is d's decodes of reqs, kept, as the Go module's
// DecodeBatch answers them: what POST /v1/decode's streamed answer
// marshals to.
func decodeAll(d decodeService, reqs []contract.Request) ([]contract.Decode, error) {
	var out []contract.Decode
	err := d.DecodeEach(context.Background(), reqs, func(_ int, dec contract.Decode) error {
		out = append(out, dec)
		return nil
	})
	return out, err
}

// vocabCases need data and testdata/vocab loaded; their bodies are the Go
// module's bytes for the same requests, refusals included. Each GET
// /v1/translate asks what one item of the POST asks, and the POST answers
// exactly the GETs' answers, in order.
func vocabCases(t *testing.T, svc decodeService) []apiCase {
	const vin = "1D7RV1GT5AS123456"
	// refused is c answered with the problem err, the Go module's refusal.
	refused := func(c apiCase, err error) apiCase {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: the Go module answers; want a refusal", c.name())
		}
		p := contract.AsProblem(err)
		c.status, c.problem, c.pointer, c.want = p.Status, p.Type, p.Pointer, wantBody(t, p, nil)
		return c
	}
	var cases []apiCase
	var items, answers []string
	for _, c := range []struct{ query, item string }{
		{"from.vin=" + vin + "&to=fleet", `{"from":"` + vin + `","to":["fleet"]}`},
		{"from.vocabulary=fleet&from.entry.make=Dodge&from.entry.model=Ram+1500&vin=" + vin + "&to=fleet",
			`{"from":{"vocabulary":"fleet","entry":{"make":"Dodge","model":"Ram 1500"}},"vin":"` + vin + `","to":["fleet"]}`},
		{"from.vocabulary=fleet&from.entry.make=+dodge&from.entry.model=RAM%20%201500&model_year=2010",
			`{"from":{"vocabulary":"fleet","entry":{"make":" dodge","model":"RAM  1500"}},"model_year":2010}`},
		{"from.make=476&to=fleet&to=fleet", `{"from":{"make":476},"to":["fleet","fleet"]}`},
		{"from.model=1938&model_year=2012&to=fleet", `{"from":{"model":1938},"model_year":2012,"to":["fleet"]}`},
		{"from.ext=ext:classics/corvair&to=fleet", `{"from":{"ext":"ext:classics/corvair"},"to":["fleet"]}`},
		{"from.spine=parts&from.id=brake-pads&to=listing", `{"from":{"spine":"parts","id":"brake-pads"},"to":["listing"]}`},
		{"from.vocabulary=listing&from.entry.category=Mystery+Box&to=listing", `{"from":{"vocabulary":"listing","entry":{"category":"Mystery Box"}},"to":["listing"]}`},
		{"from.vocabulary=fleet&from.entry.make=Tucker&from.entry.model=48&to=fleet", `{"from":{"vocabulary":"fleet","entry":{"make":"Tucker","model":"48"}},"to":["fleet"]}`},
	} {
		item := strings.TrimSuffix(c.item, "}") + `,"now":"` + now + `"}`
		req, err := contract.ParseTranslateRequest([]byte(item))
		if err != nil {
			t.Fatalf("%s: %v", item, err)
		}
		tr, err := svc.Translate(req)
		want := wantBody(t, tr, err)
		cases = append(cases, apiCase{op: opTranslateOne, method: "GET", target: "/v1/translate?" + c.query + "&now=" + now, status: 200, want: want})
		items = append(items, item)
		answers = append(answers, string(bytes.TrimSuffix(want, []byte("\n"))))
	}
	cases = append(cases, apiCase{op: opTranslateBatch, method: "POST", target: "/v1/translate", body: "[" + strings.Join(items, ",") + "]", status: 200,
		want: []byte("[" + strings.Join(answers, ",") + "]\n")})

	translate := func(query, item string) apiCase {
		t.Helper()
		req, err := contract.ParseTranslateRequest([]byte(item))
		if err != nil {
			t.Fatalf("%s: %v", item, err)
		}
		_, err = svc.Translate(req)
		return refused(apiCase{op: opTranslateOne, method: "GET", target: "/v1/translate?" + query}, err)
	}
	translateBatch := func(body string) apiCase {
		t.Helper()
		reqs, err := contract.ParseTranslateBatch([]byte(body))
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		_, err = svc.TranslateBatch(reqs)
		return refused(apiCase{op: opTranslateBatch, method: "POST", target: "/v1/translate", body: body}, err)
	}
	cases = append(cases,
		translate("from.make=476&to=listing", `{"from":{"make":476},"to":["listing"]}`),
		translate("from.make=476&to=vpic", `{"from":{"make":476},"to":["vpic"]}`),
		translate("from.vocabulary=nope&from.entry.make=Dodge", `{"from":{"vocabulary":"nope","entry":{"make":"Dodge"}}}`),
		translate("from.vocabulary=fleet&from.entry.make=Dodge", `{"from":{"vocabulary":"fleet","entry":{"make":"Dodge"}}}`),
		translate("from.spine=nope&from.id=1", `{"from":{"spine":"nope","id":"1"}}`),
		translateBatch(`[{"from":{"make":476}},{"from":{"make":476},"to":["listing"]}]`),
		// The wall clock is read once for the whole batch.
		apiCase{op: opTranslateBatch, method: "POST", target: "/v1/translate", body: batchOf(contract.MaxBatch, `{"from":{"make":476}}`), status: 200, check: func(t *testing.T, body []byte) {
			var trs []struct{ Now string }
			if err := json.Unmarshal(body, &trs); err != nil {
				t.Fatal(err)
			}
			if len(trs) != contract.MaxBatch {
				t.Fatalf("%d translations; want %d", len(trs), contract.MaxBatch)
			}
			for i, tr := range trs {
				if tr.Now != trs[0].Now {
					t.Fatalf("translation %d: now %q; translation 0: %q; want one clock reading", i, tr.Now, trs[0].Now)
				}
			}
		}},
	)

	list := func(op, target string, req contract.ListRequest) apiCase {
		t.Helper()
		l, err := svc.List(req)
		c := apiCase{op: op, method: "GET", target: target}
		if err != nil {
			return refused(c, err)
		}
		c.status, c.want = 200, wantBody(t, l, nil)
		return c
	}
	page := func(req contract.ListRequest) string {
		t.Helper()
		l, err := svc.List(req)
		if err != nil || l.Next == "" {
			t.Fatalf("list %+v: next %q, %v; want a next page", req, l.Next, err)
		}
		return l.Next
	}
	makes := contract.ListRequest{Of: "vpic", Where: map[string]string{"make": "476"}, Limit: 2}
	parts := contract.ListRequest{Of: "parts", Limit: 2}
	series := contract.ListRequest{Of: "vpic", Where: map[string]string{"model": "1850", "element": "34"}, Limit: 2}
	stocked := func(target string, req contract.StockedRequest) apiCase {
		t.Helper()
		s, err := svc.Stocked(context.Background(), req)
		if err == nil && len(s.Vehicles) == 0 {
			t.Fatalf("stocked %+v names no vehicle: the fixture's yard has VINs", req)
		}
		return apiCase{op: opStocked, method: "GET", target: target, status: 200, want: wantBody(t, s, err)}
	}
	acceptance := func(body string) apiCase {
		t.Helper()
		req, err := contract.ParseAcceptanceRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		a, err := svc.Acceptance(context.Background(), req)
		c := apiCase{op: opAcceptance, method: "POST", target: "/v1/acceptance", body: body, status: 200}
		if err != nil {
			return refused(c, err)
		}
		if len(a.Profiles) == 0 || a.Total == 0 {
			t.Fatalf("acceptance %s scores nothing: the fixture loads two profiles", body)
		}
		if body == vehicleRequest() {
			checkVehicleRows(t, "/v1", a)
		}
		c.want = wantBody(t, a, nil)
		return c
	}
	return append(cases,
		acceptance(`{"rows":[{"vin":"`+vin+`","part_code":"Fenders","interchange":"IC-100","price":"129.50","side":"left"},{"part_code":"Mystery Box","price":12}],"stock":["shelf-stock","yard-order"],"vocabularies":{"part_code":"listing","interchange":"interchange"},"now":"`+now+`"}`),
		acceptance(`{"rows":[{"interchange":"IC-900","price":"99999"}],"profiles":["receiver"],"vocabularies":{"interchange":"interchange"},"limit":0,"now":"`+now+`"}`),
		acceptance(`{"rows":[],"profiles":["nobody"]}`),
		acceptance(vehicleRequest()),
		stocked("/v1/stocked", contract.StockedRequest{}),
		stocked("/v1/stocked?limit=1&location=north&location=south", contract.StockedRequest{Limit: 1, Location: []string{"north", "south"}}),
		list(opCatalog, "/v1/vocabularies", contract.ListRequest{}),
		list(opCatalog, "/v1/vocabularies?limit=5", contract.ListRequest{Limit: 5}),
		list(opCatalog, "/v1/vocabularies?where.make=Dodge", contract.ListRequest{Where: map[string]string{"make": "Dodge"}}),
		list(opEntries, "/v1/vocabularies/fleet/entries", contract.ListRequest{Of: "fleet"}),
		list(opEntries, "/v1/vocabularies/%66leet/entries?where.make=+DODGE", contract.ListRequest{Of: "fleet", Where: map[string]string{"make": " DODGE"}}),
		list(opEntries, "/v1/vocabularies/vpic/entries?limit=3", contract.ListRequest{Of: "vpic", Limit: 3}),
		list(opEntries, "/v1/vocabularies/vpic/entries?where.make=476&limit=2", makes),
		list(opEntries, "/v1/vocabularies/vpic/entries?where.make=476&limit=2&after="+url.QueryEscape(page(makes)),
			contract.ListRequest{Of: "vpic", Where: map[string]string{"make": "476"}, Limit: 2, After: page(makes)}),
		list(opEntries, "/v1/vocabularies/parts/entries?limit=2&after="+url.QueryEscape(page(parts)), contract.ListRequest{Of: "parts", Limit: 2, After: page(parts)}),
		list(opEntries, "/v1/vocabularies/vpic/entries?where.model=1850&where.element=15", contract.ListRequest{Of: "vpic", Where: map[string]string{"model": "1850", "element": "15"}}),
		list(opEntries, "/v1/vocabularies/vpic/entries?where.model=1850&where.element=34&limit=2&after="+url.QueryEscape(page(series)),
			contract.ListRequest{Of: "vpic", Where: map[string]string{"model": "1850", "element": "34"}, Limit: 2, After: page(series)}),
		list(opEntries, "/v1/vocabularies/classics/entries", contract.ListRequest{Of: "classics"}),
		list(opEntries, "/v1/vocabularies/listing/entries", contract.ListRequest{Of: "listing"}),
		list(opEntries, "/v1/vocabularies/nope/entries", contract.ListRequest{Of: "nope"}),
		list(opEntries, "/v1/vocabularies/fleet/entries?where.trim=SLT", contract.ListRequest{Of: "fleet", Where: map[string]string{"trim": "SLT"}}),
		list(opEntries, "/v1/vocabularies/fleet/entries?after=zzz", contract.ListRequest{Of: "fleet", After: "zzz"}),
		list(opEntries, "/v1/vocabularies/parts/entries?where.id=300", contract.ListRequest{Of: "parts", Where: map[string]string{"id": "300"}}),
		list(opEntries, "/v1/vocabularies/vpic/entries?where.model=1850", contract.ListRequest{Of: "vpic", Where: map[string]string{"model": "1850"}}),
		list(opEntries, "/v1/vocabularies/vpic/entries?where.make=467&where.model=1850&where.element=34", contract.ListRequest{Of: "vpic", Where: map[string]string{"make": "467", "model": "1850", "element": "34"}}),
	)
}

// fitCases need data and the synthetic catalog loaded beside
// testdata/vocab; their bodies are the Go module's bytes for the same
// requests, refusals included. Each GET /v1/fit asks what one item of the
// POST asks, and the POST answers exactly the GETs' answers, in order.
// fitConditions' are asked beside the examples, their bodies read.
func fitCases(t *testing.T, svc decodeService) []apiCase {
	var cases []apiCase
	var items, answers []string
	examples := append(slices.Clone(fitExamples),
		// stock_fields, beside the documented examples (#371).
		struct{ query, item string }{"from.fitment.type=brake-rotor-front&from.fitment.number=BR-1999&stock=shelf&stock=yard&stock_fields=stock_number&stock_fields=row",
			`{"from":{"fitment":{"type":"brake-rotor-front","number":"BR-1999"}},"stock":["shelf","yard"],"stock_fields":["stock_number","row"]}`},
		// A declared field order, whole and cut (#390).
		struct{ query, item string }{orderFitQuery, orderFit},
		struct{ query, item string }{orderCutQuery, orderCut})
	ordered := map[string][]string{orderFit: orderedFields, orderCut: orderedCut}
	conditions := map[string][]string{}
	for _, c := range fitConditions {
		examples = append(examples, struct{ query, item string }{c.query, c.item})
		conditions[c.item] = c.want
	}
	for _, c := range examples {
		item := strings.TrimSuffix(c.item, "}") + `,"now":"` + now + `"}`
		req, err := contract.ParseFitRequest([]byte(item))
		if err != nil {
			t.Fatalf("%s: %v", item, err)
		}
		f, err := svc.Fit(context.Background(), req)
		want := wantBody(t, f, err)
		if w, ok := conditions[c.item]; ok {
			// The body every GET and the POST must answer, read: what
			// the decode confirmed, and what it could not check.
			checkConditions(t, "/v1/fit?"+c.query, want, w)
		}
		get := apiCase{op: opFitOne, method: "GET", target: "/v1/fit?" + c.query + "&now=" + now, status: 200, want: want}
		if w, ok := ordered[c.item]; ok {
			// The server's own bytes, read: the fields in the order
			// their source's header declares.
			get.check = func(t *testing.T, body []byte) { holds(t, get.name(), body, w) }
		}
		cases = append(cases, get)
		items = append(items, item)
		answers = append(answers, string(bytes.TrimSuffix(want, []byte("\n"))))
	}
	batch := "[" + strings.Join(items, ",") + "]"
	cases = append(cases, apiCase{op: opFitBatch, method: "POST", target: "/v1/fit", body: batch, status: 200,
		want: []byte("[" + strings.Join(answers, ",") + "]\n")})
	// The same batch with its stock rows once.
	reqs, err := contract.ParseFitBatch([]byte(batch))
	if err != nil {
		t.Fatal(err)
	}
	once, err := svc.FitBatchRows(context.Background(), reqs)
	// Its rows are as each fit holds them: in their source's declared
	// order, cut or whole.
	cases = append(cases, apiCase{op: opFitBatch, method: "POST", target: "/v1/fit?stock_rows=once", body: batch, status: 200, want: wantBody(t, once, err),
		check: func(t *testing.T, body []byte) {
			holds(t, "POST /v1/fit?stock_rows=once", body, slices.Concat(orderedFields, orderedCut))
		}})
	for _, c := range fitRefusals {
		req, err := contract.ParseFitRequest([]byte(c.item))
		if err != nil {
			t.Fatalf("%s: %v", c.item, err)
		}
		_, err = svc.Fit(context.Background(), req)
		if err == nil {
			t.Fatalf("%s: the Go module answers; want a refusal", c.item)
		}
		p := contract.AsProblem(err)
		cases = append(cases, apiCase{op: opFitOne, method: "GET", target: "/v1/fit?" + c.query, status: p.Status, problem: p.Type, pointer: p.Pointer, want: wantBody(t, p, nil)})
	}
	// list of the catalog pages its fitment lines.
	l, err := svc.List(contract.ListRequest{Of: "parts-catalog", Where: map[string]string{"type": "mirror"}, Limit: 1})
	return append(cases, apiCase{op: opEntries, method: "GET", target: "/v1/vocabularies/parts-catalog/entries?where.type=mirror&limit=1", status: 200, want: wantBody(t, l, err)})
}

// fitExamples are the synthetic catalog's documented fit examples
// (docs/api/README.md), each as a GET's query and a POST's item.
var fitExamples = []struct{ query, item string }{
	{"from.vocabulary=catalog-models&from.entry.make=Dodge&from.entry.model=Ram+1500&model_year=2010",
		`{"from":{"vocabulary":"catalog-models","entry":{"make":"Dodge","model":"Ram 1500"}},"model_year":2010}`},
	{"from.vin=1D7RV1GT5AS123456&part.spine=part-types&part.id=mirror&side=left",
		`{"from":"1D7RV1GT5AS123456","part":{"spine":"part-types","id":"mirror"},"side":"left"}`},
	{"from.vocabulary=catalog-models&from.entry.make=Chevrolet&from.entry.model=Silverado+1500&model_year=2010&part.spine=part-types&part.id=brake-rotor-rear",
		`{"from":{"vocabulary":"catalog-models","entry":{"make":"Chevrolet","model":"Silverado 1500"}},"model_year":2010,"part":{"spine":"part-types","id":"brake-rotor-rear"}}`},
	{"from.model=1850&model_year=2010&part.vocabulary=part-codes&part.entry.code=ROT",
		`{"from":{"model":1850},"model_year":2010,"part":{"vocabulary":"part-codes","entry":{"code":"ROT"}}}`},
	{"from.fitment.type=brake-rotor-front&from.fitment.number=BR-1999&to=fleet",
		`{"from":{"fitment":{"type":"brake-rotor-front","number":"BR-1999"}},"to":["fleet"]}`},
	{"from.vin=1D7RV1GT5AS123456&related=true", `{"from":"1D7RV1GT5AS123456","related":true}`},
	{"from.vocabulary=fleet&from.entry.make=Tucker&from.entry.model=48", `{"from":{"vocabulary":"fleet","entry":{"make":"Tucker","model":"48"}}}`},
	{"from.fitment.type=mirror&from.fitment.number=MR-1001", `{"from":{"fitment":{"type":"mirror","number":"MR-1001"}}}`},
	{"from.vocabulary=catalog-models&from.entry.make=Dodge&from.entry.model=Ram+1500&model_year=2010&part.vocabulary=part-codes&part.entry.code=ROT&stock=shelf&stock=yard",
		`{"from":{"vocabulary":"catalog-models","entry":{"make":"Dodge","model":"Ram 1500"}},"model_year":2010,"part":{"vocabulary":"part-codes","entry":{"code":"ROT"}},"stock":["shelf","yard"]}`},
	{"from.vocabulary=catalog-models&from.entry.make=Dodge&from.entry.model=Ram+1500&model_year=2010&part.spine=part-types&part.id=mirror&stock=shelf&location=north",
		`{"from":{"vocabulary":"catalog-models","entry":{"make":"Dodge","model":"Ram 1500"}},"model_year":2010,"part":{"spine":"part-types","id":"mirror"},"stock":["shelf"],"location":["north"]}`},
	{"from.fitment.type=brake-rotor-front&from.fitment.number=BR-1999&stock=shelf&stock=yard&limit=1",
		`{"from":{"fitment":{"type":"brake-rotor-front","number":"BR-1999"}},"stock":["shelf","yard"],"limit":1}`},
	{"from.model=1850&model_year=2010&related=true&stock=yard", `{"from":{"model":1850},"model_year":2010,"related":true,"stock":["yard"]}`},
}

// fitRefusals are fit requests the loaded files refuse, as a GET's query
// and a POST's item.
var fitRefusals = []struct{ query, item string }{
	{"from.model=1938&part.vocabulary=listing&part.entry.category=Brake+Pads", `{"from":{"model":1938},"part":{"vocabulary":"listing","entry":{"category":"Brake Pads"}}}`},
	{"from.model=1938&part.spine=parts&part.id=brake-rotor", `{"from":{"model":1938},"part":{"spine":"parts","id":"brake-rotor"}}`},
	{"from.vocabulary=nope&from.entry.make=Dodge", `{"from":{"vocabulary":"nope","entry":{"make":"Dodge"}}}`},
	{"from.vocabulary=catalog-models&from.entry.make=Dodge", `{"from":{"vocabulary":"catalog-models","entry":{"make":"Dodge"}}}`},
	{"from.model=1938&related=true&to=listing", `{"from":{"model":1938},"related":true,"to":["listing"]}`},
}

// faulty fails every call as a fault in nitrovin would: a decode error, or
// a panic.
type faulty struct{}

func (faulty) Info() contract.Info { panic("injected fault") }
func (faulty) Release() string     { return "" }
func (faulty) Decode(contract.Request) (contract.Decode, error) {
	return contract.Decode{}, errors.New("injected fault")
}
func (faulty) DecodeEach(context.Context, []contract.Request, func(int, contract.Decode) error) error {
	return errors.New("injected fault")
}
func (faulty) Translate(contract.TranslateRequest) (contract.Translation, error) {
	return contract.Translation{}, errors.New("injected fault")
}
func (faulty) TranslateBatch([]contract.TranslateRequest) ([]contract.Translation, error) {
	return nil, errors.New("injected fault")
}
func (faulty) List(contract.ListRequest) (contract.List, error) {
	return contract.List{}, errors.New("injected fault")
}
func (faulty) ListAll(contract.ListRequest) (contract.List, error) {
	return contract.List{}, errors.New("injected fault")
}
func (faulty) Fit(context.Context, contract.FitRequest) (contract.Fit, error) {
	return contract.Fit{}, errors.New("injected fault")
}
func (faulty) FitBatch(context.Context, []contract.FitRequest) ([]contract.Fit, error) {
	return nil, errors.New("injected fault")
}
func (faulty) FitBatchRows(context.Context, []contract.FitRequest) (contract.FitBatchRows, error) {
	return contract.FitBatchRows{}, errors.New("injected fault")
}
func (faulty) Stocked(context.Context, contract.StockedRequest) (contract.Stocked, error) {
	return contract.Stocked{}, errors.New("injected fault")
}
func (faulty) Acceptance(context.Context, contract.AcceptanceRequest) (contract.Acceptance, error) {
	return contract.Acceptance{}, errors.New("injected fault")
}
func (faulty) SpineBundle() ([]byte, error) { return nil, errors.New("injected fault") }
func (faulty) File(string) ([]byte, error)  { return nil, errors.New("injected fault") }

// faultCases are the 500s, against an API on faulty.
func faultCases() []apiCase {
	return []apiCase{
		{op: opDecodeOne, method: "GET", target: "/v1/decode/1HGCM82633A004352", status: 500, problem: contract.Internal},
		{op: opDecodeBatch, method: "POST", target: "/v1/decode", body: `[{"vin":"1HGCM82633A004352"}]`, status: 500, problem: contract.Internal},
		{op: opInfo, method: "GET", target: "/v1/info", status: 500, problem: contract.Internal},
		{op: opTranslateOne, method: "GET", target: "/v1/translate?from.make=476", status: 500, problem: contract.Internal},
		{op: opTranslateBatch, method: "POST", target: "/v1/translate", body: `[{"from":{"make":476}}]`, status: 500, problem: contract.Internal},
		{op: opFitOne, method: "GET", target: "/v1/fit?from.model=1938", status: 500, problem: contract.Internal},
		{op: opFitBatch, method: "POST", target: "/v1/fit", body: `[{"from":{"model":1938}}]`, status: 500, problem: contract.Internal},
		{op: opStocked, method: "GET", target: "/v1/stocked", status: 500, problem: contract.Internal},
		{op: opAcceptance, method: "POST", target: "/v1/acceptance", body: `{"rows":[]}`, status: 500, problem: contract.Internal},
		{op: opCatalog, method: "GET", target: "/v1/vocabularies", status: 500, problem: contract.Internal},
		{op: opEntries, method: "GET", target: "/v1/vocabularies/fleet/entries", status: 500, problem: contract.Internal},
	}
}

// busyCases are the 503s, against an API whose batch budget is full.
func busyCases() []apiCase {
	return []apiCase{
		{op: opDecodeBatch, method: "POST", target: "/v1/decode", body: `[{"vin":"1HGCM82633A004352"}]`, status: 503, problem: contract.Busy},
		{op: opTranslateBatch, method: "POST", target: "/v1/translate", body: `[{"from":{"make":476}}]`, status: 503, problem: contract.Busy},
		{op: opFitBatch, method: "POST", target: "/v1/fit", body: `[{"from":{"model":1938}}]`, status: 503, problem: contract.Busy},
		{op: opAcceptance, method: "POST", target: "/v1/acceptance", body: `{"rows":[]}`, status: 503, problem: contract.Busy},
	}
}

// busyServer is the API on faulty, in-process, its batch budget held
// whole, so every batch waits its millisecond and is refused #busy.
func busyServer(t *testing.T) string {
	g := newAdmission(1<<30, time.Millisecond)
	release, err := g.acquire(t.Context(), 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	a, err := newAPI(faulty{}, log.New(io.Discard, "", 0), io.Discard, "", g)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	return srv.URL
}

// faultyServer is the API on faulty, in-process, its CORS origin cors.
func faultyServer(t *testing.T, cors string) string {
	a, err := newAPI(faulty{}, log.New(io.Discard, "", 0), io.Discard, cors, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	return srv.URL
}

var client = &http.Client{Timeout: time.Minute}

// TestServeRefusals: without data, the cases that need none.
func TestServeRefusals(t *testing.T) {
	s := loadSpec(t)
	base := faultyServer(t, "")
	for _, c := range append(refusalCases(), faultCases()...) {
		s.run(t, client, base, c)
	}
	busy := busyServer(t)
	for _, c := range busyCases() {
		s.run(t, client, busy, c)
	}
}

// serving is a running `nitrovin serve`.
type serving struct {
	cmd  *exec.Cmd
	port string
	// internalPort is the internal listener's port (--internal-addr), ""
	// when the first line names none.
	internalPort string
	stderr       bytes.Buffer // after the first line
	done         chan struct{}
}

// startServe runs the binary with args and env, and waits for the stderr
// line naming the address it serves: its first, after any drift findings
// in the files it loaded.
func startServe(t *testing.T, env []string, args ...string) *serving {
	t.Helper()
	s := &serving{cmd: exec.Command(binary, append([]string{"serve"}, args...)...), done: make(chan struct{})}
	s.cmd.Env = append(os.Environ(), env...)
	pipe, err := s.cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.cmd.Process.Kill() })
	r := bufio.NewReader(pipe)
	line, err := r.ReadString('\n')
	for err == nil && strings.HasPrefix(line, `{"file":`) {
		line, err = r.ReadString('\n')
	}
	if err != nil {
		t.Fatalf("serve: no first line: %q, %v", line, err)
	}
	go func() {
		io.Copy(&s.stderr, r)
		close(s.done)
	}()
	const prefix = "nitrovin: serving data "
	rest, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), prefix)
	_, url, _ := strings.Cut(rest, " on http://")
	url, internal, twice := strings.Cut(url, " and its internal listener on http://")
	_, port, err := net.SplitHostPort(url)
	if !ok || err != nil {
		t.Fatalf("serve: first line %q; want %q<month> on http://<address>", line, prefix)
	}
	s.port = port
	if twice {
		if _, s.internalPort, err = net.SplitHostPort(internal); err != nil {
			t.Fatalf("serve: first line %q; want its internal listener's http://<address> last", line)
		}
	}
	return s
}

// stop interrupts the server and checks it exits 0, having said nothing
// more but the scores it took as it started (startScores).
func (s *serving) stop(t *testing.T) {
	t.Helper()
	if err := s.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	<-s.done
	if err := s.cmd.Wait(); err != nil {
		t.Errorf("serve after SIGINT: %v; want exit 0", err)
	}
	if said := startScores.ReplaceAllString(s.stderr.String(), ""); said != "" {
		t.Errorf("serve: stderr %q after the first line", said)
	}
}

// TestServeContract: the built binary, with testdata/vocab loaded, answers
// every route and status of openapi.yaml as it declares, the 500s answered
// by the API on faulty. A stock source's declared field order (#390) is in
// the bytes of its fits and of /v1/info.
func TestServeContract(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stops the server with SIGINT")
	}
	path, d := artifact(t)
	files, err := vocab.Open(fixture, fitmentFixture, stockFixture, orderStockFixture, profileFixture, acceptanceFixture)
	if err != nil {
		t.Fatal(err)
	}
	svc := translating(t, d, files...)
	s := loadSpec(t)
	srv := startServe(t, []string{"NITROVIN_DATA=" + path}, "--vocab", fixture, "--vocab", fitmentFixture, "--vocab", stockFixture, "--vocab", orderStockFixture,
		"--vocab", profileFixture, "--vocab", acceptanceFixture, "--addr", "127.0.0.1:0")
	base := "http://127.0.0.1:" + srv.port

	covered := map[string]bool{}
	for _, c := range slices.Concat(refusalCases(), decodeCases(t, svc), vocabCases(t, svc), fitCases(t, svc)) {
		s.run(t, client, base, c)
		covered[fmt.Sprintf("%s %d", c.op, c.status)] = true
	}
	s.run(t, client, base, apiCase{op: opInfo, method: "GET", target: "/v1/info", status: 200, check: func(t *testing.T, body []byte) {
		holds(t, "GET /v1/info", body, orderedInfo)
		reportsPin(t, "GET /v1/info", body)
	}})
	faults := faultyServer(t, "")
	for _, c := range faultCases() {
		s.run(t, client, faults, c)
		covered[fmt.Sprintf("%s %d", c.op, c.status)] = true
	}
	busy := busyServer(t)
	for _, c := range busyCases() {
		s.run(t, client, busy, c)
		covered[fmt.Sprintf("%s %d", c.op, c.status)] = true
	}
	ops := s.operations()
	if len(ops) == 0 {
		t.Fatal("openapi.json declares no operations")
	}
	for _, op := range ops {
		if !covered[op] {
			t.Errorf("no case drives %s", op)
		}
	}
	srv.stop(t)
}

// TestServeAddress: PORT when there is no --addr, and the outcome when the
// address is taken.
func TestServeAddress(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stops the server with SIGINT")
	}
	path, _ := artifact(t)
	env := []string{"NITROVIN_DATA=" + path}

	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := cli(t, env, "", "serve", "--addr", held.Addr().String())
	if p := problem(t, r); r.exit != 1 || r.stdout != "" || p.Type != contract.Internal {
		t.Errorf("serve on a taken address: exit %d, stdout %q, problem %+v; want exit 1 and an internal problem", r.exit, r.stdout, p)
	}

	_, port, _ := net.SplitHostPort(held.Addr().String())
	held.Close()
	srv := startServe(t, append(env, "PORT="+port))
	if srv.port != port {
		t.Errorf("serve with PORT=%s: on port %s", port, srv.port)
	}
	resp, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("GET /healthz on PORT: %d", resp.StatusCode)
	}
	srv.stop(t)
}

// TestServeNoData: with data that will not load, serve never listens: an
// internal problem naming --data, exit 1.
func TestServeNoData(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.artifact")
	r := cli(t, nil, "", "serve", "--data", missing, "--addr", "127.0.0.1:0")
	if p := problem(t, r); r.exit != 1 || r.stdout != "" || p.Type != contract.Internal || !strings.Contains(p.Detail, "--data "+missing) {
		t.Errorf("serve with missing data: exit %d, stdout %q, problem %+v; want exit 1 and an internal problem naming --data", r.exit, r.stdout, p)
	}
	r = cli(t, nil, "", "serve", "extra")
	if r.exit != 2 || r.stdout != "" || !strings.Contains(r.stderr, "\nusage: nitrovin serve") {
		t.Errorf("serve extra: exit %d, stdout %q, stderr %q; want exit 2 and the usage", r.exit, r.stdout, r.stderr)
	}
}

// TestServeCORS: with --cors, every response under /v1/ and on /mcp allows
// the origin, refusals included, and OPTIONS there is a preflight; the form,
// /healthz and anything else carry no CORS header. A --cors that is not an
// origin is a usage error. On the embedded data: no artifact needed.
func TestServeCORS(t *testing.T) {
	for _, origin := range []string{"https://yard.example/", "yard.example", "https://yard.example/app", "https://user@yard.example", "ftp://yard.example"} {
		r := cli(t, nil, "", "serve", "--cors", origin, "--addr", "127.0.0.1:0")
		if r.exit != 2 || r.stdout != "" || !strings.Contains(r.stderr, "\nusage: nitrovin serve") {
			t.Errorf("serve --cors %q: exit %d, stdout %q, stderr %q; want exit 2 and the usage", origin, r.exit, r.stdout, r.stderr)
		}
	}
	if runtime.GOOS == "windows" {
		t.Skip("stops the server with SIGINT")
	}

	const origin = "https://yard.example:8443"
	srv := startServe(t, nil, "--cors", origin, "--addr", "127.0.0.1:0")
	base := "http://127.0.0.1:" + srv.port
	preflight := http.Header{"Origin": {origin}, "Access-Control-Request-Method": {"POST"}, "Access-Control-Request-Headers": {"content-type"}}
	for _, c := range []struct {
		method, target string
		header         http.Header
		body           string
		status         int
		// cors: the response allows origin; methods: a preflight's
		// Access-Control-Allow-Methods, "" when it is not one.
		cors    bool
		methods string
	}{
		{method: "GET", target: "/v1/info", status: 200, cors: true},
		{method: "GET", target: "/v1/decode/1HGCM82633A004352", status: 200, cors: true},
		{method: "GET", target: "/v1/decode/1HGCM82633A0043521", status: 400, cors: true},
		{method: "POST", target: "/v1/decode", header: http.Header{"Content-Type": {"application/json"}}, body: `[{"vin":"1HGCM82633A004352"}]`, status: 200, cors: true},
		{method: "GET", target: "/v1/translate?from.make=476", status: 200, cors: true},
		{method: "POST", target: "/v1/translate", header: http.Header{"Content-Type": {"application/json"}}, body: `[{"from":{"make":476}}]`, status: 200, cors: true},
		{method: "GET", target: "/v1/vocabularies", status: 200, cors: true},
		{method: "GET", target: "/v1/vocabularies/vpic/entries?limit=1", status: 200, cors: true},
		{method: "GET", target: "/v1/vocabularies/fleet/entries", status: 400, cors: true},
		{method: "GET", target: "/v1/openapi.json", status: 200, cors: true},
		{method: "GET", target: "/v1/nothing", status: 404, cors: true},
		{method: "PUT", target: "/v1/info", status: 405, cors: true},
		{method: "POST", target: "/mcp", header: mcpHeader, body: `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, status: 200, cors: true},
		{method: "GET", target: "/mcp", status: 405, cors: true},
		{method: "OPTIONS", target: "/v1/decode", header: preflight, status: 204, cors: true, methods: "POST"},
		{method: "OPTIONS", target: "/v1/decode/1HGCM82633A004352", header: preflight, status: 204, cors: true, methods: "GET"},
		{method: "OPTIONS", target: "/v1/translate", header: preflight, status: 204, cors: true, methods: "GET, POST"},
		{method: "OPTIONS", target: "/v1/vocabularies/vpic/entries", header: preflight, status: 204, cors: true, methods: "GET"},
		{method: "OPTIONS", target: "/mcp", header: preflight, status: 204, cors: true, methods: "POST"},
		{method: "OPTIONS", target: "/v1/nothing", header: preflight, status: 404, cors: true},

		{method: "GET", target: "/", status: 200},
		{method: "GET", target: "/?from.vin=1HGCM82633A004352", status: 200},
		{method: "GET", target: "/?vin=1HGCM82633A004352", status: 200},
		{method: "GET", target: "/inventory", status: 200},
		{method: "GET", target: "/healthz", status: 200},
		{method: "OPTIONS", target: "/healthz", header: preflight, status: 405},
		{method: "GET", target: "/v2/info", status: 404},
		{method: "GET", target: "/mcp/", status: 404},
	} {
		name := c.method + " " + c.target
		req, err := http.NewRequest(c.method, base+c.target, strings.NewReader(c.body))
		if err != nil {
			t.Fatal(err)
		}
		for k, vs := range c.header {
			req.Header[k] = vs
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != c.status {
			t.Errorf("%s: %d; want %d", name, resp.StatusCode, c.status)
		}
		want := map[string]string{}
		if c.cors {
			want["Access-Control-Allow-Origin"] = origin
		}
		if c.methods != "" {
			want["Access-Control-Allow-Methods"] = c.methods
			want["Access-Control-Allow-Headers"] = corsAllowHeaders
			want["Access-Control-Max-Age"] = "86400"
		}
		for k := range resp.Header {
			if strings.HasPrefix(k, "Access-Control-") && want[k] == "" {
				t.Errorf("%s: unexpected %s: %q", name, k, resp.Header.Get(k))
			}
		}
		for k, v := range want {
			if got := resp.Header.Get(k); got != v {
				t.Errorf("%s: %s %q; want %q", name, k, got, v)
			}
		}
	}
	srv.stop(t)

	// * allows any origin, on the same routes.
	star := faultyServer(t, "*")
	resp, err := client.Get(star + "/v1/info")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); resp.StatusCode != 500 || got != "*" {
		t.Errorf("--cors *: GET /v1/info %d, Access-Control-Allow-Origin %q; want 500 (faulty) and *", resp.StatusCode, got)
	}
}

// TestServeRelease: every response names the release answering in
// Nitrovin-Release, as /v1/info's body reports it (decoder version, data
// month and artifact hash, joined by "/"): the API's, refusals and /mcp
// included, as well as the pages'. The Worker in front of nitrovin.app
// stores an answer only under the release that answer names (#370). On
// the embedded data: no artifact needed.
func TestServeRelease(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stops the server with SIGINT")
	}
	srv := startServe(t, nil, "--addr", "127.0.0.1:0")
	base := "http://127.0.0.1:" + srv.port
	resp, err := client.Get(base + "/v1/info")
	if err != nil {
		t.Fatal(err)
	}
	var info contract.Info
	err = json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if err != nil || info.DecoderVersion == "" || info.DataMonth == "" || info.ArtifactHash == "" {
		t.Fatalf("GET /v1/info: %+v, %v; want a decoder version, data month and artifact hash", info, err)
	}
	want := info.DecoderVersion + "/" + info.DataMonth + "/" + info.ArtifactHash
	for _, c := range []struct {
		method, target string
		header         http.Header
		body           string
		status         int
	}{
		{method: "GET", target: "/v1/info", status: 200},
		{method: "GET", target: "/v1/decode/1HGCM82633A004352", status: 200},
		{method: "GET", target: "/v1/decode/1HGCM82633A0043521", status: 400},
		{method: "POST", target: "/v1/decode", header: http.Header{"Content-Type": {"application/json"}}, body: `[{"vin":"1HGCM82633A004352"}]`, status: 200},
		{method: "GET", target: "/v1/translate?from.make=476", status: 200},
		{method: "GET", target: "/v1/nothing", status: 404},
		{method: "PUT", target: "/v1/info", status: 405},
		{method: "POST", target: "/mcp", header: mcpHeader, body: `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, status: 200},
		{method: "GET", target: "/mcp", status: 405},
		{method: "GET", target: "/healthz", status: 200},
		{method: "GET", target: "/", status: 200},
	} {
		name := c.method + " " + c.target
		req, err := http.NewRequest(c.method, base+c.target, strings.NewReader(c.body))
		if err != nil {
			t.Fatal(err)
		}
		for k, vs := range c.header {
			req.Header[k] = vs
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if got := resp.Header.Get("Nitrovin-Release"); resp.StatusCode != c.status || got != want {
			t.Errorf("%s: %d, Nitrovin-Release %q; want %d and %q", name, resp.StatusCode, got, c.status, want)
		}
	}
	srv.stop(t)
}

// TestServeFitNoCatalog: with no catalog loaded, as on nitrovin.app, GET
// and POST /v1/fit answer the status no-catalog, never a refusal.
func TestServeFitNoCatalog(t *testing.T) {
	fixtureData(t)
	d, err := nitrovin.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	files, err := vocab.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	a, err := newAPI(translating(t, d, files...), log.New(io.Discard, "", 0), io.Discard, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	for _, c := range []struct{ method, target, body, want string }{
		{"GET", "/v1/fit?from.vin=1D7RV1GT5AS123456&part.spine=part-types&part.id=mirror&now=" + now, "",
			`{"status":"no-catalog","models":[],"candidates":[],"total":0,"now":"` + now + `",`},
		{"POST", "/v1/fit", `[{"from":{"fitment":{"type":"mirror","number":"MR-1001","side":"left"}},"now":"` + now + `"}]`,
			`[{"status":"no-catalog","vehicles":[],"total":0,"now":"` + now + `",`},
	} {
		req, err := http.NewRequest(c.method, srv.URL+c.target, strings.NewReader(c.body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 || !strings.HasPrefix(string(body), c.want) {
			t.Errorf("%s %s: %d %s; want 200 and %s…", c.method, c.target, resp.StatusCode, body, c.want)
		}
	}
}

// TestServeFitEncoding: GET and POST /v1/fit answer compressed as the
// request's Accept-Encoding allows, brotli before gzip, each body
// decompressing to the bytes served uncompressed, its Content-Length the
// compressed one; a body under compressMin and a refusal go as they are;
// every fit response varies by Accept-Encoding; an answer's Server-Timing
// gives its fit, stock and encode times and nothing else; and
// stock_rows=once answers POST's batch with its rows once, and is refused
// on GET and with any other value (#371).
func TestServeFitEncoding(t *testing.T) {
	fixtureData(t)
	d, err := nitrovin.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	files, err := vocab.Open(fixture, fitmentFixture, stockFixture)
	if err != nil {
		t.Fatal(err)
	}
	svc := translating(t, d, files...)
	a, err := newAPI(svc, log.New(io.Discard, "", 0), io.Discard, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	// A client that leaves Accept-Encoding and the body as they are.
	raw := &http.Client{Timeout: time.Minute, Transport: &http.Transport{DisableCompression: true}}
	send := func(method, target, body, accept string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+target, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if accept != "" {
			req.Header.Set("Accept-Encoding", accept)
		}
		resp, err := raw.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if v := resp.Header.Values("Vary"); !slices.Contains(v, "Accept-Encoding") {
			t.Errorf("%s %s: Vary %q; want Accept-Encoding", method, target, v)
		}
		if cl := resp.Header.Get("Content-Length"); cl != strconv.Itoa(len(b)) {
			t.Errorf("%s %s: Content-Length %s for %d bytes", method, target, cl, len(b))
		}
		return resp, b
	}
	decompress := func(coding string, b []byte) []byte {
		t.Helper()
		var r io.Reader = bytes.NewReader(b)
		switch coding {
		case "br":
			r = brotli.NewReader(r)
		case "gzip":
			gz, err := gzip.NewReader(r)
			if err != nil {
				t.Fatal(err)
			}
			r = gz
		}
		out, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	timing := func(what string, resp *http.Response) {
		t.Helper()
		var names []string
		for m := range strings.SplitSeq(resp.Header.Get("Server-Timing"), ", ") {
			name, dur, ok := strings.Cut(m, ";dur=")
			if f, err := strconv.ParseFloat(dur, 64); !ok || err != nil || f < 0 {
				t.Errorf("%s: Server-Timing metric %q; want <name>;dur=<ms>", what, m)
			}
			names = append(names, name)
		}
		if want := []string{"fit", "stock", "encode"}; !slices.Equal(names, want) {
			t.Errorf("%s: Server-Timing %q; want the metrics %q", what, resp.Header.Get("Server-Timing"), want)
		}
	}

	const item = `{"from":{"fitment":{"type":"brake-rotor-front","number":"BR-1999"}},"stock":["shelf","yard"],"now":"` + now + `"}`
	batch := batchOf(4, item)
	reqs, err := contract.ParseFitBatch([]byte(batch))
	if err != nil {
		t.Fatal(err)
	}
	fits, err := svc.FitBatch(context.Background(), reqs)
	once, onceErr := svc.FitBatchRows(context.Background(), reqs)
	for _, c := range []struct {
		method, target, body string
		want                 []byte
	}{
		{"POST", "/v1/fit", batch, wantBody(t, fits, err)},
		{"POST", "/v1/fit?stock_rows=once", batch, wantBody(t, once, onceErr)},
		{"GET", "/v1/fit?from.fitment.type=brake-rotor-front&from.fitment.number=BR-1999&stock=shelf&stock=yard&now=" + now, "", wantBody(t, fits[0], nil)},
	} {
		what := c.method + " " + c.target
		resp, plain := send(c.method, c.target, c.body, "")
		if resp.StatusCode != http.StatusOK || !bytes.Equal(plain, c.want) || resp.Header.Get("Content-Encoding") != "" {
			t.Fatalf("%s: %d, Content-Encoding %q, %s; want 200, none and %s", what, resp.StatusCode, resp.Header.Get("Content-Encoding"), plain, c.want)
		}
		if len(plain) < compressMin {
			t.Fatalf("%s: %d bytes, under compressMin", what, len(plain))
		}
		timing(what, resp)
		for _, e := range []struct{ accept, coding string }{
			{"br", "br"},
			{"gzip, deflate, br", "br"},
			{"gzip", "gzip"},
			{"x-gzip", "gzip"},
			{"br;q=0, gzip;q=0.5", "gzip"},
			{"*", "br"},
			{"*;q=0, gzip", "gzip"},
			{"br;q=0, gzip;q=0", ""},
			{"identity", ""},
			{"deflate", ""},
		} {
			resp, b := send(c.method, c.target, c.body, e.accept)
			if got := resp.Header.Get("Content-Encoding"); got != e.coding {
				t.Errorf("%s, Accept-Encoding %q: Content-Encoding %q; want %q", what, e.accept, got, e.coding)
				continue
			}
			if e.coding != "" && len(b) >= len(plain) {
				t.Errorf("%s, %s: %d bytes compressed of %d", what, e.coding, len(b), len(plain))
			}
			if got := decompress(e.coding, b); !bytes.Equal(got, plain) {
				t.Errorf("%s, Accept-Encoding %q: decompressed\n%s\nwant\n%s", what, e.accept, got, plain)
			}
			timing(what+", "+e.accept, resp)
		}
	}
	var shape map[string]json.RawMessage
	if err := json.Unmarshal(wantBody(t, once, onceErr), &shape); err != nil || len(shape) != 2 || shape["fits"] == nil || shape["stock_rows"] == nil {
		t.Errorf("stock_rows=once: keys of %v; want fits and stock_rows", shape)
	}

	// A small answer and refusals are sent as they are.
	resp, b := send("GET", "/v1/fit?from.fitment.type=engine&from.fitment.number=NOPE&now="+now, "", "br, gzip")
	if resp.StatusCode != http.StatusOK || len(b) >= compressMin || resp.Header.Get("Content-Encoding") != "" {
		t.Errorf("a small answer: %d, %d bytes, Content-Encoding %q; want 200, under %d, none", resp.StatusCode, len(b), resp.Header.Get("Content-Encoding"), compressMin)
	}
	timing("a small answer", resp)
	for _, c := range []struct{ method, target, body, pointer string }{
		{"GET", "/v1/fit?from.fitment.type=engine&from.fitment.number=EN-57&stock=yard&stock_rows=once", "", "/stock_rows"},
		{"POST", "/v1/fit?stock_rows=twice", batch, ""},
		{"POST", "/v1/fit?stock_row=once", batch, ""},
		{"POST", "/v1/fit?stock_rows=once", `[{"from":{"fitment":{"type":"engine","number":"EN-57"}},"stock_rows":"once"}]`, "/0/stock_rows"},
	} {
		resp, b := send(c.method, c.target, c.body, "br, gzip")
		var p contract.Problem
		if err := json.Unmarshal(b, &p); err != nil || resp.StatusCode != http.StatusBadRequest || p.Type != contract.InvalidRequest || p.Pointer != c.pointer {
			t.Errorf("%s %s: %d %s; want #invalid-request at %q", c.method, c.target, resp.StatusCode, b, c.pointer)
		}
		if resp.Header.Get("Content-Encoding") != "" || resp.Header.Get("Server-Timing") != "" {
			t.Errorf("%s %s: Content-Encoding %q, Server-Timing %q; want neither", c.method, c.target, resp.Header.Get("Content-Encoding"), resp.Header.Get("Server-Timing"))
		}
	}
}
