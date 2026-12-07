package tinybrowser

import (
	"context"
	_ "embed"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
	"github.com/samyfodil/wazy"
	"github.com/samyfodil/wazy/imports/wasip2"
)

//go:embed tinybrowser.wasm
var wasm []byte

// Session owns an embedded engine and its tabs and contexts. Serialize calls on
// one session, including Close. Independent sessions can be used concurrently.
type Session struct {
	browser.Engine
	instance *browser.Browser
	runtime  wazy.Runtime
	host     *pageFetch
}

// compiled holds the engine's compiled code, which every session of the process shares: compiling it is most of
// the time and memory of opening one.
var compiled = wazy.NewCompilationCache()

// Open starts a fresh engine. Without hostnames, and without c.AnyHost, the
// session is offline. Each supplied hostname permits HTTP and HTTPS on any port
// through c.Transport.
func (c Client) Open(ctx context.Context, hosts ...string) (*Session, error) {
	host := &pageFetch{
		hosts:   slices.Clone(hosts),
		anyHost: c.AnyHost,
		client: http.Client{
			Transport:     c.Transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	r := wazy.NewRuntimeWithConfig(ctx, wazy.NewRuntimeConfig().WithMemoryLimitPages(4096).WithCompilationCache(compiled))
	b, err := browser.Instantiate(ctx, r, wasm, browser.Imports{Host: host}, wasip2.With(wasip2.Config{})...)
	if err != nil {
		r.Close(context.Background())
		return nil, err
	}
	return &Session{Engine: b.Engine(), instance: b, runtime: r, host: host}, nil
}

// SetPromptHandler sets the synchronous handler for alert, confirm, and prompt.
// A nil handler dismisses dialogs. The handler must not reenter the session.
// It runs within an engine turn, whose context a caller's end does not cancel,
// so it bounds its own wait.
func (s *Session) SetPromptHandler(handler func(context.Context, uint64, browser.PromptKind, string, *string) (browser.PromptOutcome, error)) {
	s.host.prompt = handler
}

// Refused returns the hostnames this session's pages asked for and were refused, because they are not among
// those the session was opened with, and forgets them. A page whose image or script is missing may name its host
// here.
func (s *Session) Refused() []string {
	refused := s.host.refused
	s.host.refused = nil
	return refused
}

// Close releases all remaining tabs, contexts, and the runtime.
func (s *Session) Close(ctx context.Context) error {
	return errors.Join(s.instance.Close(ctx), s.runtime.Close(ctx))
}

// Wait advances a tab from this session, completing its network requests and
// running ready page tasks. It returns when the tab is idle or only future
// timers remain after a short settling period. A page still working after 30s
// is [ErrBusy]: the tab is as far as it got, and another Wait takes it further.
func (s *Session) Wait(ctx context.Context, tab browser.Tab) error {
	_, err := s.wait(ctx, tab, 2*time.Second, false)
	return err
}

// ErrBusy is Wait's error for a page that was still working at its limit.
var ErrBusy = errors.New("TinyBrowser: the page is still working after 30s")

// WaitFor advances a tab as Wait does, for as long as settle while the page
// still has timers to run. It reports whether the tab went idle: an idle page
// has no request or timer left, so it changes only on new input. ctx's end
// stops it between the engine's turns: a turn begun, and a request the page
// made, finish, so the session can be used again.
func (s *Session) WaitFor(ctx context.Context, tab browser.Tab, settle time.Duration) (idle bool, err error) {
	return s.wait(ctx, tab, settle, true)
}

// wait advances tab. A detached wait runs each engine turn and each request on a context ctx's end does not cancel,
// and checks ctx between them; any other runs them on ctx.
func (s *Session) wait(ctx context.Context, tab browser.Tab, timers time.Duration, detached bool) (idle bool, err error) {
	if !s.Owns(tab) {
		return false, errors.New("TinyBrowser: tab belongs to a different session")
	}
	// The limit and ctx are checked between the engine's turns, each of which the engine bounds itself. A detached
	// turn runs on turn, which ctx's end does not cut short: the engine does not run again after a turn ended part
	// way.
	turn := ctx
	if detached {
		turn = context.WithoutCancel(ctx)
	}
	busy := time.Now().Add(30 * time.Second)
	owner, err := tab.Owner(turn)
	if err != nil {
		return false, err
	}
	settle := time.Now().Add(timers)
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if time.Now().After(busy) {
			return false, ErrBusy
		}
		if i := s.host.next(owner); i >= 0 {
			req := s.host.pending[i]
			s.host.pending = slices.Delete(s.host.pending, i, i+1)
			if _, err := s.CompleteFetch(turn, req.ID, s.host.exchange(turn, req)); err != nil {
				return false, err
			}
		}
		delay, err := tab.Step(turn)
		if err != nil {
			return false, err
		}
		if s.host.next(owner) >= 0 {
			continue
		}
		if delay == nil || (*delay > 0 && time.Now().After(settle)) {
			return delay == nil, nil
		}
		if *delay > 0 {
			timer := time.NewTimer(time.Duration(min(*delay, 50)) * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return false, ctx.Err()
			case <-timer.C:
			}
		}
	}
}
