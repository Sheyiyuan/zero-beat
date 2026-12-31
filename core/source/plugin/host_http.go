package plugin

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/dop251/goja"
	"github.com/sheyiyuan/zero-beat/core/netguard"
)

const maxResponseSize = 8 << 20

type network struct {
	hosts         []string
	allowLoopback bool
	client        http.Client
	transport     *http.Transport
	flights       netguard.FlightGroup
}

func newNetwork(m PluginManifest, opts ManagerOptions) *network {
	n := &network{hosts: m.Network.AllowedHosts, allowLoopback: opts.AllowLoopbackForTest}
	// No environment proxy, inherited cookie jar, or alternate TLS dialer.
	var transport http.RoundTripper = &http.Transport{
		DialContext: n.dial, TLSHandshakeTimeout: 10 * time.Second,
		IdleConnTimeout: 30 * time.Second, MaxIdleConns: 8, MaxResponseHeaderBytes: 1 << 20,
	}
	if opts.HTTPClient != nil {
		n.client.Timeout = opts.HTTPClient.Timeout
		if n.allowLoopback && opts.HTTPClient.Transport != nil {
			transport = opts.HTTPClient.Transport
		}
	}
	n.transport, _ = transport.(*http.Transport)
	n.client.Transport = netguard.WrapTransport(transport, netguard.NewPool(m.Netguard.options()),
		netguard.WithRiskClassifier(func(err error, status int) bool {
			return netguard.DefaultIsRiskControl(err, status) || slices.Contains(m.Netguard.RiskStatusCodes, status)
		}),
		netguard.WithRetryPredicate(func(req *http.Request) bool { return req.Method == "GET" || req.Method == "HEAD" }))
	return n
}

func (n *network) checkURL(u *url.URL) error {
	host := strings.ToLower(u.Hostname())
	if u.User != nil || u.Opaque != "" || host == "" || strings.Contains(host, "%") {
		return errors.New("invalid HTTP URL")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && n.allowLoopback) {
		return errors.New("plugin HTTP requires HTTPS")
	}
	for _, pattern := range n.hosts {
		if suffix, wild := strings.CutPrefix(pattern, "*."); wild {
			if strings.HasSuffix(host, "."+suffix) && len(host) > len(suffix)+1 {
				return nil
			}
		} else if host == pattern {
			return nil
		}
	}
	return fmt.Errorf("plugin HTTP host %q is not allowed", host)
}

func (n *network) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	if err := n.checkURL(req.URL); err != nil {
		return err
	}
	if !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
		req.Header.Del("Cookie")
		req.Header.Del("Authorization")
	}
	return nil
}

// host.http remains public-only, even when a private stream host is declared.
func (n *network) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	return (netguard.StreamPolicy{AllowLoopbackForTest: n.allowLoopback}).DialContext(ctx, network, addr)
}

type requestOptions struct {
	Method            string            `json:"method"`
	URL               string            `json:"url"`
	Headers           map[string]string `json:"headers"`
	Body              string            `json:"body"`
	BodyBase64        string            `json:"body_base64"`
	Form              map[string]string `json:"form"`
	TimeoutMS         int               `json:"timeout_ms"`
	FollowRedirects   *bool             `json:"follow_redirects"`
	DedupeKey         string            `json:"dedupe_key"`
	Cookies           map[string]string `json:"cookies"`
	UseSessionCookies *bool             `json:"use_session_cookies"`
	ResponseEncoding  string            `json:"response_encoding"`
}

type response struct {
	Status     int               `json:"status"`
	Headers    map[string]string `json:"headers"`
	SetCookies map[string]string `json:"set_cookies"`
	Body       string            `json:"body"`
	BodyBase64 *string           `json:"body_base64,omitempty"`
	FinalURL   string            `json:"final_url"`
}

func (v *machine) request(call goja.FunctionCall) goja.Value {
	if v.network == nil {
		panic(v.rt.NewTypeError("HTTP unavailable during module initialization"))
	}
	var opts requestOptions
	v.decode(call.Argument(0), &opts)
	if opts.Cookies == nil && (opts.UseSessionCookies == nil || *opts.UseSessionCookies) {
		opts.Cookies = v.state.account.cookies()
	}
	result, err := v.network.request(v.ctx, opts)
	v.check(err)
	return v.value(result)
}

func (n *network) request(ctx context.Context, o requestOptions) (any, error) {
	if o.TimeoutMS > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, ms(o.TimeoutMS))
		defer cancel()
	}
	method := strings.ToUpper(o.Method)
	switch method {
	case "":
		method = "GET"
	case "GET", "POST", "PUT", "DELETE", "HEAD":
	default:
		return nil, fmt.Errorf("unsupported HTTP method %q", method)
	}
	body := o.Body
	if o.Form != nil {
		values := make(url.Values)
		for key, value := range o.Form {
			values.Set(key, value)
		}
		body = values.Encode()
	} else if o.BodyBase64 != "" {
		decoded, err := base64.StdEncoding.DecodeString(o.BodyBase64)
		if err != nil {
			return nil, err
		}
		body = string(decoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, o.URL, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	if err = n.checkURL(req.URL); err != nil {
		return nil, err
	}
	if o.Form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for key, value := range o.Headers {
		req.Header.Set(key, value)
	}
	for key, value := range o.Cookies {
		cookie := &http.Cookie{Name: key, Value: value}
		if err := cookie.Valid(); err != nil {
			return nil, err
		}
		req.AddCookie(cookie)
	}
	client := n.client
	client.CheckRedirect = n.checkRedirect
	if o.FollowRedirects != nil && !*o.FollowRedirects {
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	// Only immutable request data crosses into the flight goroutine. A cancelled
	// waiter may have already released its VM by the time this request finishes.
	return n.flights.Do(ctx, o.DedupeKey, func(ctx context.Context) (any, error) {
		res, err := client.Do(req.WithContext(ctx))
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseSize+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxResponseSize {
			return nil, errors.New("plugin response exceeds 8 MiB")
		}
		result := response{Status: res.StatusCode, Headers: make(map[string]string), SetCookies: make(map[string]string), FinalURL: res.Request.URL.String()}
		for k := range res.Header {
			result.Headers[k] = res.Header.Get(k)
		}
		for _, c := range res.Cookies() {
			result.SetCookies[c.Name] = c.Value
		}
		if o.ResponseEncoding == "base64" {
			raw := base64.StdEncoding.EncodeToString(data)
			result.BodyBase64 = &raw
		} else {
			result.Body = string(data)
		}
		return result, nil
	})
}
