package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lakeshore-Labs/tinybrowser-go"
	"github.com/Lakeshore-Labs/tinybrowser-go/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const orders = `<title>Orders</title><h1>Orders</h1>
<form onsubmit="event.preventDefault(); document.querySelector('#shown').textContent = 'Showing ' + q.value + ' by ' + sort.value">
<label>Search <input id=q value="everything"></label>
<select id=sort aria-label="Sort"><option value=new>Newest</option><option value=old>Oldest</option></select>
<input type=checkbox aria-label="Paid only">
<button>Apply</button></form>
<p id=shown>Showing all</p><a href="/about">About the shop</a>`

// site answers a tab's requests in the test's process, and counts the documents it served.
type site struct{ documents atomic.Int32 }

func (s *site) RoundTrip(r *http.Request) (*http.Response, error) {
	page := orders
	switch r.URL.Path {
	case "/about":
		page = `<title>About</title><h1>About the shop</h1>`
	case "/broken":
		page = `<title>Broken</title><h1>Broken</h1><script>console.error("no stock", 3, {left: 0}, null); throw new Error("boom")</script>`
	case "/late":
		page = `<title>Late</title><h1>Stock</h1><p id=stock>Counting</p><script>setTimeout(() => { stock.textContent = "Twelve left" }, 4000)</script>`
	case "/keys":
		page = `<title>Keys</title><input aria-label="Note" id=note><button>Save</button><p id=seen></p><script>note.addEventListener("keydown", e => { seen.textContent += e.key + " " })</script>`
	case "/long":
		page = `<title>Long</title><form aria-label="Checkout"><button type=button onclick="this.textContent='Paid'">Pay</button></form><ul>` + strings.Repeat(`<li><a href="/about">A book</a></li>`, 1500) + `</ul>` + `<footer><button id=leave onclick="this.textContent='Left'">Leave</button></footer>`
	case "/cdn":
		page = `<title>Styled</title><h1>Styled</h1><script src="https://cdn.test/app.js"></script>`
	case "/working":
		page = `<title>Working</title><h1>Working</h1><script>for (let i = 0; i < 3e7; i++);</script>`
	case "/spin":
		page = `<title>Spin</title><h1>Spin</h1><script>const spin = () => setTimeout(spin, 0); spin()</script>`
	case "/down":
		return nil, errors.New("connection refused")
	}
	s.documents.Add(1)
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader(page)), Request: r}, nil
}

// connect is an agent's session with a browser that reaches shop.test alone, served by the site returned.
func connect(t *testing.T) (*mcp.ClientSession, *mcpserver.Browser, *site) {
	t.Helper()
	ctx := t.Context()
	served := &site{}
	b := mcpserver.New(tinybrowser.Client{Transport: served}, "shop.test")
	t.Cleanup(func() { _ = b.Close(ctx) })
	clientT, serverT := mcp.NewInMemoryTransports()
	if _, err := b.Server().Connect(ctx, serverT, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "agent"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, b, served
}

// call is a tool's result; text is its text, also when it is an error.
func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (text string, res *mcp.CallToolResult) {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	for _, c := range res.Content {
		if c, ok := c.(*mcp.TextContent); ok {
			text += c.Text
		}
	}
	return text, res
}

// ref is the ref of the snapshot's line that holds element, such as `button "Apply"`.
func ref(t *testing.T, snapshot, element string) string {
	t.Helper()
	for line := range strings.SplitSeq(snapshot, "\n") {
		if _, after, ok := strings.Cut(line, "[ref="); ok && strings.Contains(line, element) {
			return after[:strings.Index(after, "]")]
		}
	}
	t.Fatalf("no %s in the snapshot:\n%s", element, snapshot)
	return ""
}

func TestNavigateReturnsThePageAsASnapshot(t *testing.T) {
	cs, _, _ := connect(t)
	page, _ := call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/"})
	for _, want := range []string{"Page: Orders", "Address: http://shop.test/", `- heading "Orders" [level=1]`, `- textbox "Search" [ref=`, ": everything", `- button "Apply"`, `- link "About the shop"`, "- text: Showing all"} {
		if !strings.Contains(page, want) {
			t.Errorf("the snapshot lacks %q:\n%s", want, page)
		}
	}
}

// A navigation that fails leaves the page before it in place, which is not the page asked for.
func TestNavigateReportsAPageThatDidNotLoad(t *testing.T) {
	cs, _, _ := connect(t)
	call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/"})
	if page, res := call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/down"}); !res.IsError {
		t.Fatalf("a page that did not load read as:\n%s", page)
	}
	if page, res := call(t, cs, "browser_snapshot", nil); res.IsError || !strings.Contains(page, "Page: Orders") {
		t.Fatalf("the page before it: %s", page)
	}
}

func TestAFormIsFilledAcrossCallsInOneDocument(t *testing.T) {
	cs, _, served := connect(t)
	page, _ := call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/"})
	page, _ = call(t, cs, "browser_select_option", map[string]any{"target": ref(t, page, `combobox "Sort"`), "values": []string{"Oldest"}})
	page, _ = call(t, cs, "browser_click", map[string]any{"target": ref(t, page, `checkbox "Paid only"`)})
	if box := page[strings.Index(page, `checkbox "Paid only"`):]; !strings.Contains(box[:strings.Index(box, "\n")], "[checked=true]") {
		t.Errorf("the click did not check the box:\n%s", page)
	}
	page, _ = call(t, cs, "browser_type", map[string]any{"target": ref(t, page, `textbox "Search"`), "text": "paid", "submit": true})
	if !strings.Contains(page, "Showing paid by old") {
		t.Errorf("the form was not submitted with what was typed and chosen:\n%s", page)
	}
	if n := served.documents.Load(); n != 1 {
		t.Errorf("%d documents were loaded, want the one", n)
	}
}

func TestAClickedLinkOpensItsPage(t *testing.T) {
	cs, _, _ := connect(t)
	page, _ := call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/"})
	page, _ = call(t, cs, "browser_click", map[string]any{"target": ref(t, page, `link "About the shop"`)})
	if !strings.Contains(page, "Address: http://shop.test/about") {
		t.Errorf("the link was not followed:\n%s", page)
	}
}

func TestARefOfALeftPageIsRefused(t *testing.T) {
	cs, _, _ := connect(t)
	page, _ := call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/"})
	apply := ref(t, page, `button "Apply"`)
	call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/about"})
	said, res := call(t, cs, "browser_click", map[string]any{"target": apply})
	if !res.IsError || !strings.Contains(said, "take a new browser_snapshot") {
		t.Errorf("a click on a left page's button: %q, error %v", said, res.IsError)
	}
}

func TestAPagesErrorsAreToldAfterTheSnapshot(t *testing.T) {
	cs, _, _ := connect(t)
	page, _ := call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/broken"})
	if !strings.HasPrefix(page, "Page: Broken\n") {
		t.Errorf("the result does not begin with the page:\n%s", page)
	}
	_, after, _ := strings.Cut(page, `heading "Broken"`)
	for _, want := range []string{"Console error: no stock 3 Object null", "Page error: Uncaught Error: boom"} {
		if !strings.Contains(after, want) {
			t.Errorf("the result lacks %q after the snapshot:\n%s", want, page)
		}
	}
}

func TestWaitForReturnsWhenLateContentIsShown(t *testing.T) {
	cs, _, _ := connect(t)
	if page, _ := call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/late"}); strings.Contains(page, "Twelve left") {
		t.Fatalf("the page showed its late content at once:\n%s", page)
	}
	if page, res := call(t, cs, "browser_wait_for", map[string]any{"text": "Twelve left"}); res.IsError || !strings.Contains(page, "- text: Twelve left") {
		t.Errorf("after the wait: %q", page)
	}
	// Nothing is left to bring it, so the wait does not last its ten seconds.
	began := time.Now()
	said, res := call(t, cs, "browser_wait_for", map[string]any{"text": "Sold out"})
	if !res.IsError || !strings.Contains(said, "nothing left to do") || time.Since(began) > 5*time.Second {
		t.Errorf("a wait for what never comes: %q after %s", said, time.Since(began))
	}
}

func TestANamedKeyIsPressedNotTyped(t *testing.T) {
	cs, _, _ := connect(t)
	page, _ := call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/keys"})
	page, _ = call(t, cs, "browser_type", map[string]any{"target": ref(t, page, `textbox "Note"`), "text": "ab"})
	pressed := []string{"Enter", "Escape", "Home", "End", "PageUp", "PageDown", "ArrowLeft", "ArrowUp", "ArrowRight", "ArrowDown", "Insert", "Delete", "c", "Backspace", "Backspace"}
	for _, key := range pressed {
		var res *mcp.CallToolResult
		if page, res = call(t, cs, "browser_press_key", map[string]any{"key": key}); res.IsError {
			t.Fatalf("%s: %s", key, page)
		}
	}
	if !strings.Contains(page, "- text: "+strings.Join(pressed, " ")) {
		t.Errorf("the page did not see the keys by their names:\n%s", page)
	}
	// The character was typed and the two Backspaces took it and the b: no key's name is in the field.
	if !strings.Contains(page, `textbox "Note" [focused] [ref=`) || !strings.Contains(page, "]: a\n") {
		t.Errorf("the field does not hold what the keys left:\n%s", page)
	}
	if said, res := call(t, cs, "browser_press_key", map[string]any{"key": "Return"}); !res.IsError || !strings.Contains(said, `no key "Return"`) {
		t.Errorf("an unknown key: %q, error %v", said, res.IsError)
	}
	// Tab is a key too: it moves the focus on.
	if page, _ = call(t, cs, "browser_press_key", map[string]any{"key": "Tab"}); strings.Contains(page, `textbox "Note" [focused]`) {
		t.Errorf("Tab left the focus in the field:\n%s", page)
	}
}

func TestALongPagesSnapshotStopsAndAnElementsIsItsOwn(t *testing.T) {
	cs, _, _ := connect(t)
	page, _ := call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/long"})
	if lines := strings.Count(page, "\n"); lines > 1010 || !strings.Contains(page, "The snapshot stops here") {
		t.Errorf("a page of 1500 links gave %d lines, the last: %q", lines, page[max(0, len(page)-200):])
	}
	list := ref(t, page, "- list ")
	form, _ := call(t, cs, "browser_snapshot", map[string]any{"target": ref(t, page, `form "Checkout"`)})
	if !strings.Contains(form, `button "Pay"`) || strings.Contains(form, "A book") || strings.Contains(form, "stops here") {
		t.Errorf("the form's own snapshot:\n%s", form)
	}
	// A ref of the page's snapshot is still good after an element's.
	if said, res := call(t, cs, "browser_snapshot", map[string]any{"target": list}); res.IsError {
		t.Errorf("the list's snapshot after the form's: %s", said)
	}
	if page, _ = call(t, cs, "browser_click", map[string]any{"target": ref(t, form, `button "Pay"`)}); !strings.Contains(page, `button "Paid"`) {
		t.Errorf("the click on the form's button:\n%s", page[:min(len(page), 400)])
	}
}

func TestEvaluateReturnsTheValueAlsoOfAPromise(t *testing.T) {
	cs, _, _ := connect(t)
	call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/"})
	if got, _ := call(t, cs, "browser_evaluate", map[string]any{"function": "fetch('/about').then(r => r.text()).then(t => t.includes('About the shop'))"}); got != "true" {
		t.Errorf("evaluate: %q", got)
	}
	if said, res := call(t, cs, "browser_evaluate", map[string]any{"function": "missing.value"}); !res.IsError || !strings.Contains(said, "missing is not defined") {
		t.Errorf("an expression that throws: %q, error %v", said, res.IsError)
	}
}

func TestAnElementIsNamedByASelectorToo(t *testing.T) {
	cs, _, _ := connect(t)
	// The button is after the snapshot's last element, so no ref names it.
	if page, _ := call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/long"}); strings.Contains(page, "Leave") {
		t.Fatalf("the snapshot holds the page's last button:\n%s", page[max(0, len(page)-300):])
	}
	call(t, cs, "browser_click", map[string]any{"target": "#leave"})
	if foot, res := call(t, cs, "browser_snapshot", map[string]any{"target": "footer"}); res.IsError || !strings.Contains(foot, `button "Left"`) {
		t.Errorf("the footer after a click on its button by a selector: %q", foot)
	}
	if said, res := call(t, cs, "browser_click", map[string]any{"target": "#nothing"}); !res.IsError || !strings.Contains(said, `no element is "#nothing"`) {
		t.Errorf("a selector that matches nothing: %q, error %v", said, res.IsError)
	}
}

func TestAHostAPageMayNotReachIsNamed(t *testing.T) {
	cs, _, _ := connect(t)
	page, _ := call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/cdn"})
	if !strings.Contains(page, "Not loaded: the page asked for hosts this browser may not reach: cdn.test") {
		t.Errorf("the result does not name the host:\n%s", page)
	}
	if page, _ = call(t, cs, "browser_snapshot", nil); strings.Contains(page, "Not loaded") {
		t.Errorf("the host is named a second time:\n%s", page)
	}
}

func TestScreenshotIsThePNGOfTheViewport(t *testing.T) {
	cs, _, _ := connect(t)
	call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/"})
	_, res := call(t, cs, "browser_take_screenshot", nil)
	if len(res.Content) != 1 {
		t.Fatalf("screenshot: %d contents", len(res.Content))
	}
	image, ok := res.Content[0].(*mcp.ImageContent)
	if !ok || image.MIMEType != "image/png" {
		t.Fatalf("screenshot: %#v", res.Content[0])
	}
	if size, err := png.DecodeConfig(bytes.NewReader(image.Data)); err != nil || size.Width != 1280 || size.Height != 720 {
		t.Errorf("screenshot: %dx%d, %v", size.Width, size.Height, err)
	}
}

func TestAHostNotGivenIsNotReached(t *testing.T) {
	cs, _, served := connect(t)
	said, res := call(t, cs, "browser_navigate", map[string]any{"url": "http://elsewhere.test/"})
	if !res.IsError || !strings.Contains(said, "did not load") || served.documents.Load() != 0 {
		t.Errorf("another host: %q, error %v, %d documents", said, res.IsError, served.documents.Load())
	}
}

func TestAClosedBrowserAsksForANavigationAndOpensAgain(t *testing.T) {
	cs, b, _ := connect(t)
	if said, res := call(t, cs, "browser_snapshot", nil); !res.IsError || !strings.Contains(said, "call browser_navigate first") {
		t.Errorf("a snapshot before any page: %q, error %v", said, res.IsError)
	}
	call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/"})
	if err := b.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if said, res := call(t, cs, "browser_take_screenshot", nil); !res.IsError || !strings.Contains(said, "call browser_navigate first") {
		t.Errorf("a screenshot after close: %q, error %v", said, res.IsError)
	}
	if page, res := call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/about"}); res.IsError || !strings.Contains(page, "Page: About") {
		t.Errorf("a navigation after close: %q", page)
	}
}

// The engine does not run again after a call of it is cut short, so a call its caller gives up on while the page's
// script runs still finishes, and the next reads the page.
func TestACancelledCallLeavesTheTabWorking(t *testing.T) {
	cs, _, _ := connect(t)
	call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/"})
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	_, _ = cs.CallTool(ctx, &mcp.CallToolParams{Name: "browser_navigate", Arguments: map[string]any{"url": "http://shop.test/working"}})
	if page, res := call(t, cs, "browser_snapshot", nil); res.IsError || !strings.Contains(page, "Working") {
		t.Fatalf("after a cancelled navigate:\n%s", page)
	}
}

// A call cancelled while another has the tab is not run when its turn comes.
func TestACallCancelledWhileItWaitsDoesNothing(t *testing.T) {
	cs, _, _ := connect(t)
	call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/"})
	slow := make(chan struct{})
	go func() {
		defer close(slow)
		_, _ = cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "browser_navigate", Arguments: map[string]any{"url": "http://shop.test/working"}})
	}()
	time.Sleep(200 * time.Millisecond) // the navigation has the tab
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, _ = cs.CallTool(ctx, &mcp.CallToolParams{Name: "browser_navigate", Arguments: map[string]any{"url": "http://shop.test/about"}})
	<-slow
	if page, _ := call(t, cs, "browser_snapshot", nil); !strings.Contains(page, "Working") {
		t.Fatalf("the cancelled navigation ran:\n%s", page)
	}
}

func TestTheToolsThatOnlyReadSaySo(t *testing.T) {
	cs, _, _ := connect(t)
	for tool, err := range cs.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		reads := tool.Annotations != nil && tool.Annotations.ReadOnlyHint
		if want := tool.Name == "browser_snapshot" || tool.Name == "browser_take_screenshot"; reads != want {
			t.Errorf("%s: read-only is %t", tool.Name, reads)
		}
	}
}

// A script reads browser_evaluate's value as data, and a function is called as Playwright's is.
func TestEvaluateAnswersWithStructuredContent(t *testing.T) {
	cs, _, _ := connect(t)
	call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/"})
	_, res := call(t, cs, "browser_evaluate", map[string]any{"function": "() => [...document.querySelectorAll('option')].map(o => o.label)"})
	if got, _ := json.Marshal(res.StructuredContent); string(got) != `{"result":["Newest","Oldest"]}` {
		t.Errorf("structured content: %s", got)
	}
	// The page's own names are its own, and what it logs waits for the next snapshot.
	call(t, cs, "browser_evaluate", map[string]any{"function": "window.f = () => 7"})
	if value, res := call(t, cs, "browser_evaluate", map[string]any{"function": "(console.error('noted'), f())"}); res.IsError || value != "7" {
		t.Errorf("the page's f, logging: %q, error %v", value, res.IsError)
	}
	for function, want := range map[string]string{"document.title;": `"Orders"`, "() => document.title;": `"Orders"`, "NaN": `"NaN"`, "() => 42n": `"42"`} {
		if value, res := call(t, cs, "browser_evaluate", map[string]any{"function": function}); res.IsError || value != want {
			t.Errorf("browser_evaluate(%s): %q, error %v, want %s", function, value, res.IsError, want)
		}
	}
	if page, _ := call(t, cs, "browser_snapshot", nil); !strings.Contains(page, "noted") {
		t.Errorf("the next snapshot lacks what the page logged:\n%s", page)
	}
}

// A wait its caller gives up on releases the tab between engine turns.
func TestACancelledWaitReleasesTheTab(t *testing.T) {
	cs, _, _ := connect(t)
	call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/about"})
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	began := time.Now()
	_, _ = cs.CallTool(ctx, &mcp.CallToolParams{Name: "browser_wait_for", Arguments: map[string]any{"time": 30}})
	if _, res := call(t, cs, "browser_snapshot", nil); res.IsError || time.Since(began) > 10*time.Second {
		t.Errorf("a snapshot after a cancelled wait came after %s, error %v", time.Since(began), res.IsError)
	}
}

// A wait on a page that never rests is given up between the engine's turns when its caller gives it up.
func TestACancelledWaitOnABusyPageReleasesTheTab(t *testing.T) {
	cs, _, _ := connect(t)
	call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/spin"})
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	began := time.Now()
	_, _ = cs.CallTool(ctx, &mcp.CallToolParams{Name: "browser_wait_for", Arguments: map[string]any{"text": "never", "time": 30}})
	if _, res := call(t, cs, "browser_evaluate", map[string]any{"function": "1"}); res.IsError || time.Since(began) > 10*time.Second {
		t.Errorf("a call after a cancelled wait on a busy page came after %s, error %v", time.Since(began), res.IsError)
	}
	// Its own deadline ends it as well.
	began = time.Now()
	if _, res := call(t, cs, "browser_wait_for", map[string]any{"time": 1}); res.IsError || time.Since(began) > 10*time.Second {
		t.Errorf("a wait of a second on a busy page took %s, error %v", time.Since(began), res.IsError)
	}
}

// CloseIdle keeps a tab used within the time given, and closes one that was not.
func TestCloseIdleKeepsATabInUse(t *testing.T) {
	cs, b, _ := connect(t)
	call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/about"})
	if err := b.CloseIdle(t.Context(), time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, res := call(t, cs, "browser_snapshot", nil); res.IsError {
		t.Fatal("a tab used just now was closed")
	}
	time.Sleep(20 * time.Millisecond)
	if err := b.CloseIdle(t.Context(), 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if _, res := call(t, cs, "browser_snapshot", nil); !res.IsError {
		t.Error("an idle tab was kept")
	}
}

// A wait for time alone lasts that time, and a wait for text and textGone ends at the first of the two.
func TestWaitForTimeAndForEitherText(t *testing.T) {
	cs, _, _ := connect(t)
	call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/about"})
	began := time.Now()
	if _, res := call(t, cs, "browser_wait_for", map[string]any{"time": 2}); res.IsError || time.Since(began) < 2*time.Second {
		t.Errorf("a wait of two seconds on an idle page: %s, error %v", time.Since(began), res.IsError)
	}
	if _, res := call(t, cs, "browser_wait_for", map[string]any{"text": "About the shop", "time": 0}); res.IsError {
		t.Error("a wait of no time for text already shown failed")
	}
	call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/late"})
	if page, res := call(t, cs, "browser_wait_for", map[string]any{"text": "Sold out", "textGone": "counting"}); res.IsError || !strings.Contains(page, "Twelve left") {
		t.Errorf("a wait for either: %q, error %v", page, res.IsError)
	}
}

// A selector names one element: one that matches several is refused, not taken at its first match.
func TestASelectorOfSeveralElementsIsRefused(t *testing.T) {
	cs, _, _ := connect(t)
	call(t, cs, "browser_navigate", map[string]any{"url": "http://shop.test/"})
	if said, res := call(t, cs, "browser_click", map[string]any{"target": "option"}); !res.IsError || !strings.Contains(said, "2 elements match") {
		t.Errorf("a click on two options: %q, error %v", said, res.IsError)
	}
}
