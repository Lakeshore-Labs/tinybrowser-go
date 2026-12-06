//go:build spike

package tinybrowser_test

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Lakeshore-Labs/tinybrowser-go"
	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
	"github.com/chromedp/cdproto"
	"github.com/chromedp/chromedp"
	"github.com/go-json-experiment/json"
)

// wire is a chromedp transport over a session's DevTools connection. It answers itself the commands in absent,
// which chromedp sends and the engine does not know, as a command with nothing to say is answered.
type wire struct {
	d      *tinybrowser.DevTools
	absent map[string]bool
	own    chan string
	stubs  map[string]int
}

func (w wire) Read(ctx context.Context, m *cdproto.Message) error {
	var text string
	select {
	case text = <-w.own:
	default:
		got := make(chan error, 1)
		rctx, cancel := context.WithCancel(ctx)
		go func() {
			var err error
			text, err = w.d.Receive(rctx)
			got <- err
		}()
		select {
		case own := <-w.own:
			cancel()
			if err := <-got; err == nil {
				// The browser's message came too: it is read next.
				go func(late string) { w.own <- late }(text)
			}
			text = own
		case err := <-got:
			cancel()
			if err != nil {
				return err
			}
		}
	}
	if testing.Verbose() {
		fmt.Printf("  <- %.260s\n", text)
	}
	*m = cdproto.Message{}
	if err := json.Unmarshal([]byte(text), m); err != nil {
		fmt.Printf("  !! cannot decode: %v\n", err)
		return err
	}
	// Chrome says a navigated frame's document is new; chromedp reads the document only when told.
	if os.Getenv("DOCUMENT_UPDATED") != "" && m.Method == "Page.loadEventFired" {
		w.own <- fmt.Sprintf(`{"method":"DOM.documentUpdated","params":{},"sessionId":%q}`, m.SessionID)
	}
	return nil
}

func (w wire) Write(ctx context.Context, m *cdproto.Message) error {
	text, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if testing.Verbose() {
		fmt.Printf("  -> %.260s\n", text)
	}
	if w.absent[string(m.Method)] {
		w.stubs[string(m.Method)]++
		w.own <- fmt.Sprintf(`{"id":%d,"sessionId":%q,"result":{}}`, m.ID, m.SessionID)
		return nil
	}
	return w.d.Send(ctx, string(text))
}

func (w wire) Close() error { return w.d.Close() }

// embedded allocates the one browser there is: the session's.
type embedded struct{ tr chromedp.Transport }

func (e embedded) Allocate(ctx context.Context, opts ...chromedp.BrowserOption) (*chromedp.Browser, error) {
	return chromedp.NewBrowserTransport(ctx, e.tr, opts...)
}
func (embedded) Wait() {}

type shopSite struct{}

func (shopSite) RoundTrip(r *http.Request) (*http.Response, error) {
	page := `<title>Orders</title><h1>Orders</h1>
<form onsubmit="event.preventDefault(); shown.textContent = 'Showing ' + q.value + ' by ' + sort.value">
<label>Search <input id=q value="everything"></label>
<select id=sort><option value=new>Newest</option><option value=old>Oldest</option></select>
<button id=apply>Apply</button></form><p id=shown>Showing all</p><a id=about href="/about">About</a>
<script>setTimeout(() => { const p = document.createElement("p"); p.id = "late"; p.textContent = "Twelve left"; document.body.append(p) }, 3000)</script>`
	if r.URL.Path == "/about" {
		page = `<title>About</title><h1 id=h>About the shop</h1>`
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader(page)), Request: r}, nil
}

func TestChromedpDrivesTheEmbeddedEngine(t *testing.T) {
	s, err := (tinybrowser.Client{Transport: shopSite{}}).Open(t.Context(), "shop.test")
	if err != nil {
		t.Fatal(err)
	}
	// A browser a client connects to has a tab already.
	if _, err := browser.Unwrap(s.NewTab(t.Context(), "about:blank", "")); err != nil {
		t.Fatal(err)
	}
	d, err := s.DevTools(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	logf := func(string, ...any) {}
	if testing.Verbose() {
		logf = func(f string, a ...any) { fmt.Printf("  CDP "+f[:min(len(f), 400)]+"\n", a...) }
	}
	ctx, cancel := chromedp.NewContext(t.Context(), chromedp.WithDebugf(logf))
	defer cancel()
	w := wire{d: d, own: make(chan string, 64), stubs: map[string]int{}, absent: map[string]bool{}}
	for _, method := range strings.Fields(os.Getenv("ABSENT")) {
		w.absent[method] = true
	}
	defer func() { fmt.Printf("RESULT answered for the engine: %v\n", w.stubs) }()
	chromedp.FromContext(ctx).Allocator = embedded{w}
	ctx, stop := context.WithTimeout(ctx, 25*time.Second)
	defer stop()

	report := func(name string, began time.Time, err error) bool {
		fmt.Printf("RESULT %-24s %v (%.1fs)\n", name, map[bool]string{true: "ok", false: fmt.Sprint(err)}[err == nil], time.Since(began).Seconds())
		return err == nil
	}
	do := func(name string, steps ...chromedp.Action[chromedp.Void]) bool {
		began := time.Now()
		return report(name, began, chromedp.Do(ctx, steps...))
	}
	text := func(name string, a chromedp.Action[string]) string {
		began := time.Now()
		v, err := chromedp.Run(ctx, a)
		report(name, began, err)
		return v
	}
	if !do("navigate", chromedp.Navigate("http://shop.test/")) {
		return
	}
	title := text("title", chromedp.Title())
	do("wait visible #q", chromedp.WaitVisible(chromedp.CSS("#q")))
	do("set value (fill)", chromedp.SetValue(chromedp.CSS("#q"), "paid"))
	do("send keys", chromedp.SendKeys(chromedp.CSS("#q"), " orders"))
	do("select option", chromedp.SetValue(chromedp.CSS("#sort"), "old"))
	do("click button", chromedp.Click(chromedp.CSS("#apply")))
	shown := text("read text", chromedp.Text(chromedp.CSS("#shown")))
	do("sleep 4s", chromedp.Sleep(4*time.Second))
	late := text("late via evaluate", chromedp.Evaluate[string](`String(document.getElementById("late") && document.getElementById("late").textContent)`))
	if os.Getenv("WAIT_LATE") != "" {
		do("wait visible #late", chromedp.WaitVisible(chromedp.CSS("#late")))
	}
	promised := text("evaluate a promise", chromedp.Evaluate[string](`new Promise(r => setTimeout(() => r(document.title + "!"), 300))`, chromedp.EvalAwaitPromise))
	began := time.Now()
	shot, err := chromedp.Run(ctx, chromedp.CaptureScreenshot())
	report("screenshot", began, err)
	do("click link", chromedp.Click(chromedp.CSS("#about")), chromedp.WaitVisible(chromedp.CSS("#h")))
	heading := text("heading after link", chromedp.Text(chromedp.CSS("#h")))
	address := text("location", chromedp.Location())
	size, _ := png.DecodeConfig(bytes.NewReader(shot))
	fmt.Printf("RESULT values: title=%q shown=%q late=%q promised=%q heading=%q address=%q screenshot=%dx%d\n", title, shown, late, promised, heading, address, size.Width, size.Height)
}
