package tinybrowser

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"time"

	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
)

const documentOrigin = "https://render.invalid/"

// RenderHTML renders a self-contained document to a PNG. External requests
// are declined. The caller can set an earlier deadline on ctx.
func RenderHTML(ctx context.Context, html string, width, height uint32) ([]byte, error) {
	return Client{}.render(ctx, html, "", width, height, nil)
}

func (c Client) render(ctx context.Context, html, address string, width, height uint32, hosts []string) ([]byte, error) {
	if width == 0 || height == 0 || uint64(width)*uint64(height) > 16_000_000 {
		return nil, fmt.Errorf("invalid screenshot dimensions %dx%d", width, height)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	session, err := c.Open(ctx, hosts...)
	if err != nil {
		return nil, err
	}
	defer session.Close(context.Background())
	tab, err := browser.Unwrap(session.NewTab(ctx, documentOrigin, ""))
	if err != nil {
		return nil, err
	}
	if _, err := browser.Unwrap(tab.SetViewport(ctx, width, height)); err != nil {
		return nil, err
	}
	if address != "" {
		_, err = browser.Unwrap(tab.Goto(ctx, address))
	} else {
		_, err = browser.Unwrap(tab.Mount(ctx, documentOrigin, html))
	}
	if err != nil {
		return nil, err
	}
	// Offline snapshots capture the current document before future timers fire.
	if address == "" {
		_, err = session.wait(ctx, tab, 0, false)
	} else {
		err = session.Wait(ctx, tab)
	}
	if err != nil {
		return nil, err
	}
	if address != "" {
		res, err := tab.LastResponse(ctx)
		if err != nil {
			return nil, err
		}
		if res == nil {
			return nil, fmt.Errorf("navigation did not load %s", address)
		}
		if res.Status >= 400 {
			return nil, fmt.Errorf("navigation returned HTTP %d", res.Status)
		}
	}
	data, err := browser.Unwrap(tab.Screenshot(ctx, browser.ScreenshotRequest{Width: width, Height: height, Format: browser.ScreenshotFormatPng()}))
	if err != nil {
		return nil, err
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode TinyBrowser PNG: %w", err)
	}
	if config.Width != int(width) || config.Height != int(height) {
		return nil, fmt.Errorf("TinyBrowser rendered %dx%d, expected %dx%d", config.Width, config.Height, width, height)
	}
	return data, nil
}
