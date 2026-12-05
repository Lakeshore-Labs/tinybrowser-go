# TinyBrowser screenshots in pure Go

`tinyshot.RenderHTML(ctx, html, width, height)` renders self-contained HTML to PNG bytes. The Go binary embeds the upstream TinyBrowser WASI component and runs it in-process with wazy. External network requests are disabled, so inline your CSS and use embedded assets.

```sh
CGO_ENABLED=0 go run ./cmd/tinyshot -out screenshot.png testdata/card.html
```

The embedded `tinybrowser.wasm` is the original component from `@tinybrowser/wasm` version 0.0.16. The build uses Go 1.25 or later. The component is already included, so the Go build needs no JavaScript tooling.

## Live pages

`tinyshot.RenderURL(ctx, url, width, height, assetHosts...)` navigates to a trusted URL. TinyBrowser handles cookies and redirects, and the Go host performs each HTTP exchange. The initial hostname and any explicit asset hostnames are permitted. Use caller-controlled destinations and hostnames.

```sh
CGO_ENABLED=0 go run ./cmd/tinyshot -width 1440 -height 1000 -out go-playground.png https://go.dev/play/
CGO_ENABLED=0 go run ./cmd/tinyshot -width 1440 -height 1000 -out github.png \
  -asset-hosts github.githubassets.com,avatars.githubusercontent.com,raw.githubusercontent.com \
  https://github.com/tinybrowser-dev/tinybrowser
```

The integration test serves an external script that changes a page's background and checks the resulting PNG pixel.
