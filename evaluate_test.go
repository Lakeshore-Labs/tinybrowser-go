package tinybrowser_test

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Lakeshore-Labs/tinybrowser-go"
	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
)

func TestEvaluateReturnsAValueOrAPromisesOnceItSettles(t *testing.T) {
	ctx := t.Context()
	s, err := (tinybrowser.Client{}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	tab, err := browser.Unwrap(s.NewTab(ctx, "https://example.test/", `<title>Orders</title><select id=sort><option value=new>Newest</option></select>`))
	if err != nil {
		t.Fatal(err)
	}
	for source, want := range map[string]string{
		`document.title`: "Orders",
		`[1, "two"]`:     `[1,"two"]`,
		`undefined`:      "undefined",
		`new Promise(done => setTimeout(() => done({sort: sort.value}), 3000))`: `{"sort":"new"}`,
	} {
		if got, err := s.Evaluate(ctx, tab, source); err != nil || got != want {
			t.Errorf("%s: %q, %v, want %q", source, got, err, want)
		}
	}
	for source, want := range map[string]string{
		`Promise.reject(new Error("out of stock"))`: "out of stock",
		`missing.value`: "missing is not defined",
	} {
		if got, err := s.Evaluate(ctx, tab, source); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q, %v, want an error with %q", source, got, err, want)
		}
	}
}

// policy answers every request with a page whose Content Security Policy forbids eval.
type policy struct{}

func (policy) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: 200, Request: r, Body: io.NopCloser(strings.NewReader(`<title>Strict</title>`)),
		Header: http.Header{"Content-Type": {"text/html"}, "Content-Security-Policy": {"script-src 'self'"}},
	}, nil
}

func TestEvaluateRunsUnderAPagesContentSecurityPolicy(t *testing.T) {
	ctx := t.Context()
	s, err := (tinybrowser.Client{Transport: policy{}}).Open(ctx, "strict.test")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	tab, err := browser.Unwrap(s.NewTab(ctx, "about:blank", ""))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := browser.Unwrap(tab.Goto(ctx, "http://strict.test/")); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(ctx, tab); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Evaluate(ctx, tab, `Promise.resolve(document.title)`); err != nil || got != "Strict" {
		t.Errorf("evaluate: %q, %v", got, err)
	}
}
func TestRefusedNamesTheHostsAPageAskedForAndMayNotReach(t *testing.T) {
	ctx := t.Context()
	s, err := (tinybrowser.Client{}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	tab, err := browser.Unwrap(s.NewTab(ctx, "https://example.test/", `<img src="https://images.test/a.png"><img src="https://images.test/b.png"><script src="https://cdn.test/app.js"></script>`))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(ctx, tab); err != nil {
		t.Fatal(err)
	}
	refused := s.Refused()
	slices.Sort(refused)
	if !slices.Equal(refused, []string{"cdn.test", "images.test"}) {
		t.Errorf("refused: %q", refused)
	}
	if again := s.Refused(); len(again) != 0 {
		t.Errorf("refused, asked again: %q", again)
	}
}
