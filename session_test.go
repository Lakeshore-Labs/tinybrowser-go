package tinybrowser_test

import (
	"bytes"
	"image/png"
	"strings"
	"testing"

	"github.com/Lakeshore-Labs/tinybrowser-go"
	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
)

func TestPersistentTab(t *testing.T) {
	ctx := t.Context()
	s, err := (tinybrowser.Client{}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	tab, err := browser.Unwrap(s.NewTab(ctx, "https://example.test/", `<button onclick="this.textContent='Paid'">Filter</button>`))
	if err != nil {
		t.Fatal(err)
	}
	defer tab.Drop(ctx)
	if err := s.Wait(ctx, tab); err != nil {
		t.Fatal(err)
	}
	tree, err := browser.Unwrap(tab.AxTree(ctx, nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range tree.Nodes {
		if node.Role != "button" || node.Name == nil || *node.Name != "Filter" {
			continue
		}
		box, err := browser.Unwrap(tab.NodeBox(ctx, node.Handle))
		if err != nil || box == nil {
			t.Fatalf("button box: %v, %v", box, err)
		}
		point := browser.PointerEvent{X: box.X + box.Width/2, Y: box.Y + box.Height/2}
		for _, ev := range []browser.InputEvent{browser.InputEventPointerDown(point), browser.InputEventPointerUp(point)} {
			if _, err := browser.Unwrap(tab.DispatchInput(ctx, ev)); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Wait(ctx, tab); err != nil {
			t.Fatal(err)
		}
		text, err := browser.Unwrap(tab.Text(ctx))
		if err != nil || !strings.Contains(text, "Paid") {
			t.Fatalf("after click: %q, %v", text, err)
		}
		b, err := browser.Unwrap(tab.Screenshot(ctx, browser.ScreenshotRequest{Width: 320, Height: 180, Format: browser.ScreenshotFormatPng()}))
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil || img.Bounds().Dx() != 320 {
			t.Fatalf("screenshot: %v", err)
		}
		return
	}
	t.Fatal("missing Filter button")
}

func TestWaitRejectsTabFromAnotherSession(t *testing.T) {
	ctx := t.Context()
	first, err := (tinybrowser.Client{}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close(ctx)
	second, err := (tinybrowser.Client{}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close(ctx)
	tab, err := browser.Unwrap(first.NewTab(ctx, "https://example.test/", ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Wait(ctx, tab); err == nil {
		t.Fatal("accepted a tab from another session")
	}
}

func TestRenderHTMLDoesNotWaitForFutureTimers(t *testing.T) {
	data, err := tinybrowser.RenderHTML(t.Context(), `<body style="background:#00ff00"><script>setTimeout(()=>document.body.style.background="#ff0000",400)</script></body>`, 64, 64)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	r, g, _, _ := img.At(20, 20).RGBA()
	if r != 0 || g != 65535 {
		t.Fatalf("future timer ran: red=%d green=%d", r, g)
	}
}

func TestBrowserReportsPageExceptions(t *testing.T) {
	ctx := t.Context()
	s, err := (tinybrowser.Client{}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	tab, err := browser.Unwrap(s.NewTab(ctx, "https://example.test/", `<script>throw new Error("preview failed")</script>`))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(ctx, tab); err != nil {
		t.Fatal(err)
	}
	events, err := browser.Unwrap(tab.Events(ctx))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if ex, ok := e.Event.ExceptionThrown(); ok && strings.Contains(ex.Text, "preview failed") {
			return
		}
	}
	t.Fatalf("missing page exception among %d events", len(events))
}

func TestContextsIsolateStoredCookies(t *testing.T) {
	ctx := t.Context()
	s, err := (tinybrowser.Client{}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	first, err := browser.Unwrap(s.NewContext(ctx, nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	second, err := browser.Unwrap(s.NewContext(ctx, nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	ok, err := browser.Unwrap(first.SetCookie(ctx, "https://example.test/", "user=first; Path=/"))
	if err != nil || !ok {
		t.Fatalf("set cookie: %v, %v", ok, err)
	}
	state, err := first.ExportStorageState(ctx)
	if err != nil || len(state.Cookies) != 1 || state.Cookies[0].Value != "first" {
		t.Fatalf("first context: %+v, %v", state, err)
	}
	cookies, err := second.Cookies(ctx)
	if err != nil || len(cookies) != 0 {
		t.Fatalf("other context: %+v, %v", cookies, err)
	}
}
