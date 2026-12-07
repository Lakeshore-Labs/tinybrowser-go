// Package mcpserver serves one TinyBrowser tab as Model Context Protocol tools, so an agent can open a page, read
// it as an accessibility snapshot, act on the controls the snapshot names, and capture what the tab shows. The tab
// and its page state stay alive between calls. A call that has begun finishes even if its caller cancels it, within
// the engine's own limits, about a minute at most: the engine does not run again once a call of it is cut short.
//
// The tools are Playwright MCP's, by name and argument, and follow its snapshot-and-reference pattern: every result that changes the
// page ends with a fresh snapshot, and each control in it carries a ref an action takes.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Lakeshore-Labs/tinybrowser-go"
	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The viewport of the tab, and so of a screenshot.
const width, height = 1280, 720

const (
	// scriptMillis bounds the script a tool runs in the page.
	scriptMillis = 5000
	// maxNodes is how much of a page one snapshot holds. A page such as an encyclopedia article has several
	// thousand elements, more than an agent reads at once.
	maxNodes = 1000
)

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
	used    time.Time                     // when the last call gave the tab back
}

// New is a browser that reaches only hosts, through client's transport, as [tinybrowser.Client.Open] describes.
// Without hosts no page can load. The caller decides the network policy: the tools add none of their own.
func New(client tinybrowser.Client, hosts ...string) *Browser {
	return &Browser{client: client, hosts: slices.Clone(hosts)}
}

// Close releases the engine and the page. A later navigation starts a fresh one.
func (b *Browser) Close(ctx context.Context) error {
	return b.CloseIdle(ctx, 0)
}

// CloseIdle is Close, if no call has used the tab for idle: a host that releases an unused engine calls it from
// time to time, and a call under way or just made keeps the tab.
func (b *Browser) CloseIdle(ctx context.Context, idle time.Duration) error {
	switch {
	case idle == 0:
		b.mu.Lock()
	case !b.mu.TryLock(): // a call has the tab, so it is in use
		return nil
	}
	defer b.mu.Unlock()
	if b.session == nil || time.Since(b.used) < idle {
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
	// element names one element of the page, as Playwright's MCP server does: target is a ref from a snapshot or a
	// CSS selector, and element describes it for a person who approves the call.
	element struct {
		Target  string `json:"target" jsonschema:"Exact target element reference from the page snapshot, or a unique element selector"`
		Element string `json:"element,omitempty" jsonschema:"Human-readable element description used to obtain permission to interact with the element"`
	}
	snapshotInput struct {
		Target string `json:"target,omitempty" jsonschema:"Exact target element reference from the page snapshot, or a unique element selector: a snapshot of that element alone"`
	}
	typeInput struct {
		element
		Text   string `json:"text" jsonschema:"Text to type into the element"`
		Submit bool   `json:"submit,omitempty" jsonschema:"Whether to submit entered text (press Enter after)"`
	}
	selectInput struct {
		element
		Values []string `json:"values" jsonschema:"The option to select, by its label or its value: one, as this browser selects one option"`
	}
	keyInput struct {
		Key string `json:"key" jsonschema:"Name of the key to press or a character to generate: one character, or a key by its KeyboardEvent.key name: Enter, Tab, Escape, Backspace, Delete, Insert, Home, End, PageUp, PageDown, ArrowLeft, ArrowRight, ArrowUp or ArrowDown."`
	}
	waitInput struct {
		Text     string   `json:"text,omitempty" jsonschema:"The text to wait for"`
		TextGone string   `json:"textGone,omitempty" jsonschema:"The text to wait for to disappear"`
		Time     *float64 `json:"time,omitempty" jsonschema:"The time to wait in seconds, at most 60. When combined with text or textGone, serves as a timeout for them (10 when omitted). Without any of the three the wait ends when the page has nothing left to do."`
	}
	evaluateInput struct {
		Function string `json:"function" jsonschema:"() => { /* code */ }, or an expression"`
	}
	screenshotInput struct {
		Scale string `json:"scale,omitempty" jsonschema:"Accepted as Playwright's; this browser captures CSS pixels"`
	}
)

// Server is the browser's tools as an MCP server, for the caller to connect or run.
func (b *Browser) Server() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "tinybrowser"}, nil)
	const after = " It answers once the page's requests and ready scripts have run, with the page's new snapshot."
	// A host that asks a person before an agent's call need not ask for one that only reads the page.
	reads := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mcp.AddTool(server, &mcp.Tool{Name: "browser_navigate", Description: "Navigate to a URL." + after + " A snapshot is the page's accessibility tree, each element with a ref the other tools take, and after it the errors the page logged and the hosts it asked for that this browser may not reach."},
		tool(b, func(ctx context.Context, in navigateInput) (string, error) {
			return b.then(ctx, b.navigate(ctx, in.URL))
		}))
	mcp.AddTool(server, &mcp.Tool{Name: "browser_snapshot", Annotations: reads, Description: fmt.Sprintf("Return a snapshot of the page as it is now, or of one element of it. A snapshot holds at most %d elements and says when it stops short: an element's own snapshot shows what it holds.", maxNodes)},
		tool(b, func(ctx context.Context, in snapshotInput) (string, error) {
			if in.Target == "" {
				return b.snapshot(ctx, nil)
			}
			root, err := b.node(ctx, element{Target: in.Target})
			if err != nil {
				return "", err
			}
			return b.snapshot(ctx, &root)
		}))
	mcp.AddTool(server, &mcp.Tool{Name: "browser_click", Description: "Click an element." + after},
		tool(b, func(ctx context.Context, in element) (string, error) { return b.then(ctx, b.click(ctx, in)) }))
	mcp.AddTool(server, &mcp.Tool{Name: "browser_type", Description: "Replace the text of a text field." + after},
		tool(b, func(ctx context.Context, in typeInput) (string, error) { return b.then(ctx, b.typeText(ctx, in)) }))
	mcp.AddTool(server, &mcp.Tool{Name: "browser_select_option", Description: "Select an option in a dropdown." + after},
		tool(b, func(ctx context.Context, in selectInput) (string, error) { return b.then(ctx, b.selectOption(ctx, in)) }))
	mcp.AddTool(server, &mcp.Tool{Name: "browser_press_key", Description: "Press a key on the focused element." + after},
		tool(b, func(ctx context.Context, in keyInput) (string, error) { return b.then(ctx, b.pressKey(ctx, in.Key)) }))
	mcp.AddTool(server, &mcp.Tool{Name: "browser_wait_for", Description: "Wait for content that arrives late, such as data a page loads some seconds after it opens, and return the page's new snapshot. The other tools wait about two seconds for a page's timers."},
		func(caller context.Context, _ *mcp.CallToolRequest, in waitInput) (*mcp.CallToolResult, any, error) {
			ctx, err := b.held(caller)
			if err != nil {
				return nil, nil, err
			}
			defer b.release()
			if b.session == nil {
				return nil, nil, errNoPage
			}
			if err := b.waitFor(ctx, caller, in); err != nil {
				return nil, nil, b.failed(ctx, err)
			}
			page, err := b.snapshot(ctx, nil)
			if err != nil {
				return nil, nil, b.failed(ctx, err)
			}
			return b.report(ctx, page), nil, nil
		})
	mcp.AddTool(server, &mcp.Tool{Name: "browser_evaluate", Description: "Evaluate JavaScript on the page: a function, called with no argument, or an expression. Its value, a Promise's once it resolves, is the answer as JSON and as structured content. The page's HTML is document.documentElement.outerHTML."},
		// The answer is the value alone: what the page logged waits for the next snapshot, as for a screenshot.
		func(ctx context.Context, _ *mcp.CallToolRequest, in evaluateInput) (*mcp.CallToolResult, any, error) {
			ctx, err := b.held(ctx)
			if err != nil {
				return nil, nil, err
			}
			defer b.release()
			if b.session == nil {
				return nil, nil, errNoPage
			}
			// The caller's code is an argument, not in any binding's scope, so it sees the page's own names.
			// A trailing semicolon ends a statement, not the argument it is put in.
			source := strings.TrimRight(strings.TrimSpace(in.Function), ";")
			value, err := b.session.EvaluateJSON(ctx, b.tab, `(v => typeof v === "function" ? v() : v)((`+source+`
))`)
			if err != nil {
				return nil, nil, b.failed(ctx, err)
			}
			// MCP's structured content is an object, so a value is wrapped as {"result": value}.
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(value)}}, StructuredContent: map[string]any{"result": value}}, nil, nil
		})
	mcp.AddTool(server, &mcp.Tool{Name: "browser_take_screenshot", Annotations: reads, Description: fmt.Sprintf("Take a screenshot of the tab's %d by %d viewport as a PNG image. Use browser_snapshot for actions.", width, height)},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ screenshotInput) (*mcp.CallToolResult, any, error) {
			ctx, err := b.held(ctx)
			if err != nil {
				return nil, nil, err
			}
			defer b.release()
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

// snapshotRef is how a snapshot names an element (snapshot).
var snapshotRef = regexp.MustCompile(`^e[0-9]+$`)

var errNoPage = errors.New("no page is open: call browser_navigate first")

// held takes the tab for one call, which unlocks it. The engine does not run again after a call of it is cut
// short, so a call that has the tab runs on the context returned, which outlives its caller's cancellation; a call
// cancelled while it waited for the tab does nothing.
func (b *Browser) held(ctx context.Context) (context.Context, error) {
	b.mu.Lock()
	if err := ctx.Err(); err != nil {
		b.mu.Unlock()
		return nil, err
	}
	return context.WithoutCancel(ctx), nil
}

// release gives the tab back at the end of a call, which is when the tab was last used.
func (b *Browser) release() {
	b.used = time.Now()
	b.mu.Unlock()
}

// tool is a tool whose answer is the text do returns, reported.
func tool[In any](b *Browser, do func(context.Context, In) (string, error)) mcp.ToolHandlerFor[In, any] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		ctx, err := b.held(ctx)
		if err != nil {
			return nil, nil, err
		}
		defer b.release()
		if _, opens := any(in).(navigateInput); !opens && b.session == nil {
			return nil, nil, errNoPage
		}
		text, err := do(ctx, in)
		if err != nil {
			return nil, nil, b.failed(ctx, err)
		}
		return b.report(ctx, text), nil, nil
	}
}

// report is text and, in a second content item, the errors the page has logged since the last report.
func (b *Browser) report(ctx context.Context, text string) *mcp.CallToolResult {
	b.drain(ctx)
	if refused := b.session.Refused(); len(refused) > 0 {
		b.logged = append(b.logged, "Not loaded: the page asked for hosts this browser may not reach: "+strings.Join(refused, ", "))
	}
	content := []mcp.Content{&mcp.TextContent{Text: text}}
	if len(b.logged) > 0 {
		content = append(content, &mcp.TextContent{Text: strings.Join(b.logged, "\n")})
		b.logged = nil
	}
	return &mcp.CallToolResult{Content: content}
}

// failed is a tool's error as the caller is told it. A page that crashes the engine leaves it refusing every
// call after, so the engine is released and the caller told to open a page again, without the engine's trace.
func (b *Browser) failed(ctx context.Context, err error) error {
	if b.session == nil {
		return err
	}
	if _, dead := b.tab.IsClosed(ctx); dead == nil {
		return err
	}
	session := b.session
	b.session, b.refs, b.logged = nil, nil, nil
	_ = session.Close(ctx)
	cause, _, _ := strings.Cut(err.Error(), "\n")
	return fmt.Errorf("the page crashed the browser, which is closed: navigate to open a page again (%s)", cause)
}

// then is the page's snapshot once it has finished the work an action that did not fail gave it. A page still
// working at Wait's limit is shown as far as it got, and says so.
func (b *Browser) then(ctx context.Context, err error) (string, error) {
	if err == nil {
		err = b.session.Wait(ctx, b.tab)
	}
	busy := errors.Is(err, tinybrowser.ErrBusy)
	if err != nil && !busy {
		return "", err
	}
	page, err := b.snapshot(ctx, nil)
	if err == nil && busy {
		page += "(The page was still working when this snapshot was taken. browser_wait_for lets it go on.)\n"
	}
	return page, err
}

func (b *Browser) navigate(ctx context.Context, address string) error {
	if b.session == nil {
		session, err := b.client.Open(ctx, b.hosts...)
		if err != nil {
			return err
		}
		tab, err := browser.Unwrap(session.NewTab(ctx, "about:blank", ""))
		if err == nil {
			_, err = browser.Unwrap(tab.SetViewport(ctx, width, height))
		}
		if err != nil {
			return errors.Join(err, session.Close(ctx))
		}
		b.session, b.tab = session, tab
	}
	// The events before this navigation are not its own.
	b.drain(ctx)
	if _, err := browser.Unwrap(b.tab.Goto(ctx, address)); err != nil {
		return err
	}
	// The document itself arrives within the wait's short settling time; what a busy page still does, then waits for.
	if _, err := b.session.WaitFor(ctx, b.tab, 0); err != nil && !errors.Is(err, tinybrowser.ErrBusy) {
		return err
	}
	// A navigation that fails leaves the page before it, and its response, in place.
	if b.drain(ctx) {
		return fmt.Errorf("%s did not load", address)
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

// node is the element in names: by its ref, one of the page's snapshots', or by its selector, the first the page
// has now.
// node is the element target names: a ref of the page's snapshots, or else the one element a CSS selector matches.
func (b *Browser) node(ctx context.Context, in element) (browser.NodeHandle, error) {
	if handle, ok := b.refs[in.Target]; ok {
		return handle, nil
	}
	if snapshotRef.MatchString(in.Target) { // a ref of a page gone, not a selector of an element named e42
		return browser.NodeHandle{}, fmt.Errorf("no element %q in the page's snapshots: take a new browser_snapshot", in.Target)
	}
	found, err := browser.Unwrap(b.tab.QuerySelectorAll(ctx, nil, in.Target))
	if err != nil {
		return browser.NodeHandle{}, fmt.Errorf("%q is no ref of the page's snapshots and no selector: take a new browser_snapshot (%w)", in.Target, err)
	}
	switch len(found) {
	case 0:
		return browser.NodeHandle{}, fmt.Errorf("no element is %q: take a new browser_snapshot", in.Target)
	case 1:
		return found[0], nil
	}
	return browser.NodeHandle{}, fmt.Errorf("%d elements match %q: name one by its ref or a selector that matches it alone", len(found), in.Target)
}

// fresh tells the caller what to do about an element that has gone since the snapshot.
func fresh(err error) error {
	if gone := (browser.DomError{}); errors.As(err, &gone) && gone.Case != browser.DomErrorCaseFailed {
		return fmt.Errorf("%w: the page changed, take a new browser_snapshot", err)
	}
	return err
}

func (b *Browser) click(ctx context.Context, in element) error {
	handle, err := b.node(ctx, in)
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
		return fmt.Errorf("element %q is not displayed", in.Target)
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

// focused focuses the element in names and runs script, a function of the focused element, in the page.
func (b *Browser) focused(ctx context.Context, in element, script string) (string, error) {
	handle, err := b.node(ctx, in)
	if err != nil {
		return "", err
	}
	if _, err := browser.Unwrap(b.tab.FocusNode(ctx, handle)); err != nil {
		return "", fresh(err)
	}
	return browser.Unwrap(b.tab.EvalBounded(ctx, "("+script+")(document.activeElement)", scriptMillis))
}

func (b *Browser) typeText(ctx context.Context, in typeInput) error {
	// The engine inserts at the caret, so what the field holds is selected first.
	if _, err := b.focused(ctx, in.element, `e => { if (e && e.select) e.select() }`); err != nil {
		return err
	}
	if err := b.input(ctx, browser.InputEventInsertText(in.Text)); err != nil || !in.Submit {
		return err
	}
	return b.pressKey(ctx, "Enter")
}

func (b *Browser) selectOption(ctx context.Context, in selectInput) error {
	// The engine shows no list of a select's options to click in, so the option is chosen as a script chooses one.
	if len(in.Values) != 1 {
		return errors.New("give one value: this browser selects one option")
	}
	value, _ := json.Marshal(in.Values[0])
	chosen, err := b.focused(ctx, in.element, `e => {
		const option = [...(e && e.options || [])].find(o => o.label === `+string(value)+` || o.value === `+string(value)+`)
		if (!option) return false
		e.value = option.value
		e.dispatchEvent(new Event('input', {bubbles: true}))
		e.dispatchEvent(new Event('change', {bubbles: true}))
		return true
	}`)
	if err == nil && chosen != "true" {
		err = fmt.Errorf("element %q has no option %q", in.Target, in.Values[0])
	}
	return err
}

func (b *Browser) pressKey(ctx context.Context, name string) error {
	key, err := browser.Key(name)
	if err != nil {
		return fmt.Errorf("%w: press one character, or a key the tool's description names", err)
	}
	return b.input(ctx, browser.InputEventKeyDown(key), browser.InputEventKeyUp(key))
}

// waitFor advances the page as Playwright MCP's wait does: until it shows in.Text or no longer shows in.TextGone,
// whichever comes first, within in.Time; for in.Time alone, for that long; without any, until it has nothing left
// to do. The engine runs on ctx, which outlives the call; caller's end stops a wait between engine turns.
func (b *Browser) waitFor(ctx, caller context.Context, in waitInput) error {
	limit := 10 * time.Second
	if in.Time != nil {
		if *in.Time < 0 {
			return errors.New("time is a number of seconds, not negative")
		}
		limit = time.Duration(min(*in.Time, 60) * float64(time.Second))
	}
	until := time.Now().Add(limit)
	// The session checks the wait's end, its deadline or its caller's, between the engine's turns and finishes a
	// turn begun.
	waiting, stop := context.WithDeadline(caller, until)
	defer stop()
	text := in.Text != "" || in.TextGone != ""
	shows := func() (bool, error) {
		shown, err := browser.Unwrap(b.tab.Text(ctx))
		if err != nil {
			return false, err
		}
		// As Playwright's getByText matches a string: whitespace collapsed, case ignored.
		shown = plain(shown)
		return in.Text != "" && strings.Contains(shown, plain(in.Text)) || in.TextGone != "" && !strings.Contains(shown, plain(in.TextGone)), nil
	}
	for {
		if text { // the page as it is, before it is advanced
			if met, err := shows(); err != nil || met {
				return err
			}
		}
		idle, err := b.session.WaitFor(waiting, b.tab, min(250*time.Millisecond, max(time.Until(until), 0)))
		switch {
		case caller.Err() != nil:
			return caller.Err()
		case err != nil && !errors.Is(err, tinybrowser.ErrBusy) && !errors.Is(err, context.DeadlineExceeded):
			return err
		}
		late := !time.Now().Before(until)
		if text {
			if met, err := shows(); err != nil || met {
				return err
			}
		}
		switch {
		case !text && (late || idle && in.Time == nil):
			return nil
		case !text && idle:
			// A page with nothing to do is waited on for the time asked, as Playwright's wait for time is.
			select {
			case <-caller.Done():
				return caller.Err()
			case <-time.After(time.Until(until)):
			}
		case idle:
			return errors.New("the page does not show what was waited for and has nothing left to do")
		case late:
			return fmt.Errorf("the page did not show what was waited for within %v", limit)
		}
	}
}

// drain takes the page's events since the last call: its uncaught exceptions and console errors, a line each
// for the next answer. It reports whether a navigation failed among them.
func (b *Browser) drain(ctx context.Context) (failed bool) {
	events, err := browser.Unwrap(b.tab.Events(ctx))
	if err != nil {
		return false
	}
	for _, e := range events {
		if _, ok := e.Event.NavigationFailed(); ok {
			failed = true
		}
		if thrown, ok := e.Event.ExceptionThrown(); ok {
			b.logged = append(b.logged, fmt.Sprintf("Page error: %s (%s:%d)", thrown.Text, thrown.Filename, thrown.Line))
		}
		if logged, ok := e.Event.Console(); ok && logged.F0 == browser.ConsoleLevelError {
			b.logged = append(b.logged, "Console error: "+consoleText(logged.F1))
		}
	}
	return failed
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
		fmt.Fprintf(&out, "(The snapshot stops here, at %d elements, and the page has more. Take the snapshot of one element, by its ref or by a selector such as main, to read what it holds.)\n", maxNodes)
	}
	return out.String(), nil
}

// plain is text as Playwright compares it: its words, one space apart, in lower case.
func plain(text string) string { return strings.ToLower(strings.Join(strings.Fields(text), " ")) }
