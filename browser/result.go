package browser

import (
	"fmt"

	"github.com/samyfodil/wazy/component/witgo"
)

//go:generate go run github.com/samyfodil/wazy/cmd/wazy-bindgen -wit browser.wit -world browser -package browser -o bindings.go

// Unwrap converts a component result and a runtime error into a Go value and error.
// A DOM error remains available through errors.As.
func Unwrap[T, E any](r witgo.Result[T, E], err error) (T, error) {
	if err == nil && r.IsErr {
		if cause, ok := any(r.Err).(error); ok {
			err = cause
		} else {
			err = fmt.Errorf("TinyBrowser: %v", r.Err)
		}
	}
	if err != nil {
		var zero T
		return zero, err
	}
	return r.Ok, nil
}

func (e DomError) Error() string {
	switch e.Case {
	case DomErrorCaseStale:
		return "TinyBrowser: stale node"
	case DomErrorCaseMissing:
		return "TinyBrowser: missing node"
	default:
		msg, _ := e.Failed()
		return "TinyBrowser: " + msg
	}
}

// Owns reports whether tab belongs to this engine instance.
func (e Engine) Owns(tab Tab) bool {
	return e.inst != nil && e.inst == tab.inst
}
