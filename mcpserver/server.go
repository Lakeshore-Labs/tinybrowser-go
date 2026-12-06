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
	"time"
	"unicode/utf8"

	"github.com/Lakeshore-Labs/tinybrowser-go"
	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The viewport of the tab, and so of a screenshot.
const width, height = 1280, 720

const (
	// evalMillis bounds the script a tool runs in the page, and evalWait a promise it returns.
	evalMillis = 5000
	evalWait   = 30 * time.Second
	// maxNodes is how much of a page one snapshot holds. A page such as an encyclopedia article has several
	// thousand elements, more than an agent reads at once.
	maxNodes = 1000
	// settled is the page's property that holds each evaluated promise's outcome until evaluate reads it.
	settled = "__tinybrowser_settled"
)

// keys is each key that is not a character, by the name KeyboardEvent.key gives it, as the code point the engine
// takes it by: WebDriver's (W3C WebDriver, keyboard actions). A name sent as it is would be typed as text.
var keys = map[string]rune{
	"Backspace": 0xE003, "Tab": 0xE004, "Enter": 0xE006, "Escape": 0xE00C, "PageUp": 0xE00E, "PageDown": 0xE00F,
	"End": 0xE010, "Home": 0xE011, "ArrowLeft": 0xE012, "ArrowUp": 0xE013, "ArrowRight": 0xE014, "ArrowDown": 0xE015,
	"Insert": 0xE016, "Delete": 0xE017,
}

// Browser is one tab an agent drives. Its engine starts at the first navigation and holds memory until Close.
// Calls are serialized, so every server made from one Browser shares the tab.
type Browser struct {
	client tinybrowser.Client
	hosts  []string

	mu      sync.Mutex
	session *tinybrowser.Session
	tab     browser.Tab
	refs    map[string]browser.NodeHandle // the elements of the snapshots of the page
	logged  []string                      // the page's errors not yet told
	calls   uint64                        // evaluate calls made, each one's number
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
	b.session, b.refs, b.logged = nil, nil, nil
	return session.Close(ctx)
}

type (
	navigateInput struct {
		URL string `json:"url" jsonschema:"The absolute http or https address to open."`
	}
	snapshotInput struct {
		Ref string `json:"ref,omitempty" jsonschema:"An element's ref, for a snapshot of what that element holds; the whole page when omitted."`
	}
	refInput struct {
		Ref string `json:"ref" jsonschema:"The ref of the element, from a snapshot."`
	}
	typeInput struct {
		Ref    string `json:"ref" jsonschema:"The ref of the text field, from a snapshot."`
		Text   string `json:"text" jsonschema:"The text the field holds afterwards."`
		Submit bool   `json:"submit,omitempty" jsonschema:"Press Enter afterwards."`
	}
	selectInput struct {
		Ref   string `json:"ref" jsonschema:"The ref of the select, from a snapshot."`
		Value string `json:"value" jsonschema:"The option to choose, by its label or its value."`
	}
	keyInput struct {
		Key string `json:"key" jsonschema:"One character, or a key by its KeyboardEvent.key name: Enter, Tab, Escape, Backspace, Delete, Insert, Home, End, PageUp, PageDown, ArrowLeft, ArrowRight, ArrowUp or ArrowDown."`
	}
	waitInput struct {
		Text    string `json:"text,omitempty" jsonschema:"Text the page must show before the wait ends. Without it the wait ends when the page has nothing left to do."`
		Seconds int    `json:"seconds,omitempty" jsonschema:"The longest to wait: 10 when omitted, 60 at most."`
	}
	evaluateInput struct {
		Expression string `json:"expression" jsonschema:"JavaScript evaluated in the page."`
	}
	noInput struct{}
)

// Server is the browser's tools as an MCP server, for the caller to connect or run.
func (b *Browser) Server() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "tinybrowser"}, nil)
	const after = " It answers once the page's requests and ready scripts have run, with the page's new snapshot."
	mcp.AddTool(server, &mcp.Tool{Name: "navigate", Description: "Open an address in the tab." + after + " A snapshot is the page's accessibility tree, each element with a ref the other tools take."},
		tool(b, func(ctx context.Context, in navigateInput) (string, error) {
			if err := b.navigate(ctx, in.URL); err != nil {
				return "", err
			}
			return b.snapshot(ctx, nil)
		}))
	mcp.AddTool(server, &mcp.Tool{Name: "snapshot", Description: fmt.Sprintf("Return a snapshot of the page as it is now, or of one element of it. A snapshot holds at most %d elements and says when it stops short: an element's own snapshot shows what it holds.", maxNodes)},
		tool(b, func(ctx context.Context, in snapshotInput) (string, error) {
			if in.Ref == "" {
				return b.snapshot(ctx, nil)
			}
			root, err := b.node(in.Ref)
			if err != nil {
				return "", err
			}
			return b.snapshot(ctx, &root)
		}))
	mcp.AddTool(server, &mcp.Tool{Name: "click", Description: "Click an element." + after},
		tool(b, func(ctx context.Context, in refInput) (string, error) { return b.then(ctx, b.click(ctx, in.Ref)) }))
	mcp.AddTool(server, &mcp.Tool{Name: "type", Description: "Replace the text of a text field." + after},
		tool(b, func(ctx context.Context, in typeInput) (string, error) { return b.then(ctx, b.typeText(ctx, in)) }))
	mcp.AddTool(server, &mcp.Tool{Name: "select_option", Description: "Choose an option of a select." + after},
		tool(b, func(ctx context.Context, in selectInput) (string, error) { return b.then(ctx, b.selectOption(ctx, in)) }))
	mcp.AddTool(server, &mcp.Tool{Name: "press_key", Description: "Press a key on the focused element." + after},
		tool(b, func(ctx context.Context, in keyInput) (string, error) { return b.then(ctx, b.pressKey(ctx, in.Key)) }))
	mcp.AddTool(server, &mcp.Tool{Name: "wait_for", Description: "Wait for content that arrives late, such as data a page loads some seconds after it opens, and return the page's new snapshot. The other tools wait about two seconds for a page's timers."},
		tool(b, func(ctx context.Context, in waitInput) (string, error) {
			if err := b.waitFor(ctx, in); err != nil {
				return "", err
			}
			return b.snapshot(ctx, nil)
		}))
	mcp.AddTool(server, &mcp.Tool{Name: "evaluate", Description: "Evaluate JavaScript in the page and return its value: a string as it is, anything else as JSON, a Promise's once it resolves. The page's HTML is document.documentElement.outerHTML."},
		tool(b, b.evaluate))
	mcp.AddTool(server, &mcp.Tool{Name: "screenshot", Description: fmt.Sprintf("Capture the tab's %d by %d viewport as a PNG image.", width, height)},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, any, error) {
			b.mu.Lock()
			defer b.mu.Unlock()
			if b.session == nil {
				return nil, nil, errNoPage
			}
			data, err := browser.Unwrap(b.tab.Screenshot(ctx, browser.ScreenshotRequest{Width: width, Height: height, Format: browser.ScreenshotFormatPng()}))
			if err != nil {
				return nil, nil, b.failed(ctx, err)
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{Data: data, MIMEType: "image/png"}}}, nil, nil
		})
	return server
}

var errNoPage = errors.New("no page is open: call navigate first")

// tool is a tool whose answer is the text do returns, followed by the errors the page has logged since the last
// answer, so the first lines are always the tool's own.
func tool[In any](b *Browser, do func(context.Context, In) (string, error)) mcp.ToolHandlerFor[In, any] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, opens := any(in).(navigateInput); !opens && b.session == nil {
			return nil, nil, errNoPage
		}
		text, err := do(ctx, in)
		if err != nil {
			return nil, nil, b.failed(ctx, err)
		}
		b.drain(ctx)
		if len(b.logged) > 0 {
			text = strings.TrimSuffix(text, "\n") + "\n" + strings.Join(b.logged, "\n")
			b.logged = nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
	}
}

// failed is a tool's error as the caller is told it. A page that crashes the engine leaves it refusing every
// call after, so the engine is released and the caller told to open a page again, without the engine's trace.
func (b *Browser) failed(ctx context.Context, err error) error {
	if b.session == nil {
		return err
	}
	if _, dead := b.tab.IsClosed(ctx); dead == nil || ctx.Err() != nil {
		return err
	}
	session := b.session
	b.session, b.refs, b.logged = nil, nil, nil
	_ = session.Close(context.WithoutCancel(ctx))
	cause, _, _ := strings.Cut(err.Error(), "\n")
	return fmt.Errorf("the page crashed the browser, which is closed: navigate to open a page again (%s)", cause)
}

// then is the page's snapshot once it has finished the work an action that did not fail gave it.
func (b *Browser) then(ctx context.Context, err error) (string, error) {
	if err == nil {
		err = b.session.Wait(ctx, b.tab)
	}
	if err != nil {
		return "", err
	}
	return b.snapshot(ctx, nil)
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

// node is the element ref names, in the snapshots of the page.
func (b *Browser) node(ref string) (browser.NodeHandle, error) {
	handle, ok := b.refs[ref]
	if !ok {
		return handle, fmt.Errorf("no element %q in the page's snapshots: take a new snapshot", ref)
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
	return b.pressKey(ctx, "Enter")
}

func (b *Browser) selectOption(ctx context.Context, in selectInput) error {
	// The engine shows no list of a select's options to click in, so the option is chosen as a script chooses one.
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
	if code, named := keys[key]; named {
		key = string(code)
	} else if utf8.RuneCountInString(key) != 1 {
		return fmt.Errorf("no key %q: press one character, or a key the tool's description names", key)
	}
	return b.input(ctx, browser.InputEventKeyDown(browser.KeyEvent{Key: key}), browser.InputEventKeyUp(browser.KeyEvent{Key: key}))
}

// waitFor advances the page until it shows in.Text, or, without one, until it has nothing left to do.
func (b *Browser) waitFor(ctx context.Context, in waitInput) error {
	seconds := min(in.Seconds, 60)
	if seconds <= 0 {
		seconds = 10
	}
	until := time.Now().Add(time.Duration(seconds) * time.Second)
	for {
		idle, err := b.session.WaitFor(ctx, b.tab, 250*time.Millisecond)
		if err != nil {
			return err
		}
		if in.Text != "" {
			shown, err := browser.Unwrap(b.tab.Text(ctx))
			if err != nil {
				return err
			}
			if strings.Contains(shown, in.Text) {
				return nil
			}
		}
		late := !time.Now().Before(until)
		switch {
		case in.Text == "" && (idle || late):
			return nil
		case idle:
			return fmt.Errorf("the page does not show %q and has nothing left to do", in.Text)
		case late:
			return fmt.Errorf("the page did not show %q within %d seconds", in.Text, seconds)
		}
	}
}

// evaluate is the value of an expression, a promise's once it settles. The engine's own eval answers at once,
// with the value coerced to a string and a promise as "[object Promise]", so the page keeps the outcome and
// evaluate asks for it as the page runs. The engine's binding would tell it without asking, but a tab with a
// binding crashes the engine on some pages, Wikipedia's articles among them.
func (b *Browser) evaluate(ctx context.Context, in evaluateInput) (string, error) {
	b.calls++
	source, _ := json.Marshal(in.Expression)
	// Not enumerable, so a page that walks its window does not meet it.
	script := fmt.Sprintf(`if (!window.%[1]s) Object.defineProperty(window, %[1]q, {value: {}});
	(async () => (0, eval)(%[2]s))()
		.then(v => [false, typeof v === "string" ? v : JSON.stringify(v) ?? String(v)])
		.catch(e => [true, String(e)])
		.then(r => { window.%[1]s[%[3]d] = r })
	undefined`, settled, source, b.calls)
	if _, err := browser.Unwrap(b.tab.EvalBounded(ctx, script, evalMillis)); err != nil {
		return "", err
	}
	// The outcome, taken from the page; "" while there is none, also once the page has gone to another.
	take := fmt.Sprintf(`(held => { const r = held && held[%[2]d]; if (!r) return ""; delete held[%[2]d]; return JSON.stringify(r) })(window.%[1]s)`, settled, b.calls)
	until := time.Now().Add(evalWait)
	for {
		idle, err := b.session.WaitFor(ctx, b.tab, 100*time.Millisecond)
		if err != nil {
			return "", err
		}
		got, err := browser.Unwrap(b.tab.EvalBounded(ctx, take, evalMillis))
		if err != nil {
			return "", err
		}
		if got != "" {
			var failed bool
			var text string
			if err := json.Unmarshal([]byte(got), &[]any{&failed, &text}); err != nil {
				return "", err
			}
			if failed {
				return "", errors.New(text)
			}
			return text, nil
		}
		if idle {
			return "", errors.New("the expression's promise never settles: the page has nothing left to do")
		}
		if !time.Now().Before(until) {
			return "", fmt.Errorf("the expression's promise did not settle within %s", evalWait)
		}
	}
}

// drain takes the page's events since the last call: its uncaught exceptions and console errors, a line each
// for the next answer.
func (b *Browser) drain(ctx context.Context) {
	events, err := browser.Unwrap(b.tab.Events(ctx))
	if err != nil {
		return
	}
	for _, e := range events {
		if thrown, ok := e.Event.ExceptionThrown(); ok {
			b.logged = append(b.logged, fmt.Sprintf("Page error: %s (%s:%d)", thrown.Text, thrown.Filename, thrown.Line))
		}
		if logged, ok := e.Event.Console(); ok && logged.F0 == browser.ConsoleLevelError {
			b.logged = append(b.logged, "Console error: "+consoleText(logged.F1))
		}
	}
}

// consoleText is a console call's arguments as one line. The engine gives each as a JSON object: a primitive
// with its value, an object with its class alone.
func consoleText(arguments string) string {
	var args []struct {
		Type, ClassName string
		Value           json.RawMessage
	}
	if json.Unmarshal([]byte(arguments), &args) != nil {
		return arguments
	}
	parts := make([]string, len(args))
	for i, a := range args {
		var text string
		switch {
		case len(a.Value) > 0 && a.Value[0] == '"' && json.Unmarshal(a.Value, &text) == nil: // without its quotes
			parts[i] = text
		case len(a.Value) > 0:
			parts[i] = string(a.Value)
		case a.ClassName != "":
			parts[i] = a.ClassName
		default:
			parts[i] = a.Type
		}
	}
	return strings.Join(parts, " ")
}

// snapshot is the page as text: its title and address, then the accessibility tree under root, the whole page's
// when root is nil, a line for each element, indented under its parent, with the ref an action takes. The page's
// own snapshot replaces the refs of those before; an element's adds to them.
func (b *Browser) snapshot(ctx context.Context, root *browser.NodeHandle) (string, error) {
	title, err := browser.Unwrap(b.tab.Title(ctx))
	if err != nil {
		return "", err
	}
	address, err := browser.Unwrap(b.tab.URL(ctx))
	if err != nil {
		return "", err
	}
	tree, err := browser.Unwrap(b.tab.AxTree(ctx, &browser.AxTreeOptions{Root: root, IncludeText: true, MaxNodes: maxNodes}))
	if err != nil {
		return "", fresh(err)
	}
	nodes := make(map[uint64]browser.AxNode, len(tree.Nodes))
	for _, n := range tree.Nodes {
		nodes[n.Handle.Node] = n
	}
	if root == nil || b.refs == nil {
		b.refs = map[string]browser.NodeHandle{}
	}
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
		fmt.Fprintf(&out, "(The snapshot stops here, at %d elements, and the page has more. Take the snapshot of an element above by its ref to read what it holds, or read the page with evaluate.)\n", maxNodes)
	}
	return out.String(), nil
}
