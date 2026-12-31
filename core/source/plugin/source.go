package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/netguard"
	"github.com/sheyiyuan/zero-beat/core/source"
)

// A fresh instance (and classification cache) is published for each pool.
type PluginSource struct {
	pool   *vmPool
	kindMu sync.Mutex
	kinds  map[string]source.TrackKind
}

var (
	_ source.Source           = (*PluginSource)(nil)
	_ source.FeatureChecker   = (*PluginSource)(nil)
	_ source.ManifestProvider = (*PluginSource)(nil)
)

// Secondary read-only methods (roots, profiles, sort order) have safe empty
// defaults. Cloud management requires every operation advertised by its UI.
var featureExports = map[string][]string{
	source.FeatureBrowser:              {"browse"},
	source.FeatureBrowseValidator:      {"validateBrowseRef"},
	source.FeatureBrowseImporter:       {"canImportBrowseRef"},
	source.FeatureBrowseTargetParser:   {"parseBrowseTarget"},
	source.FeatureCommentReader:        {"comments"},
	source.FeatureCommentReplyReader:   {"commentReplies"},
	source.FeatureRelatedRecommender:   {"related"},
	source.FeatureTypedSearcher:        {"searchTyped"},
	source.FeatureFMProvider:           {"personalFM"},
	source.FeatureTrackLiker:           {"likeTrack"},
	source.FeatureLikedTracksReader:    {"likedTrackIDs"},
	source.FeatureFMTrasher:            {"trashFMTrack"},
	source.FeatureDailyRecommender:     {"dailyRecommendations"},
	source.FeaturePlaylistWriter:       {"addToPlaylist"},
	source.FeaturePlaylistRemover:      {"removeFromPlaylist"},
	source.FeatureCloudPlaylistManager: {"createPlaylist", "renamePlaylist", "deletePlaylist", "unsubscribePlaylist"},
	source.FeaturePagedPlaylistReader:  {"playlistTracksPage"},
	source.FeatureCoverHeadersProvider: {"coverHeaders"},
	source.FeatureTargetParser:         {"parseTarget"},
	source.FeatureTrackReader:          {"track"},
	source.FeatureLinkOpener:           {"openTrackLink"},
	source.FeatureSessionRefresher:     {"refreshSession"},
	source.FeatureTrackClassifier:      {"trackKind"},
	source.FeatureTrackCapabilities:    {"supportsPlaylistWrite", "supportsFeedback", "supportsRelated"},
}

func (s *PluginSource) SupportsFeature(feature string) bool {
	methods := featureExports[feature]
	if feature == source.FeatureTrackCapabilities {
		return slices.ContainsFunc(methods, func(name string) bool { return s.pool.exports[name] })
	}
	for _, name := range methods {
		if !s.pool.exports[name] {
			return false
		}
	}
	return len(methods) != 0
}

func (s *PluginSource) ID() source.ID { return source.ID(s.pool.manifest.ID) }

func (s *PluginSource) Name() string { return s.pool.manifest.Name }

func (s *PluginSource) Mark() string { return s.pool.manifest.Mark }

func (s *PluginSource) Caps() source.Capability { return s.pool.manifest.caps() }

func (s *PluginSource) Aliases() []string { return slices.Clone(s.pool.manifest.Aliases) }

func (s *PluginSource) LoginAppName() string {
	if value := s.pool.manifest.LoginAppName; value != "" {
		return value
	}
	return s.Name() + " App"
}

func (s *PluginSource) LyricName() string {
	if value := s.pool.manifest.LyricName; value != "" {
		return value
	}
	return s.Name() + "歌词"
}

func (s *PluginSource) Manifest() source.SourceManifest {
	out := source.DefaultManifest(s)
	m := s.pool.manifest
	out.Brand = m.Brand
	if m.WebLogin != nil {
		w := *m.WebLogin
		w.AllowedCookies = slices.Clone(w.AllowedCookies)
		w.AllowedDomains = slices.Clone(w.AllowedDomains)
		w.CookieURLs = slices.Clone(w.CookieURLs)
		out.WebLogin = &w
	}
	out.CoverHeaders = maps.Clone(m.CoverHeaders)
	out.NonWritableRemotePrefixes = slices.Clone(m.NonWritableRemotePrefixes)
	out.URLHints = slices.Clone(m.URLHints)
	return out
}

func (s *PluginSource) Session() map[string]string { return s.pool.state.account.cookies() }

func (s *PluginSource) SetSession(session map[string]string) {
	s.pool.state.account.setSession(session, true)
}

func (s *PluginSource) Logout() { s.SetSession(nil) }

func (s *PluginSource) LoggedIn() bool { return s.User().LoggedIn }

func (s *PluginSource) User() source.User {
	state := s.pool.state.account
	state.mu.Lock()
	defer state.mu.Unlock()
	user := state.user
	user.LoggedIn = s.loggedInLocked(state)
	return user
}

func (s *PluginSource) loggedInLocked(state *accountState) bool {
	if policy := s.pool.manifest.WebLogin; policy != nil && policy.RequiredCookie != "" {
		return state.session[policy.RequiredCookie] != ""
	}
	return state.hasCookies()
}

func (s *PluginSource) PersistSession(store source.AccountStore) (bool, error) {
	return s.flushSession(store, false)
}

// Serialize saves with the final flush. In-flight calls can finish using a
// detached account, but must never overwrite a subsequent installation.
func (s *PluginSource) flushSession(store AccountLoader, detach bool) (bool, error) {
	state := s.pool.state.account
	state.persistMu.Lock()
	defer state.persistMu.Unlock()
	if state.detached {
		return false, nil
	}
	state.detached = detach
	writer, ok := store.(interface{ SaveAccount(string, []byte) error })
	if !ok {
		return false, nil
	}
	state.mu.Lock()
	if !state.dirty {
		state.mu.Unlock()
		return false, nil
	}
	state.dirty = false
	var session map[string]string
	if s.loggedInLocked(state) {
		session = maps.Clone(state.session)
	}
	state.mu.Unlock()

	id := string(s.ID())
	var err error
	if deleter, ok := store.(interface{ DeleteAccount(string) error }); session == nil && ok {
		err = deleter.DeleteAccount(id)
	} else {
		// A string map always marshals to JSON. Save-only stores can also
		// represent a cleared session as null.
		payload, _ := json.Marshal(session)
		if old, loadErr := store.LoadAccount(id); loadErr == nil && bytes.Equal(old, payload) {
			return false, nil
		}
		err = writer.SaveAccount(id, payload)
	}
	if err != nil {
		state.mu.Lock()
		state.dirty = true
		state.mu.Unlock()
	}
	return err == nil, err
}

func (s *PluginSource) Account(ctx context.Context) (source.User, error) {
	state := s.pool.state.account
	state.mu.Lock()
	gen := state.gen
	state.mu.Unlock()
	user, err := invoke[source.User](ctx, s.pool, "account")
	state.mu.Lock()
	defer state.mu.Unlock()
	if gen != state.gen {
		return source.User{}, context.Canceled
	}
	if err != nil {
		return source.User{}, err
	}
	if !user.LoggedIn && state.hasCookies() {
		return source.User{}, source.ErrSessionExpired
	}
	state.user = user
	return user, nil
}

// NewLoginSource stages QR cookies outside the live session until the caller
// accepts the poll. The attempt shares the plugin's network and VM slot limit.
func (s *PluginSource) NewLoginSource() *PluginSource {
	p := s.pool
	login := &PluginSource{pool: &vmPool{
		program: p.program, manifest: p.manifest, exports: p.exports, network: p.network,
		state: newHostState(), slots: p.slots, idle: make(chan *machine, cap(p.slots)),
	}}
	login.SetSession(s.Session())
	return login
}

func (s *PluginSource) StartQRLogin(ctx context.Context) (source.QRCode, error) {
	return invoke[source.QRCode](ctx, s.pool, "startQRLogin")
}

func (s *PluginSource) PollQRLogin(ctx context.Context, key string) (source.LoginStatus, error) {
	return invoke[source.LoginStatus](ctx, s.pool, "pollQRLogin", key)
}

func (s *PluginSource) RefreshSession(ctx context.Context) error {
	return s.pool.action(ctx, "refreshSession")
}

// The plugin owns its entire result set. Never let a returned source field
// route an imported track or browse entry into another account.
func (s *PluginSource) tracks(tracks []source.Track) {
	for i := range tracks {
		tracks[i].Source = s.ID()
	}
}

func (s *PluginSource) candidates(items []source.Candidate) {
	for i := range items {
		items[i].Source = s.ID()
	}
}

func (s *PluginSource) entries(items []source.BrowseEntry) {
	for i := range items {
		if t := items[i].Track; t != nil {
			t.Source = s.ID()
		}
		if items[i].Ref.Kind != "" {
			items[i].Ref.Source = s.ID()
		}
	}
}

func (s *PluginSource) Search(ctx context.Context, keyword string, page int) (source.SearchPage, error) {
	result, err := invoke[source.SearchPage](ctx, s.pool, "search", keyword, page)
	s.candidates(result.Candidates)
	return result, err
}

func (s *PluginSource) Resolve(ctx context.Context, ref source.Ref, quality source.Quality) (source.Resolved, error) {
	record, err := invoke[resolvedRecord](ctx, s.pool, "resolve", refArg(ref), quality)
	if err != nil {
		return source.Resolved{}, err
	}
	result := record.resolved()
	result.Track.Source = s.ID()
	if result.Track.ExternalID == "" {
		result.Track.ExternalID = ref.ExternalID
	}
	if result.Track.Page == 0 {
		result.Track.Page = ref.Page
	}
	u, err := url.Parse(result.Stream.URL)
	if err != nil {
		return source.Resolved{}, errors.New("resolve must return an HTTP(S) stream URL")
	}
	policy := &netguard.StreamPolicy{
		PrivateHosts:         slices.Clone(s.pool.network.hosts),
		AllowLoopbackForTest: s.pool.network.allowLoopback,
	}
	if err := policy.CheckURL(u); err != nil {
		return source.Resolved{}, fmt.Errorf("resolve: %w", err)
	}
	result.Stream.Policy = policy
	return result, nil
}

func (s *PluginSource) Track(ctx context.Context, ref source.Ref) (source.Track, error) {
	track, err := invoke[source.Track](ctx, s.pool, "track", refArg(ref))
	track.Source = s.ID()
	return track, err
}

func (s *PluginSource) Lyrics(ctx context.Context, ref source.Ref) ([]lyrics.Line, string, error) {
	result, err := s.pool.fetchLyrics(ctx, "lyrics", refArg(ref), s.LyricName())
	return result.Lines, result.SourceLabel, err
}

// Core persists ID as a library-wide key. Only the remote ID comes from JS.
func (s *PluginSource) playlist(list *source.Playlist) error {
	list.Source = s.ID()
	list.RemoteID = strings.TrimSpace(list.RemoteID)
	if list.RemoteID == "" {
		return errors.New("playlist missing remote_id")
	}
	list.ID = source.PluginPlaylistID(list.Source, list.RemoteID)
	return nil
}

func (s *PluginSource) RemotePlaylists(ctx context.Context) ([]source.Playlist, error) {
	lists, err := invoke[[]source.Playlist](ctx, s.pool, "remotePlaylists")
	if err != nil {
		return nil, err
	}
	for i := range lists {
		if err = s.playlist(&lists[i]); err != nil {
			return nil, err
		}
	}
	return lists, nil
}

func (s *PluginSource) PlaylistTracks(ctx context.Context, id string) ([]source.Track, error) {
	tracks, err := invoke[[]source.Track](ctx, s.pool, "playlistTracks", id)
	if err == nil && tracks == nil {
		return nil, errors.New("playlistTracks must return an array")
	}
	s.tracks(tracks)
	return tracks, err
}

func (s *PluginSource) PlaylistTracksPage(ctx context.Context, id string, page int) (source.PlaylistTrackPage, error) {
	result, err := invoke[source.PlaylistTrackPage](ctx, s.pool, "playlistTracksPage", id, page)
	if err == nil && result.Tracks == nil {
		return source.PlaylistTrackPage{}, errors.New("playlistTracksPage must return a tracks array")
	}
	s.tracks(result.Tracks)
	return result, err
}

func (s *PluginSource) PlaylistTrackOrder(id string) source.PlaylistOrder {
	order, _ := metadata[source.PlaylistOrder](s.pool, "playlistTrackOrder", id)
	return order
}

func (s *PluginSource) AddToPlaylist(ctx context.Context, id string, ref source.Ref) error {
	return s.pool.action(ctx, "addToPlaylist", id, refArg(ref))
}

func (s *PluginSource) RemoveFromPlaylist(ctx context.Context, id string, ref source.Ref) error {
	return s.pool.action(ctx, "removeFromPlaylist", id, refArg(ref))
}

func (s *PluginSource) CreatePlaylist(ctx context.Context, title string, private bool) (source.Playlist, error) {
	list, err := invoke[source.Playlist](ctx, s.pool, "createPlaylist", title, private)
	if err == nil {
		err = s.playlist(&list)
	}
	return list, err
}

func (s *PluginSource) RenamePlaylist(ctx context.Context, id, title string) error {
	return s.pool.action(ctx, "renamePlaylist", id, title)
}

func (s *PluginSource) DeletePlaylist(ctx context.Context, id string) error {
	return s.pool.action(ctx, "deletePlaylist", id)
}

func (s *PluginSource) UnsubscribePlaylist(ctx context.Context, id string) error {
	return s.pool.action(ctx, "unsubscribePlaylist", id)
}

func (s *PluginSource) ParseTarget(input string, page int) (source.Ref, bool, error) {
	ref, ok, err := parseRef[source.Ref](s.pool, "parseTarget", input, page)
	if ok {
		ref.Source = s.ID()
	}
	return ref, ok, err
}

func (s *PluginSource) OpenTrackLink(ref source.Ref, positionSec int) (source.ExternalLink, bool) {
	link, err := metadata[source.ExternalLink](s.pool, "openTrackLink", refArg(ref), positionSec)
	return link, err == nil && (link.WebURL != "" || link.AppURL != "")
}

func (s *PluginSource) CoverHeaders() map[string]string {
	if !s.pool.exports["coverHeaders"] {
		return maps.Clone(s.pool.manifest.CoverHeaders)
	}
	headers, _ := metadata[map[string]string](s.pool, "coverHeaders")
	return headers
}

func (s *PluginSource) TrackKind(ref source.Ref) source.TrackKind {
	if !s.pool.exports["trackKind"] {
		return source.TrackKindDefault
	}
	key := ref.Key()
	s.kindMu.Lock()
	kind, ok := s.kinds[key]
	s.kindMu.Unlock()
	if ok {
		return kind
	}
	kind, err := metadata[source.TrackKind](s.pool, "trackKind", refArg(ref))
	if err != nil {
		return source.TrackKindDefault
	}
	s.kindMu.Lock()
	if s.kinds == nil || len(s.kinds) >= 256 {
		s.kinds = make(map[string]source.TrackKind)
	}
	s.kinds[key] = kind
	s.kindMu.Unlock()
	return kind
}

func (s *PluginSource) check(name string, arg any) bool {
	ok, err := metadata[bool](s.pool, name, arg)
	return err == nil && ok
}

func (s *PluginSource) trackPolicy(name string, ref source.Ref) bool {
	if !s.pool.exports[name] {
		return s.TrackKind(ref) != source.TrackKindEpisode
	}
	return s.check(name, refArg(ref))
}

func (s *PluginSource) SupportsPlaylistWrite(ref source.Ref) bool {
	return s.trackPolicy("supportsPlaylistWrite", ref)
}

func (s *PluginSource) SupportsFeedback(ref source.Ref) bool {
	return s.trackPolicy("supportsFeedback", ref)
}

func (s *PluginSource) SupportsRelated(ref source.Ref) bool {
	return s.trackPolicy("supportsRelated", ref)
}

func (s *PluginSource) BrowseRoots() []source.BrowseEntry {
	items, _ := metadata[[]source.BrowseEntry](s.pool, "browseRoots")
	s.entries(items)
	return items
}

func (s *PluginSource) TrackProfiles(ctx context.Context, ref source.Ref) ([]source.BrowseEntry, error) {
	if !s.pool.exports["trackProfiles"] {
		return nil, nil
	}
	items, err := invoke[[]source.BrowseEntry](ctx, s.pool, "trackProfiles", refArg(ref))
	s.entries(items)
	return items, err
}

func (s *PluginSource) Browse(ctx context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
	result, err := invoke[source.BrowsePage](ctx, s.pool, "browse", browseArg(ref), page)
	s.entries(result.Entries)
	return result, err
}

func (s *PluginSource) ValidateBrowseRef(ref source.BrowseRef) error {
	raw, err := s.pool.metadata("validateBrowseRef", browseArg(ref))
	if err != nil {
		return err
	}
	switch string(raw) {
	case "true", "null", `""`:
		return nil
	case "false":
		return errors.New("invalid browse reference")
	}
	var message string
	if err = json.Unmarshal(raw, &message); err != nil {
		return fmt.Errorf("validateBrowseRef: %w", err)
	}
	return errors.New(message)
}

func (s *PluginSource) CanImportBrowseRef(ref source.BrowseRef) bool {
	if s.pool.exports["canImportBrowseRef"] {
		return s.check("canImportBrowseRef", browseArg(ref))
	}
	return s.ValidateBrowseRef(ref) == nil && source.DefaultCanImportBrowseRef(ref)
}

func (s *PluginSource) ParseBrowseTarget(input string) (source.BrowseRef, bool, error) {
	ref, ok, err := parseRef[source.BrowseRef](s.pool, "parseBrowseTarget", input)
	if ok {
		ref.Source = s.ID()
	}
	return ref, ok, err
}

func (s *PluginSource) scopeComment(c *source.Comment) {
	if c.AuthorRef.Kind != "" {
		c.AuthorRef.Source = s.ID()
	}
	if c.Quoted != nil && c.Quoted.AuthorRef.Kind != "" {
		c.Quoted.AuthorRef.Source = s.ID()
	}
	for i := range c.Replies {
		s.scopeComment(&c.Replies[i])
	}
}

func (s *PluginSource) commentPage(ctx context.Context, name string, args ...any) (source.CommentPage, error) {
	result, err := invoke[source.CommentPage](ctx, s.pool, name, args...)
	if result.Root != nil {
		s.scopeComment(result.Root)
	}
	for i := range result.Comments {
		s.scopeComment(&result.Comments[i])
	}
	return result, err
}

func (s *PluginSource) Comments(ctx context.Context, ref source.Ref, page int) (source.CommentPage, error) {
	return s.commentPage(ctx, "comments", refArg(ref), page)
}

func (s *PluginSource) CommentReplies(ctx context.Context, ref source.Ref, root string, page int) (source.CommentPage, error) {
	return s.commentPage(ctx, "commentReplies", refArg(ref), root, page)
}

func (s *PluginSource) Related(ctx context.Context, ref source.Ref) ([]source.Candidate, error) {
	items, err := invoke[[]source.Candidate](ctx, s.pool, "related", refArg(ref))
	s.candidates(items)
	return items, err
}

func (s *PluginSource) SearchTyped(ctx context.Context, keyword string, kind source.SearchKind, page int) (source.TypedSearchResult, error) {
	result, err := invoke[source.TypedSearchResult](ctx, s.pool, "searchTyped", keyword, kind, page)
	s.entries(result.Entries)
	return result, err
}

func (s *PluginSource) PersonalFM(ctx context.Context) ([]source.Track, error) {
	tracks, err := invoke[[]source.Track](ctx, s.pool, "personalFM")
	s.tracks(tracks)
	return tracks, err
}

func (s *PluginSource) DailyRecommendations(ctx context.Context) ([]source.Track, error) {
	tracks, err := invoke[[]source.Track](ctx, s.pool, "dailyRecommendations")
	s.tracks(tracks)
	return tracks, err
}

func (s *PluginSource) LikeTrack(ctx context.Context, ref source.Ref, like bool) error {
	return s.pool.action(ctx, "likeTrack", refArg(ref), like)
}

func (s *PluginSource) LikedTrackIDs(ctx context.Context) (map[string]bool, error) {
	return invoke[map[string]bool](ctx, s.pool, "likedTrackIDs")
}

func (s *PluginSource) TrashFMTrack(ctx context.Context, ref source.Ref, playedSec int) error {
	return s.pool.action(ctx, "trashFMTrack", refArg(ref), playedSec)
}
