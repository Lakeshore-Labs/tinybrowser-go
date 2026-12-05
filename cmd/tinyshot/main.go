package main

import (
	"context"
	"flag"
	"log"
	"os"
	"strings"

	"github.com/Lakeshore-Labs/tinybrowser-go"
)

func main() {
	width := flag.Uint("width", 640, "viewport width")
	height := flag.Uint("height", 240, "viewport height")
	output := flag.String("out", "screenshot.png", "output PNG path")
	hosts := flag.String("asset-hosts", "", "comma-separated additional URL asset hostnames")
	flag.Parse()
	if flag.NArg() != 1 || *width > 16000000 || *height > 16000000 {
		log.Fatal("usage: tinyshot [-width 640] [-height 240] [-out screenshot.png] page.html|URL")
	}
	var data []byte
	var err error
	input := flag.Arg(0)
	if strings.HasPrefix(input, "https://") || strings.HasPrefix(input, "http://") {
		data, err = tinybrowser.RenderURL(context.Background(), input, uint32(*width), uint32(*height), strings.Split(*hosts, ",")...)
	} else {
		html, readErr := os.ReadFile(input)
		if readErr != nil {
			log.Fatal(readErr)
		}
		data, err = tinybrowser.RenderHTML(context.Background(), string(html), uint32(*width), uint32(*height))
	}
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*output, data, 0644); err != nil {
		log.Fatal(err)
	}
}
