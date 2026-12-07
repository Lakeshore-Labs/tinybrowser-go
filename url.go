package tinybrowser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Lakeshore-Labs/tinybrowser-go/browser"
	"github.com/samyfodil/wazy/component/witgo"
)

// Client renders trusted HTTP and HTTPS pages. Its zero value is ready to use.
type Client struct {
	// Transport performs each permitted HTTP exchange, including asset requests.
	// A nil Transport uses http.DefaultTransport.
	Transport http.RoundTripper
}

// RenderURL captures a trusted URL as a PNG using the default HTTP transport.
// See [Client.RenderURL] for hostname and redirect handling.
func RenderURL(ctx context.Context, address string, width, height uint32, assetHosts ...string) ([]byte, error) {
	return Client{}.RenderURL(ctx, address, width, height, assetHosts...)
}

// RenderURL captures a fresh viewport at address. Only the initial hostname
// and assetHosts may be fetched, including after a redirect. Hostname checks
// permit any port and do not restrict resolved IP addresses. Applications
// accepting untrusted destinations must enforce their network policy in Transport.
func (c Client) RenderURL(ctx context.Context, address string, width, height uint32, assetHosts ...string) ([]byte, error) {
	page, err := url.Parse(address)
	if err != nil || !webURL(page) {
		return nil, fmt.Errorf("expected an HTTPS or HTTP URL")
	}
	return c.render(ctx, "", address, width, height, append([]string{page.Hostname()}, assetHosts...))
}

// webURL is whether u is an address a page may be fetched from. "*" is no hostname: as a permitted host it means
// every host, which an address must not grant itself.
func webURL(u *url.URL) bool {
	return u != nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.Hostname() != "*" && u.User == nil
}

func (f *pageFetch) exchange(ctx context.Context, data browser.FetchRequest) witgo.Result[browser.FetchResponse, browser.FetchError] {
	failure := witgo.Err[browser.FetchResponse, browser.FetchError]
	address, err := url.Parse(data.URL)
	if err != nil || !webURL(address) {
		return failure(browser.FetchErrorConnect)
	}
	if !slices.ContainsFunc(f.hosts, func(host string) bool { return host == "*" || strings.EqualFold(host, address.Hostname()) }) {
		f.refuse(address.Hostname())
		return failure(browser.FetchErrorConnect)
	}
	ms := uint64(10_000)
	if data.TimeoutMs != nil {
		ms = *data.TimeoutMs
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(min(ms, 10_000))*time.Millisecond)
	defer cancel()

	var body []byte
	if data.Body != nil {
		body = *data.Body
	}
	req, err := http.NewRequestWithContext(ctx, data.Method, address.String(), bytes.NewReader(body))
	if err != nil {
		return failure(browser.FetchErrorConnect)
	}
	for _, header := range data.Headers {
		if !strings.EqualFold(header.Name, "Accept-Encoding") {
			req.Header.Add(header.Name, header.Value)
		}
	}
	res, err := f.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return failure(browser.FetchErrorTimeout)
		}
		return failure(browser.FetchErrorConnect)
	}
	defer res.Body.Close()
	capacity := int64(min(data.MaxBodyBytes, 16<<20))
	content, err := io.ReadAll(io.LimitReader(res.Body, capacity+1))
	if err != nil {
		return failure(browser.FetchErrorConnect)
	}
	if int64(len(content)) > capacity {
		return failure(browser.FetchErrorLimit)
	}
	var headers []browser.Header
	for name, values := range res.Header {
		for _, value := range values {
			headers = append(headers, browser.Header{Name: name, Value: value})
		}
	}
	return witgo.Ok[browser.FetchResponse, browser.FetchError](browser.FetchResponse{
		Status:  uint16(res.StatusCode),
		Http2:   res.ProtoMajor == 2,
		Headers: headers,
		Body:    content,
	})
}
