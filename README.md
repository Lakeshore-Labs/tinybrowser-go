# tinybrowser-go

Run a headless browser inside your Go program. Give it HTML, let the page’s JavaScript run, then read the accessibility tree, interact with a control, or capture the viewport as a PNG. The Go binary embeds TinyBrowser’s WebAssembly engine and builds with `CGO_ENABLED=0`. A deployed service needs neither a Chrome installation nor a browser server.

| On page load | After Go clicks **Westbound** |
| --- | --- |
| ![Eastbound selected at North Pier. Next train at 08:12 to Saltmarsh from platform 2.](examples/departures/eastbound.png) | ![Westbound selected in the same tab. Next train at 08:19 to Alder Park from platform 3.](examples/departures/westbound.png) |

**Try it.** From a checkout with Go 1.25 or newer, run the example.

```sh
go run ./examples/departures -out ./out
```

```text
eastbound.png  08:12 to Saltmarsh
westbound.png  08:19 to Alder Park
```

The example opens one offline tab, finds the button by its accessible name, and dispatches pointer input at its bounding box. The page’s click handler updates the timetable. Go reads the new destination from the DOM and saves the second screenshot. Both PNGs are in `./out`. [Go example](examples/departures/main.go) · [Self-contained HTML](examples/departures/board.html)

## Install

```sh
go get github.com/Lakeshore-Labs/tinybrowser-go
go install github.com/Lakeshore-Labs/tinybrowser-go/cmd/tinyshot@latest
```

The root Go package is `tinybrowser`. The `browser` subpackage contains the typed tab, event, input, and screenshot APIs. The CLI is `tinyshot`. [Go reference](https://pkg.go.dev/github.com/Lakeshore-Labs/tinybrowser-go) · [Migrating from v0.2](https://github.com/Lakeshore-Labs/tinybrowser-go/releases/tag/v0.3.0)

## Take a single screenshot

Use `RenderHTML` to turn a self-contained report or generated page into PNG bytes. Given a `report.html` in the working directory, this program writes `report.png`. A service can return the same bytes in an HTTP response or pass them to a vision model.

```go
package main

import (
	"context"
	"log"
	"os"

	"github.com/Lakeshore-Labs/tinybrowser-go"
)

func main() {
	html, err := os.ReadFile("report.html")
	if err != nil {
		log.Fatal(err)
	}
	data, err := tinybrowser.RenderHTML(context.Background(), string(html), 1200, 630)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("report.png", data, 0644); err != nil {
		log.Fatal(err)
	}
}
```

For the same job from a shell, pass the CLI a file or a trusted URL. The first command uses the timetable from this repository.

```sh
tinyshot -width 500 -height 340 -out board.png examples/departures/board.html
tinyshot -width 1280 -height 720 -out site.png https://example.org
```

## Inspect a generated page before sending its screenshot

A page can paint a background even if its startup script throws. In an agent that previews generated HTML, inspect the tab’s events before handing the image to the model. After advancing the tab with `session.Wait(ctx, tab)`, this function reports a pending exception or captures a 1280 × 720 image. It uses `context`, `fmt`, and `github.com/Lakeshore-Labs/tinybrowser-go/browser`.

```go
func preview(ctx context.Context, tab browser.Tab) ([]byte, error) {
	events, err := browser.Unwrap(tab.Events(ctx))
	if err != nil {
		return nil, err
	}
	for _, e := range events {
		if ex, ok := e.Event.ExceptionThrown(); ok {
			return nil, fmt.Errorf("page script failed at %s:%d: %s", ex.Filename, ex.Line, ex.Text)
		}
	}
	return browser.Unwrap(tab.Screenshot(ctx, browser.ScreenshotRequest{
		Width: 1280, Height: 720, Format: browser.ScreenshotFormatPng(),
	}))
}
```

`tab.Events` drains pending events. `browser.Unwrap` combines the component result and runtime error into a Go value and error. [How to open and advance a tab](example_test.go) · [Page exception test](session_test.go) · [Tab API](https://pkg.go.dev/github.com/Lakeshore-Labs/tinybrowser-go/browser#Tab)

## Render a React app at two widths

The Fieldwork dashboard starts with an empty React root. Its cards, chart, and order table are built by the JavaScript that TinyBrowser executes. At desktop width the chart and sales channels sit side by side. At narrow width they stack and the sidebar becomes top navigation.

| Desktop · 1440 × 1080 | Narrow · 540 × 1540 |
| --- | --- |
| <a href="examples/dashboard/dashboard.png"><img src="examples/dashboard/dashboard.png" width="610" alt="Desktop dashboard with a left sidebar, four metrics across, and a five-row order table."></a> | <a href="examples/dashboard/dashboard-mobile.png"><img src="examples/dashboard/dashboard-mobile.png" width="164" alt="Narrow dashboard with top navigation, two metrics per row, and vertically stacked charts."></a> |

Open either image for the full resolution. Node builds this fixture once. The Go CLI renders both images offline, and the integration test changes the order filter to **Paid** and verifies that three rows remain. [Build and reproduce both captures](examples/dashboard/) · [Order-filter test](examples/dashboard/session_test.go)

## Choose the right entry point

| If you need to… | Use |
| --- | --- |
| Render a self-contained HTML string once | `tinybrowser.RenderHTML`. Inline CSS, JavaScript, and images. External requests and sibling files are unavailable in this mode. |
| Capture a trusted website once | `tinybrowser.RenderURL`. Pass additional asset hostnames for CDNs, or use `-asset-hosts` in the CLI. |
| Inspect or change a page across calls | `tinybrowser.Client{}.Open`, then `NewTab`. Call `Wait` on that tab after mounting, navigating, or sending input. |
| Isolate cookies and storage within one session | `NewContext`, then `Context.OpenTab`. Drop finished tabs and contexts, and close the session when done. |

**Network and lifecycle.** Sessions start offline. Pass permitted hostnames to `client.Open(ctx, hosts...)` for live requests. Each hostname permits any port, including after a redirect. The default transport can reach internal addresses. If a user or model chooses the URL, enforce outbound policy in `Client.Transport`. Serialize calls within a session and use separate sessions for concurrent work.

**Capture limits.** One-shot calls start fresh tabs, accept up to 16 million pixels, and set a 30-second deadline that callers can shorten. TinyBrowser has its own CSS, font, and JavaScript support. Check a representative page when a particular browser’s rendering matters.

**Related tools.** go-webengine also renders scripted pages in-process. Ogre renders HTML/CSS templates for cards and slides. chromedp drives a separate Chrome process when you need Chrome’s rendering. Upstream TinyBrowser supplies the embedded engine and offers CDP and WebDriver through its native daemon. [go-webengine](https://github.com/go-webengine/engine) · [Ogre](https://ogre.macawls.dev/) · [chromedp](https://github.com/chromedp/chromedp) · [TinyBrowser](https://github.com/tinybrowser-dev/tinybrowser/tree/v0.0.16)

## Development and license

```sh
CGO_ENABLED=0 go test ./...
go vet ./...
go generate ./browser
```

The Go bindings are MIT licensed. They are generated from the versioned interface and run the unmodified TinyBrowser 0.0.16 component with wazy. [License](LICENSE) · [Notices](NOTICE) · [Credits](CREDITS.md) · [Component interface](browser/browser.wit) · [Upstream dependency lockfile](https://github.com/tinybrowser-dev/tinybrowser/blob/v0.0.16/Cargo.lock) · [wazy](https://github.com/samyfodil/wazy)
