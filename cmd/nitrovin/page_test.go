package main

import (
	"context"
	"html"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/ui"
)

// The page's helpers shared by the browser tests.

// versioned is the embedded decoder reporting another decoder version, as
// a release build would.
type versioned struct {
	loaded
	version string
}

func (v versioned) Info() contract.Info {
	info := v.loaded.Info()
	info.DecoderVersion = v.version
	return info
}

func (v versioned) LoadInfo() contract.Info {
	info := v.loaded.LoadInfo()
	info.DecoderVersion = v.version
	return info
}

func (v versioned) Release() string { return ui.Release(v.LoadInfo()) }

var tag = regexp.MustCompile(`<[^>]*>`)

// text is markup's text: tags dropped, references decoded.
func text(markup string) string { return html.UnescapeString(tag.ReplaceAllString(markup, "")) }

// window sets the page's window to width by height CSS pixels.
func (tb *tab) window(width, height int64) {
	tb.t.Helper()
	tb.call(func(ctx context.Context) error {
		_, err := chromedp.Call(ctx, emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: width, Height: height, DeviceScaleFactor: 1})
		return err
	})
}

// costlyInfo is loaded whose Info, which measures model-qualifier drift on
// its first call (ADR 0015), must not be reached.
type costlyInfo struct{ loaded }

func (costlyInfo) Info() contract.Info { panic("Info read: model-qualifier drift measured") }

// TestPagesReadLoadInfo: requests that show no drift (the Service Worker,
// assets, an unknown page) read the info load measured, never Info, so no
// page but the browser's files' list builds the model values index.
func TestPagesReadLoadInfo(t *testing.T) {
	d, err := nitrovin.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(d)
	if err != nil {
		t.Fatal(err)
	}
	a, err := newAPI(costlyInfo{loaded{d, tr}}, log.New(io.Discard, "", 0), io.Discard, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	for _, path := range []string{"/", "/inventory", "/sw.js", "/ui/no-such-page"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusInternalServerError {
			t.Errorf("%s: 500, Info was read", path)
		}
	}
}
