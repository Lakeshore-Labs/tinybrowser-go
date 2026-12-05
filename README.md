# tinybrowser-go

Go bindings for the TinyBrowser WebAssembly engine. The `tinybrowser` package runs the browser inside your Go process. Keep a tab open to run JavaScript, inspect the page and send input, or use the `tinyshot` CLI for a single screenshot. The module builds with cgo disabled and runs without a separate browser installation.

For example, a coding agent can write a dashboard, render it at phone and desktop widths, and pass the PNGs to a vision model to check whether the chart labels fit. A Go service can use the same call to attach a preview of an HTML report to an email. Self-contained pages render offline.

![Desktop screenshot of the Fieldwork React dashboard](examples/dashboard/dashboard.png)

This dashboard starts as an empty HTML element. React builds the interface when TinyBrowser runs the bundled JavaScript. Node is used only to build the example. [Source and reproduction steps](examples/dashboard/) · [Narrow viewport](examples/dashboard/dashboard-mobile.png)

## Take your first screenshot

With Go 1.25 or newer, run this from a checkout. It writes `screenshot.png` in the current directory.

```sh
go run ./cmd/tinyshot examples/card/card.html
```

You can also install the CLI and capture a trusted website at a specific viewport size.

```sh
go install github.com/Lakeshore-Labs/tinybrowser-go/cmd/tinyshot@latest
tinyshot -width 1280 -height 720 -out site.png https://example.org
```

## Use it from Go

If you used v0.2 or earlier, update your imports using the [v0.3.0 migration notes](https://github.com/Lakeshore-Labs/tinybrowser-go/releases/tag/v0.3.0).

```sh
go get github.com/Lakeshore-Labs/tinybrowser-go
```

```go
package main

import (
	"context"
	"log"
	"os"

	"github.com/Lakeshore-Labs/tinybrowser-go"
)

func main() {
	const html = `<!doctype html><body><h1>Weekly report</h1><p>42 orders shipped.</p>`
	data, err := tinybrowser.RenderHTML(context.Background(), html, 640, 240)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("report.png", data, 0644); err != nil {
		log.Fatal(err)
	}
}
```

**HTML.** Inline scripts and styles, and embed images as data URLs. `RenderHTML` declines external requests, including requests for files beside the input HTML.

**URLs.** `RenderURL(ctx, address, width, height, assetHosts...)` permits the initial hostname and any additional asset hostnames you supply. The same rule applies to redirects. The CLI accepts these names through `-asset-hosts`. When a user or model chooses the URL, supply a `tinybrowser.Client.Transport` that enforces your outbound network policy. The default transport can reach internal addresses, and hostname matching allows any port. [Go API](https://pkg.go.dev/github.com/Lakeshore-Labs/tinybrowser-go)

**One-shot capture limits.** Each call starts a fresh tab and captures one viewport. The user’s open tab, cookies, and sign-in state belong to their browser. Width and height must be positive, up to 16 million pixels in total. Each render has a 30-second context deadline that the caller can shorten. Check your own pages for CSS, font, and JavaScript compatibility before relying on the result for a visual regression test.

## Drive a browser tab from Go

Use `tinybrowser.Client.Open` when you want to inspect or change a page between captures. Open one session, create a tab, and call `Wait` after mounting, navigating, or sending input. The same tab retains its DOM, JavaScript, and form state. [Runnable Go example](example_test.go) · [React order-filter test](examples/dashboard/session_test.go)

```go
func pageText(ctx context.Context, html string) (string, error) {
	session, err := (tinybrowser.Client{}).Open(ctx)
	if err != nil {
		return "", err
	}
	defer session.Close(context.Background())

	tab, err := browser.Unwrap(session.NewTab(ctx, "https://preview.test/", html))
	if err != nil {
		return "", err
	}
	if err := session.Wait(ctx, tab); err != nil {
		return "", err
	}
	return browser.Unwrap(tab.Text(ctx))
}
```

Import `github.com/Lakeshore-Labs/tinybrowser-go/browser` alongside the root package. Its Go types and methods are generated from the embedded TinyBrowser version’s component interface. Use `browser.Unwrap` on methods that return both a component result and a Go error. Page JavaScript exceptions arrive in `tab.Events`, which drains the pending events.

| Task | Methods |
| --- | --- |
| Inspect the page | `AxTree`, `QuerySelector`, `NodeState`, `NodeBox`, `Text` |
| Work with the page | `FocusNode`, `DispatchInput`, `SetFileInput`, `EvalBounded` |
| Capture pixels | `SetViewport`, `SetDeviceScaleFactor`, `Screenshot` (PNG or JPEG), `Render` (RGBA) |
| Navigate and diagnose | `Goto`, `Back`, `Forward`, `Frames`, `LastResponse`, `Events` |
| Share or isolate state | `NewContext`, `Context.OpenTab`, `ExportStorageState`, `ImportStorageState` |

Sessions open offline by default. Pass permitted hostnames to `client.Open(ctx, hosts...)` to enable HTTP. Requests use `client.Transport`; dialogs are dismissed unless you supply a handler with `SetPromptHandler`. Calls on one session and its tabs must be serialized. Use separate sessions for concurrent work. Drop tabs and contexts you finish with during a long-running session, and close the session to release the runtime and any remaining resources. When waiting on several tabs, call `Wait` for each tab whose work you want to advance.

The complete API covers the embedded WebAssembly engine. Upstream’s native daemon provides CDP and WebDriver; its JavaScript driver provides Playwright-style locators. [Go bindings](https://pkg.go.dev/github.com/Lakeshore-Labs/tinybrowser-go/browser) · [Versioned interface](browser/browser.wit) · [Upstream drivers](https://github.com/tinybrowser-dev/tinybrowser/tree/v0.0.16)

## How it fits among other renderers

Several projects can produce a screenshot from Go. Choose by the engine you want to render the page and how you intend to deploy it.

| Project | When it fits |
| --- | --- |
| tinybrowser-go | You want TinyBrowser inside an existing Go service. Call it with an HTML string or trusted URL and receive PNG bytes. Your Go HTTP transport handles live requests. |
| [go-webengine](https://github.com/go-webengine/engine) | A direct alternative for in-process screenshots. Its rendering engine is written in Go, runs page JavaScript, and exposes layout and image APIs. |
| [Ogre](https://ogre.macawls.dev/) | You generate social cards or slides from HTML and CSS templates and want SVG or JPEG output as well as PNG. It also ships a CLI and HTTP server. |
| [chromedp](https://github.com/chromedp/examples/tree/main/screenshot) | You need Chrome’s rendering or want to drive the browser before capturing an element, viewport, or full page. Go controls a Chrome process over the DevTools Protocol. |
| [TinyBrowser](https://github.com/tinybrowser-dev/tinybrowser/tree/v0.0.16) | You want the underlying engine directly. Upstream provides a native browser with WebDriver and CDP, and a WebAssembly package for JavaScript. This module supplies its Go host and screenshot API. |

## Development and license

```sh
CGO_ENABLED=0 go test ./...
go vet ./...
```

To run the dashboard integration test locally, build its React fixture first. Regenerate the bindings after updating the vendored upstream interface.

```sh
npm --prefix examples/dashboard ci
npm --prefix examples/dashboard run build
go test -tags dashboard ./examples/dashboard
go generate ./browser
```

The Go bindings are MIT licensed. The embedded engine is the unmodified `tinybrowser.component.wasm` from `@tinybrowser/wasm` 0.0.16, run by wazy. [License](LICENSE) · [Third-party notices](NOTICE) · [Upstream credits](CREDITS.md) · [Component source and dependency lockfile](https://github.com/tinybrowser-dev/tinybrowser/blob/v0.0.16/Cargo.lock) · [wazy](https://github.com/samyfodil/wazy)
