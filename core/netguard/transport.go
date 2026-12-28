package netguard

import (
	"io"
	"net/http"
)

// TransportOption 配置 WrapTransport 的行为。
type TransportOption func(*guardedTransport)

// WithRiskClassifier 自定义 HTTP 响应/错误风控判定函数。
func WithRiskClassifier(fn RiskClassifier) TransportOption {
	return func(t *guardedTransport) {
		if fn != nil {
			t.isRisk = fn
		}
	}
}

// WithRetryPredicate 自定义请求是否允许在命中风控后重试。
func WithRetryPredicate(fn func(*http.Request) bool) TransportOption {
	return func(t *guardedTransport) {
		t.canRetry = fn
	}
}

type guardedTransport struct {
	base     http.RoundTripper
	pool     *Pool
	isRisk   RiskClassifier
	canRetry func(*http.Request) bool
}

// WrapTransport 将普通 http.RoundTripper 接入 Pool 串行池化与风控退避中间件。
// base 为 nil 时动态委派给 http.DefaultTransport。
func WrapTransport(base http.RoundTripper, pool *Pool, opts ...TransportOption) http.RoundTripper {
	t := &guardedTransport{
		base:   base,
		pool:   pool,
		isRisk: DefaultIsRiskControl,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(t)
		}
	}
	return t
}

func (t *guardedTransport) roundTripper() http.RoundTripper {
	if t.base != nil {
		return t.base
	}
	return http.DefaultTransport
}

func (t *guardedTransport) retryable(req *http.Request) bool {
	if t.canRetry != nil {
		return t.canRetry(req)
	}
	if req.Body == nil || req.Body == http.NoBody {
		return true
	}
	return req.GetBody != nil
}

func (t *guardedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rt := t.roundTripper()
	if t.pool == nil {
		return rt.RoundTrip(req)
	}
	ctx := req.Context()
	maxRetries := t.pool.MaxRetries(ctx)
	allowRetry := t.retryable(req)

	for attempt := 0; ; attempt++ {
		release, err := t.pool.Acquire(ctx)
		if err != nil {
			return nil, err
		}

		attemptReq := req
		if attempt > 0 {
			attemptReq = req.Clone(ctx)
			if req.Body != nil && req.Body != http.NoBody {
				body, berr := req.GetBody()
				if berr != nil {
					release()
					return nil, berr
				}
				attemptReq.Body = body
			}
		}

		resp, err := rt.RoundTrip(attemptReq)
		statusCode := 0
		if resp != nil {
			statusCode = resp.StatusCode
		}
		riskHit := t.isRisk(err, statusCode)
		if riskHit {
			t.pool.RecordRiskControl()
			if allowRetry && attempt < maxRetries {
				if resp != nil && resp.Body != nil {
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
					_ = resp.Body.Close()
				}
				release()
				continue
			}
			if resp == nil || resp.Body == nil || resp.Body == http.NoBody {
				release()
				return resp, err
			}
			resp.Body = &releaseReadCloser{ReadCloser: resp.Body, release: release}
			return resp, err
		}

		if err != nil {
			release()
			return nil, err
		}

		t.pool.RecordSuccess()
		if resp == nil || resp.Body == nil || resp.Body == http.NoBody {
			release()
			return resp, nil
		}
		resp.Body = &releaseReadCloser{ReadCloser: resp.Body, release: release}
		return resp, nil
	}
}

type releaseReadCloser struct {
	io.ReadCloser
	release func()
}

func (r *releaseReadCloser) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if err != nil {
		r.release()
	}
	return n, err
}

func (r *releaseReadCloser) Close() error {
	err := r.ReadCloser.Close()
	r.release()
	return err
}
