package tinybrowser_test

import (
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
		`new Promise(done => setTimeout(() => done({sort: sort.value, options: 1}), 3000))`: `{"sort":"new","options":1}`,
	} {
		if got, err := s.Evaluate(ctx, tab, source); err != nil || got != want {
			t.Errorf("%s: %q, %v, want %q", source, got, err, want)
		}
	}
	for source, want := range map[string]string{
		`Promise.reject(new Error("out of stock"))`: "Error: out of stock",
		`missing.value`:         "ReferenceError",
		`new Promise(() => {})`: "never settles",
	} {
		if got, err := s.Evaluate(ctx, tab, source); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q, %v, want an error with %q", source, got, err, want)
		}
	}
	// The page does not meet what Evaluate keeps in it.
	if seen, err := s.Evaluate(ctx, tab, `Object.keys(window).filter(k => k.includes("tinybrowser"))`); err != nil || seen != "[]" {
		t.Errorf("the window's own keys: %q, %v", seen, err)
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
