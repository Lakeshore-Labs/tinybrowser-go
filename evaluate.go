package tinybrowser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
)

// evaluateWait bounds how long Evaluate waits for an answer. The engine gives a promise 30 seconds itself.
const evaluateWait = 40 * time.Second

// Evaluate runs source in the main frame of a tab from this session and returns its value: a string as it is,
// anything else as JSON, and a promise's value once it settles, advancing the tab meanwhile as Wait does. A throw
// or a rejection is the error. A promise that has not settled after 30 seconds is an error too.
//
// It is the Chrome DevTools Protocol's Runtime.evaluate, which the engine serves, so a page's Content Security
// Policy does not apply to it. [browser.Tab.Eval] answers at once, with the value coerced to a string and a
// promise as "[object Promise]".
func (s *Session) Evaluate(ctx context.Context, tab browser.Tab, source string) (string, error) {
	value, err := s.evaluate(ctx, tab, source)
	if err != nil {
		return "", err
	}
	var text string
	switch {
	case value.Type == "string" && json.Unmarshal(value.Value, &text) == nil:
		return text, nil
	case value.UnserializableValue != "":
		return value.UnserializableValue, nil
	case len(value.Value) > 0:
		var compact bytes.Buffer
		if err := json.Compact(&compact, value.Value); err != nil {
			return "", err
		}
		return compact.String(), nil
	case value.Description != "":
		return value.Description, nil
	}
	return value.Type, nil
}

// EvaluateJSON is Evaluate's value as the DevTools protocol gives it, JSON: null for undefined, and as a string a
// number JSON cannot spell (NaN, Infinity, a BigInt) or the description of a value JSON cannot hold,
// such as a function.
func (s *Session) EvaluateJSON(ctx context.Context, tab browser.Tab, source string) (json.RawMessage, error) {
	value, err := s.evaluate(ctx, tab, source)
	switch {
	case err != nil:
		return nil, err
	case len(value.Value) > 0:
		return value.Value, nil
	case value.UnserializableValue != "":
		return json.Marshal(value.UnserializableValue)
	case value.Description != "":
		return json.Marshal(value.Description)
	}
	return json.RawMessage("null"), nil
}

// remoteObject is the DevTools protocol's Runtime.RemoteObject, as far as Evaluate reads it.
type remoteObject struct {
	Type, Description, UnserializableValue string
	Value                                  json.RawMessage
}

func (s *Session) evaluate(ctx context.Context, tab browser.Tab, source string) (remoteObject, error) {
	if !s.Owns(tab) {
		return remoteObject{}, errors.New("TinyBrowser: tab belongs to a different session")
	}
	target, err := tab.Owner(ctx)
	if err != nil {
		return remoteObject{}, err
	}
	devtools, err := browser.Unwrap(s.NewCdpSession(ctx, &target))
	if err != nil {
		return remoteObject{}, err
	}
	defer devtools.Drop(context.WithoutCancel(ctx))
	call, _ := json.Marshal(map[string]any{"id": 1, "method": "Runtime.evaluate", "params": map[string]any{
		"expression": source, "awaitPromise": true, "returnByValue": true,
	}})
	if _, err := browser.Unwrap(devtools.HandleMessage(ctx, string(call))); err != nil {
		return remoteObject{}, err
	}
	until := time.Now().Add(evaluateWait)
	for {
		if _, err := s.WaitFor(ctx, tab, 100*time.Millisecond); err != nil {
			return remoteObject{}, err
		}
		if _, err := devtools.Step(ctx); err != nil {
			return remoteObject{}, err
		}
		messages, err := devtools.TakeOutbound(ctx)
		if err != nil {
			return remoteObject{}, err
		}
		for _, message := range messages {
			var reply struct {
				ID     int
				Error  *struct{ Message string }
				Result struct {
					Result           remoteObject
					ExceptionDetails *struct{ Text string }
				}
			}
			// The connection also sends events, which have no id.
			if json.Unmarshal([]byte(message), &reply) != nil || reply.ID != 1 {
				continue
			}
			if reply.Error != nil {
				return remoteObject{}, errors.New("TinyBrowser: " + reply.Error.Message)
			}
			if thrown := reply.Result.ExceptionDetails; thrown != nil {
				// The message, without the stack the engine puts after it.
				message, _, _ := strings.Cut(thrown.Text, " |")
				return remoteObject{}, errors.New(strings.TrimSpace(message))
			}
			return reply.Result.Result, nil
		}
		if !time.Now().Before(until) {
			return remoteObject{}, fmt.Errorf("TinyBrowser: no answer to the evaluation within %s", evaluateWait)
		}
	}
}
