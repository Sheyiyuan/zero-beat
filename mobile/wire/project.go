package wire

import (
	"maps"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/download"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	coresync "github.com/sheyiyuan/zero-beat/core/sync"
)

func decimal(v int64) Decimal { return Decimal(strconv.FormatInt(v, 10)) }
func timestamp(v time.Time) *Timestamp {
	if v.IsZero() {
		return nil
	}
	t := Timestamp(v.UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z"))
	return &t
}
func unixTimestamp(v int64) *Timestamp {
	if v == 0 {
		return nil
	}
	return timestamp(time.Unix(v, 0))
}
func page(v int) int {
	if v <= 0 {
		return 1
	}
	return v
}
func items[A, B any](in []A, project func(A) B) []B {
	out := make([]B, len(in))
	for i, v := range in {
		out[i] = project(v)
	}
	return out
}

func FromRef(v source.Ref) TrackRef {
	return TrackRef{SourceID(v.Source), v.ExternalID, page(v.Page), decimal(v.CID), v.CloneExtra()}
}
func FromTrack(v source.Track) Track {
	return Track{v.Key(), SourceID(v.Source), v.ExternalID, page(v.Page), decimal(v.CID), v.PartCount, v.Title, v.Artist, v.Album, int64(v.Duration) * 1000, v.Cover, source.CloneExtra(v.Extra)}
}
func FromSong(v store.Song) Song {
	v = store.NormalizeSong(v)
	return Song{v.ID, SourceID(v.Source), v.ExternalID(), v.Page, v.PartCount, decimal(v.CID), v.Title, v.CustomTitle, v.Artist, v.Album, int64(v.Duration) * 1000, v.Cover, timestamp(v.AddedAt), source.CloneExtra(v.Extra)}
}
func FromCandidate(v source.Candidate) Candidate {
	return Candidate{FromTrack(v.Track), decimal(v.Play), v.VIP}
}
func FromSearchPage(v source.SearchPage) SearchPage {
	return SearchPage{items(v.Candidates, FromCandidate), v.Page, v.Pages}
}
func FromRelated(v []source.Candidate) RelatedPage { return RelatedPage{items(v, FromCandidate)} }
func FromPlaylist(v store.Playlist) Playlist {
	return Playlist{v.ID, SourceID(v.Source), v.Title, PlaylistKind(v.Kind), v.RemoteID, v.Count, v.Frozen, v.SyncExcluded, v.RootPath, v.ScanStatus, v.ScanError != "", unixTimestamp(v.ScannedAt), unixTimestamp(v.CreatedAt)}
}
func FromRemotePlaylist(v source.Playlist) RemotePlaylist {
	return RemotePlaylist{v.ID, SourceID(v.Source), v.RemoteID, v.Title, v.Count, v.ReadOnly}
}
func FromQueue(v store.QueueState) QueueSnapshot {
	return QueueSnapshot{append([]string{}, v.IDs...), v.Index, v.Position}
}
func FromPlayer(v player.State) PlaybackSnapshot {
	var current *Song
	if v.Current != nil {
		s := FromSong(*v.Current)
		current = &s
	}
	return PlaybackSnapshot{items(v.Queue, FromSong), v.Index, current, PlaybackStatus(enumInt(playbackStates, int(v.PlaybackState))), v.Position.Milliseconds(), v.Duration.Milliseconds(), PlaybackMode(enumInt(playbackModes, int(v.Mode))), v.Volume, v.CompDB, v.SongCompDB, v.AutoGain, v.Muted, v.Awaiting, v.Request, timestamp(v.SleepUntil), Quality(enumInt(qualities, int(v.Quality)))}
}
func FromStream(v media.Stream) StreamInfo {
	return StreamInfo{v.Codec, v.DurationMS, timestamp(v.ExpiresAt), v.Quality, v.ClipStartMS, v.ClipEndMS}
}
func FromEngineStream(v media.Stream) EngineStream {
	headers := make(map[string]string, len(v.Headers))
	for k, val := range v.Headers {
		headers[k] = val
	}
	return EngineStream{v.URL, headers, v.Codec, v.DurationMS, timestamp(v.ExpiresAt), v.Quality, v.ClipStartMS, v.ClipEndMS}
}
func FromSourceStream(v source.Stream) StreamInfo {
	return StreamInfo{v.Codec, v.Duration.Milliseconds(), timestamp(v.ExpiresAt), v.Quality, 0, 0}
}
func FromLyricWord(v lyrics.Word) LyricWord {
	return LyricWord{v.StartMS, v.DurationMS, v.Text}
}
func FromLyricLine(v lyrics.Line) LyricLine {
	return LyricLine{int64(v.StartMS), v.EndMS, v.Text, v.Translation, items(v.Words, FromLyricWord)}
}
func FromBrowseRef(v source.BrowseRef) *BrowseRef {
	if v.Source == "" && v.Kind == "" && v.ID == "" {
		return nil
	}
	return &BrowseRef{SourceID(v.Source), BrowseKind(v.Kind), v.ID}
}
func FromBrowseEntry(v source.BrowseEntry) BrowseEntry {
	var track *Track
	if v.Track != nil {
		t := FromTrack(*v.Track)
		track = &t
	}
	return BrowseEntry{
		Title:    v.Title,
		Subtitle: v.Subtitle,
		Cover:    v.Cover,
		Ref:      FromBrowseRef(v.Ref),
		Track:    track,
	}
}
func FromBrowsePage(v source.BrowsePage) BrowsePage {
	return BrowsePage{
		Title:       v.Title,
		Description: v.Description,
		Cover:       v.Cover,
		Notice:      v.Notice,
		Entries:     items(v.Entries, FromBrowseEntry),
		Page:        v.Page,
		HasMore:     v.HasMore,
	}
}
func FromBrowsePageFor(v source.BrowsePage, ref source.BrowseRef) BrowsePage {
	out := FromBrowsePage(v)
	out.Importable = source.CanImportBrowseRef(ref)
	return out
}
func FromProfiles(v []source.BrowseEntry) ProfileList { return ProfileList{items(v, FromBrowseEntry)} }
func FromCommentQuote(v source.CommentQuote) CommentQuote {
	if v.Deleted {
		v.Content = ""
	}
	return CommentQuote{v.ID, v.Author, FromBrowseRef(v.AuthorRef), v.Content, v.Deleted}
}
func FromComment(v source.Comment) Comment {
	out := Comment{
		ID: v.ID, Author: v.Author, AuthorRef: FromBrowseRef(v.AuthorRef), Avatar: v.Avatar,
		Content: v.Content, Likes: decimal(v.Likes), CreatedAt: timestamp(v.CreatedAt), ReplyCount: v.ReplyCount,
		ParentID: v.ParentID, RootID: v.RootID, AuthorLevel: v.AuthorLevel,
		AuthorBadges: append([]string{}, v.AuthorBadges...), Location: v.Location,
		Hot: v.Hot, Pinned: v.Pinned, UpLiked: v.UpLiked,
	}
	if v.Quoted != nil {
		quote := FromCommentQuote(*v.Quoted)
		out.Quoted = &quote
	}
	out.Replies = items(v.Replies, func(reply source.Comment) Comment {
		reply.Replies = nil // 只投影一层预览，完整回复由 content.comments 分页返回。
		return FromComment(reply)
	})
	return out
}
func FromComments(v source.CommentPage) CommentPage {
	out := CommentPage{Comments: items(v.Comments, FromComment), Page: v.Page, HasMore: v.HasMore, Notice: v.Notice}
	if v.Root != nil {
		root := FromComment(*v.Root)
		out.Root = &root
	}
	return out
}
func FromUser(v source.User) User { return User{v.ID, v.Name, v.Avatar, v.LoggedIn} }
func FromSource(v source.Source) SourceInfo {
	return FromSourceInfo(v, source.NewRegistry(v).Manifest(v.ID()))
}

func FromSourceInfo(src source.Source, m source.SourceManifest) SourceInfo {
	if m.ID == "" {
		m = source.DefaultManifest(src)
	}
	return sourceInfo(m, src.User())
}

func sourceInfo(m source.SourceManifest, user source.User) SourceInfo {
	headers := make(map[string]string, len(m.CoverHeaders))
	maps.Copy(headers, m.CoverHeaders)
	return SourceInfo{
		ID: SourceID(m.ID), Name: m.Name, Mark: m.Mark, Capabilities: FromCapabilities(m.Caps), User: FromUser(user),
		LoginAppName: m.LoginAppName, LyricName: m.LyricName, Aliases: append([]string{}, m.Aliases...),
		Brand:    BrandMeta{AccentHex: m.Brand.AccentHex, BadgeText: m.Brand.BadgeText, IconKey: m.Brand.IconKey, IconSVG: m.Brand.IconSVG},
		WebLogin: fromWebLogin(m.WebLogin), URLHints: append([]string{}, m.URLHints...),
		SupportsTypedSearch: m.SupportsTypedSearch, SupportsFM: m.SupportsFM, SupportsLike: m.SupportsLike,
		SupportsFMTrash: m.SupportsFMTrash, SupportsPlaylistManage: m.SupportsPlaylistManage,
		SupportsMultiPart: m.SupportsMultiPart, SupportsOfficialLyrics: m.SupportsOfficialLyrics,
		CoverHeaders: headers, NonWritableRemotePrefixes: append([]string{}, m.NonWritableRemotePrefixes...),
	}
}

func fromWebLogin(p *source.WebLoginPolicy) *WebLoginPolicy {
	if p == nil {
		return nil
	}
	return &WebLoginPolicy{
		MobileURL: p.MobileURL, WideURL: p.WideURL, MobileUserAgent: p.MobileUserAgent, WideUserAgent: p.WideUserAgent,
		WideViewportOnMobile: p.WideViewportOnMobile, CookieURLs: append([]string{}, p.CookieURLs...),
		AllowedDomains: append([]string{}, p.AllowedDomains...), AllowedCookies: append([]string{}, p.AllowedCookies...),
		RequiredCookie: p.RequiredCookie,
	}
}

func FromExternalLink(v source.ExternalLink) ExternalLink {
	return ExternalLink{
		WebURL: v.WebURL, AppURL: v.AppURL,
		AndroidPackages: append([]string{}, v.AndroidPackages...), Label: v.Label,
	}
}

func FromLyricProvider(v lyrics.ProviderInfo) LyricProviderInfo {
	return LyricProviderInfo{
		ID: v.ID, Name: v.Name, Mark: v.Mark, Kind: v.Kind,
		SupportsSearch: v.SupportsSearch, SupportsWordSync: v.SupportsWordSync,
	}
}

func FromCapabilities(v source.Capability) SourceCapabilities {
	names := []string{}
	var known source.Capability
	for _, c := range Capabilities {
		known |= c.Bit
		if v.Has(c.Bit) {
			names = append(names, c.Name)
		}
	}
	return SourceCapabilities{names, decimal(int64(v &^ known))}
}

// PublicRemote strips credentials and query/fragment; an invalid URL-like value
// is omitted rather than risking accidental secret disclosure. SCP-style remotes
// use only user@host:path, with no password component.
func PublicRemote(v string) string {
	v = strings.TrimSpace(v)
	if strings.Contains(v, "://") {
		u, err := url.Parse(v)
		if err != nil || u.Hostname() == "" {
			return ""
		}
		u.User = nil
		u.RawQuery = ""
		u.ForceQuery = false
		u.Fragment = ""
		return u.String()
	}
	if strings.ContainsAny(v, "?#\r\n") {
		return ""
	}
	if at := strings.IndexByte(v, '@'); at >= 0 && strings.Contains(v[:at], ":") {
		return ""
	}
	return v
}
func backend(v coresync.Backend) SyncBackend {
	if v == "" {
		return SyncBackend(coresync.BackendAuto)
	}
	return SyncBackend(v)
}
func FromSyncConfig(v coresync.Config) SyncConfig {
	return SyncConfig{backend(v.Backend), PublicRemote(v.Remote), v.Branch, v.Auto, v.SyncAccounts}
}
func FromSyncStatus(v coresync.Status) SyncStatus {
	return SyncStatus{backend(v.RequestedBackend), backend(v.ActualBackend), v.Configured, PublicRemote(v.Remote), v.Branch, v.Auto, v.SyncAccounts, v.KeyCached, v.KeyMatchesRepo, v.KeyVersion, timestamp(v.LastSyncAt), v.LastError != "", v.KeyIssue != "", v.ConflictTx, v.Conflicts, len(v.Warnings)}
}

func enumInt(values []IntValue, v int) string {
	for _, p := range values {
		if p.Core == v {
			return p.Name
		}
	}
	return "unknown:" + strconv.Itoa(v)
}

type IntValue struct {
	Core int
	Name string
}

var playbackStates = []IntValue{{int(media.StateIdle), "idle"}, {int(media.StateBuffering), "buffering"}, {int(media.StatePlaying), "playing"}, {int(media.StatePaused), "paused"}, {int(media.StateEnded), "ended"}, {int(media.StateFailed), "failed"}}
var playbackModes = []IntValue{{int(player.ModeListLoop), "list_loop"}, {int(player.ModeLoopOne), "loop_one"}, {int(player.ModeShuffle), "shuffle"}, {int(player.ModeOrdered), "ordered"}}
var qualities = []IntValue{{int(source.QualityAuto), "auto"}, {int(source.QualityHigh), "high"}, {int(source.QualityLossless), "lossless"}}

type CapabilityValue struct {
	Bit  source.Capability
	Name string
}

var Capabilities = []CapabilityValue{
	{source.CapSearch, "search"}, {source.CapMultiPart, "multi_part"}, {source.CapRemotePlaylists, "remote_playlists"}, {source.CapOfficialLyrics, "official_lyrics"}, {source.CapQualitySelect, "quality_select"}, {source.CapLossless, "lossless"}, {source.CapDailyRecommendations, "daily_recommendations"}, {source.CapPlaylistWrite, "playlist_write"}, {source.CapAccount, "account"}, {source.CapComments, "comments"}, {source.CapRelated, "related"}, {source.CapBrowse, "browse"},
}

func FromClip(v store.Clip) Clip { return Clip{v.StartMS, v.EndMS} }
func FromPreferences(v app.Preferences) Preferences {
	return Preferences{v.Volume, v.CompDB, v.AutoGain, Quality(enumInt(qualities, int(v.Quality))), PlaybackMode(enumInt(playbackModes, v.Mode)), v.PlayingPlaylist, v.LocalFirst, v.Mouse}
}
func FromDownload(v store.Download) Download {
	return Download{v.SongID, v.Path, decimal(v.Size), v.Codec, v.DurationMS, timestamp(v.CreatedAt)}
}
func FromDownloadEntry(v store.DownloadEntry) DownloadEntry {
	var s *Song
	if v.Song.ID != "" || v.Song.ExternalID() != "" {
		projected := FromSong(v.Song)
		s = &projected
	}
	return DownloadEntry{FromDownload(v.Download), s}
}
func FromDownloadProgress(v download.Progress) DownloadProgress {
	return DownloadProgress{decimal(v.Done), decimal(v.Total)}
}
func FromDownloadResult(v app.DownloadResult) DownloadResult {
	return DownloadResult{FromSong(v.Song), v.Path, decimal(v.Size), v.Err != nil}
}
func FromLyricBinding(v store.LyricBinding) LyricBinding {
	return LyricBinding{BindingKind(v.Kind), SourceID(v.Source), v.ExternalID, v.Page, decimal(v.CID), decimal(v.LRCLIBID), v.Path, v.SongID, v.Title, v.Artist, int64(v.Duration) * 1000, int64(v.OffsetMS), unixTimestamp(v.BoundAt)}
}
func lyricBinding(v *store.LyricBinding) *LyricBinding {
	if v == nil {
		return nil
	}
	b := FromLyricBinding(*v)
	return &b
}
func FromSongAnnotation(v store.SongAnnotation) SongAnnotation {
	return SongAnnotation{v.SongID, v.CustomTitle, int64(v.LyricOffsetMS), v.CompDB, v.ClipStartMS, v.ClipEndMS, lyricBinding(v.LyricBind)}
}
func FromLyricsResult(v app.LyricsResult) LyricsResult {
	return LyricsResult{items(v.Lines, FromLyricLine), int64(v.OffsetMS), BindingScope(v.OffsetKey), v.Source, v.Bound, v.Degraded, v.Warning != "", lyricBinding(v.Binding), BindingScope(v.BindingKind)}
}
func FromLyricCandidate(v app.LyricCandidate) LyricCandidate {
	return LyricCandidate{BindingKind(v.Kind), SourceID(v.Source), v.ExternalID, v.Page, decimal(v.CID), decimal(v.LRCLIBID), v.Path, v.SongID, v.Title, v.Artist, int64(v.Duration) * 1000, v.HasSynced, v.Known, v.Mark}
}
func FromLyricPreview(v app.LyricPreview) LyricPreview {
	return LyricPreview{items(v.Lines, FromLyricLine), v.Label, v.Count, FromLyricBinding(v.Binding)}
}
func FromSearchResult(v app.SearchResult) SearchResult {
	return SearchResult{items(v.Candidates, FromCandidate), v.Pages, v.Warn != nil}
}
func FromTypedSearch(v app.TypedSearchResult) TypedSearchPage {
	warn := ""
	if v.Warn != nil {
		warn = v.Warn.Error()
	}
	return TypedSearchPage{
		Entries: items(v.Entries, FromBrowseEntry),
		HasMore: v.HasMore,
		Warning: warn,
	}
}
func FromLibraryScan(v app.LibraryScan) LibraryScan {
	return LibraryScan{FromPlaylist(v.Playlist), v.Subdirs, v.Scanned, v.Added, v.Reused, v.Missing, len(v.Warnings)}
}
