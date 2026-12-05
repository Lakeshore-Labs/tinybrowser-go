//go:build dashboard

package dashboard_test

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"testing"

	"github.com/Lakeshore-Labs/tinybrowser-go"
	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
)

// The fixture starts with an empty root. React must run both to build the
// table and to update it after the filter changes.
func TestPaidOrderPreview(t *testing.T) {
	ctx := t.Context()
	html, err := os.ReadFile("dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	s, err := (tinybrowser.Client{}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	tab, err := browser.Unwrap(s.NewTab(ctx, "https://dashboard.test/", ""))
	if err != nil {
		t.Fatal(err)
	}
	const width, height = 1440, 1080
	if _, err := browser.Unwrap(tab.SetViewport(ctx, width, height)); err != nil {
		t.Fatal(err)
	}
	if _, err := browser.Unwrap(tab.Mount(ctx, "https://dashboard.test/", string(html))); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(ctx, tab); err != nil {
		t.Fatal(err)
	}

	statuses := `Array.from(document.querySelectorAll('tbody tr'), row => row.lastElementChild.textContent).join(',')`
	checkRows := func(want string) {
		t.Helper()
		got, err := browser.Unwrap(tab.EvalBounded(ctx, statuses, 1000))
		if err != nil || got != want {
			t.Fatalf("visible order statuses = %q, want %q, error %v", got, want, err)
		}
	}
	checkRows("Paid,Paid,Pending,Paid,Refunded")
	capture := func() []byte {
		t.Helper()
		data, err := browser.Unwrap(tab.Screenshot(ctx, browser.ScreenshotRequest{Width: width, Height: height, Format: browser.ScreenshotFormatPng()}))
		if err != nil {
			t.Fatal(err)
		}
		im, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if im.Bounds() != image.Rect(0, 0, width, height) {
			t.Fatalf("screenshot bounds = %v", im.Bounds())
		}
		return data
	}
	before := capture()
	_, err = browser.Unwrap(tab.EvalBounded(ctx, `const filter = document.querySelector('.orders-header select'); filter.value = 'Paid'; filter.dispatchEvent(new Event('change', {bubbles:true}));`, 1000))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(ctx, tab); err != nil {
		t.Fatal(err)
	}
	checkRows("Paid,Paid,Paid")
	if bytes.Equal(capture(), before) {
		t.Fatal("screenshot did not change after filtering")
	}
}
