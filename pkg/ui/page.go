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

// GET / is nitrovin's one page for browsers: the landing (landing.go,
// ADR 0031). A query naming from.… or vin is a link to a page that is
// gone (#456): the VIN decoder's plate (/?from.vin=…), its part-number
// mode (/?from.fitment.number=…) and the older forms before them. Such a
// link moves to the landing for good (301), with the VIN it named in the
// yard lane, where a VIN is decoded now, and nothing else of its query.
// Any other key the landing does not read is dropped, by a 302 to the
// same landing without it. The
// pages before the landing, /ui/inventory, the Vocabularies dialog's
// /ui/vocabularies and /ui/files, and the older /ui/decode, /ui/translate
// and /vocab, move to it the same way, or answer 410 Gone with a link to
// it (gone.go).

const homePath = "/"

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

// home is GET /: the landing, or a link to a page that is gone moved to
// it.
func (h *Handler) home(r *http.Request) (view, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return view{}, &pageError{Status: http.StatusBadRequest, Message: "The query string is malformed: " + err.Error() + "."}
	}
	if isOldLink(q) {
		return view{location: oldLink(q), status: http.StatusMovedPermanently}, nil
	}
	if !isLanding(q) {
		// A key the landing does not read, a tracker's or a newer
		// release's: the same landing without it, for now only (302),
		// since a key added later must not stay redirected in a browser.
		for k := range q {
			if !landingKey(k) {
				delete(q, k)
			}
		}
		location := homePath
		if len(q) > 0 {
			location += "?" + q.Encode()
		}
		return view{location: location, status: http.StatusFound}, nil
	}
	return h.landing(r, q)
}

// isOldLink is whether q is a link to the plate that is gone: it names a
// VIN or a question as the plate (from.…) or the older form (vin) did.
func isOldLink(q url.Values) bool {
	for k := range q {
		if k == "vin" || strings.HasPrefix(k, "from.") {
			return true
		}
	}
	return false
}

// oldLink is where a link to a page that is gone moves: the landing,
// with the VIN it named, as the plate's from.vin or the old form's vin,
// and part-number mode's number, in the yard lane, its fragment the
// field it came for (the VIN's, else the number's), which the page rings.
func oldLink(q url.Values) string {
	vin := strings.TrimSpace(q.Get("from.vin"))
	if vin == "" {
		vin = strings.TrimSpace(q.Get("vin"))
	}
	// Part-number mode's number is an interchange number in the yard lane.
	number := strings.TrimSpace(q.Get("from.fitment.number"))
	to := url.Values{}
	if vin != "" && len(vin) <= maxLaneValue {
		to.Set(fieldPrefix+"vin", vin)
	}
	if number != "" && len(number) <= maxLaneValue {
		to.Set(fieldPrefix+"interchange", number)
	}
	if len(to) == 0 {
		return homePath
	}
	field := "interchange"
	if to.Has(fieldPrefix + "vin") {
		field = "vin"
	}
	return homePath + "?" + to.Encode() + "#lane0-" + field
}

// moved answers an old page whose links move to the landing for good
// (oldLink).
func (h *Handler) moved(r *http.Request) (view, error) {
	return view{location: oldLink(r.URL.Query()), status: http.StatusMovedPermanently}, nil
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
