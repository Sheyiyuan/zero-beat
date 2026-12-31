package audio

import (
	"net"
	"net/url"

	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/netguard"
)

// Built-in sources may use a loopback origin. Redirects never implicitly
// authorize a different local host. Plugins always supply their own policy.
func newHeaderProxy(target string, headers map[string]string) (*media.HeaderProxy, error) {
	var policy netguard.StreamPolicy
	if u, err := url.Parse(target); err == nil && net.ParseIP(u.Hostname()).IsLoopback() {
		policy.PrivateHosts = []string{u.Hostname()}
	}
	return media.NewHeaderProxy(target, headers, policy)
}
