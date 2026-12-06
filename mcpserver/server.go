// Package mcpserver serves one TinyBrowser tab as Model Context Protocol tools, so an agent can open a page, read
// it as an accessibility snapshot, act on the controls the snapshot names, and capture what the tab shows. The tab
// and its page state stay alive between calls.
//
// The tools follow the snapshot-and-reference pattern of Playwright's MCP server: every result that changes the
// page ends with a fresh snapshot, and each control in it carries a ref an action takes.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Lakeshore-Labs/tinybrowser-go"
	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The viewport of the tab, and so of a screenshot.
const width, height = 1280, 720

// evalMillis bounds a script the caller or a tool runs in the page.
const evalMillis = 5000

// Browser is one tab an agent drives. Its engine starts at the first navigation and holds memory until Close.
// Calls are serialized, so every server made from one Browser shares the tab.
type Browser struct {
	client tinybrowser.Client
	hosts  []string

	mu      sync.Mutex
	session *tinybrowser.Session
	tab     browser.Tab
	refs    map[string]browser.NodeHandle // the controls of the last snapshot
}

// New is a browser that reaches only hosts, through client's transport, as [tinybrowser.Client.Open] describes.
// Without hosts no page can load. The caller decides the network policy: the tools add none of their own.
func New(client tinybrowser.Client, hosts ...string) *Browser {
	return &Browser{client: client, hosts: slices.Clone(hosts)}
}

// Close releases the engine and the page. A later navigation starts a fresh one.
func (b *Browser) Close(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session == nil {
		return nil
	}
	session := b.session
	b.session, b.refs = nil, nil
	return session.Close(ctx)
}

type (
	navigateInput struct {
		URL string `json:"url" jsonschema:"The absolute http or https address to open."`
	}
	refInput struct {
		Ref string `json:"ref" jsonschema:"The ref of the element, from the last snapshot."`
	}
	typeInput struct {
		Ref    string `json:"ref" jsonschema:"The ref of the text field, from the last snapshot."`
		Text   string `json:"text" jsonschema:"The text the field holds afterwards."`
		Submit bool   `json:"submit,omitempty" jsonschema:"Submit the field's form afterwards, as Enter does."`
	}
	selectInput struct {
		Ref   string `json:"ref" jsonschema:"The ref of the select, from the last snapshot."`
		Value string `json:"value" jsonschema:"The option to choose, by its label or its value."`
	}
	keyInput struct {
		Key string `json:"key" jsonschema:"The key as KeyboardEvent.key names it, such as Enter, Tab, Escape, ArrowDown or a."`
	}
	evaluateInput struct {
		Expression string `json:"expression" jsonschema:"JavaScript evaluated in the page. Its value is returned as text."`
	}
	noInput struct{}
)

// Server is the browser's tools as an MCP server, for the caller to connect or run.
func (b *Browser) Server() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "tinybrowser"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "navigate", Description: "Open an address in the tab and return a snapshot of the page: its accessibility tree, each element with a ref."},
		act(b, func(ctx context.Context, in navigateInput) (string, error) { return "", b.navigate(ctx, in.URL) }, true))
	mcp.AddTool(server, &mcp.Tool{Name: "snapshot", Description: "Return a snapshot of the page as it is now."},
		act(b, func(context.Context, noInput) (string, error) { return "", nil }, true))
	mcp.AddTool(server, &mcp.Tool{Name: "click", Description: "Click an element and return the page's new snapshot."},
		act(b, func(ctx context.Context, in refInput) (string, error) { return "", b.click(ctx, in.Ref) }, true))
	mcp.AddTool(server, &mcp.Tool{Name: "type", Description: "Replace the text of a text field and return the page's new snapshot."},
		act(b, func(ctx context.Context, in typeInput) (string, error) { return "", b.typeText(ctx, in) }, true))
	mcp.AddTool(server, &mcp.Tool{Name: "select_option", Description: "Choose an option of a select and return the page's new snapshot."},
		act(b, func(ctx context.Context, in selectInput) (string, error) { return "", b.selectOption(ctx, in) }, true))
	mcp.AddTool(server, &mcp.Tool{Name: "press_key", Description: "Press a key on the focused element and return the page's new snapshot."},
		act(b, func(ctx context.Context, in keyInput) (string, error) { return "", b.pressKey(ctx, in.Key) }, true))
	mcp.AddTool(server, &mcp.Tool{Name: "evaluate", Description: "Evaluate JavaScript in the page and return its value."},
		act(b, func(ctx context.Context, in evaluateInput) (string, error) {
			return browser.Unwrap(b.tab.EvalBounded(ctx, in.Expression, evalMillis))
		}, false))
	mcp.AddTool(server, &mcp.Tool{Name: "screenshot", Description: fmt.Sprintf("Capture the tab's %d by %d viewport as a PNG image.", width, height)},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, any, error) {
			b.mu.Lock()
			defer b.mu.Unlock()
			if b.session == nil {
				return nil, nil, errNoPage
			}
			data, err := browser.Unwrap(b.tab.Screenshot(ctx, browser.ScreenshotRequest{Width: width, Height: height, Format: browser.ScreenshotFormatPng()}))
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{Data: data, MIMEType: "image/png"}}}, nil, nil
		})
	return server
}

var errNoPage = errors.New("no page is open: call navigate first")

// act is a tool that does one thing to the page, lets the page finish its work, and answers with what do returned,
// the errors the page logged meanwhile and, when snapshot is set, the page as it is now.
func act[In any](b *Browser, do func(context.Context, In) (string, error), snapshot bool) mcp.ToolHandlerFor[In, any] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, opens := any(in).(navigateInput); !opens && b.session == nil {
			return nil, nil, errNoPage
		}
		said, err := do(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		if err := b.session.Wait(ctx, b.tab); err != nil {
			return nil, nil, err
		}
		out := []string{}
		if said != "" {
			out = append(out, said)
		}
		if logged := b.pageErrors(ctx); logged != "" {
			out = append(out, logged)
		}
		if snapshot {
			page, err := b.snapshot(ctx)
			if err != nil {
				return nil, nil, err
			}
			out = append(out, page)
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Join(out, "\n")}}}, nil, nil
	}
}

func (b *Browser) navigate(ctx context.Context, address string) error {
	if b.session == nil {
		// The engine outlives the call that starts it.
		session, err := b.client.Open(context.WithoutCancel(ctx), b.hosts...)
		if err != nil {
			return err
		}
		tab, err := browser.Unwrap(session.NewTab(ctx, "about:blank", ""))
		if err == nil {
			_, err = browser.Unwrap(tab.SetViewport(ctx, width, height))
		}
		if err != nil {
			return errors.Join(err, session.Close(context.WithoutCancel(ctx)))
		}
		b.session, b.tab = session, tab
	}
	if _, err := browser.Unwrap(b.tab.Goto(ctx, address)); err != nil {
		return err
	}
	if err := b.session.Wait(ctx, b.tab); err != nil {
		return err
	}
	res, err := b.tab.LastResponse(ctx)
	if err != nil {
		return err
	}
	if res == nil || res.URL == "about:blank" {
		return fmt.Errorf("%s did not load: its host may not be one this browser reaches", address)
	}
	return nil
}

// node is the element ref names, in the last snapshot.
func (b *Browser) node(ref string) (browser.NodeHandle, error) {
	handle, ok := b.refs[ref]
	if !ok {
		return handle, fmt.Errorf("no element %q in the last snapshot: take a new snapshot", ref)
	}
	return handle, nil
}

// fresh tells the caller what to do about an element that has gone since the snapshot.
func fresh(err error) error {
	if gone := (browser.DomError{}); errors.As(err, &gone) && gone.Case != browser.DomErrorCaseFailed {
		return fmt.Errorf("%w: the page changed, take a new snapshot", err)
	}
	return err
}

func (b *Browser) click(ctx context.Context, ref string) error {
	handle, err := b.node(ref)
	if err != nil {
		return err
	}
	if _, err := browser.Unwrap(b.tab.ScrollIntoView(ctx, handle)); err != nil {
		return fresh(err)
	}
	box, err := browser.Unwrap(b.tab.NodeBox(ctx, handle))
	if err != nil {
		return fresh(err)
	}
	if box == nil {
		return fmt.Errorf("element %q is not displayed", ref)
	}
	at := browser.PointerEvent{X: box.X + box.Width/2, Y: box.Y + box.Height/2}
	return b.input(ctx, browser.InputEventPointerMove(at), browser.InputEventPointerDown(at), browser.InputEventPointerUp(at))
}

func (b *Browser) input(ctx context.Context, events ...browser.InputEvent) error {
	for _, event := range events {
		if _, err := browser.Unwrap(b.tab.DispatchInput(ctx, event)); err != nil {
			return err
		}
	}
	return nil
}

// focused focuses the element ref names and runs script, a function of the focused element, in the page.
func (b *Browser) focused(ctx context.Context, ref, script string) (string, error) {
	handle, err := b.node(ref)
	if err != nil {
		return "", err
	}
	if _, err := browser.Unwrap(b.tab.FocusNode(ctx, handle)); err != nil {
		return "", fresh(err)
	}
	return browser.Unwrap(b.tab.EvalBounded(ctx, "("+script+")(document.activeElement)", evalMillis))
}

func (b *Browser) typeText(ctx context.Context, in typeInput) error {
	// The engine inserts at the caret, so what the field holds is selected first.
	if _, err := b.focused(ctx, in.Ref, `e => { if (e && e.select) e.select() }`); err != nil {
		return err
	}
	if err := b.input(ctx, browser.InputEventInsertText(in.Text)); err != nil || !in.Submit {
		return err
	}
	// The engine does not submit a form on Enter, so a field in a form submits it; any other gets the key.
	submitted, err := browser.Unwrap(b.tab.EvalBounded(ctx, `(e => { if (!e || !e.form) return false; e.form.requestSubmit(); return true })(document.activeElement)`, evalMillis))
	if err != nil || submitted == "true" {
		return err
	}
	return b.pressKey(ctx, "Enter")
}

func (b *Browser) selectOption(ctx context.Context, in selectInput) error {
	value, _ := json.Marshal(in.Value)
	chosen, err := b.focused(ctx, in.Ref, `e => {
		const option = [...(e && e.options || [])].find(o => o.label === `+string(value)+` || o.value === `+string(value)+`)
		if (!option) return false
		e.value = option.value
		e.dispatchEvent(new Event('input', {bubbles: true}))
		e.dispatchEvent(new Event('change', {bubbles: true}))
		return true
	}`)
	if err == nil && chosen != "true" {
		err = fmt.Errorf("element %q has no option %q", in.Ref, in.Value)
	}
	return err
}

func (b *Browser) pressKey(ctx context.Context, key string) error {
	return b.input(ctx, browser.InputEventKeyDown(browser.KeyEvent{Key: key}), browser.InputEventKeyUp(browser.KeyEvent{Key: key}))
}

// pageErrors is the uncaught exceptions and console errors of the page since the last call, a line each.
func (b *Browser) pageErrors(ctx context.Context) string {
	events, err := browser.Unwrap(b.tab.Events(ctx))
	if err != nil {
		return ""
	}
	var lines []string
	for _, e := range events {
		if thrown, ok := e.Event.ExceptionThrown(); ok {
			lines = append(lines, fmt.Sprintf("Page error: %s (%s:%d)", thrown.Text, thrown.Filename, thrown.Line))
		}
		if logged, ok := e.Event.Console(); ok && logged.F0 == browser.ConsoleLevelError {
			var args []struct{ Value any }
			text := logged.F1
			if json.Unmarshal([]byte(logged.F1), &args) == nil {
				var parts []string
				for _, a := range args {
					parts = append(parts, fmt.Sprint(a.Value))
				}
				text = strings.Join(parts, " ")
			}
			lines = append(lines, "Console error: "+text)
		}
	}
	return strings.Join(lines, "\n")
}

// snapshot is the page as text: its title and address, then its accessibility tree, a line for each element,
// indented under its parent, with the ref an action takes. It replaces the refs of the snapshot before.
func (b *Browser) snapshot(ctx context.Context) (string, error) {
	title, err := browser.Unwrap(b.tab.Title(ctx))
	if err != nil {
		return "", err
	}
	address, err := browser.Unwrap(b.tab.URL(ctx))
	if err != nil {
		return "", err
	}
	tree, err := browser.Unwrap(b.tab.AxTree(ctx, &browser.AxTreeOptions{IncludeText: true}))
	if err != nil {
		return "", err
	}
	nodes := make(map[uint64]browser.AxNode, len(tree.Nodes))
	for _, n := range tree.Nodes {
		nodes[n.Handle.Node] = n
	}
	b.refs = map[string]browser.NodeHandle{}
	var out strings.Builder
	fmt.Fprintf(&out, "Page: %s\nAddress: %s\n", title, address)
	var write func(id uint64, depth int)
	write = func(id uint64, depth int) {
		n, ok := nodes[id]
		if !ok {
			return
		}
		name := ""
		if n.Name != nil {
			name = *n.Name
		}
		children := n.Children
		switch {
		case n.Ignored, n.Role == "RootWebArea", (n.Role == "generic" || n.Role == "none") && name == "":
			// Not a line of its own: what it holds stands where it would.
			depth--
		case n.Role == "StaticText":
			fmt.Fprintf(&out, "%s- text: %s\n", strings.Repeat("  ", depth), name)
		default:
			ref := "e" + strconv.FormatUint(id, 10)
			b.refs[ref] = n.Handle
			fmt.Fprintf(&out, "%s- %s", strings.Repeat("  ", depth), n.Role)
			if name != "" {
				fmt.Fprintf(&out, " %q", name)
			}
			for _, p := range n.Properties {
				if flag, ok := p.Value.Flag(); ok && flag && p.Name != "focusable" {
					fmt.Fprintf(&out, " [%s]", p.Name)
				} else if text, ok := p.Value.Text(); ok {
					fmt.Fprintf(&out, " [%s=%s]", p.Name, text)
				} else if level, ok := p.Value.Integer(); ok {
					fmt.Fprintf(&out, " [%s=%d]", p.Name, level)
				}
			}
			fmt.Fprintf(&out, " [ref=%s]", ref)
			if n.Value != nil && *n.Value != "" {
				fmt.Fprintf(&out, ": %s", *n.Value)
			}
			out.WriteByte('\n')
			// A name made of the element's own text says it already.
			if name != "" && !slices.ContainsFunc(children, func(c browser.NodeHandle) bool { return nodes[c.Node].Role != "StaticText" }) {
				children = nil
			}
		}
		for _, c := range children {
			write(c.Node, depth+1)
		}
	}
	if tree.Root != nil {
		write(tree.Root.Node, 0)
	}
	if tree.Truncated {
		out.WriteString("(The page has more elements than a snapshot holds.)\n")
	}
	return out.String(), nil
}
