# React and shadcn/ui screenshot fixture

Fieldwork is a React dashboard with sample commerce data. It uses shadcn/ui Button, Card, and Badge components, Tailwind CSS, and Lucide icons. The dashboard includes date-range switching, sales and orders views, an order-status filter, and CSV export.

From the repository root, build the self-contained HTML and capture it with the `tinyshot` CLI.

```sh
npm --prefix examples/dashboard ci
npm --prefix examples/dashboard run build
CGO_ENABLED=0 go run ./cmd/tinyshot -width 1440 -height 1080 \
  -out examples/dashboard/dashboard.png examples/dashboard/dist/index.html
CGO_ENABLED=0 go run ./cmd/tinyshot -width 540 -height 1540 \
  -out examples/dashboard/dashboard-mobile.png examples/dashboard/dist/index.html
```

Node builds the fixture. The Go renderer then runs the bundled browser JavaScript inside TinyBrowser's WASM guest. The generated HTML contains an empty mount point, so the UI in the PNG comes from React executing in the guest.

[Desktop capture](dashboard.png) · [Narrow capture](dashboard-mobile.png)

The vendored components in `ui/` come from the [shadcn/ui New York registry](https://github.com/shadcn-ui/ui/tree/main/apps/v4/registry/new-york-v4/ui). Their imports were adjusted for this standalone fixture.
