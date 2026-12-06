//go:build spike

package tinybrowser_test

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Lakeshore-Labs/tinybrowser-go"
	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/cdp"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
)

// socket is rod's connection over a session's DevTools connection.
type socket struct {
	d       *tinybrowser.DevTools
	sent    map[string]int
	bad     map[string]int
	shown   []int
	located map[int]bool
}

func (s socket) Send(data []byte) error {
	text := string(data)
	if i := strings.Index(text, `"method":"`); i >= 0 {
		rest := text[i+10:]
		method := rest[:strings.Index(rest, `"`)]
		s.sent[method]++
		if method == "DOM.getNodeForLocation" {
			var id int
			fmt.Sscanf(text[strings.Index(text, `"id":`)+5:], "%d", &id)
			s.located[id] = true
		}
	}
	return s.d.Send(context.Background(), text)
}

func (s socket) Read() ([]byte, error) {
	text, err := s.d.Receive(context.Background())
	var id int
	if i := strings.Index(text, `"id":`); i >= 0 {
		fmt.Sscanf(text[i+5:], "%d", &id)
	}
	// Chrome's answer to DOM.getNodeForLocation names the node by backendNodeId; the engine's has nodeId alone.
	if os.Getenv("BACKEND_ID") != "" && s.located[id] && !strings.Contains(text, "backendNodeId") {
		text = strings.Replace(text, `"nodeId":`, `"backendNodeId":`, 1)
	}
	if i := strings.Index(text, `wasn't found`); i >= 0 {
		s.bad[text[max(0, i-60):i+12]]++
	}
	return []byte(text), err
}

func TestRodDrivesTheEmbeddedEngine(t *testing.T) {
	s, err := (tinybrowser.Client{Transport: shopSite{}}).Open(t.Context(), "shop.test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := browser.Unwrap(s.NewTab(t.Context(), "about:blank", "")); err != nil {
		t.Fatal(err)
	}
	d, err := s.DevTools(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	sock := socket{d, map[string]int{}, map[string]int{}, []int{0}, map[int]bool{}}
	defer func() {
		fmt.Printf("RESULT rod sent: %v\nRESULT rod, not found by the engine: %v\n", sock.sent, sock.bad)
	}()
	var root, page *rod.Page
	step := func(name string, f func() error) bool {
		began := time.Now()
		if root != nil {
			page = root.Timeout(8 * time.Second)
		}
		done := make(chan error, 1)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					done <- fmt.Errorf("panic: %v", r)
				}
			}()
			done <- f()
		}()
		var err error
		select {
		case err = <-done:
		case <-time.After(20 * time.Second):
			err = fmt.Errorf("no answer in 20s")
		}
		fmt.Printf("RESULT rod %-22s %v (%.1fs)\n", name, map[bool]string{true: "ok", false: fmt.Sprint(err)}[err == nil], time.Since(began).Seconds())
		return err == nil
	}
	b := rod.New().Client(cdp.New().Start(sock)).NoDefaultDevice()
	if !step("connect", b.Connect) {
		return
	}
	if !step("attach to the tab", func() (err error) {
		pages, err := b.Pages()
		if err == nil && len(pages) == 0 {
			err = fmt.Errorf("no pages")
		}
		if err == nil {
			page = pages[0]
		}
		return err
	}) {
		return
	}
	root = page
	var shown, late, promised, heading, address string
	var shot []byte
	if !step("navigate", func() error { return page.Navigate("http://shop.test/") }) {
		return
	}
	step("wait load", page.WaitLoad)
	step("fill", func() error {
		el, err := page.Element("#q")
		if err != nil {
			return err
		}
		if err := el.SelectAllText(); err != nil {
			return err
		}
		return el.Input("paid orders")
	})
	step("select option", func() error {
		el, err := page.Element("#sort")
		if err != nil {
			return err
		}
		return el.Select([]string{"Oldest"}, true, rod.SelectorTypeText)
	})
	step("click button", func() error {
		el, err := page.Element("#apply")
		if err != nil {
			return err
		}
		return el.Click(proto.InputMouseButtonLeft, 1)
	})
	step("read text", func() (err error) {
		el, err := page.Element("#shown")
		if err == nil {
			shown, err = el.Text()
		}
		return err
	})
	step("wait for late element", func() (err error) {
		el, err := page.Element("#late") // retries until the element exists
		if err == nil {
			late, err = el.Text()
		}
		return err
	})
	step("press a key", func() error {
		el, err := page.Element("#q")
		if err != nil {
			return err
		}
		if err := el.Focus(); err != nil {
			return err
		}
		return page.Keyboard.Type(input.End, input.Backspace)
	})
	step("evaluate a promise", func() error {
		res, err := page.Eval(`() => new Promise(r => setTimeout(() => r(document.title + "!" + q.value), 300))`)
		if err == nil {
			promised = res.Value.Str()
		}
		return err
	})
	step("screenshot", func() (err error) {
		shot, err = page.Screenshot(false, &proto.PageCaptureScreenshot{Format: proto.PageCaptureScreenshotFormatPng})
		return err
	})
	step("click link, read new page", func() error {
		el, err := page.Element("#about")
		if err != nil {
			return err
		}
		if err := el.Click(proto.InputMouseButtonLeft, 1); err != nil {
			return err
		}
		h, err := page.Element("#h")
		if err != nil {
			return err
		}
		heading, err = h.Text()
		if info, ierr := page.Info(); ierr == nil {
			address = info.URL
		}
		return err
	})
	size, _ := png.DecodeConfig(bytes.NewReader(shot))
	fmt.Printf("RESULT rod values: shown=%q late=%q promised=%q heading=%q address=%q screenshot=%dx%d\n", shown, late, promised, heading, address, size.Width, size.Height)
}
