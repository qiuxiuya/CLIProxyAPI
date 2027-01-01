# Embedded Management Web UI

This directory holds the React source for the management panel that is bundled
into the CLIProxyAPI server binary. The build produces a single HTML file that is
embedded at [`internal/managementasset/assets/management.html`](internal/managementasset/assets/management.html)
and served at `/management.html`.

The panel includes built-in usage statistics backed by the server's embedded
SQLite store (see [`internal/usagestore`](internal/usagestore)), so no separate
Usage Service process is required.

## Development

```bash
npm ci
npm run dev          # Vite dev server
npm run type-check
npm run test
npm run lint
```

## Build

```bash
npm run build
cp dist/index.html ../internal/managementasset/assets/management.html
```

The `vite-plugin-singlefile` plugin inlines all scripts and styles into a single
`index.html`, which is what the Go server embeds and serves.

## CI

Release builds no longer rely on the manually committed
`internal/managementasset/assets/management.html`. Each workflow run builds the
panel with the composite action
[`.github/actions/build-management-panel`](../.github/actions/build-management-panel/action.yml)
(uploaded as the `management-panel` artifact), and every release job downloads
that artifact and overwrites `internal/managementasset/assets/management.html`
before `go build`, so all released binaries embed the same freshly built panel.

`pr-test-build` also runs the action before compiling so embedded assets are
always current during pull-request checks.
