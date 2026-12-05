package tinyshot

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"image/png"
	"time"

	"github.com/samyfodil/wazy"
	"github.com/samyfodil/wazy/component"
	"github.com/samyfodil/wazy/imports/wasip2"
)

const documentOrigin = "https://render.invalid/"

//go:embed tinybrowser.wasm
var browser []byte

// RenderHTML renders a self-contained document to a PNG. External requests
// are declined. The caller can set an earlier deadline on ctx.
func RenderHTML(ctx context.Context, html string, width, height uint32) ([]byte, error) {
	return render(ctx, html, "", width, height, nil)
}

func render(ctx context.Context, html, address string, width, height uint32, fetch *pageFetch) ([]byte, error) {
	if width == 0 || height == 0 || uint64(width)*uint64(height) > 16_000_000 {
		return nil, fmt.Errorf("invalid screenshot dimensions %dx%d", width, height)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	runtime := wazy.NewRuntimeWithConfig(ctx, wazy.NewRuntimeConfig().WithMemoryLimitPages(4096))
	defer runtime.Close(context.Background())

	options := append(hostImports(fetch), wasip2.With(wasip2.Config{})...)
	instance, err := component.Instantiate(ctx, runtime, browser, options...)
	if err != nil {
		return nil, fmt.Errorf("instantiate TinyBrowser: %w", err)
	}
	defer instance.Close(context.Background())

	const engine = "tinybrowser:browser/engine@0.8.0"
	call := func(method string, args ...component.Value) (component.Value, error) {
		values, err := instance.CallExport(ctx, engine, method, args...)
		if err != nil {
			return nil, fmt.Errorf("TinyBrowser %s: %w", method, err)
		}
		if len(values) != 1 {
			return nil, fmt.Errorf("TinyBrowser %s returned %d values", method, len(values))
		}
		if result, ok := values[0].(component.ResultValue); ok {
			if result.IsErr {
				return nil, fmt.Errorf("TinyBrowser %s: %v", method, result.Payload)
			}
			return result.Payload, nil
		}
		return values[0], nil
	}

	tab, err := call("[constructor]tab", documentOrigin, "")
	if err != nil {
		return nil, err
	}
	if _, err := call("[method]tab.set-viewport", tab, width, height); err != nil {
		return nil, err
	}
	if address != "" {
		if _, err := call("[method]tab.goto", tab, address); err != nil {
			return nil, err
		}
	} else if _, err := call("[method]tab.mount", tab, documentOrigin, html); err != nil {
		return nil, err
	}
	if err := settleTab(ctx, tab, call, fetch); err != nil {
		return nil, err
	}
	if fetch != nil {
		response, err := call("[method]tab.last-response", tab)
		if err != nil {
			return nil, err
		}
		fields, ok := response.([]component.Value)
		if !ok || len(fields) < 2 {
			return nil, fmt.Errorf("navigation did not load %s", address)
		}
		if status, ok := fields[1].(uint32); ok && status >= 400 {
			return nil, fmt.Errorf("navigation returned HTTP %d", status)
		}
	}

	value, err := call("[method]tab.screenshot", tab, []component.Value{
		uint64(0), width, height, nil, component.VariantValue{Disc: 0}, false,
	})
	if err != nil {
		return nil, err
	}
	data, err := component.ListOf[byte](value)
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

// TinyBrowser yields while a fetch or timer is pending. Give a live page
// a short window for its timers, while still completing queued requests.
func settleTab(ctx context.Context, tab component.Value, call func(string, ...component.Value) (component.Value, error), fetch *pageFetch) error {
	settle := time.Now().Add(2 * time.Second)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if fetch != nil && len(fetch.pending) != 0 {
			request := fetch.pending[0]
			fetch.pending = fetch.pending[1:]
			if _, err := call("complete-fetch", request[0], fetch.exchange(ctx, request)); err != nil {
				return err
			}
		}
		delay, err := call("[method]tab.step", tab)
		if err != nil {
			return err
		}
		if fetch != nil && len(fetch.pending) != 0 {
			continue
		}
		ms, timer := delay.(uint64)
		if !timer || (ms > 0 && (fetch == nil || time.Now().After(settle))) {
			break
		}
		if ms > 0 {
			timer := time.NewTimer(time.Duration(min(ms, 50)) * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return nil
}
