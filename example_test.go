package tinyshot_test

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"log"

	"github.com/Lakeshore-Labs/tinyshot"
)

func ExampleRenderHTML() {
	data, err := tinyshot.RenderHTML(context.Background(),
		"<!doctype html><h1>Hello, Tinyshot!</h1>", 320, 180)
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
