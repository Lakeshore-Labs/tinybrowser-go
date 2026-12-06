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

	evaluations uint64 // Evaluate calls made, each one's number
}

// Open starts a fresh engine. Without hostnames the session is offline. Each
// supplied hostname permits HTTP and HTTPS on any port through c.Transport.
func (c Client) Open(ctx context.Context, hosts ...string) (*Session, error) {
	host := &pageFetch{
		hosts: slices.Clone(hosts),
		client: http.Client{
			Transport:     c.Transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	r := wazy.NewRuntimeWithConfig(ctx, wazy.NewRuntimeConfig().WithMemoryLimitPages(4096))
	b, err := browser.Instantiate(ctx, r, wasm, browser.Imports{Host: host}, wasip2.With(wasip2.Config{})...)
	if err != nil {
		r.Close(context.Background())
		return nil, err
	}
	return &Session{Engine: b.Engine(), instance: b, runtime: r, host: host}, nil
}

// SetPromptHandler sets the synchronous handler for alert, confirm, and prompt.
// A nil handler dismisses dialogs. The handler must not reenter the session.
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
// timers remain after a short settling period. The deadline is at most 30s.
func (s *Session) Wait(ctx context.Context, tab browser.Tab) error {
	_, err := s.wait(ctx, tab, 2*time.Second)
	return err
}

// WaitFor advances a tab as Wait does, for as long as settle while the page
// still has timers to run. It reports whether the tab went idle: an idle page
// has no request or timer left, so it changes only on new input.
func (s *Session) WaitFor(ctx context.Context, tab browser.Tab, settle time.Duration) (idle bool, err error) {
	return s.wait(ctx, tab, settle)
}

func (s *Session) wait(ctx context.Context, tab browser.Tab, timers time.Duration) (idle bool, err error) {
	if !s.Owns(tab) {
		return false, errors.New("TinyBrowser: tab belongs to a different session")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	owner, err := tab.Owner(ctx)
	if err != nil {
		return false, err
	}
	settle := time.Now().Add(timers)
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if i := s.host.next(owner); i >= 0 {
			req := s.host.pending[i]
			s.host.pending = slices.Delete(s.host.pending, i, i+1)
			if _, err := s.CompleteFetch(ctx, req.ID, s.host.exchange(ctx, req)); err != nil {
				return false, err
			}
		}
		delay, err := tab.Step(ctx)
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
