package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

// GET / is the VIN decoder (decoder.go, ADR 0034): a box for a VIN, the
// vehicle it names, and the same vehicle in every vocabulary loaded. GET
// /inventory is the landing (landing.go, ADR 0031), which was `/` until
// the decoder took it.
//
// An old URL keeps working:
//
//   - `/` with a key of the landing's (/?demo=…, /?file=…, /?f.vin=…) is
//     a link to the landing from when it was `/`: it moves to /inventory
//     for good (301), its query as it was.
//   - /?from.vin=… (ADR 0027's plate) and the older /ui/decode?vin=… named
//     a VIN to decode: they move to the decoder on that VIN (301).
//   - /?from.fitment.number=… (the plate's part-number mode) named a part:
//     it moves to the landing, the number, and the VIN beside it, in the
//     yard's lane (301), as before.
//   - /ui/translate and /vocab, older still, translated a vocabulary's
//     entry, which the landing's lanes do: with no VIN they move to the
//     landing.
//   - Any other key is dropped, by a 302 to the same page without it.
//
// The pages before the landing, /ui/inventory and the Vocabularies
// dialog's /ui/vocabularies and /ui/files, move to the landing, or answer
// 410 Gone with a link to it (gone.go).

const (
	// homePath is the decoder's address, and landingPath the landing's.
	homePath    = "/"
	landingPath = "/inventory"
	// landingName is the landing's name where a page needs one.
	landingName = "An inventory, partner by partner"
	// homeName is the decoder's name where a page needs one.
	homeName = "VIN decoder"
)

const (
	repoURL = "https://github.com/joshuasprow/nitrovin"
	// elementMake, elementModel and elementBodyClass are vPIC's element
	// ids a vehicle card reads of a VIN's decode, and elementModelYear
	// the one a part's vehicle reads besides them.
	elementBodyClass = 5
	elementMake      = 26
	elementModel     = 28
	elementModelYear = 29
)

// vinParam is the decoder's one query key.
const vinParam = "vin"

// errNoDecoder is the decoder asked of the browser's pages, which hold
// none: a VIN's decode is the server's (ADR 0013), and worker.js leaves
// `/` to the network.
var errNoDecoder = &pageError{Status: http.StatusNotFound, Message: "The VIN decoder is the server's page: this browser's files hold no decoder."}

// home is GET /: the decoder, or an old link moved to where its page
// went.
func (h *Handler) home(r *http.Request) (view, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return view{}, &pageError{Status: http.StatusBadRequest, Message: "The query string is malformed: " + err.Error() + "."}
	}
	if isOldLink(q) {
		return view{location: oldLink(q, homePath), status: http.StatusMovedPermanently}, nil
	}
	known := true
	for k := range q {
		if landingKey(k) {
			// A link to the landing from when it was `/`: the same query
			// on its own address.
			return view{location: landingPath + "?" + r.URL.RawQuery, status: http.StatusMovedPermanently}, nil
		}
		known = known && k == vinParam
	}
	if !known {
		// A key the decoder does not read, a tracker's or a newer
		// release's: the same page without it, for now only (302), since
		// a key added later must not stay redirected in a browser.
		location := homePath
		if q.Has(vinParam) {
			location += "?" + url.Values{vinParam: {q.Get(vinParam)}}.Encode()
		}
		return view{location: location, status: http.StatusFound}, nil
	}
	return h.decoder(r, q)
}

// landingHome is GET /inventory: the landing.
func (h *Handler) landingHome(r *http.Request) (view, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return view{}, &pageError{Status: http.StatusBadRequest, Message: "The query string is malformed: " + err.Error() + "."}
	}
	if !isLanding(q) {
		// A key the landing does not read: the same landing without it,
		// for now only (302), as home drops one.
		for k := range q {
			if !landingKey(k) {
				delete(q, k)
			}
		}
		location := landingPath
		if len(q) > 0 {
			location += "?" + q.Encode()
		}
		return view{location: location, status: http.StatusFound}, nil
	}
	return h.landing(r, q)
}

// isOldLink is whether q is a link to the plate that is gone: it names a
// VIN or a question as the plate did (from.…).
func isOldLink(q url.Values) bool {
	for k := range q {
		if strings.HasPrefix(k, "from.") {
			return true
		}
	}
	return false
}

// oldLink is where a link to a page that is gone moves, from the query q
// it carried to path. One that named a part number (part-number mode's)
// meant a part: the landing, the number as an interchange number in the
// yard's lane and the VIN beside it, its fragment the field it came for,
// which the page rings. One that named a VIN alone (the plate's from.vin,
// the old form's vin) meant a decode: the decoder on that VIN. One that
// named neither goes to the decoder, or, from a page that translated an
// entry (/ui/translate, /vocab), to the landing, whose lanes do.
func oldLink(q url.Values, path string) string {
	vin := strings.TrimSpace(q.Get("from.vin"))
	if vin == "" {
		vin = strings.TrimSpace(q.Get(vinParam))
	}
	if len(vin) > maxLaneValue {
		vin = ""
	}
	number := strings.TrimSpace(q.Get("from.fitment.number"))
	switch {
	case number != "" && len(number) <= maxLaneValue:
		to := url.Values{fieldPrefix + "interchange": {number}}
		field := "interchange"
		if vin != "" {
			to.Set(fieldPrefix+"vin", vin)
			field = "vin"
		}
		return landingPath + "?" + to.Encode() + "#lane0-" + field
	case vin != "":
		return homePath + "?" + url.Values{vinParam: {vin}}.Encode()
	case path == homePath || path == decodeMovedPath:
		return homePath
	}
	return landingPath
}

// moved answers an old page whose links move for good (oldLink).
func (h *Handler) moved(r *http.Request) (view, error) {
	return view{location: oldLink(r.URL.Query(), r.URL.Path), status: http.StatusMovedPermanently}, nil
}

// releaseTag matches a release's version, which is its tag; pseudoVersion
// matches the Go pseudo-version of any other commit.
var (
	releaseTag    = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)
	pseudoVersion = regexp.MustCompile(`\d{14}-[0-9a-f]{12}$`)
)

// releaseTagOf is version when it is a release's tag, "" for any other
// build: a Go pseudo-version or (devel).
func releaseTagOf(version string) string {
	if releaseTag.MatchString(version) && !pseudoVersion.MatchString(version) {
		return version
	}
	return ""
}

// requestOrigin is the scheme and host r was sent to, as the client named
// them: https behind a proxy that says so, and in the browser's worker,
// whose requests carry their whole URL, that URL's.
func requestOrigin(r *http.Request) string {
	if r.Host == "" {
		return ""
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" || r.URL.Scheme == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// shellQuote is s as one word of a POSIX shell (zsh included): itself when
// it holds only characters no shell treats specially, else single-quoted.
func shellQuote(s string) string {
	plain := s != ""
	for _, c := range s {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.ContainsRune("-_./:,+@%", c)) {
			plain = false
			break
		}
	}
	if plain {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// attribute is element id's single value in dec, "" when it has none.
func attribute(dec contract.Decode, elements contract.Elements, id int32) string {
	e, ok := elements.Find(id)
	if !ok {
		return ""
	}
	switch attrs := dec.Attributes.(type) {
	case contract.VpicAttributes:
		return attrs[e.Code]
	case contract.NitrovinAttributes:
		return attrs[e.Variable].Value
	}
	return ""
}

// indentText is raw, JSON, indented by two spaces and escaped as
// html/template escapes an element's text.
func indentText(raw []byte) (template.HTML, error) {
	var indented bytes.Buffer
	if err := json.Indent(&indented, raw, "", "  "); err != nil {
		return "", err
	}
	return template.HTML(template.HTMLEscapeString(indented.String())), nil
}

// refusal is err as the page says it: its status and its words; or, when
// err is a fault in nitrovin, fault, which is the error page, logged.
func refusal(err error) (status int, words string, fault error) {
	if e, ok := errors.AsType[*pageError](err); ok {
		return e.Status, e.Message, nil
	}
	p := contract.AsProblem(err)
	if p.Type == contract.Internal {
		return 0, "", err
	}
	return p.Status, p.Detail, nil
}
