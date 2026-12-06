package tinybrowser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
)

const (
	// evaluateMillis bounds the script Evaluate runs in the page, and evaluateWait a promise it returns.
	evaluateMillis = 5000
	evaluateWait   = 30 * time.Second
	// settled is the page's property that holds each evaluated promise's outcome until Evaluate reads it.
	settled = "__tinybrowser_settled"
)

// Evaluate runs source in the main frame of a tab from this session and returns its value: a string as it is,
// anything else as JSON, and a promise's value once it settles, advancing the tab meanwhile as Wait does. A throw
// or a rejection is the error. A promise that has not settled when the page has nothing left to do, or after 30
// seconds, is an error too.
//
// [browser.Tab.Eval] answers at once, with the value coerced to a string and a promise as "[object Promise]". So
// the page keeps the outcome and Evaluate asks for it as the page runs. The engine's binding would tell it without
// asking, but a tab with a binding crashes engine 0.0.16 on some pages, Wikipedia's articles among them.
func (s *Session) Evaluate(ctx context.Context, tab browser.Tab, source string) (string, error) {
	if !s.Owns(tab) {
		return "", errors.New("TinyBrowser: tab belongs to a different session")
	}
	s.evaluations++
	quoted, _ := json.Marshal(source)
	// Not enumerable, so a page that walks its window does not meet it.
	script := fmt.Sprintf(`if (!window.%[1]s) Object.defineProperty(window, %[1]q, {value: {}});
	(async () => (0, eval)(%[2]s))()
		.then(v => [false, typeof v === "string" ? v : JSON.stringify(v) ?? String(v)])
		.catch(e => [true, String(e)])
		.then(r => { window.%[1]s[%[3]d] = r })
	undefined`, settled, quoted, s.evaluations)
	if _, err := browser.Unwrap(tab.EvalBounded(ctx, script, evaluateMillis)); err != nil {
		return "", err
	}
	// The outcome, taken from the page; "" while there is none, also once the page has gone to another.
	take := fmt.Sprintf(`(held => { const r = held && held[%[2]d]; if (!r) return ""; delete held[%[2]d]; return JSON.stringify(r) })(window.%[1]s)`, settled, s.evaluations)
	until := time.Now().Add(evaluateWait)
	for {
		idle, err := s.WaitFor(ctx, tab, 100*time.Millisecond)
		if err != nil {
			return "", err
		}
		got, err := browser.Unwrap(tab.EvalBounded(ctx, take, evaluateMillis))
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
			return "", errors.New("TinyBrowser: the promise never settles: the page has nothing left to do")
		}
		if !time.Now().Before(until) {
			return "", fmt.Errorf("TinyBrowser: the promise did not settle within %s", evaluateWait)
		}
	}
}
