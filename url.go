package tinyshot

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

	"github.com/samyfodil/wazy/component"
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
	fetch := &pageFetch{
		hosts: append([]string{page.Hostname()}, assetHosts...),
		client: http.Client{
			Transport: c.Transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	return render(ctx, "", address, width, height, fetch)
}

type pageFetch struct {
	hosts   []string
	pending [][]component.Value
	client  http.Client
}

func webURL(u *url.URL) bool {
	return u != nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

func (f *pageFetch) cancel(id component.Value) {
	f.pending = slices.DeleteFunc(f.pending, func(request []component.Value) bool {
		return request[0] == id
	})
}

func (f *pageFetch) exchange(ctx context.Context, data []component.Value) component.ResultValue {
	const (
		connect = uint32(1)
		timeout = uint32(3)
		limit   = uint32(4)
	)
	failure := func(code uint32) component.ResultValue { return component.ResultValue{IsErr: true, Payload: code} }
	address, err := url.Parse(data[3].(string))
	if err != nil || !webURL(address) || !slices.ContainsFunc(f.hosts, func(host string) bool {
		return strings.EqualFold(host, address.Hostname())
	}) {
		return failure(connect)
	}
	ms, ok := data[6].(uint64)
	if !ok {
		ms = 10_000
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(min(ms, 10_000))*time.Millisecond)
	defer cancel()

	body, _ := data[5].([]byte)
	req, err := http.NewRequestWithContext(ctx, data[2].(string), address.String(), bytes.NewReader(body))
	if err != nil {
		return failure(connect)
	}
	for _, value := range data[4].([]component.Value) {
		header := value.([]component.Value)
		name := header[0].(string)
		if !strings.EqualFold(name, "Accept-Encoding") {
			req.Header.Add(name, header[1].(string))
		}
	}
	res, err := f.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return failure(timeout)
		}
		return failure(connect)
	}
	defer res.Body.Close()
	capacity := int64(min(data[7].(uint64), 16<<20))
	content, err := io.ReadAll(io.LimitReader(res.Body, capacity+1))
	if err != nil {
		return failure(connect)
	}
	if int64(len(content)) > capacity {
		return failure(limit)
	}
	headers := []component.Value{}
	for name, values := range res.Header {
		for _, value := range values {
			headers = append(headers, []component.Value{name, value})
		}
	}
	return component.ResultValue{Payload: []component.Value{uint32(res.StatusCode), res.ProtoMajor == 2, headers, content}}
}
