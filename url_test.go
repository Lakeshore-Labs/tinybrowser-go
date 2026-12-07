package tinybrowser

import (
	"bytes"
	"context"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
)

func TestRenderURLAppliesExternalScript(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!doctype html><body style="margin:0;background:#f00"><script src="/paint.js"></script></body>`))
	})
	mux.HandleFunc("/paint.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/javascript")
		w.Write([]byte(`document.body.style.background = "#00ff00";`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	data, err := RenderURL(context.Background(), server.URL, 96, 64)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	want := color.RGBA{G: 255, A: 255}
	got := color.RGBAModel.Convert(img.At(20, 20))
	if got != want {
		t.Fatalf("pixel after external script = %v, want %v", got, want)
	}
}

func TestClientUsesTransportForNavigationAndAssets(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<body style="margin:0"><script src="/paint.js"></script></body>`)
	})
	mux.HandleFunc("/paint.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript")
		io.WriteString(w, `document.body.style.background = "#0000ff"`)
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()

	client := Client{Transport: server.Client().Transport}
	data, err := client.RenderURL(t.Context(), server.URL, 96, 64)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if got := color.RGBAModel.Convert(img.At(20, 20)); got != (color.RGBA{B: 255, A: 255}) {
		t.Fatalf("pixel after loading the script over TLS = %v", got)
	}
}

func TestWaitCompletesOnlyTheRequestedTabsNetworkWork(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<title>"+r.URL.Path+"</title>")
	}))
	defer server.Close()
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	s, err := (Client{}).Open(ctx, address.Hostname())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	open := func(path string) browser.Tab {
		t.Helper()
		tab, err := browser.Unwrap(s.NewTab(ctx, server.URL, ""))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := browser.Unwrap(tab.Goto(ctx, server.URL+path)); err != nil {
			t.Fatal(err)
		}
		return tab
	}
	a, b := open("/one"), open("/two")
	for _, test := range []struct {
		tab   browser.Tab
		title string
	}{{b, "/two"}, {a, "/one"}} {
		if err := s.Wait(ctx, test.tab); err != nil {
			t.Fatal(err)
		}
		title, err := browser.Unwrap(test.tab.Title(ctx))
		if err != nil || title != test.title {
			t.Fatalf("tab title = %q, want %q, err %v", title, test.title, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 2 || paths[0] != "/two" || paths[1] != "/one" {
		t.Fatalf("request order = %v", paths)
	}
}

// With AnyHost every request reaches the transport, whatever its host, and none is refused.
func TestAnyHostSendsEveryRequestToTheTransport(t *testing.T) {
	var asked []string
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.Host)
		page := `<script src="https://cdn.test/paint.js"></script>`
		if r.URL.Host == "cdn.test" {
			page = `document.body.style.background = "#0000ff"`
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader(page)), Request: r}, nil
	})
	if _, err := (Client{Transport: transport, AnyHost: true}).RenderURL(t.Context(), "https://shop.test/", 32, 32); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(asked, "cdn.test") {
		t.Errorf("the transport was asked for %v, not cdn.test", asked)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
