package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
)

// JS records use snake_case. Most of the original Core structs predate JSON
// tags. Normalize only record keys, leaving plugin-defined dictionaries intact.
func normalizeRecord(value any) {
	switch x := value.(type) {
	case []any:
		for _, item := range x {
			normalizeRecord(item)
		}
	case map[string]any:
		for key, val := range x {
			switch strings.ToLower(key) {
			case "cid":
				if str, ok := val.(string); ok {
					if n, err := strconv.ParseInt(str, 10, 64); err == nil {
						x[key] = n
					}
				}
				continue
			case "extra", "headers", "set_cookies":
				continue
			case "external_id", "part_count", "logged_in", "read_only", "remote_id",
				"has_synced", "provider_id", "has_more", "expires_at", "author_ref",
				"created_at", "reply_count", "parent_id", "root_id", "author_level",
				"author_badges", "up_liked":
				delete(x, key)
				x[strings.ReplaceAll(key, "_", "")] = val
				continue
			}
			normalizeRecord(val)
		}
	}
}

func decodeRecord(raw []byte, out any) error {
	if bytes.Contains(raw, []byte("_")) || bytes.Contains(raw, []byte(`"track"`)) || bytes.Contains(raw, []byte(`"cid"`)) {
		var value any
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&value); err != nil {
			return err
		}
		normalizeRecord(value)
		// source.Candidate embeds Track. Also accept the nested JS representation.
		switch out.(type) {
		case *source.SearchPage, *[]source.Candidate:
			candidates := value
			if page, ok := value.(map[string]any); ok {
				candidates = page["candidates"]
			}
			if items, ok := candidates.([]any); ok {
				for _, item := range items {
					if c, ok := item.(map[string]any); ok {
						if track, ok := c["track"].(map[string]any); ok {
							maps.Copy(c, track)
						}
					}
				}
			}
		}
		var err error
		raw, err = json.Marshal(value)
		if err != nil {
			return err
		}
	}
	return json.Unmarshal(raw, out)
}

func invoke[T any](ctx context.Context, p *vmPool, name string, args ...any) (T, error) {
	raw, err := p.call(ctx, name, args...)
	return decodeResult[T](p, name, raw, err)
}

func metadata[T any](p *vmPool, name string, args ...any) (T, error) {
	raw, err := p.metadata(name, args...)
	return decodeResult[T](p, name, raw, err)
}

func decodeResult[T any](p *vmPool, name string, raw []byte, err error) (T, error) {
	var out T
	if err != nil {
		return out, err
	}
	switch any(&out).(type) {
	case *map[string]string, *map[string]bool, *source.ExternalLink, *lyricPayload:
		err = json.Unmarshal(raw, &out)
	default:
		err = decodeRecord(raw, &out)
	}
	if err != nil {
		return out, fmt.Errorf("%s.%s result: %w", p.manifest.ID, name, err)
	}
	return out, nil
}

func (p *vmPool) action(ctx context.Context, name string, args ...any) error {
	_, err := p.call(ctx, name, args...)
	return err
}

type resolvedRecord struct {
	Track  source.Track
	Stream struct {
		URL, Codec, Quality string
		Headers             map[string]string
		ExpiresAt           time.Time
		DurationMS          int64 `json:"duration_ms"`
		Duration            float64
	}
}

func (r resolvedRecord) resolved() source.Resolved {
	st := r.Stream
	duration := time.Duration(st.DurationMS) * time.Millisecond
	if st.DurationMS == 0 {
		duration = time.Duration(st.Duration * float64(time.Second))
	}
	return source.Resolved{Track: r.Track, Stream: source.Stream{
		URL: st.URL, Codec: st.Codec, Quality: st.Quality, Headers: st.Headers,
		ExpiresAt: st.ExpiresAt, Duration: duration,
	}}
}

func refArg(r source.Ref) map[string]any {
	const maxSafeInteger = 1<<53 - 1
	var cid any = r.CID
	if r.CID > maxSafeInteger || r.CID < -maxSafeInteger {
		cid = strconv.FormatInt(r.CID, 10)
	}
	return map[string]any{"source": r.Source, "external_id": r.ExternalID, "page": r.Page, "cid": cid, "extra": r.Extra}
}

func browseArg(r source.BrowseRef) map[string]any {
	return map[string]any{"source": r.Source, "kind": r.Kind, "id": r.ID}
}

func candidateArg(c lyrics.Candidate) map[string]any {
	return map[string]any{
		"provider_id": c.ProviderID, "kind": c.Kind, "external_id": c.ExternalID, "page": c.Page,
		"title": c.Title, "artist": c.Artist, "duration": c.Duration,
		"has_synced": c.HasSynced, "known": c.Known, "mark": c.Mark,
	}
}

// Parsers may return null for no match, a ref, or {matched, ref}.
func parseRef[T any](p *vmPool, name string, args ...any) (T, bool, error) {
	var ref T
	raw, err := p.metadata(name, args...)
	if err != nil {
		return ref, true, err
	}
	if string(raw) == "null" || string(raw) == "false" {
		return ref, false, nil
	}
	var wrapped struct {
		Matched *bool
		Ref     json.RawMessage
	}
	if err = json.Unmarshal(raw, &wrapped); err != nil {
		return ref, true, err
	}
	if wrapped.Matched != nil && !*wrapped.Matched {
		return ref, false, nil
	}
	if wrapped.Ref != nil {
		raw = wrapped.Ref
	}
	if err = decodeRecord(raw, &ref); err != nil {
		return ref, true, err
	}
	var required string
	switch r := any(ref).(type) {
	case source.Ref:
		required = r.ExternalID
	case source.BrowseRef:
		required = string(r.Kind)
	}
	if strings.TrimSpace(required) == "" {
		if wrapped.Matched != nil {
			return ref, true, fmt.Errorf("%s matched without a valid ref", name)
		}
		return ref, false, nil
	}
	return ref, true, nil
}
