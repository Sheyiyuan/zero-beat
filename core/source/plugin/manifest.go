// Package plugin loads synchronous JavaScript music sources and lyrics providers.
// Each plugin owns its HTTP policy, sessions, cache and bounded VM pool.
package plugin

import (
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/netguard"
	"github.com/sheyiyuan/zero-beat/core/source"
)

const (
	maxScriptSize  = 2 << 20
	defaultTimeout = 15 * time.Second
	kindSource     = "source"
	kindLyrics     = "lyrics"
)

type PluginManifest struct {
	ID                        string                 `json:"id"`
	Name                      string                 `json:"name"`
	Version                   string                 `json:"version"`
	Author                    string                 `json:"author"`
	Description               string                 `json:"description"`
	Kind                      string                 `json:"kind"`
	Mark                      string                 `json:"mark"`
	Aliases                   []string               `json:"aliases"`
	Capabilities              []string               `json:"capabilities"`
	LoginAppName              string                 `json:"login_app_name"`
	LyricName                 string                 `json:"lyric_name"`
	Brand                     source.BrandMeta       `json:"brand"`
	WebLogin                  *source.WebLoginPolicy `json:"web_login"`
	CoverHeaders              map[string]string      `json:"cover_headers"`
	NonWritableRemotePrefixes []string               `json:"non_writable_remote_prefixes"`
	URLHints                  []string               `json:"url_hints"`
	Network                   struct {
		AllowedHosts []string `json:"allowed_hosts"`
	} `json:"network"`
	Netguard  GuardOptions `json:"netguard"`
	TimeoutMS int          `json:"timeout_ms"`
}

type GuardOptions struct {
	MaxInFlight          int   `json:"max_in_flight"`
	ForegroundIntervalMS int   `json:"foreground_interval_ms"`
	BackgroundIntervalMS int   `json:"background_interval_ms"`
	BackgroundJitterMS   int   `json:"background_jitter_ms"`
	CooldownBaseMS       int   `json:"cooldown_base_ms"`
	CooldownMaxMS        int   `json:"cooldown_max_ms"`
	CircuitThreshold     int   `json:"circuit_threshold"`
	CircuitCooldownMS    int   `json:"circuit_cooldown_ms"`
	RiskStatusCodes      []int `json:"risk_status_codes"`
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

func (o GuardOptions) options() netguard.Options {
	return netguard.Options{
		MaxInFlight: o.MaxInFlight, ForegroundInterval: ms(o.ForegroundIntervalMS),
		BackgroundInterval: ms(o.BackgroundIntervalMS), BackgroundJitter: ms(o.BackgroundJitterMS),
		CooldownBase: ms(o.CooldownBaseMS), CooldownMax: ms(o.CooldownMaxMS),
		CircuitThreshold: o.CircuitThreshold, CircuitCooldown: ms(o.CircuitCooldownMS),
	}
}

var (
	validID   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// Keep the JS vocabulary in sync with SourceManifest.CapNames.
var capabilities = func() map[string]source.Capability {
	out := make(map[string]source.Capability)
	for bit := source.Capability(1); bit != 0; bit <<= 1 {
		for _, name := range bit.Names() {
			out[name] = bit
		}
	}
	return out
}()

func (m *PluginManifest) validate() error {
	if !validID.MatchString(m.ID) || m.ID == "local" || m.ID == "lrclib" {
		return fmt.Errorf("invalid or reserved plugin id %q", m.ID)
	}
	if m.Kind == "" {
		m.Kind = kindSource
	}
	if m.Kind != kindSource && m.Kind != kindLyrics {
		return fmt.Errorf("unknown plugin kind %q", m.Kind)
	}
	if strings.TrimSpace(m.Name) == "" {
		m.Name = m.ID
	}
	if m.Mark == "" {
		m.Mark = m.ID
	}
	if m.TimeoutMS <= 0 {
		m.TimeoutMS = int(defaultTimeout.Milliseconds())
	}
	m.TimeoutMS = min(m.TimeoutMS, 60000)
	for _, name := range m.Capabilities {
		if capabilities[name] == 0 {
			return fmt.Errorf("unknown capability %q", name)
		}
	}
	for i, h := range m.Network.AllowedHosts {
		host := strings.ToLower(h)
		if !validHostPattern(host) {
			return fmt.Errorf("invalid allowed host %q", h)
		}
		m.Network.AllowedHosts[i] = host
	}
	return nil
}

func validHostPattern(host string) bool {
	name, wild := strings.CutPrefix(host, "*.")
	if ip := net.ParseIP(name); ip != nil {
		return !wild
	}
	if len(name) > 253 || wild && !strings.Contains(name, ".") {
		return false
	}
	for label := range strings.SplitSeq(name, ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func (m PluginManifest) caps() source.Capability {
	var caps source.Capability
	for _, name := range m.Capabilities {
		caps |= capabilities[name]
	}
	return caps
}
