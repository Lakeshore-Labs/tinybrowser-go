package mcpserver_test

import (
	"bytes"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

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
		page = `<title>Broken</title><script>console.error("no stock", 3); throw new Error("boom")</script>`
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
	page, _ := call(t, cs, "navigate", map[string]any{"url": "http://shop.test/"})
	for _, want := range []string{"Page: Orders", "Address: http://shop.test/", `- heading "Orders" [level=1]`, `- textbox "Search" [ref=`, ": everything", `- button "Apply"`, `- link "About the shop"`, "- text: Showing all"} {
		if !strings.Contains(page, want) {
			t.Errorf("the snapshot lacks %q:\n%s", want, page)
		}
	}
}

func TestAFormIsFilledAcrossCallsInOneDocument(t *testing.T) {
	cs, _, served := connect(t)
	page, _ := call(t, cs, "navigate", map[string]any{"url": "http://shop.test/"})
	page, _ = call(t, cs, "select_option", map[string]any{"ref": ref(t, page, `combobox "Sort"`), "value": "Oldest"})
	page, _ = call(t, cs, "click", map[string]any{"ref": ref(t, page, `checkbox "Paid only"`)})
	if box := page[strings.Index(page, `checkbox "Paid only"`):]; !strings.Contains(box[:strings.Index(box, "\n")], "[checked=true]") {
		t.Errorf("the click did not check the box:\n%s", page)
	}
	page, _ = call(t, cs, "type", map[string]any{"ref": ref(t, page, `textbox "Search"`), "text": "paid", "submit": true})
	if !strings.Contains(page, "Showing paid by old") {
		t.Errorf("the form was not submitted with what was typed and chosen:\n%s", page)
	}
	if n := served.documents.Load(); n != 1 {
		t.Errorf("%d documents were loaded, want the one", n)
	}
}

func TestAClickedLinkOpensItsPage(t *testing.T) {
	cs, _, _ := connect(t)
	page, _ := call(t, cs, "navigate", map[string]any{"url": "http://shop.test/"})
	page, _ = call(t, cs, "click", map[string]any{"ref": ref(t, page, `link "About the shop"`)})
	if !strings.Contains(page, "Address: http://shop.test/about") {
		t.Errorf("the link was not followed:\n%s", page)
	}
}

func TestARefOfALeftPageIsRefused(t *testing.T) {
	cs, _, _ := connect(t)
	page, _ := call(t, cs, "navigate", map[string]any{"url": "http://shop.test/"})
	apply := ref(t, page, `button "Apply"`)
	call(t, cs, "navigate", map[string]any{"url": "http://shop.test/about"})
	said, res := call(t, cs, "click", map[string]any{"ref": apply})
	if !res.IsError || !strings.Contains(said, "take a new snapshot") {
		t.Errorf("a click on a left page's button: %q, error %v", said, res.IsError)
	}
}

func TestAPagesErrorsAreTold(t *testing.T) {
	cs, _, _ := connect(t)
	page, _ := call(t, cs, "navigate", map[string]any{"url": "http://shop.test/broken"})
	for _, want := range []string{"Console error: no stock 3", "Page error: Uncaught Error: boom"} {
		if !strings.Contains(page, want) {
			t.Errorf("the result lacks %q:\n%s", want, page)
		}
	}
}

func TestEvaluateReturnsTheValue(t *testing.T) {
	cs, _, _ := connect(t)
	call(t, cs, "navigate", map[string]any{"url": "http://shop.test/"})
	if got, _ := call(t, cs, "evaluate", map[string]any{"expression": "document.querySelectorAll('option').length"}); got != "2" {
		t.Errorf("evaluate: %q", got)
	}
}

func TestScreenshotIsThePNGOfTheViewport(t *testing.T) {
	cs, _, _ := connect(t)
	call(t, cs, "navigate", map[string]any{"url": "http://shop.test/"})
	_, res := call(t, cs, "screenshot", nil)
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
	said, res := call(t, cs, "navigate", map[string]any{"url": "http://elsewhere.test/"})
	if !res.IsError || !strings.Contains(said, "did not load") || served.documents.Load() != 0 {
		t.Errorf("another host: %q, error %v, %d documents", said, res.IsError, served.documents.Load())
	}
}

func TestAClosedBrowserAsksForANavigationAndOpensAgain(t *testing.T) {
	cs, b, _ := connect(t)
	if said, res := call(t, cs, "snapshot", nil); !res.IsError || !strings.Contains(said, "call navigate first") {
		t.Errorf("a snapshot before any page: %q, error %v", said, res.IsError)
	}
	call(t, cs, "navigate", map[string]any{"url": "http://shop.test/"})
	if err := b.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if said, res := call(t, cs, "screenshot", nil); !res.IsError || !strings.Contains(said, "call navigate first") {
		t.Errorf("a screenshot after close: %q, error %v", said, res.IsError)
	}
	if page, res := call(t, cs, "navigate", map[string]any{"url": "http://shop.test/about"}); res.IsError || !strings.Contains(page, "Page: About") {
		t.Errorf("a navigation after close: %q", page)
	}
}
