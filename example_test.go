package tinybrowser_test

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"log"

	"github.com/Lakeshore-Labs/tinybrowser-go"
	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
)

func ExampleRenderHTML() {
	data, err := tinybrowser.RenderHTML(context.Background(),
		"<!doctype html><h1>Hello, TinyBrowser!</h1>", 320, 180)
	if err != nil {
		log.Fatal(err)
	}
	image, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d x %d\n", image.Width, image.Height)
	// Output: 320 x 180
}

// A tab keeps its JavaScript and DOM state until it is dropped or the session closes.
func ExampleClient_Open() {
	ctx := context.Background()
	session, err := (tinybrowser.Client{}).Open(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer session.Close(ctx)

	tab, err := browser.Unwrap(session.NewTab(ctx, "https://preview.test/",
		`<button onclick="this.textContent='Paid'">Filter</button>`))
	if err != nil {
		log.Fatal(err)
	}
	if err := session.Wait(ctx, tab); err != nil {
		log.Fatal(err)
	}
	if _, err := browser.Unwrap(tab.EvalBounded(ctx, `document.querySelector("button").click()`, 1000)); err != nil {
		log.Fatal(err)
	}
	if err := session.Wait(ctx, tab); err != nil {
		log.Fatal(err)
	}
	text, err := browser.Unwrap(tab.Text(ctx))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(text)
	// Output: Paid
}
