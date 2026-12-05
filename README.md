# Tinyshot

Tinyshot is a Go library and command-line tool for rendering HTML or a trusted URL to a PNG. It runs an embedded [TinyBrowser](https://github.com/tinybrowser-dev/tinybrowser) WebAssembly component in-process. A Go 1.25 or newer toolchain is sufficient to build it, including with `CGO_ENABLED=0`.

![A sample card rendered by Tinyshot](screenshot.png)

## Use it from Go

Add the module to your project.

```sh
go get github.com/Lakeshore-Labs/tinyshot
```

This program writes a 640 × 240 PNG to the current directory.

```go
package main

import (
	"context"
	"log"
	"os"

	"github.com/Lakeshore-Labs/tinyshot"
)

func main() {
	const html = `<!doctype html><body style="background:#15243c;color:white"><h1>Hello, Tinyshot!</h1></body>`
	data, err := tinyshot.RenderHTML(context.Background(), html, 640, 240)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("hello.png", data, 0644); err != nil {
		log.Fatal(err)
	}
}
```

`RenderHTML` works offline. Inline your styles and scripts, and embed images as data URLs. Each render starts with a fresh tab. Width and height are positive pixel counts, up to 16 million pixels in total. The renderer sets a 30-second context deadline and respects an earlier deadline supplied by the caller.

## Capture a trusted URL

```go
data, err := tinyshot.RenderURL(ctx, "https://example.org", 1280, 720)
```

The initial hostname can serve scripts, styles, images, and redirects. Pass additional asset hostnames as trailing arguments when a page uses a CDN. A hostname match permits any port. Each call starts a new browser session, so it has no access to a user's open tab or sign-in state. TinyBrowser runs scripts and processes pending requests before capturing the viewport. Pages that depend on browser-specific features or long-running interactions can render differently.

For applications that choose URLs on behalf of a user or model, configure a `tinyshot.Client` with an `http.RoundTripper` that enforces your outbound network policy. Its `RenderURL` method uses that transport for navigation, redirects, and assets. The default transport can reach addresses available to the Go process, including internal services.

## Use the CLI

```sh
go install github.com/Lakeshore-Labs/tinyshot/cmd/tinyshot@latest
tinyshot -out card.png page.html
tinyshot -width 1280 -height 720 -out site.png https://example.org
tinyshot -asset-hosts cdn.example.org,images.example.org -out site.png https://example.org
```

The executable is installed in `$(go env GOBIN)` when set, otherwise in the Go workspace's `bin` directory (usually `$HOME/go/bin`). Run `tinyshot -help` to list the flags.

## Build and test

From a checkout, the tests render the documented Go example and exercise live pages against local HTTP servers.

```sh
CGO_ENABLED=0 go test ./...
go vet ./...
go run ./cmd/tinyshot -out card.png testdata/card.html
```

## React and shadcn/ui example

See the [Fieldwork dashboard](examples/dashboard/README.md) for a runnable React fixture and desktop and narrow screenshots rendered by Tinyshot.

## License and component source

Tinyshot uses the [MIT license](LICENSE). It embeds the unmodified `dist/wasm/tinybrowser.component.wasm` from [@tinybrowser/wasm 0.0.16](https://www.npmjs.com/package/@tinybrowser/wasm/v/0.0.16) and runs it with [wazy](https://github.com/samyfodil/wazy). The [TinyBrowser source at v0.0.16](https://github.com/tinybrowser-dev/tinybrowser/tree/v0.0.16) includes the build inputs and [Cargo.lock](https://github.com/tinybrowser-dev/tinybrowser/blob/v0.0.16/Cargo.lock). See the upstream [notices](NOTICE) and [credits](CREDITS.md) for the bundled component.
