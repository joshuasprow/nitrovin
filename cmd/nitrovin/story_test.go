package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/joshuasprow/nitrovin/pkg/ui"
)

// exampleStory is a deployer's story file, in invented names.
const exampleStory = `{"member":"Example Recycling","people":"the parts desk","contact":"partners@example.org","host":"Example Hosting","inventory":"demo=demo-yard","partner":"demo-aces-shaped","lists_through_network":true,"no_licence":true,"first":"Build the ordering side with you.","otherwise":"We keep our own, and license the ids."}`

// TestServeStory (ADR 0033): serve has a story page only when --story or
// NITROVIN_STORY names a story file, the flag first; a file that is
// missing or is no story is a usage error, exit 2, before anything is
// served.
func TestServeStory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stops the server with SIGINT")
	}
	fixtureData(t)
	dir := t.TempDir()
	good, other, bad := filepath.Join(dir, "story.json"), filepath.Join(dir, "other.json"), filepath.Join(dir, "bad.json")
	for path, body := range map[string]string{
		good:  exampleStory,
		other: `{"member":"Another Recycler"}`,
		bad:   `{"member":"Example Recycling","contcat":"partners@example.org"}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"a file that is no story", []string{"--story", bad}, `unknown field "contcat"`},
		{"a file that is missing", []string{"--story", filepath.Join(dir, "none.json")}, "--story: open "},
	} {
		got := cli(t, nil, "", append([]string{"serve", "--addr", "127.0.0.1:0"}, c.args...)...)
		if got.exit != 2 || got.stdout != "" || !strings.Contains(got.stderr, c.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %.300q; want 2, nothing and %q", c.name, got.exit, got.stdout, got.stderr, c.want)
		}
	}

	story := func(s *serving) (int, string) {
		t.Helper()
		// As curl asks, with no Accept: the page is a route, not a guess.
		resp, err := http.Get("http://127.0.0.1:" + s.port + "/ui/story")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	for _, c := range []struct {
		name   string
		env    []string
		args   []string
		status int
		member string
	}{
		{"neither", []string{"NITROVIN_STORY="}, nil, http.StatusNotFound, ""},
		{"the flag", []string{"NITROVIN_STORY="}, []string{"--story", good}, http.StatusOK, "Example Recycling"},
		{"the variable", []string{"NITROVIN_STORY=" + good}, nil, http.StatusOK, "Example Recycling"},
		{"the flag over the variable", []string{"NITROVIN_STORY=" + good}, []string{"--story", other}, http.StatusOK, "Another Recycler"},
	} {
		s := startServe(t, append([]string{"NITROVIN_SEED=", "NITROVIN_VOCAB="}, c.env...), append([]string{"--addr", "127.0.0.1:0", "--seed"}, c.args...)...)
		status, body := story(s)
		if status != c.status || (c.member != "" && !strings.Contains(body, "software that "+c.member+", a member of your network")) {
			t.Errorf("%s: GET /ui/story %d, %.200q; want %d naming %q", c.name, status, body, c.status, c.member)
		}
		s.stop(t)
	}
}

// TestStoryPage (ADR 0033) runs the story page in Chrome against a
// server that loaded the seed, without JavaScript, which the page has no
// use for, axe auditing it at 1280, 390 and 320 px in both colour
// schemes. At no width does the page scroll sideways. CI (CI set) needs
// the browser.
func TestStoryPage(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the story page in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the story page in a browser")
	}
	fixtureData(t)
	s, err := ui.ParseStory([]byte(exampleStory))
	if err != nil {
		t.Fatal(err)
	}
	h := seededServer(t, nil)
	h.(*api).ui.WithStory(s)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	tb := newTab(t, path, srv.URL, false)
	for _, w := range [][2]int64{{1280, 900}, {390, 844}, {320, 640}} {
		tb.window(w[0], w[1])
		tb.do(chromedp.Navigate(srv.URL + "/ui/story"))
		tb.wait("main.story .st-ask")
		width := strconv.FormatInt(w[0], 10) + " px"
		tb.audit("the story page, " + width)
		if over := eval[int](tb, `document.documentElement.scrollWidth - document.documentElement.clientWidth`); over > 0 {
			t.Errorf("the story page, %s: scrolls sideways by %d px", width, over)
		}
	}
	if got := tb.html(".st-count"); !strings.Contains(got, "would pass today") {
		t.Errorf("the story's count: %s", got)
	}
	if got := tb.html(".st-do"); !strings.Contains(got, `href="mailto:partners@example.org"`) {
		t.Errorf("the story's contact: %s", got)
	}
}
