// Command tinybrowser-mcp serves one TinyBrowser tab to an agent as a Model Context Protocol server on standard
// input and output.
package main

import (
	"context"
	"flag"
	"log"
	"strings"

	"github.com/Lakeshore-Labs/tinybrowser-go"
	"github.com/Lakeshore-Labs/tinybrowser-go/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	hosts := flag.String("hosts", "", "comma-separated hostnames the browser may reach; none without it")
	flag.Parse()
	var allowed []string
	if *hosts != "" {
		allowed = strings.Split(*hosts, ",")
	}
	ctx := context.Background()
	b := mcpserver.New(tinybrowser.Client{}, allowed...)
	defer b.Close(ctx)
	if err := b.Server().Run(ctx, &mcp.StdioTransport{}); err != nil {
		log.Print(err)
	}
}
