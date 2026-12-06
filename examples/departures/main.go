// Command departures switches directions on an offline timetable and prints the next trains.
package main

import (
	"context"
	_ "embed"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/Lakeshore-Labs/tinybrowser-go"
	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
)

//go:embed board.html
var board string

func main() {
	out := flag.String("out", "", "optionally save a PNG of each direction in this directory")
	flag.Parse()
	if err := run(context.Background(), *out); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, out string) error {
	if out != "" {
		if err := os.MkdirAll(out, 0755); err != nil {
			return err
		}
	}
	session, err := (tinybrowser.Client{}).Open(ctx)
	if err != nil {
		return err
	}
	defer session.Close(ctx)
	tab, err := browser.Unwrap(session.NewTab(ctx, "https://station.test/", ""))
	if err != nil {
		return err
	}
	if _, err := browser.Unwrap(tab.Mount(ctx, "https://station.test/", board)); err != nil {
		return err
	}
	const width, height = 500, 340
	if _, err := browser.Unwrap(tab.SetViewport(ctx, width, height)); err != nil {
		return err
	}
	readDeparture := func(filename string) error {
		if err := session.Wait(ctx, tab); err != nil {
			return err
		}
		next, err := browser.Unwrap(tab.EvalBounded(ctx,
			`document.querySelector('button[aria-pressed="true"]').textContent + ": " +
			 document.querySelector("#time").textContent + " to " + document.querySelector("#to").textContent`, 1000))
		if err != nil {
			return err
		}
		fmt.Println(next)
		if out == "" {
			return nil
		}
		data, err := browser.Unwrap(tab.Screenshot(ctx, browser.ScreenshotRequest{Width: width, Height: height}))
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(out, filename), data, 0644)
	}
	if err := readDeparture("eastbound.png"); err != nil {
		return err
	}
	if err := clickButton(ctx, tab, "Westbound"); err != nil {
		return err
	}
	return readDeparture("westbound.png")
}

// Use the accessible name and the engine's hit target so the example also
// works if the layout moves the button.
func clickButton(ctx context.Context, tab browser.Tab, name string) error {
	tree, err := browser.Unwrap(tab.AxTree(ctx, nil))
	if err != nil {
		return err
	}
	for _, node := range tree.Nodes {
		if node.Role != "button" || node.Name == nil || *node.Name != name {
			continue
		}
		box, err := browser.Unwrap(tab.NodeBox(ctx, node.Handle))
		if err != nil {
			return err
		}
		if box == nil {
			return fmt.Errorf("button %q has no bounding box", name)
		}
		point := browser.PointerEvent{X: box.X + box.Width/2, Y: box.Y + box.Height/2}
		for _, event := range []browser.InputEvent{browser.InputEventPointerDown(point), browser.InputEventPointerUp(point)} {
			if _, err := browser.Unwrap(tab.DispatchInput(ctx, event)); err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("button %q missing from accessibility tree", name)
}
