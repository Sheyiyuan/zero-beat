package rpc

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/mobile/wire"
)

type manageParams struct {
	ID           string     `json:"id"`
	PlaylistID   string     `json:"playlist_id"`
	SongID       string     `json:"song_id"`
	Song         *wire.Song `json:"song"`
	Hidden       bool       `json:"hidden"`
	Source       string     `json:"source"`
	ExternalID   string     `json:"external_id"`
	ForceRefresh bool       `json:"force_refresh"`
	Mode         string     `json:"mode"`
}

func (p manageParams) playlistID() string {
	if id := strings.TrimSpace(p.PlaylistID); id != "" {
		return id
	}
	return strings.TrimSpace(p.ID)
}

// Older clients sometimes provide just an external ID. Never guess when
// multiple multipart sources could own the same ID.
func (p manageParams) videoRef(reg *source.Registry) (string, string) {
	id, ext := strings.TrimSpace(p.Source), strings.TrimSpace(p.ExternalID)
	if id != "" || ext == "" {
		return id, ext
	}
	var parsed source.Ref
	var fallback []source.ID
	for _, src := range reg.All() {
		if !reg.SupportsMultiPart(src.ID()) {
			continue
		}
		if parser, ok := source.AsTargetParser(src); ok {
			ref, matched, err := parser.ParseTarget(ext, 0)
			if matched {
				if err != nil || ref.Source != src.ID() || ref.ExternalID == "" ||
					reg.ValidateBrowseRef(source.BrowseRef{Source: src.ID(), Kind: source.BrowseVideoParts, ID: ref.ExternalID}) != nil {
					continue
				}
				if parsed.Source != "" {
					return "", ext
				}
				parsed = ref
				continue
			}
		}
		if reg.ValidateBrowseRef(source.BrowseRef{Source: src.ID(), Kind: source.BrowseVideoParts, ID: ext}) == nil {
			fallback = append(fallback, src.ID())
		}
	}
	if parsed.Source != "" {
		return string(parsed.Source), parsed.ExternalID
	}
	if len(fallback) == 1 {
		return string(fallback[0]), ext
	}
	return "", ext
}

type wireManagedPartItem struct {
	Song      wire.Song `json:"song"`
	PartTitle string    `json:"part_title"`
	Page      int       `json:"page"`
	Hidden    bool      `json:"hidden"`
	Unlocked  bool      `json:"unlocked"`
}

type wireManagedEntry struct {
	Song         wire.Song             `json:"song"`
	Hidden       bool                  `json:"hidden"`
	Inherited    bool                  `json:"inherited"`
	IsMultiPart  bool                  `json:"is_multi_part"`
	GroupTitle   string                `json:"group_title"`
	PartCount    int                   `json:"part_count"`
	VisibleCount int                   `json:"visible_count"`
	PartsLoaded  bool                  `json:"parts_loaded"`
	Parts        []wireManagedPartItem `json:"parts"`
}

type wirePlaylistManageView struct {
	Playlist     wire.Playlist      `json:"playlist"`
	Entries      []wireManagedEntry `json:"entries"`
	TotalVisible int                `json:"total_visible"`
	TotalHidden  int                `json:"total_hidden"`
}

type wireVideoPart struct {
	Source     wire.SourceID `json:"source"`
	ExternalID string        `json:"external_id"`
	Page       int           `json:"page"`
	CID        wire.Decimal  `json:"cid"`
	Title      string        `json:"title"`
	PartTitle  string        `json:"part_title"`
	SongTitle  string        `json:"song_title"`
	DurationMS int64         `json:"duration_ms"`
	Artist     string        `json:"artist"`
	Cover      string        `json:"cover"`
	TotalParts int           `json:"total_parts"`
	FetchedAt  int64         `json:"fetched_at"`
}

func (c *clientConn) handleManageFeature(ctx context.Context, method string, raw json.RawMessage, f *session.Features, reg *source.Registry) (any, error) {
	var p manageParams
	if err := decodeParams(raw, &p); err != nil {
		return nil, errParams
	}

	result, err := func() (any, error) {
		switch method {
		case "library.playlist.manage":
			id := p.playlistID()
			if id == "" {
				return nil, errParams
			}
			view, err := f.PlaylistManage(ctx, id)
			if err != nil {
				return nil, err
			}
			return projectMobileManageView(view), nil

		case "library.playlist.hide":
			id := p.playlistID()
			if id == "" {
				return nil, errParams
			}
			song, err := resolveMobileManageSong(p)
			if err != nil {
				return nil, err
			}
			if err := f.SetPlaylistSongHidden(ctx, id, song, p.Hidden); err != nil {
				return nil, err
			}
			return map[string]any{
				"playlist_id": id,
				"song_id":     song.ID,
				"hidden":      p.Hidden,
			}, nil

		case "library.video_parts":
			src, extID := p.videoRef(reg)
			if src == "" || extID == "" {
				return nil, errParams
			}
			parts, err := f.VideoParts(ctx, source.ID(src), extID, p.ForceRefresh)
			if err != nil {
				return nil, err
			}
			return projectMobileVideoParts(src, extID, parts), nil

		case "library.playlist.parts_mode":
			id := p.playlistID()
			src, extID := p.videoRef(reg)
			mode := strings.TrimSpace(p.Mode)
			if id == "" || src == "" || extID == "" {
				return nil, errParams
			}
			if mode != "all" && mode != "first_only" && mode != "none" {
				return nil, errParams
			}
			if err := f.SetVideoPartsMode(ctx, id, src, extID, mode); err != nil {
				return nil, err
			}
			return map[string]any{
				"playlist_id": id,
				"source":      src,
				"external_id": extID,
				"mode":        mode,
			}, nil

		default:
			return nil, errMethod
		}
	}()
	if err != nil && err != errMethod && err != errParams {
		return nil, featureError{err}
	}
	return result, err
}

func resolveMobileManageSong(p manageParams) (store.Song, error) {
	if p.Song != nil {
		return songFromWire(*p.Song)
	}
	songID := strings.TrimSpace(p.SongID)
	if songID == "" {
		return store.Song{}, errParams
	}
	first := strings.IndexByte(songID, ':')
	last := strings.LastIndexByte(songID, ':')
	if first > 0 && last > first+1 && last < len(songID)-1 {
		if page, err := strconv.Atoi(songID[last+1:]); err == nil && page > 0 {
			src := songID[:first]
			ext := songID[first+1 : last]
			return store.NormalizeSong(store.Song{
				ID:       songID,
				Source:   src,
				RemoteID: ext,
				Page:     page,
			}), nil
		}
	}
	return store.Song{ID: songID}, nil
}

func projectMobileManageView(view app.PlaylistManageView) wirePlaylistManageView {
	entries := make([]wireManagedEntry, 0, len(view.Entries))
	for _, entry := range view.Entries {
		parts := make([]wireManagedPartItem, 0, len(entry.Parts))
		for _, part := range entry.Parts {
			parts = append(parts, wireManagedPartItem{
				Song:      wire.FromSong(part.Song),
				PartTitle: part.PartTitle,
				Page:      part.Page,
				Hidden:    part.Hidden,
				Unlocked:  part.Unlocked,
			})
		}
		entries = append(entries, wireManagedEntry{
			Song:         wire.FromSong(entry.Song),
			Hidden:       entry.Hidden,
			Inherited:    entry.Inherited,
			IsMultiPart:  entry.IsMultiPart,
			GroupTitle:   entry.GroupTitle,
			PartCount:    entry.PartCount,
			VisibleCount: entry.VisibleCount,
			PartsLoaded:  entry.PartsLoaded,
			Parts:        parts,
		})
	}
	return wirePlaylistManageView{
		Playlist:     wire.FromPlaylist(view.Playlist),
		Entries:      entries,
		TotalVisible: view.TotalVisible,
		TotalHidden:  view.TotalHidden,
	}
}

func projectMobileVideoParts(src, externalID string, parts []store.VideoPart) map[string]any {
	total := len(parts)
	title := ""
	out := make([]wireVideoPart, 0, total)
	for _, vp := range parts {
		if title == "" && strings.TrimSpace(vp.Title) != "" {
			title = strings.TrimSpace(vp.Title)
		}
		tp := vp.TotalParts
		if tp < total {
			tp = total
		}
		out = append(out, wireVideoPart{
			Source:     wire.SourceID(vp.Source),
			ExternalID: vp.ExternalID,
			Page:       vp.Page,
			CID:        wire.Decimal(strconv.FormatInt(vp.CID, 10)),
			Title:      vp.Title,
			PartTitle:  vp.PartTitle,
			SongTitle:  app.FormatPartSongTitle(vp.Title, vp.PartTitle, vp.Page, tp),
			DurationMS: int64(vp.Duration) * 1000,
			Artist:     vp.Artist,
			Cover:      vp.Cover,
			TotalParts: tp,
			FetchedAt:  vp.FetchedAt,
		})
	}
	return map[string]any{
		"source":      src,
		"external_id": externalID,
		"title":       title,
		"total_parts": total,
		"parts":       out,
	}
}
