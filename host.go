package tinybrowser

import (
	"context"
	"net/http"
	"net/url"
	"slices"

	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
)

type pageFetch struct {
	hosts   []string
	anyHost bool     // every host is permitted: Client.AnyHost
	refused []string // hostnames asked for and not among hosts, each once, until Session.Refused takes them
	pending []browser.FetchRequest
	client  http.Client
	prompt  func(context.Context, uint64, browser.PromptKind, string, *string) (browser.PromptOutcome, error)
}

func (f *pageFetch) StartFetch(_ context.Context, req browser.FetchRequest) (bool, error) {
	if len(f.hosts) == 0 && !f.anyHost {
		if address, err := url.Parse(req.URL); err == nil {
			f.refuse(address.Hostname())
		}
		return false, nil
	}
	if len(f.pending) >= 256 {
		return false, nil
	}
	f.pending = append(f.pending, req)
	return true, nil
}

func (f *pageFetch) CancelFetch(_ context.Context, id uint64) error {
	f.pending = slices.DeleteFunc(f.pending, func(req browser.FetchRequest) bool { return req.ID == id })
	return nil
}

func (f *pageFetch) UserPrompt(ctx context.Context, frame uint64, kind browser.PromptKind, message string, value *string) (browser.PromptOutcome, error) {
	if f.prompt != nil {
		return f.prompt(ctx, frame, kind, message, value)
	}
	return browser.PromptOutcomeDismissed(), nil
}

// refuse remembers a hostname a request was refused for. The list is bounded: a session nobody asks keeps few.
func (f *pageFetch) refuse(host string) {
	if host != "" && len(f.refused) < 64 && !slices.Contains(f.refused, host) {
		f.refused = append(f.refused, host)
	}
}

func (f *pageFetch) next(owner uint64) int {
	return slices.IndexFunc(f.pending, func(req browser.FetchRequest) bool { return req.Owner == owner })
}
