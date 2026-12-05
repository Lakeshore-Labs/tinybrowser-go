package tinybrowser

import (
	"context"
	"net/http"
	"slices"

	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
)

type pageFetch struct {
	hosts   []string
	pending []browser.FetchRequest
	client  http.Client
	prompt  func(context.Context, uint64, browser.PromptKind, string, *string) (browser.PromptOutcome, error)
}

func (f *pageFetch) StartFetch(_ context.Context, req browser.FetchRequest) (bool, error) {
	if len(f.hosts) == 0 || len(f.pending) >= 256 {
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

func (f *pageFetch) next(owner uint64) int {
	return slices.IndexFunc(f.pending, func(req browser.FetchRequest) bool { return req.Owner == owner })
}
