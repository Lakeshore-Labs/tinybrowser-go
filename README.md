# tinybrowser-go

**Drive a headless browser from Go.** Open a tab, run a page’s JavaScript, find controls by accessible name, send keyboard or pointer input, and read back what changed. The tab stays alive between calls. Your Go binary embeds the TinyBrowser WebAssembly engine. It builds with `CGO_ENABLED=0` and needs no separate browser installation.

## Read the next westbound departure

From a checkout with Go 1.25 or newer, run the offline example.

```sh
go run ./examples/departures
```

```text
Eastbound: 08:12 to Saltmarsh
Westbound: 08:19 to Alder Park
```

The page starts eastbound. Go reads the next departure from the DOM, finds **Westbound** in the accessibility tree, clicks the center of that button, and advances the same tab. The second line comes from the timetable after its JavaScript click handler runs. [Run through the Go code](examples/departures/main.go) · [Page source](examples/departures/board.html)

| On page load | After the click |
| --- | --- |
| ![Eastbound selected at North Pier. Next train at 08:12 to Saltmarsh from platform 2.](examples/departures/eastbound.png) | ![Westbound selected in the same tab. Next train at 08:19 to Alder Park from platform 3.](examples/departures/westbound.png) |

Add `-out ./out` to save both PNGs in the `out` directory.

## Install

```sh
go get github.com/Lakeshore-Labs/tinybrowser-go
go install github.com/Lakeshore-Labs/tinybrowser-go/cmd/tinyshot@latest
```

The root Go package is `tinybrowser`. The `browser` subpackage contains the typed tab, event, input, and screenshot APIs. The CLI is `tinyshot`. [Go reference](https://pkg.go.dev/github.com/Lakeshore-Labs/tinybrowser-go) · [Migrating from v0.2](https://github.com/Lakeshore-Labs/tinybrowser-go/releases/tag/v0.3.0)

## Inspect a page from Go

An agent can ask which actions are available on a JavaScript-rendered page. This function opens an offline session, lets the page run, and returns the names of its accessible buttons. With the timetable HTML above, the result is `["Eastbound", "Westbound"]`.

```go
package inspect

import (
	"context"

	"github.com/Lakeshore-Labs/tinybrowser-go"
	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
)

func ButtonNames(ctx context.Context, html string) ([]string, error) {
	session, err := (tinybrowser.Client{}).Open(ctx)
	if err != nil {
		return nil, err
	}
	defer session.Close(context.Background())

	tab, err := browser.Unwrap(session.NewTab(ctx, "https://preview.test/", ""))
	if err != nil {
		return nil, err
	}
	if _, err := browser.Unwrap(tab.Mount(ctx, "https://preview.test/", html)); err != nil {
		return nil, err
	}
	if err := session.Wait(ctx, tab); err != nil {
		return nil, err
	}
	tree, err := browser.Unwrap(tab.AxTree(ctx, nil))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, node := range tree.Nodes {
		if node.Role == "button" && node.Name != nil {
			names = append(names, *node.Name)
		}
	}
	return names, nil
}
```

To act on a control, keep the session open. The timetable example passes the node’s handle to `NodeBox`, sends a pointer-down and pointer-up with `DispatchInput`, then calls `Wait` before reading the updated DOM with `EvalBounded`. [Interaction example](examples/departures/main.go) · [Tab API](https://pkg.go.dev/github.com/Lakeshore-Labs/tinybrowser-go/browser#Tab)

## Diagnose a page that opened but did not finish rendering

An uncaught JavaScript exception is a page event. After advancing the tab, drain its pending events to see what failed. This helper uses `context`, `fmt`, and the `browser` subpackage.

```go
func pageError(ctx context.Context, tab browser.Tab) error {
	events, err := browser.Unwrap(tab.Events(ctx))
	if err != nil {
		return err
	}
	for _, e := range events {
		if ex, ok := e.Event.ExceptionThrown(); ok {
			return fmt.Errorf("page script failed at %s:%d: %s", ex.Filename, ex.Line, ex.Text)
		}
	}
	return nil
}
```

`browser.Unwrap` combines the component result and runtime error into a Go value and error. [Working exception test](session_test.go)

## Exercise a React app and capture its layout

The Fieldwork dashboard starts with an empty React root. Its integration test mounts the page, reads five orders from the table, selects **Paid**, and verifies the three remaining rows before taking a second screenshot. [Order-filter test](examples/dashboard/session_test.go)

The same app can be rendered at two viewport widths. At desktop width the chart and sales channels sit side by side. At narrow width they stack and the sidebar becomes top navigation.

| Desktop · 1440 × 1080 | Narrow · 540 × 1540 |
| --- | --- |
| <a href="examples/dashboard/dashboard.png"><img src="examples/dashboard/dashboard.png" width="610" alt="Desktop dashboard with a left sidebar, four metrics across, and a five-row order table."></a> | <a href="examples/dashboard/dashboard-mobile.png"><img src="examples/dashboard/dashboard-mobile.png" width="164" alt="Narrow dashboard with top navigation, two metrics per row, and vertically stacked charts."></a> |

Open either image for the full resolution. Node builds this fixture once. The Go CLI renders both images offline. [Build and reproduce both captures](examples/dashboard/)

## Take a one-shot screenshot with `tinyshot`

From the repository root, the first command captures the timetable’s initial state. The second opens a trusted website. Go callers can use `RenderHTML` or `RenderURL` to get the PNG bytes directly.

```sh
tinyshot -width 500 -height 340 -out board.png examples/departures/board.html
tinyshot -width 1280 -height 720 -out site.png https://example.org
```

## Give an agent the browser

`tinybrowser-mcp` serves one tab as a Model Context Protocol server on standard input and output. An agent opens a page, reads it as an accessibility snapshot in which every control has a ref, and acts on those refs. The tab keeps its page state between calls.

```sh
go install github.com/Lakeshore-Labs/tinybrowser-go/cmd/tinybrowser-mcp@latest
tinybrowser-mcp -hosts example.org
```

The tools are a subset of Playwright MCP's, with its names and arguments, so an agent that knows Playwright MCP knows them. Not supported: Playwright's other tools (such as back, hover, tabs and console), `doubleClick`, `button` and `modifiers` on a click, more than one value on a select, `target` on `browser_evaluate`, and `fullPage`, `type` and `filename` on a screenshot.

| Tool | Result |
| --- | --- |
| `browser_navigate(url)` | Open an address and return the page's snapshot. |
| `browser_snapshot(target)` | Return the snapshot of the page as it is now, or of one element. A snapshot holds at most 1,000 elements and says when it stops short. |
| `browser_click(target)`, `browser_type(target, text, submit)`, `browser_select_option(target, values)`, `browser_press_key(key)` | Act on an element, its `target` a ref from a snapshot or a CSS selector, let the page finish its work, and return the new snapshot. |
| `browser_wait_for(text, textGone, time)` | Wait for content that arrives late, until the page shows the text or has nothing left to do. |
| `browser_evaluate(function)` | Run JavaScript in the page and return its value as JSON and as structured content, a Promise's once it resolves. |
| `browser_take_screenshot()` | Return the 1280 × 720 viewport as a PNG image. |

After a snapshot come the errors the page logged and the hosts it asked for that the browser may not reach, so a page that looks broken says why.

A Go program embeds the same server with the `mcpserver` package and supplies the `Client`, so the transport and the permitted hostnames stay the caller's policy. Without `-hosts` the browser reaches nothing. A call that has begun finishes even if its caller cancels it, within the engine's own limits (about a minute at most), because the engine does not run again once a call of it is cut short. [Server package](mcpserver/server.go) · [Tool tests](mcpserver/server_test.go)

## Choose the right entry point

| If you need to… | Use |
| --- | --- |
| Inspect or change a page across calls | `Client.Open`, then `NewTab` with no document and `Mount` or `Goto`. Engine 0.0.17 fails on a `NewTab` given more than about 2 KB of HTML. Call `Wait` on that tab after mounting, navigating, or sending input. |
| Isolate cookies and storage within one session | `NewContext`, then `Context.OpenTab`. Export or import its storage state when you need to restore it. |
| Get a script's value, also a Promise's | `Session.Evaluate`, the DevTools protocol's `Runtime.evaluate`, which a page's Content Security Policy does not stop. `Tab.Eval` answers at once and gives a Promise as `[object Promise]`. |
| Press Enter, Tab or an arrow key | `browser.Key("Enter")`. The engine takes a named key as a WebDriver code point and types any other string as text. |
| Learn why an image or script is missing | `Session.Refused` lists the hosts a page asked for outside the permitted ones. |
| Read a specific element or form | `QuerySelector`, `NodeState`, and `NodeAttributes`. Use `AxTree` for roles and accessible names. |
| Let an agent drive a tab over MCP | `tinybrowser-mcp`, or `mcpserver.New` in a Go program. |
| Render a self-contained HTML string once | `RenderHTML`. Inline CSS, JavaScript, and images. External requests and sibling files are unavailable in this mode. |
| Capture a trusted website once | `RenderURL`. Pass additional asset hostnames for CDNs, or use `-asset-hosts` in the CLI. |

**Network and lifecycle.** Sessions start offline. Pass permitted hostnames to `client.Open(ctx, hosts...)` for live requests. Each hostname permits any port, including after a redirect. With `Client.AnyHost` every request goes to `Client.Transport`, which is then the whole network policy. The default transport can reach internal addresses. If a user or model chooses the URL, enforce outbound policy in `Client.Transport`. Serialize calls within a session and use separate sessions for concurrent work. Drop finished tabs and contexts in long-running sessions. Closing the session releases its runtime.

**Capture limits.** One-shot calls start fresh tabs, accept up to 16 million pixels, and set a 30-second deadline that callers can shorten. TinyBrowser has its own CSS, font, and JavaScript support. Check a representative page when a particular browser’s rendering matters.

**Related tools.** go-webengine also renders scripted pages in-process. Ogre renders HTML/CSS templates for cards and slides. chromedp drives a separate Chrome process when you need Chrome’s rendering. Upstream TinyBrowser supplies the embedded engine and offers CDP and WebDriver through its native daemon. [go-webengine](https://github.com/go-webengine/engine) · [Ogre](https://ogre.macawls.dev/) · [chromedp](https://github.com/chromedp/chromedp) · [TinyBrowser](https://github.com/tinybrowser-dev/tinybrowser/tree/v0.0.17)

## Development and license

```sh
CGO_ENABLED=0 go test ./...
go vet ./...
go generate ./browser
```

The Go bindings are MIT licensed. They are generated from the versioned interface and run the unmodified TinyBrowser 0.0.17 component with wazy. [License](LICENSE) · [Notices](NOTICE) · [Credits](CREDITS.md) · [Component interface](browser/browser.wit) · [Upstream dependency lockfile](https://github.com/tinybrowser-dev/tinybrowser/blob/v0.0.17/Cargo.lock) · [wazy](https://github.com/samyfodil/wazy)
