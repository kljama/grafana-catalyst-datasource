package backend

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
	"golang.org/x/sync/singleflight"
)

// newHTTPClient builds the HTTP client of one datasource from the SDK options:
// proxy from the environment, secure socks proxy, and the standard TLS fields
// tlsAuthWithCACert, tlsCACert and serverName (ADR-0005). It also returns the
// transport, because the SDK's wrapper cannot close idle connections.
func newHTTPClient(ctx context.Context, ds backend.DataSourceInstanceSettings, s *InstanceSettings) (*http.Client, *http.Transport, error) {
	ds.JSONData = s.sdkSettings // a copy: ds is passed by value
	opts, err := ds.HTTPClientOptions(ctx)
	if err != nil {
		return nil, nil, errors.New("the HTTP settings of the data source are not valid")
	}
	// insecureSkipVerify is the only switch of this plugin that turns
	// verification off. Keep the other TLS options.
	if opts.TLS == nil {
		opts.TLS = &httpclient.TLSOptions{}
	}
	opts.TLS.InsecureSkipVerify = s.InsecureSkipVerify
	opts.Timeouts.Timeout = requestTimeout
	// The plugin authenticates by itself. These options have no field in the
	// editor and would send further credentials with each request.
	opts.BasicAuth = nil
	opts.Header = nil
	// The SDK's defaults without BasicAuthenticationMiddleware and
	// CustomHeadersMiddleware (not used, see above) and without
	// ContextualMiddleware. The latter lets the SDK add to a request whatever the
	// incoming Grafana request asks for. With the header X-Grafana-HAR-Capture
	// that is a recorder, which returns the service token, the answer of the token
	// API and all upstream text to the caller (ADR-0008).
	opts.Middlewares = []httpclient.Middleware{
		httpclient.TracingMiddleware(nil),
		httpclient.DataSourceMetricsMiddleware(),
		httpclient.UserAgentMiddleware(),
		httpclient.ErrorSourceMiddleware(),
		httpclient.ResponseLimitMiddleware(0),
	}

	var transport *http.Transport
	opts.ConfigureTransport = func(_ httpclient.Options, t *http.Transport) { transport = t }
	c, err := httpclient.New(opts)
	if err != nil {
		return nil, nil, errors.New("the HTTP client could not be created; check that the CA certificate is a PEM file")
	}
	return c, transport, nil
}

// redirectError reports a redirect that was not followed. The target is text of
// the other side and can carry the token in any encoding, so users only see how it
// differs. The log names scheme and host.
type redirectError struct{ msg, target string }

func (e *redirectError) Error() string { return e.msg }

// checkRedirect allows a redirect only within the same scheme, host and port, or
// from http to https on the same host name (ADR-0006). Go forwards the custom
// X-Auth-Token header to every target, and Basic auth to the same host name even
// from https to http.
func checkRedirect(req *http.Request, via []*http.Request) error {
	from, to := via[len(via)-1].URL, req.URL
	refuse := func(what string) error {
		return &redirectError{
			msg:    "redirects to " + what + ", which is not followed; enter the final address as the base URL (the Grafana server log names the target)",
			target: to.Scheme + "://" + to.Host,
		}
	}
	upgrade := from.Scheme == "http" && to.Scheme == "https"
	switch {
	case !strings.EqualFold(from.Hostname(), to.Hostname()):
		return refuse("another host")
	case from.Scheme != to.Scheme && !upgrade:
		return refuse("another scheme")
	case portOf(from) != portOf(to) && !upgrade:
		return refuse("another port")
	case len(via) >= 5:
		return &redirectError{msg: "answered with too many redirects", target: to.Scheme + "://" + to.Host}
	}
	return nil
}

func portOf(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

// shared runs fn once for all concurrent callers with the same key. fn does not
// stop when the first caller gives up, but each caller stops waiting when its own
// context ends.
func shared(ctx context.Context, api string, g *singleflight.Group, key string, timeout time.Duration, fn func(context.Context) error) error {
	ch := g.DoChan(key, func() (_ any, err error) {
		// This is not the goroutine of the request, so the SDK's panic handler
		// does not cover it.
		defer func() {
			if p := recover(); p != nil {
				err = errors.New("internal error in the data source plugin")
			}
		}()
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		defer cancel()
		return nil, fn(c)
	})
	select {
	case r := <-ch:
		return r.Err
	case <-ctx.Done():
		return &apiError{api: api, msg: "did not answer in time", cause: ctx.Err(), unsent: true}
	}
}
