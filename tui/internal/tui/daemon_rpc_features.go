package tui

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// ---- Auth / Sources RPC ----

type daemonSourceInfo struct {
	ID                        source.ID              `json:"id"`
	Name                      string                 `json:"name"`
	Mark                      string                 `json:"mark"`
	Caps                      []string               `json:"caps"`
	CapsMask                  source.Capability      `json:"caps_mask"`
	SupportsLogin             bool                   `json:"supports_login"`
	SupportsTypedSearch       bool                   `json:"supports_typed_search,omitempty"`
	LoggedIn                  bool                   `json:"logged_in"`
	UserID                    string                 `json:"user_id,omitempty"`
	Username                  string                 `json:"username,omitempty"`
	LoginAppName              string                 `json:"login_app_name,omitempty"`
	LyricName                 string                 `json:"lyric_name,omitempty"`
	Aliases                   []string               `json:"aliases,omitempty"`
	Brand                     source.BrandMeta       `json:"brand"`
	WebLogin                  *source.WebLoginPolicy `json:"web_login,omitempty"`
	URLHints                  []string               `json:"url_hints,omitempty"`
	SupportsFM                bool                   `json:"supports_fm"`
	SupportsLike              bool                   `json:"supports_like"`
	SupportsFMTrash           bool                   `json:"supports_fm_trash"`
	SupportsPlaylistManage    bool                   `json:"supports_playlist_manage"`
	SupportsMultiPart         bool                   `json:"supports_multi_part"`
	SupportsOfficialLyrics    bool                   `json:"supports_official_lyrics"`
	NonWritableRemotePrefixes []string               `json:"non_writable_remote_prefixes,omitempty"`
}

type daemonAuthAccount struct {
	Source       source.ID `json:"source"`
	Name         string    `json:"name"`
	Mark         string    `json:"mark,omitempty"`
	LoginAppName string    `json:"login_app_name,omitempty"`
	LoggedIn     bool      `json:"logged_in"`
	UserID       string    `json:"user_id,omitempty"`
	Username     string    `json:"username,omitempty"`
	Avatar       string    `json:"avatar,omitempty"`
}

type daemonLoginStartResult struct {
	Source       string `json:"source"`
	Method       string `json:"method"`
	Key          string `json:"key"`
	URL          string `json:"url"`
	State        string `json:"state"`
	LoginAppName string `json:"login_app_name,omitempty"`
}

type daemonLoginPollResult struct {
	Source   string             `json:"source"`
	Code     int                `json:"code"`
	Message  string             `json:"message"`
	LoggedIn bool               `json:"logged_in"`
	Expired  bool               `json:"expired"`
	State    string             `json:"state"`
	Account  *daemonAuthAccount `json:"account,omitempty"`
}

// AuthSources 通过 daemon RPC auth.sources 查询全部已注册音源能力与登录摘要。
func (c *DaemonClient) AuthSources(ctx context.Context) ([]daemonSourceInfo, error) {
	var res struct {
		Sources []daemonSourceInfo `json:"sources"`
	}
	if err := c.Call(ctx, "auth.sources", nil, &res); err != nil {
		return nil, err
	}
	return res.Sources, nil
}

// AuthAccounts 通过 daemon RPC auth.accounts 查询（可选刷新校验）各音源账号状态。
func (c *DaemonClient) AuthAccounts(ctx context.Context, refresh bool) ([]daemonAuthAccount, error) {
	var res struct {
		Accounts []daemonAuthAccount `json:"accounts"`
	}
	if err := c.Call(ctx, "auth.accounts", map[string]any{"refresh": refresh}, &res); err != nil {
		return nil, err
	}
	return res.Accounts, nil
}

// AuthLoginStart 通过 daemon RPC auth.login.start 获取二维码登录会话。
func (c *DaemonClient) AuthLoginStart(ctx context.Context, src, method string) (daemonLoginStartResult, error) {
	if method == "" {
		method = "qr"
	}
	var res daemonLoginStartResult
	err := c.Call(ctx, "auth.login.start", map[string]any{
		"source": src,
		"method": method,
	}, &res)
	return res, err
}

// AuthLoginPoll 通过 daemon RPC auth.login.poll 轮询二维码扫码状态。
func (c *DaemonClient) AuthLoginPoll(ctx context.Context, src, key string) (daemonLoginPollResult, error) {
	var res daemonLoginPollResult
	err := c.Call(ctx, "auth.login.poll", map[string]any{
		"source": src,
		"key":    key,
	}, &res)
	return res, err
}

// AuthLoginCancel 通过 daemon RPC auth.login.cancel 取消进行中的登录尝试。
func (c *DaemonClient) AuthLoginCancel(ctx context.Context, src, key string) error {
	return c.Call(ctx, "auth.login.cancel", map[string]any{
		"source": src,
		"key":    key,
	}, nil)
}

// AuthLogout 通过 daemon RPC auth.logout 退出指定音源账号。
func (c *DaemonClient) AuthLogout(ctx context.Context, src string) error {
	return c.Call(ctx, "auth.logout", map[string]any{"source": src}, nil)
}

// ---- Browse & Content RPC ----

func toBrowseEntry(item contentBrowseEntry) source.BrowseEntry {
	entry := source.BrowseEntry{
		Title:    item.Title,
		Subtitle: item.Subtitle,
		Cover:    item.Cover,
	}
	if item.BrowseRef != nil {
		entry.Ref = source.BrowseRef{
			Source: item.BrowseRef.Source,
			Kind:   item.BrowseRef.Kind,
			ID:     item.BrowseRef.ID,
		}
	}
	if item.Track != nil {
		t := item.Track.toTrack()
		entry.Track = &t
	}
	return entry
}

func toBrowseEntries(items []contentBrowseEntry) []source.BrowseEntry {
	out := make([]source.BrowseEntry, 0, len(items))
	for _, item := range items {
		out = append(out, toBrowseEntry(item))
	}
	return out
}

// BrowseRoots 通过 daemon RPC browse.roots 拉取全部音源的发现/电台根入口。
func (c *DaemonClient) BrowseRoots(ctx context.Context) ([]source.BrowseEntry, error) {
	var res struct {
		Entries []contentBrowseEntry `json:"entries"`
	}
	if err := c.Call(ctx, "browse.roots", nil, &res); err != nil {
		return nil, err
	}
	return toBrowseEntries(res.Entries), nil
}

type daemonBrowsePage struct {
	source.BrowsePage
	Importable *bool
}

// BrowsePage 通过 daemon RPC browse.page 拉取指定浏览页面。
func (c *DaemonClient) BrowsePage(ctx context.Context, ref source.BrowseRef, page int) (daemonBrowsePage, error) {
	var res struct {
		Title       string               `json:"title"`
		Description string               `json:"description"`
		Cover       string               `json:"cover"`
		Notice      string               `json:"notice"`
		Entries     []contentBrowseEntry `json:"entries"`
		Page        int                  `json:"page"`
		HasMore     bool                 `json:"has_more"`
		Importable  *bool                `json:"importable"`
	}
	if err := c.Call(ctx, "browse.page", map[string]any{
		"browse_ref": publicBrowseRef(ref),
		"page":       max(1, page),
	}, &res); err != nil {
		return daemonBrowsePage{}, err
	}
	return daemonBrowsePage{Importable: res.Importable, BrowsePage: source.BrowsePage{
		Title:       res.Title,
		Description: res.Description,
		Cover:       res.Cover,
		Notice:      res.Notice,
		Entries:     toBrowseEntries(res.Entries),
		Page:        max(1, res.Page),
		HasMore:     res.HasMore,
	}}, nil
}

// BrowseParse 通过 daemon RPC browse.parse 解析主页/电台链接。
func (c *DaemonClient) BrowseParse(ctx context.Context, text string) (source.BrowseRef, error) {
	var res struct {
		Ref *contentBrowseRef `json:"ref"`
	}
	if err := c.Call(ctx, "browse.parse", map[string]any{"text": text}, &res); err != nil {
		return source.BrowseRef{}, err
	}
	if res.Ref == nil {
		return source.BrowseRef{}, nil
	}
	return source.BrowseRef{
		Source: res.Ref.Source,
		Kind:   res.Ref.Kind,
		ID:     res.Ref.ID,
	}, nil
}

func daemonSongLookupParams(song store.Song) map[string]any {
	song = store.NormalizeSong(song)
	if song.Source != "" && song.Source != string(source.Local) && song.ExternalID() != "" {
		return map[string]any{"track_ref": daemonTrackRefParam(song)}
	}
	if song.ID != "" {
		return map[string]any{"song_id": song.ID}
	}
	if song.Source != "" && song.ExternalID() != "" {
		return map[string]any{"track_ref": daemonTrackRefParam(song)}
	}
	return map[string]any{}
}

// BrowseProfiles 通过 daemon RPC browse.profiles 查询曲目关联的歌手/UP主/电台主页。
func (c *DaemonClient) BrowseProfiles(ctx context.Context, song store.Song, authorsOnly bool) ([]source.BrowseEntry, error) {
	params := daemonSongLookupParams(song)
	params["authors_only"] = authorsOnly
	var res struct {
		Entries []contentBrowseEntry `json:"entries"`
	}
	if err := c.Call(ctx, "browse.profiles", params, &res); err != nil {
		return nil, err
	}
	return toBrowseEntries(res.Entries), nil
}

type daemonCommentQuote struct {
	ID      string `json:"id,omitempty"`
	Author  string `json:"author,omitempty"`
	Content string `json:"content,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
}

type daemonComment struct {
	ID           string              `json:"id"`
	Author       string              `json:"author"`
	AuthorRef    *contentBrowseRef   `json:"author_ref,omitempty"`
	Content      string              `json:"content"`
	Likes        string              `json:"likes"`
	CreatedAt    string              `json:"created_at,omitempty"`
	ReplyCount   int                 `json:"reply_count"`
	ParentID     string              `json:"parent_id,omitempty"`
	RootID       string              `json:"root_id,omitempty"`
	AuthorLevel  int                 `json:"author_level,omitempty"`
	AuthorBadges []string            `json:"author_badges,omitempty"`
	Location     string              `json:"location,omitempty"`
	Hot          bool                `json:"hot,omitempty"`
	Pinned       bool                `json:"pinned,omitempty"`
	UpLiked      bool                `json:"up_liked,omitempty"`
	Quoted       *daemonCommentQuote `json:"quoted,omitempty"`
	Replies      []daemonComment     `json:"replies,omitempty"`
}

func toSourceComment(c daemonComment) source.Comment {
	likes, _ := strconv.ParseInt(strings.TrimSpace(c.Likes), 10, 64)
	var createdAt time.Time
	if c.CreatedAt != "" {
		if t, err := time.Parse(time.RFC3339Nano, c.CreatedAt); err == nil {
			createdAt = t
		}
	}
	out := source.Comment{
		ID:           c.ID,
		Author:       c.Author,
		Content:      c.Content,
		Likes:        likes,
		CreatedAt:    createdAt,
		ReplyCount:   c.ReplyCount,
		ParentID:     c.ParentID,
		RootID:       c.RootID,
		AuthorLevel:  c.AuthorLevel,
		AuthorBadges: c.AuthorBadges,
		Location:     c.Location,
		Hot:          c.Hot,
		Pinned:       c.Pinned,
		UpLiked:      c.UpLiked,
	}
	if c.AuthorRef != nil {
		out.AuthorRef = source.BrowseRef{
			Source: c.AuthorRef.Source,
			Kind:   c.AuthorRef.Kind,
			ID:     c.AuthorRef.ID,
		}
	}
	if c.Quoted != nil {
		out.Quoted = &source.CommentQuote{
			ID:      c.Quoted.ID,
			Author:  c.Quoted.Author,
			Content: c.Quoted.Content,
			Deleted: c.Quoted.Deleted,
		}
	}
	if len(c.Replies) > 0 {
		out.Replies = make([]source.Comment, 0, len(c.Replies))
		for _, r := range c.Replies {
			out.Replies = append(out.Replies, toSourceComment(r))
		}
	}
	return out
}

// ContentComments 通过 daemon RPC content.comments 拉取曲目评论或楼中楼回复。
func (c *DaemonClient) ContentComments(ctx context.Context, song store.Song, page int, rootID string) (source.CommentPage, error) {
	params := daemonSongLookupParams(song)
	params["page"] = max(1, page)
	if rootID = strings.TrimSpace(rootID); rootID != "" {
		params["root_id"] = rootID
	}
	var res struct {
		Comments    []daemonComment `json:"comments"`
		RootComment *daemonComment  `json:"root_comment,omitempty"`
		Page        int             `json:"page"`
		HasMore     bool            `json:"has_more"`
		Notice      string          `json:"notice"`
	}
	if err := c.Call(ctx, "content.comments", params, &res); err != nil {
		return source.CommentPage{}, err
	}
	comments := make([]source.Comment, 0, len(res.Comments))
	for _, item := range res.Comments {
		comments = append(comments, toSourceComment(item))
	}
	out := source.CommentPage{
		Comments: comments,
		Page:     max(1, res.Page),
		HasMore:  res.HasMore,
		Notice:   res.Notice,
	}
	if res.RootComment != nil {
		rc := toSourceComment(*res.RootComment)
		out.Root = &rc
	}
	return out, nil
}

// ContentRelated 通过 daemon RPC content.related 拉取曲目的相关推荐。
func (c *DaemonClient) ContentRelated(ctx context.Context, song store.Song) ([]source.Candidate, error) {
	params := daemonSongLookupParams(song)
	var res struct {
		Candidates []struct {
			Track     rpcLibraryTrack `json:"track"`
			PlayCount string          `json:"play_count"`
			VIP       bool            `json:"vip"`
		} `json:"candidates"`
	}
	if err := c.Call(ctx, "content.related", params, &res); err != nil {
		return nil, err
	}
	out := make([]source.Candidate, 0, len(res.Candidates))
	for _, item := range res.Candidates {
		play, _ := strconv.ParseInt(strings.TrimSpace(item.PlayCount), 10, 64)
		out = append(out, source.Candidate{
			Track: item.Track.toTrack(),
			Play:  play,
			VIP:   item.VIP,
		})
	}
	return out, nil
}

// ---- Lyrics & Binding RPC ----

type daemonLyricWord struct {
	StartMS    int64  `json:"start_ms"`
	DurationMS int64  `json:"duration_ms"`
	Text       string `json:"text"`
}

type daemonLyricLine struct {
	StartMS     int               `json:"start_ms"`
	EndMS       int64             `json:"end_ms,omitempty"`
	Text        string            `json:"text"`
	Translation string            `json:"translation,omitempty"`
	Words       []daemonLyricWord `json:"words,omitempty"`
}

func toLyricLines(src []daemonLyricLine) []lyrics.Line {
	if len(src) == 0 {
		return nil
	}
	out := make([]lyrics.Line, 0, len(src))
	for _, line := range src {
		l := lyrics.Line{
			StartMS:     line.StartMS,
			EndMS:       line.EndMS,
			Text:        line.Text,
			Translation: line.Translation,
		}
		if len(line.Words) > 0 {
			l.Words = make([]lyrics.Word, 0, len(line.Words))
			for _, w := range line.Words {
				l.Words = append(l.Words, lyrics.Word{
					StartMS:    w.StartMS,
					DurationMS: w.DurationMS,
					Text:       w.Text,
				})
			}
		}
		out = append(out, l)
	}
	return out
}

type daemonLyricsResult struct {
	SongID    string
	Lines     []lyrics.Line
	Plain     string
	Synced    bool
	OffsetMS  int
	OffsetKey store.BindingScope
	Source    string
	Bound     bool
	Degraded  bool
	Warning   string
}

type daemonLyricCandidate struct {
	Kind       string    `json:"kind"`
	Source     source.ID `json:"source,omitempty"`
	ExternalID string    `json:"external_id,omitempty"`
	Page       int       `json:"page,omitempty"`
	CID        int64     `json:"cid,omitempty"`
	LRCLIBID   int64     `json:"lrclib_id,omitempty"`
	Path       string    `json:"path,omitempty"`
	SongID     string    `json:"song_id,omitempty"`
	Title      string    `json:"title,omitempty"`
	Artist     string    `json:"artist,omitempty"`
	Duration   int       `json:"duration,omitempty"`
	HasSynced  bool      `json:"has_synced"`
	Known      bool      `json:"known"`
	Mark       string    `json:"mark,omitempty"`
}

func toDaemonLyricCandidate(c app.LyricCandidate) daemonLyricCandidate {
	return daemonLyricCandidate{
		Kind:       c.Kind,
		Source:     c.Source,
		ExternalID: c.ExternalID,
		Page:       c.Page,
		CID:        c.CID,
		LRCLIBID:   c.LRCLIBID,
		Path:       c.Path,
		SongID:     c.SongID,
		Title:      c.Title,
		Artist:     c.Artist,
		Duration:   c.Duration,
		HasSynced:  c.HasSynced,
		Known:      c.Known,
		Mark:       c.Mark,
	}
}

func fromDaemonLyricCandidate(c daemonLyricCandidate) app.LyricCandidate {
	return app.LyricCandidate{
		Kind:       c.Kind,
		Source:     c.Source,
		ExternalID: c.ExternalID,
		Page:       c.Page,
		CID:        c.CID,
		LRCLIBID:   c.LRCLIBID,
		Path:       c.Path,
		SongID:     c.SongID,
		Title:      c.Title,
		Artist:     c.Artist,
		Duration:   c.Duration,
		HasSynced:  c.HasSynced,
		Known:      c.Known,
		Mark:       c.Mark,
	}
}

// Lyrics 通过 daemon RPC lyrics.get 获取含逐字时间轴与译文的完整歌词。
func (c *DaemonClient) Lyrics(ctx context.Context, song store.Song, force bool) (daemonLyricsResult, error) {
	params := daemonSongLookupParams(song)
	if force {
		params["force"] = true
	}
	var res struct {
		SongID    string            `json:"song_id"`
		Lines     []daemonLyricLine `json:"lines"`
		Plain     string            `json:"plain"`
		Synced    bool              `json:"synced"`
		OffsetMS  int               `json:"offset_ms"`
		OffsetKey string            `json:"offset_key"`
		Source    string            `json:"source"`
		Bound     bool              `json:"bound"`
		Degraded  bool              `json:"degraded"`
		Warning   string            `json:"warning"`
	}
	if err := c.Call(ctx, "lyrics.get", params, &res); err != nil {
		return daemonLyricsResult{}, err
	}
	return daemonLyricsResult{
		SongID:    res.SongID,
		Lines:     toLyricLines(res.Lines),
		Plain:     res.Plain,
		Synced:    res.Synced,
		OffsetMS:  res.OffsetMS,
		OffsetKey: store.BindingScope(res.OffsetKey),
		Source:    res.Source,
		Bound:     res.Bound,
		Degraded:  res.Degraded,
		Warning:   res.Warning,
	}, nil
}

// LyricsProviders 按注册顺序返回歌词来源（包括只支持手动绑定的来源）。
func (c *DaemonClient) LyricsProviders(ctx context.Context) ([]lyrics.ProviderInfo, error) {
	var res struct {
		Providers []struct {
			ID               string `json:"id"`
			Name             string `json:"name"`
			Mark             string `json:"mark"`
			Kind             string `json:"kind"`
			SupportsSearch   bool   `json:"supports_search"`
			SupportsWordSync bool   `json:"supports_word_sync"`
		} `json:"providers"`
	}
	if err := c.Call(ctx, "lyrics.providers", nil, &res); err != nil {
		return nil, err
	}
	out := make([]lyrics.ProviderInfo, len(res.Providers))
	for i, p := range res.Providers {
		out[i] = lyrics.ProviderInfo(p)
	}
	return out, nil
}

// LyricCandidates 通过 daemon RPC lyrics.candidates 搜索歌词候选。
func (c *DaemonClient) LyricCandidates(ctx context.Context, song store.Song, query, filter string) ([]app.LyricCandidate, error) {
	params := daemonSongLookupParams(song)
	params["query"] = query
	if filter != "" {
		params["source"] = filter
	}
	var res struct {
		Candidates []daemonLyricCandidate `json:"candidates"`
	}
	if err := c.Call(ctx, "lyrics.candidates", params, &res); err != nil {
		return nil, err
	}
	out := make([]app.LyricCandidate, 0, len(res.Candidates))
	for _, item := range res.Candidates {
		out = append(out, fromDaemonLyricCandidate(item))
	}
	return out, nil
}

// PreviewLyrics 通过 daemon RPC lyrics.preview 预览某个歌词候选。
func (c *DaemonClient) PreviewLyrics(ctx context.Context, song store.Song, cand app.LyricCandidate) (app.LyricPreview, error) {
	params := daemonSongLookupParams(song)
	dc := toDaemonLyricCandidate(cand)
	params["candidate"] = &dc
	var res struct {
		Label   string             `json:"label"`
		Count   int                `json:"count"`
		Lines   []daemonLyricLine  `json:"lines"`
		Binding store.LyricBinding `json:"binding"`
	}
	if err := c.Call(ctx, "lyrics.preview", params, &res); err != nil {
		return app.LyricPreview{}, err
	}
	return app.LyricPreview{
		Label:   res.Label,
		Count:   res.Count,
		Lines:   toLyricLines(res.Lines),
		Binding: res.Binding,
	}, nil
}

// BindLyrics 通过 daemon RPC lyrics.bind 绑定歌词来源。
func (c *DaemonClient) BindLyrics(ctx context.Context, song store.Song, cand app.LyricCandidate) (bool, error) {
	params := daemonSongLookupParams(song)
	dc := toDaemonLyricCandidate(cand)
	params["candidate"] = &dc
	var res struct {
		Bound bool `json:"bound"`
	}
	err := c.Call(ctx, "lyrics.bind", params, &res)
	return res.Bound, err
}

// UnbindLyrics 通过 daemon RPC lyrics.unbind 解除歌词绑定。
func (c *DaemonClient) UnbindLyrics(ctx context.Context, song store.Song) error {
	return c.Call(ctx, "lyrics.unbind", daemonSongLookupParams(song), nil)
}

// SaveLyricOffset 通过 daemon RPC lyrics.offset 保存歌词偏移量。
func (c *DaemonClient) SaveLyricOffset(ctx context.Context, song store.Song, scope store.BindingScope, offsetMS int) error {
	params := daemonSongLookupParams(song)
	params["offset_ms"] = offsetMS
	if scope != "" {
		params["offset_key"] = string(scope)
	}
	return c.Call(ctx, "lyrics.offset", params, nil)
}

// ---- Clip RPC ----

type daemonClipResult struct {
	SongID     string     `json:"song_id"`
	Token      string     `json:"token"`
	StartMS    int64      `json:"start_ms"`
	EndMS      int64      `json:"end_ms"`
	Active     bool       `json:"active"`
	DurationMS int64      `json:"duration_ms"`
	Clip       store.Clip `json:"clip"`
}

// ClipGet 通过 daemon RPC clip.get 查询曲目片段区间。
func (c *DaemonClient) ClipGet(ctx context.Context, song store.Song) (store.Clip, error) {
	var res daemonClipResult
	if err := c.Call(ctx, "clip.get", daemonSongLookupParams(song), &res); err != nil {
		return store.Clip{}, err
	}
	return store.Clip{StartMS: res.StartMS, EndMS: res.EndMS}, nil
}

// ClipBegin 通过 daemon RPC clip.begin 开启当前曲目片段编辑会话并返回防过期 token。
func (c *DaemonClient) ClipBegin(ctx context.Context, song store.Song) (daemonClipResult, error) {
	var res daemonClipResult
	err := c.Call(ctx, "clip.begin", daemonSongLookupParams(song), &res)
	return res, err
}

// ClipEdit 通过 daemon RPC clip.edit 执行片段预览、保存、清除或取消。
func (c *DaemonClient) ClipEdit(ctx context.Context, song store.Song, token, action string, startMS, endMS, posMS int64) (daemonClipResult, error) {
	params := daemonSongLookupParams(song)
	params["token"] = token
	params["action"] = action
	params["start_ms"] = startMS
	params["end_ms"] = endMS
	params["position_ms"] = posMS
	var res daemonClipResult
	err := c.Call(ctx, "clip.edit", params, &res)
	return res, err
}
