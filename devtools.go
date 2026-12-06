package tinybrowser

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
)

// DevTools is a Chrome DevTools Protocol connection to the session's browser: the messages a client would send
// and receive over a WebSocket, as text. While it is open it runs the engine itself, so every other call on the
// session waits for it: nothing else advances the session's tabs.
type DevTools struct {
	session *Session
	conn    browser.CdpSession

	mu     sync.Mutex    // the engine runs one call at a time
	out    chan string   // messages for the client
	wake   chan struct{} // a message arrived: run now
	closed chan struct{}
	done   chan struct{} // the run loop has ended
	err    error         // why it ended, once done is closed
}

// DevTools opens a protocol connection for the whole browser, as a client that connects to a browser's endpoint
// has. Close it before the session.
func (s *Session) DevTools(ctx context.Context) (*DevTools, error) {
	conn, err := browser.Unwrap(s.NewCdpSession(ctx, nil))
	if err != nil {
		return nil, err
	}
	d := &DevTools{
		session: s, conn: conn, out: make(chan string, 4096),
		wake: make(chan struct{}, 1), closed: make(chan struct{}), done: make(chan struct{}),
	}
	go d.run(context.WithoutCancel(ctx))
	return d, nil
}

// Send gives the browser one protocol message.
func (d *DevTools) Send(ctx context.Context, message string) error {
	d.mu.Lock()
	_, err := browser.Unwrap(d.conn.HandleMessage(ctx, message))
	d.mu.Unlock()
	select {
	case d.wake <- struct{}{}:
	default:
	}
	return err
}

// Receive waits for the browser's next protocol message: an answer or an event.
func (d *DevTools) Receive(ctx context.Context) (string, error) {
	select {
	case message := <-d.out:
		return message, nil
	case <-d.done:
		return "", errors.Join(errors.New("TinyBrowser: the DevTools connection is closed"), d.err)
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// Close ends the connection.
func (d *DevTools) Close() error {
	select {
	case <-d.closed:
	default:
		close(d.closed)
	}
	<-d.done
	return d.conn.Drop(context.Background())
}

// run advances the engine until Close: it answers the page's requests, runs the tabs' and the connection's ready
// work, and hands the connection's messages to Receive, then rests until the next timer or message.
func (d *DevTools) run(ctx context.Context) {
	defer close(d.done)
	for {
		rest, err := d.turn(ctx)
		if err != nil {
			d.err = err
			return
		}
		timer := time.NewTimer(rest)
		select {
		case <-d.closed:
			timer.Stop()
			return
		case <-d.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// turn is one round of the engine's work, and how long until there is more.
func (d *DevTools) turn(ctx context.Context) (time.Duration, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	host := d.session.host
	for len(host.pending) > 0 {
		req := host.pending[0]
		host.pending = slices.Delete(host.pending, 0, 1)
		if _, err := d.session.CompleteFetch(ctx, req.ID, host.exchange(ctx, req)); err != nil {
			return 0, err
		}
	}
	tabs, err := d.session.Engine.Step(ctx)
	if err != nil {
		return 0, err
	}
	conn, err := d.conn.Step(ctx)
	if err != nil {
		return 0, err
	}
	messages, err := d.conn.TakeOutbound(ctx)
	if err != nil {
		return 0, err
	}
	for _, message := range messages {
		d.out <- message
	}
	rest := 20 * time.Millisecond // a request the page starts in a later turn is answered within this
	for _, next := range []*uint64{tabs, conn} {
		if next != nil {
			rest = min(rest, time.Duration(*next)*time.Millisecond)
		}
	}
	if len(host.pending) > 0 || len(messages) > 0 {
		rest = 0
	}
	return rest, nil
}
