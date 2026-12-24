package ui

import (
	"context"
	"errors"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

// The stub route's fragment, parsed into the package's templates before
// any test executes them.
var _ = template.Must(tpl.New("stub").Parse(`<p id="stub">{{.}}</p>`))

// backend is a Backend answering a fixed Info, every decode with decode
// (of the VIN asked) or, when it is nil, the error codes alone, or err,
// testSpine as its spine bundle and "<name> bytes" as each loaded file's
// but broken's, which it fails to read. It counts SpineBundle's calls in
// spines, when not nil.
type backend struct {
	info   contract.Info
	decode *contract.Decode
	err    error
	spines *atomic.Int32
}

func (b backend) Info() contract.Info { return b.info }

func (b backend) Decode(req contract.Request) (contract.Decode, error) {
	if b.err != nil {
		return contract.Decode{}, b.err
	}
	if b.decode != nil {
		dec := *b.decode
		dec.VIN = req.VIN
		return dec, nil
	}
	return contract.Decode{VIN: req.VIN, ErrorCodes: []int{0}, Attributes: contract.VpicAttributes{}}, nil
}

// Translate and List answer from no files: the catalog is vPIC alone, a
// VIN reaches nothing on it, and nothing else translates.
func (backend) Translate(req contract.TranslateRequest) (contract.Translation, error) {
	if req.From.VIN != "" {
		return contract.Translation{From: contract.TranslationFrom{VIN: req.From.VIN, Status: contract.FromUnknown}, Spine: []contract.SpineEntry{}, To: []contract.Translated{}}, nil
	}
	return contract.Translation{}, contract.NewProblem(contract.InvalidRequest, "/from", "nothing to translate in the stub")
}

func (backend) List(contract.ListRequest) (contract.List, error) {
	return contract.List{Entries: []contract.ListEntry{contract.CatalogEntry{Name: "vpic", Kind: "spine", Version: "2026_10", Subject: "vehicle"}}}, nil
}

func (backend) Acceptance(context.Context, contract.AcceptanceRequest) (contract.Acceptance, error) {
	return contract.Acceptance{}, contract.NewProblem(contract.InvalidRequest, "/profiles", "no profile is loaded in the stub")
}

func (b backend) SpineBundle() ([]byte, error) {
	if b.spines != nil {
		b.spines.Add(1)
	}
	return []byte(testSpine), nil
}

func (b backend) File(name string) ([]byte, error) {
	if name == "broken" {
		return nil, errors.New("/srv/broken.jsonl changed since nitrovin loaded it")
	}
	return []byte(name + " bytes"), nil
}

const testSpine = `{"format":1,"month":"2026_10"}`

// testInfo's release has two files loaded, fleet and broken.
var testInfo = contract.Info{DecoderVersion: "v0.1.9-0.20261110120000-0123456789ab+dirty", DataMonth: "2026_10", ArtifactHash: "blake3:00ff",
	Vocabularies: []contract.VocabularyFile{{Name: "fleet", Blake3: "ab12"}, {Name: "broken", Blake3: "cd34"}}}

// testAssets is where testInfo's release keeps its assets.
const testAssets = "/ui/r/v0.1.9-0.20261110120000-0123456789ab+dirty/2026_10/blake3:00ff"

// testAssetsAttr is testAssets in an attribute, as html/template escapes
// it and a browser reads it back.
var testAssetsAttr = strings.ReplaceAll(testAssets, "+", "&#43;")

// stubHandler is a Handler on testInfo with the stub route at /ui/stub:
// "hello" as its fragment, or err.
func stubHandler(t *testing.T, err error) *Handler {
	t.Helper()
	h := New(backend{info: testInfo}, log.New(io.Discard, "", 0))
	h.routes["/ui/stub"] = func(*http.Request) (view, error) {
		return view{title: "Stub", template: "stub", data: "hello"}, err
	}
	return h
}

// response is one request to h: the status, headers and body.
func response(t *testing.T, h http.Handler, method, target string, header http.Header) (int, http.Header, string) {
	t.Helper()
	r := httptest.NewRequest(method, target, nil)
	for k, vs := range header {
		r.Header[k] = vs
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Result().Header, w.Body.String()
}

// checkHTML checks what every page carries: HTML, the CSP and testInfo's
// release.
func checkHTML(t *testing.T, name string, header http.Header) {
	t.Helper()
	checkHTMLOf(t, name, header, Release(testInfo))
}

// checkHTMLOf is checkHTML of a page answered by release, "" when the
// release is not known.
func checkHTMLOf(t *testing.T, name string, header http.Header, release string) {
	t.Helper()
	for k, want := range map[string]string{
		"Content-Type":            "text/html; charset=utf-8",
		"Content-Security-Policy": CSP,
		"X-Content-Type-Options":  "nosniff",
		ReleaseHeader:             release,
	} {
		if got := header.Get(k); got != want {
			t.Errorf("%s: %s %q; want %q", name, k, got, want)
		}
	}
	if !strings.Contains(header.Get("Content-Security-Policy"), "script-src 'self';") {
		t.Errorf("%s: CSP %q lacks script-src 'self'", name, header.Get("Content-Security-Policy"))
	}
}

// checkPage checks body is a whole page in the layout, titled title,
// linking the release's stylesheet and scripts.
func checkPage(t *testing.T, name, body, title string) {
	t.Helper()
	for _, want := range []string{
		"<!doctype html>\n",
		"<title>" + title + " · nitrovin</title>",
		`<meta name="referrer" content="no-referrer">`,
		`<link rel="stylesheet" href="` + testAssetsAttr + `/landing.css">`,
		`<script src="` + testAssetsAttr + `/landing.js" defer></script>`,
		`<script src="` + testAssetsAttr + `/files.js" defer></script>`,
		`<body class="lp">`,
		"</html>\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("%s: page lacks %q:\n%s", name, want, body)
		}
	}
	if strings.Contains(body, "<script>") || strings.Contains(body, "style=") || strings.Contains(body, "<style") {
		t.Errorf("%s: inline script or style, which CSP refuses:\n%s", name, body)
	}
}

// TestStubRoute walks a route: its body in the layout, HEAD answered, a
// POST refused.
func TestStubRoute(t *testing.T) {
	h := stubHandler(t, nil)
	status, hdr, body := response(t, h, "GET", "/ui/stub", nil)
	if status != 200 {
		t.Errorf("page: %d; want 200", status)
	}
	checkHTML(t, "page", hdr)
	checkPage(t, "page", body, "Stub")
	if !strings.Contains(body, "<body class=\"lp\">\n<p id=\"stub\">hello</p>\n</body>") {
		t.Errorf("the body is not the page's:\n%s", body)
	}
	if status, _, _ := response(t, h, "HEAD", "/ui/stub", nil); status != 200 {
		t.Errorf("HEAD: %d; want 200", status)
	}
	status, hdr, body = response(t, h, "POST", "/ui/stub", nil)
	if status != 405 || hdr.Get("Allow") != "GET, HEAD" {
		t.Errorf("POST: %d, Allow %q; want 405, GET, HEAD", status, hdr.Get("Allow"))
	}
	checkHTML(t, "POST", hdr)
	checkPage(t, "POST", body, "Method Not Allowed")
}

// TestErrors: every error has its real status, on the one error page,
// which links the landing.
func TestErrors(t *testing.T) {
	refused := stubHandler(t, contract.NewProblem(contract.InvalidRequest, "/from/vocabulary", `no vocabulary "fleet" is loaded`))
	faulty := stubHandler(t, io.ErrUnexpectedEOF)
	for _, c := range []struct {
		name           string
		h              *Handler
		target         string
		status         int
		title, heading string
		message        string
	}{
		{"unknown path", stubHandler(t, nil), "/ui/nothing", 404, "Not Found", "There is nothing here", "There is no page at /ui/nothing."},
		{"/ui itself", stubHandler(t, nil), "/ui/", 404, "Not Found", "There is nothing here", "There is no page at /ui/."},
		{"escaped path", stubHandler(t, nil), "/ui/%3Cscript%3E", 404, "Not Found", "There is nothing here", "There is no page at /ui/&lt;script&gt;."},
		{"refusal", refused, "/ui/stub", 400, "Bad Request", "nitrovin cannot read this request", "no vocabulary &#34;fleet&#34; is loaded"},
		{"fault", faulty, "/ui/stub", 500, "Internal Server Error", "nitrovin failed", "nitrovin failed: unexpected EOF"},
	} {
		status, hdr, body := response(t, c.h, "GET", c.target, nil)
		if status != c.status {
			t.Errorf("%s: page %d; want %d", c.name, status, c.status)
		}
		checkHTML(t, c.name, hdr)
		checkPage(t, c.name, body, c.title)
		if want := `<header class="top"><a class="brand" href="/">nitrovin</a></header>` + "\n" + `<main id="main" class="msg">` + "\n<p class=\"status\"><span class=\"code-badge\">" + strconv.Itoa(c.status) + " " + c.title + "</span></p>\n<h1>" + c.heading + "</h1>\n<p>" + c.message + "</p>\n" + `<p><a class="go-link" href="/">`; !strings.Contains(body, want) {
			t.Errorf("%s: page lacks %q:\n%s", c.name, want, body)
		}
	}
}

// panicky is a Backend whose Info panics.
type panicky struct{ backend }

func (panicky) Info() contract.Info { panic("injected fault") }

// TestPanic: a panic is the 500 error page, which links no assets and
// names no release or version, and has no foot, when the release is what
// failed.
func TestPanic(t *testing.T) {
	h := New(panicky{}, log.New(io.Discard, "", 0))
	status, hdr, body := response(t, h, "GET", "/ui/nothing", nil)
	if status != 500 {
		t.Errorf("%d; want 500", status)
	}
	checkHTMLOf(t, "panic", hdr, "")
	if !strings.Contains(body, "<h1>nitrovin failed</h1>\n<p>nitrovin failed: injected fault</p>") || strings.Contains(body, "/ui/r/") ||
		!strings.Contains(body, `<header class="top"><a class="brand" href="/">nitrovin</a></header>`) || strings.Contains(body, "<footer") {
		t.Errorf("page:\n%s", body)
	}
}

// TestVersion: the foot of the landing and of the error page shows the
// running release's version, linked to its release on GitHub when it is
// a tagged release, and every
// response names the release (ReleaseHeader), errors, assets and /sw.js
// included.
func TestVersion(t *testing.T) {
	for version, want := range map[string]string{
		"v0.3.4":                `<small class="version"><a href="https://github.com/joshuasprow/nitrovin/releases/tag/v0.3.4">v0.3.4</a>`,
		"v0.3.5-rc.1":           `<small class="version"><a href="https://github.com/joshuasprow/nitrovin/releases/tag/v0.3.5-rc.1">v0.3.5-rc.1</a>`,
		"(devel)":               `<small class="version">(devel)`,
		testInfo.DecoderVersion: `<small class="version">v0.1.9-0.20261110120000-0123456789ab&#43;dirty`,
	} {
		info := testInfo
		info.DecoderVersion = version
		h := New(backend{info: info}, log.New(io.Discard, "", 0)).WithWorker(Worker{Module: []byte("\x00asm"), Exec: []byte("// go")})
		for _, target := range []string{"/inventory", "/ui/nothing"} {
			_, hdr, body := response(t, h, "GET", target, nil)
			// The release is the foot's.
			_, foot, _ := strings.Cut(body, `<footer class="foot">`)
			if !strings.Contains(foot, "\n"+want) {
				t.Errorf("%s %s: the foot lacks %s\n%s", version, target, want, body)
			}
			if got := hdr.Get(ReleaseHeader); got != Release(info) {
				t.Errorf("%s %s: %s %q; want %q", version, target, ReleaseHeader, got, Release(info))
			}
		}
		for _, target := range []string{"/sw.js", assetsPath(Release(info)) + "/landing.css", "/ui/r/v0.0.1/2026_10/blake3:00ff/landing.css"} {
			if _, hdr, _ := response(t, h, "HEAD", target, nil); hdr.Get(ReleaseHeader) != Release(info) {
				t.Errorf("%s HEAD %s: %s %q; want %q", version, target, ReleaseHeader, hdr.Get(ReleaseHeader), Release(info))
			}
		}
	}
}

// TestAssets: the release's assets are immutable at its URL; another
// release's, or a file it lacks, is the error page.
func TestAssets(t *testing.T) {
	h := stubHandler(t, nil)
	for name, contentType := range map[string]string{
		"landing.css": "text/css; charset=utf-8",
		"landing.js":  "text/javascript; charset=utf-8",
		"files.js":    "text/javascript; charset=utf-8",
		"search.js":   "text/javascript; charset=utf-8",
		"story.js":    "text/javascript; charset=utf-8",
		"disk.js":     "text/javascript; charset=utf-8",
		"worker.js":   "text/javascript; charset=utf-8",
	} {
		want, err := files.ReadFile("static/" + name)
		if err != nil {
			t.Fatal(err)
		}
		status, hdr, body := response(t, h, "GET", testAssets+"/"+name, nil)
		if status != 200 || body != string(want) {
			t.Errorf("%s: %d, %d bytes; want 200, %d bytes", name, status, len(body), len(want))
		}
		for k, v := range map[string]string{
			"Content-Type":            contentType,
			"Cache-Control":           "public, max-age=31536000, immutable",
			"Content-Security-Policy": CSP,
			"Vary":                    "",
		} {
			if got := hdr.Get(k); got != v {
				t.Errorf("%s: %s %q; want %q", name, k, got, v)
			}
		}
	}
	for _, target := range []string{
		"/ui/r/v0.1.8/2026_10/blake3:00ff/landing.css",
		testAssets + "/nothing.js",
		testAssets + "/",
		testAssets,
		"/ui/r/",
	} {
		status, hdr, body := response(t, h, "GET", target, nil)
		if status != 404 {
			t.Errorf("%s: %d; want 404", target, status)
		}
		checkHTML(t, target, hdr)
		checkPage(t, target, body, "Not Found")
		if hdr.Get("Cache-Control") != "" {
			t.Errorf("%s: Cache-Control %q", target, hdr.Get("Cache-Control"))
		}
	}
	if status, hdr, _ := response(t, h, "POST", testAssets+"/landing.css", nil); status != 405 || hdr.Get("Allow") != "GET, HEAD" {
		t.Errorf("POST: %d, Allow %q; want 405, GET, HEAD", status, hdr.Get("Allow"))
	}
}

// TestPublished: the spine bundle and each loaded file are immutable at
// their release's URLs, a file's naming its blake3; the bundle is asked
// for once; another release's, another blake3 and a file not loaded are
// the error page saying so, and a file that fails to read the 500 page.
func TestPublished(t *testing.T) {
	var spines atomic.Int32
	h := New(backend{info: testInfo, spines: &spines}, log.New(io.Discard, "", 0))
	fleet := FilePath(testInfo, testInfo.Vocabularies[0])
	if SpinePath(testInfo) != testAssets+"/spine.json" || fleet != testAssets+"/vocab/ab12/fleet.jsonl" {
		t.Errorf("SpinePath %s, FilePath %s", SpinePath(testInfo), fleet)
	}
	for _, c := range []struct{ target, contentType, body string }{
		{SpinePath(testInfo), "application/json", testSpine},
		{SpinePath(testInfo), "application/json", testSpine},
		{fleet, "application/jsonl", "fleet bytes"},
	} {
		status, hdr, body := response(t, h, "GET", c.target, nil)
		if status != 200 || body != c.body {
			t.Errorf("%s: %d, %q; want 200, %q", c.target, status, body, c.body)
		}
		for k, v := range map[string]string{
			"Content-Type":            c.contentType,
			"Cache-Control":           "public, max-age=31536000, immutable",
			"Content-Security-Policy": CSP,
			"X-Content-Type-Options":  "nosniff",
		} {
			if got := hdr.Get(k); got != v {
				t.Errorf("%s: %s %q; want %q", c.target, k, got, v)
			}
		}
	}
	if n := spines.Load(); n != 1 {
		t.Errorf("the spine bundle was asked for %d times; want once", n)
	}

	for _, c := range []struct {
		target string
		status int
		want   string
	}{
		{"/ui/r/v0.1.8/2026_10/blake3:00ff/spine.json", 404, "This release of nitrovin (" + strings.ReplaceAll(Release(testInfo), "+", "&#43;") + ") has no file /ui/r/v0.1.8/2026_10/blake3:00ff/spine.json."},
		{"/ui/r/v0.1.8/2026_10/blake3:00ff/vocab/ab12/fleet.jsonl", 404, "has no file /ui/r/v0.1.8/2026_10/blake3:00ff/vocab/ab12/fleet.jsonl."},
		{testAssets + "/vocab/ef56/fleet.jsonl", 404, "This nitrovin&#39;s fleet is another file now (blake3 ab12): reload the page."},
		{testAssets + "/vocab/ab12/classics.jsonl", 404, "This nitrovin has no file named classics loaded now: reload the page."},
		{testAssets + "/vocab/ab12/fleet.json", 404, "has no file " + testAssetsAttr + "/vocab/ab12/fleet.json."},
		{testAssets + "/vocab/ab12", 404, "has no file " + testAssetsAttr + "/vocab/ab12."},
		{testAssets + "/vocab/", 404, "has no file " + testAssetsAttr + "/vocab/."},
		{FilePath(testInfo, testInfo.Vocabularies[1]), 500, "nitrovin failed: /srv/broken.jsonl changed since nitrovin loaded it"},
	} {
		status, hdr, body := response(t, h, "GET", c.target, nil)
		if status != c.status || !strings.Contains(body, c.want) {
			t.Errorf("%s: %d\n%s\nwant %d with %q", c.target, status, body, c.status, c.want)
		}
		checkHTML(t, c.target, hdr)
		if hdr.Get("Cache-Control") != "" {
			t.Errorf("%s: Cache-Control %q", c.target, hdr.Get("Cache-Control"))
		}
	}
	for _, target := range []string{SpinePath(testInfo), fleet} {
		if status, hdr, _ := response(t, h, "POST", target, nil); status != 405 || hdr.Get("Allow") != "GET, HEAD" {
			t.Errorf("POST %s: %d, Allow %q; want 405, GET, HEAD", target, status, hdr.Get("Allow"))
		}
	}
}

// TestRelease is the Worker's cache key.
func TestRelease(t *testing.T) {
	if got, want := Release(testInfo), "v0.1.9-0.20261110120000-0123456789ab+dirty/2026_10/blake3:00ff"; got != want {
		t.Errorf("Release %q; want %q", got, want)
	}
}

// TestFootLinks (#543): every page's foot links the decoder, the
// inventory's page and the API's documentation, the page a visitor is on
// said as words and no link. A deployer's story page is linked from no
// foot, and its own foot has no links.
func TestFootLinks(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	h.WithStory(Story{Member: "Example Recycling"})
	item := regexp.MustCompile(`<li>(?:<span aria-current="page">([^<]+)</span>|<a href="([^"]+)">([^<]+)</a>)</li>`)
	foot := func(body string) (links map[string]string, current string, ok bool) {
		nav := regexp.MustCompile(`(?s)<footer class="foot">.*?<nav class="foot-nav" aria-label="Pages"><ul>(.*?)</ul></nav>`).FindStringSubmatch(body)
		if nav == nil {
			return nil, "", false
		}
		links = map[string]string{}
		for _, m := range item.FindAllStringSubmatch(nav[1], -1) {
			if m[1] != "" {
				current = m[1]
				continue
			}
			links[m[3]] = m[2]
		}
		return links, current, true
	}
	api := `https://github.com/joshuasprow/nitrovin/blob/`
	for _, c := range []struct {
		target, current string
		status          int
	}{
		{"/", homeName, http.StatusOK},
		{"/?vin=1FTEW1EG5FF100212", homeName, http.StatusOK},
		{"/inventory", landingName, http.StatusOK},
		{"/inventory?demo=demo-yard&" + searchParam + "=tahoe", "", http.StatusOK},
		{"/inventory?demo=demo-yard&vehicle=1GNAC2AA8FR100003", "", http.StatusOK},
		{"/inventory?demo=demo-yard&row=3", "", http.StatusOK},
		{"/inventory?demo=demo-yard&reason=nope", "", http.StatusNotFound},
		{"/inventory?demo=no-such-yard", "", http.StatusNotFound},
	} {
		status, _, body := response(t, h, "GET", c.target, nil)
		if status != c.status {
			t.Errorf("GET %s: %d, want %d", c.target, status, c.status)
			continue
		}
		links, current, ok := foot(body)
		if !ok {
			t.Errorf("GET %s: its foot has no links", c.target)
			continue
		}
		if current != c.current {
			t.Errorf("GET %s: its foot says the visitor is on %q, want %q", c.target, current, c.current)
		}
		want := map[string]string{homeName: homePath, landingName: landingPath}
		delete(want, c.current)
		for label, href := range want {
			if links[label] != href {
				t.Errorf("GET %s: its foot links %q to %q, want %q", c.target, label, links[label], href)
			}
		}
		if !strings.HasPrefix(links["API"], api) || len(links) != len(want)+1 {
			t.Errorf("GET %s: its foot's links are %v; want the pages and the API's documentation", c.target, links)
		}
		if strings.Contains(body, `href="`+storyPath+`"`) {
			t.Errorf("GET %s: it links the story page", c.target)
		}
	}
	status, _, story := response(t, h, "GET", storyPath, nil)
	if _, _, ok := foot(story); status != http.StatusOK || ok || !strings.Contains(story, `<footer class="foot"><small class="version">`) {
		t.Errorf("GET %s: %d; its foot has the pages' links, or no release line", storyPath, status)
	}
}
