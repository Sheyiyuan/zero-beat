// Package bilibili 把 B 站客户端适配成统一的 source.Source。
package bilibili

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/bili"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
)

// Source 是 B 站音源。
var (
	_ source.PlaylistWriter       = (*Source)(nil)
	_ source.PagedPlaylistReader  = (*Source)(nil)
	_ source.CoverHeadersProvider = (*Source)(nil)
	_ source.CommentReader        = (*Source)(nil)
	_ source.CommentReplyReader   = (*Source)(nil)
	_ source.RelatedRecommender   = (*Source)(nil)
)

type Source struct {
	client *bili.Client
}

// New 包装一个 B 站客户端。
func New(client *bili.Client) *Source {
	return &Source{client: client}
}

// ID 实现 source.Source。
func (s *Source) ID() source.ID { return source.Bilibili }

// Name 实现 source.Source。
func (s *Source) Name() string { return "Bilibili" }

// Mark 实现 source.Source。
func (s *Source) Mark() string { return "B" }

// Aliases 实现 source.Aliased。
func (s *Source) Aliases() []string { return []string{"bilibili", "bili", "b站"} }

// LyricName 实现 source.LyricNamer。
func (s *Source) LyricName() string { return "B 站字幕" }

// LoginAppName 实现 source.LoginNamer。
func (s *Source) LoginAppName() string { return "B 站 App" }

// CoverHeaders 实现 source.CoverHeadersProvider：B 站图床需要 Referer。
func (s *Source) CoverHeaders() map[string]string {
	return map[string]string{"Referer": "https://www.bilibili.com/"}
}

// ParseTarget 实现 source.TargetParser：BV 号、av 号与 B 站视频链接。
func (s *Source) ParseTarget(input string, pageOverride int) (source.Ref, bool, error) {
	bvid, err := bili.ParseBVID(input)
	if err != nil {
		return source.Ref{}, false, nil
	}
	page := 1
	if pageOverride > 0 {
		page = pageOverride
	} else if u, uerr := url.Parse(input); uerr == nil && u.Host != "" {
		if v := u.Query().Get("p"); v != "" {
			if n, aerr := strconv.Atoi(v); aerr == nil && n > 0 {
				page = n
			}
		}
	}
	return source.Ref{Source: source.Bilibili, ExternalID: bvid, Page: page}, true, nil
}

// Caps 实现 source.Source。
func (s *Source) Caps() source.Capability {
	return source.CapSearch | source.CapMultiPart | source.CapRemotePlaylists |
		source.CapOfficialLyrics | source.CapQualitySelect | source.CapLossless |
		source.CapPlaylistWrite | source.CapAccount | source.CapComments | source.CapRelated | source.CapBrowse
}

// LoggedIn 实现 source.Source。
func (s *Source) LoggedIn() bool {
	return s != nil && s.client != nil && s.client.LoggedIn()
}

// User 实现 source.Source。
func (s *Source) User() source.User {
	if s == nil || s.client == nil {
		return source.User{}
	}
	u := s.client.User()
	return source.User{
		ID:       strconv.FormatInt(u.Mid, 10),
		Name:     u.Name,
		Avatar:   u.Face,
		LoggedIn: u.LoggedIn,
	}
}

// Account 实现 source.Source。
func (s *Source) Account(ctx context.Context) (source.User, error) {
	u, err := s.client.Nav(ctx)
	if err != nil {
		return source.User{}, err
	}
	return source.User{
		ID:       strconv.FormatInt(u.Mid, 10),
		Name:     u.Name,
		Avatar:   u.Face,
		LoggedIn: u.LoggedIn,
	}, nil
}

// StartQRLogin 实现 source.Source。
func (s *Source) StartQRLogin(ctx context.Context) (source.QRCode, error) {
	qr, err := s.client.StartQRLogin(ctx)
	if err != nil {
		return source.QRCode{}, err
	}
	return source.QRCode{Key: qr.Key, URL: qr.URL}, nil
}

// PollQRLogin 实现 source.Source。
func (s *Source) PollQRLogin(ctx context.Context, key string) (source.LoginStatus, error) {
	st, err := s.client.PollQRLogin(ctx, key)
	if err != nil {
		return source.LoginStatus{}, err
	}
	return source.LoginStatus{
		Code:     st.Code,
		Message:  st.Message,
		LoggedIn: st.LoggedIn,
		Expired:  st.Code == 86038,
	}, nil
}

// Search 实现 source.Source。
func (s *Source) Search(ctx context.Context, keyword string, page int) (source.SearchPage, error) {
	items, pages, err := s.client.Search(ctx, keyword, page)
	if err != nil {
		return source.SearchPage{}, err
	}
	out := source.SearchPage{Page: page, Pages: pages}
	for _, it := range items {
		out.Candidates = append(out.Candidates, source.Candidate{
			Track: source.Track{
				Source:     source.Bilibili,
				ExternalID: it.BVID,
				Page:       1,
				Title:      it.Title,
				Artist:     it.Author,
				Duration:   it.Duration,
				Cover:      it.Cover,
			},
			Play: it.Play,
		})
	}
	return out, nil
}

// Resolve 实现 source.Source。
func (s *Source) Resolve(ctx context.Context, ref source.Ref, quality source.Quality) (source.Resolved, error) {
	page := ref.Page
	if page <= 0 {
		page = 1
	}
	track := source.Track{
		Source:     source.Bilibili,
		ExternalID: ref.ExternalID,
		Page:       page,
		CID:        ref.CID,
	}
	cid := ref.CID
	if cid == 0 {
		info, err := s.client.VideoInfo(ctx, ref.ExternalID)
		if err != nil {
			return source.Resolved{}, err
		}
		chosen := bili.VideoPage{}
		for _, p := range info.Pages {
			if p.Page == page {
				chosen = p
				break
			}
		}
		if chosen.CID == 0 && len(info.Pages) > 0 {
			chosen = info.Pages[0]
			track.Page = chosen.Page
		}
		if chosen.CID == 0 {
			return source.Resolved{}, fmt.Errorf("bilibili: 视频 %s 没有可播放分 P", ref.ExternalID)
		}
		cid = chosen.CID
		track.CID = cid
		track.PartCount = len(info.Pages)
		track.Title, track.Album = formatPartTitle(info.Title, chosen.Part, chosen.Page, len(info.Pages))
		track.Artist = info.Owner
		track.Cover = info.Cover
		if chosen.Duration > 0 {
			track.Duration = int(chosen.Duration)
		} else {
			track.Duration = int(info.Duration)
		}
	}
	stream, err := s.client.PlayURL(ctx, ref.ExternalID, cid, mapQuality(quality))
	if err != nil {
		return source.Resolved{}, err
	}
	if track.Duration == 0 && stream.DurationMS > 0 {
		track.Duration = int((stream.DurationMS + 500) / 1000)
	}
	return source.Resolved{
		Track: track,
		Stream: source.Stream{
			URL:       stream.URL,
			Headers:   stream.Headers,
			Codec:     stream.Codec,
			Duration:  timeMS(stream.DurationMS),
			ExpiresAt: stream.ExpiresAt,
			Quality:   stream.Quality,
		},
	}, nil
}

// Lyrics 实现 source.Source。
func (s *Source) Lyrics(ctx context.Context, ref source.Ref) ([]lyrics.Line, string, error) {
	if ref.CID == 0 {
		return nil, "", nil
	}
	subs, err := s.client.Subtitles(ctx, ref.ExternalID, ref.CID)
	if err != nil {
		return nil, "", err
	}
	out := make([]lyrics.Line, 0, len(subs))
	for _, l := range subs {
		if l.Text == "" {
			continue
		}
		out = append(out, lyrics.Line{StartMS: l.StartMS, Text: l.Text})
	}
	if len(out) == 0 {
		return nil, "", nil
	}
	return out, "B站字幕", nil
}

// Comments 实现 source.CommentReader。B 站评论按 aid 定位，因此先读取视频信息。
func (s *Source) Comments(ctx context.Context, ref source.Ref, page int) (source.CommentPage, error) {
	if ref.Source != source.Bilibili {
		return source.CommentPage{}, fmt.Errorf("bilibili: 评论引用来源不是 B 站")
	}
	info, err := s.client.VideoInfo(ctx, ref.ExternalID)
	if err != nil {
		return source.CommentPage{}, err
	}
	return convertCommentPage(s.client.Comments(ctx, info.Aid, page))
}

// CommentReplies 实现 source.CommentReplyReader，按视频 aid 和根评论 ID 读取楼中楼。
func (s *Source) CommentReplies(ctx context.Context, ref source.Ref, rootID string, page int) (source.CommentPage, error) {
	if ref.Source != source.Bilibili {
		return source.CommentPage{}, fmt.Errorf("bilibili: 评论引用来源不是 B 站")
	}
	info, err := s.client.VideoInfo(ctx, ref.ExternalID)
	if err != nil {
		return source.CommentPage{}, err
	}
	return convertCommentPage(s.client.CommentReplies(ctx, info.Aid, rootID, page))
}

func convertCommentPage(page bili.CommentPage, err error) (source.CommentPage, error) {
	if err != nil {
		return source.CommentPage{}, err
	}
	out := source.CommentPage{Page: page.Page, HasMore: page.HasMore, Notice: page.Notice, Comments: convertComments(page.Comments)}
	if page.Root != nil {
		root := convertComment(*page.Root)
		out.Root = &root
	}
	return out, nil
}

// Related 实现 source.RelatedRecommender。
func (s *Source) Related(ctx context.Context, ref source.Ref) ([]source.Candidate, error) {
	if ref.Source != source.Bilibili {
		return nil, fmt.Errorf("bilibili: 推荐引用来源不是 B 站")
	}
	items, err := s.client.Related(ctx, ref.ExternalID)
	if err != nil {
		return nil, err
	}
	out := make([]source.Candidate, 0, len(items))
	for _, item := range items {
		out = append(out, source.Candidate{Track: source.Track{
			Source: source.Bilibili, ExternalID: item.BVID, Page: 1, PartCount: item.PartCount,
			Title: item.Title, Artist: item.Author, Duration: item.Duration, Cover: item.Cover,
		}, Play: item.Play})
	}
	return out, nil
}

func convertComments(items []bili.Comment) []source.Comment {
	out := make([]source.Comment, 0, len(items))
	for _, item := range items {
		out = append(out, convertComment(item))
	}
	return out
}

func convertComment(item bili.Comment) source.Comment {
	out := source.Comment{
		ID: item.ID, Author: item.Author, AuthorRef: commentAuthorRef(item.AuthorID), Avatar: item.Avatar,
		Content: item.Content, Likes: item.Likes, CreatedAt: item.CreatedAt, ReplyCount: item.ReplyCount,
		ParentID: item.ParentID, RootID: item.RootID, AuthorLevel: item.AuthorLevel, AuthorBadges: item.AuthorBadges,
		Location: item.Location, Hot: item.Hot, Pinned: item.Pinned, UpLiked: item.UpLiked,
	}
	if q := item.Quoted; q != nil {
		out.Quoted = &source.CommentQuote{ID: q.ID, Author: q.Author, AuthorRef: commentAuthorRef(q.AuthorID), Content: q.Content, Deleted: q.Deleted}
	}
	for _, reply := range item.Replies {
		reply.Replies = nil
		out.Replies = append(out.Replies, convertComment(reply))
	}
	return out
}

func commentAuthorRef(id string) source.BrowseRef {
	if id == "" {
		return source.BrowseRef{}
	}
	return source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUser, ID: id}
}

// formatPartTitle 规范化分 P 曲目的主标题与专辑名（视频标题）。
//
// 当多 P 视频的分 P 名具有实质内容（非空、不同于视频标题、非纯数字或 P<数字> 占位）时，
// 使用分 P 名作为主标题、视频标题作为专辑名；否则以视频标题为主标题，多 P 且第 2 P 起补齐 P<page>。
func formatPartTitle(videoTitle, partTitle string, page, totalPages int) (title, album string) {
	videoTitle = strings.TrimSpace(videoTitle)
	partTitle = strings.TrimSpace(partTitle)
	if totalPages <= 1 {
		return videoTitle, ""
	}
	if !isPlaceholderPartTitle(partTitle, videoTitle) {
		return partTitle, videoTitle
	}
	if page > 1 {
		return fmt.Sprintf("%s · P%d", videoTitle, page), videoTitle
	}
	return videoTitle, ""
}

func isPlaceholderPartTitle(part, videoTitle string) bool {
	if part == "" || part == videoTitle {
		return true
	}
	trimmed := part
	if (trimmed[0] == 'P' || trimmed[0] == 'p') && len(trimmed) > 1 {
		trimmed = trimmed[1:]
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < '0' || trimmed[i] > '9' {
			return false
		}
	}
	return true
}

type remotePlaylistKind int

const (
	remotePlaylistInvalid remotePlaylistKind = iota
	remotePlaylistFavorite
	remotePlaylistSeason
	remotePlaylistSeries
	remotePlaylistWatchLater
)

type parsedRemotePlaylist struct {
	kind    remotePlaylistKind
	mediaID int64
	mid     int64
	id      int64
}

func parseRemotePlaylistID(remoteID string) parsedRemotePlaylist {
	raw := strings.TrimSpace(remoteID)
	if raw == "" {
		return parsedRemotePlaylist{}
	}
	if raw == "watchlater" {
		return parsedRemotePlaylist{kind: remotePlaylistWatchLater}
	}
	if rest, ok := strings.CutPrefix(raw, "season:"); ok {
		mid, id, ok := parseCompositeID(rest)
		if ok {
			return parsedRemotePlaylist{kind: remotePlaylistSeason, mid: mid, id: id}
		}
		return parsedRemotePlaylist{}
	}
	if rest, ok := strings.CutPrefix(raw, "series:"); ok {
		mid, id, ok := parseCompositeID(rest)
		if ok {
			return parsedRemotePlaylist{kind: remotePlaylistSeries, mid: mid, id: id}
		}
		return parsedRemotePlaylist{}
	}
	if mediaID, err := strconv.ParseInt(raw, 10, 64); err == nil && mediaID > 0 {
		return parsedRemotePlaylist{kind: remotePlaylistFavorite, mediaID: mediaID}
	}
	return parsedRemotePlaylist{}
}

func parseCompositeID(raw string) (int64, int64, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 2 {
		return 0, 0, false
	}
	a, err1 := strconv.ParseInt(parts[0], 10, 64)
	b, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil || a <= 0 || b <= 0 {
		return 0, 0, false
	}
	return a, b, true
}

// RemotePlaylists 实现 source.Source。
func (s *Source) RemotePlaylists(ctx context.Context) ([]source.Playlist, error) {
	folders, err := s.client.FavoriteFolders(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]source.Playlist, 0, len(folders)+1)
	seen := make(map[string]bool, len(folders)+1)
	for _, f := range folders {
		remoteID := strconv.FormatInt(f.MediaID, 10)
		id := "bili-fav-" + remoteID
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, source.Playlist{
			ID:       id,
			Source:   source.Bilibili,
			RemoteID: remoteID,
			Title:    f.Title,
			Count:    f.Count,
		})
	}

	user := s.client.User()
	if s.LoggedIn() || (user.LoggedIn && user.Mid > 0) {
		if user.Mid > 0 {
			const maxCollectedPages = 20
			for page := 1; page <= maxCollectedPages; page++ {
				collected, hasMore, cerr := s.client.CollectedFolders(ctx, user.Mid, page)
				if cerr != nil {
					// 订阅列表失败时温和降级，不阻断已创建收藏夹返回。
					break
				}
				for _, cf := range collected {
					if cf.Type == 21 {
						if cf.Mid <= 0 || cf.ID <= 0 {
							continue
						}
						id := fmt.Sprintf("bili-season-%d-%d", cf.Mid, cf.ID)
						if seen[id] {
							continue
						}
						seen[id] = true
						out = append(out, source.Playlist{
							ID:       id,
							Source:   source.Bilibili,
							RemoteID: fmt.Sprintf("season:%d:%d", cf.Mid, cf.ID),
							Title:    cf.Title,
							Count:    cf.MediaCount,
							ReadOnly: true,
						})
						continue
					}
					if cf.ID <= 0 {
						continue
					}
					remoteID := strconv.FormatInt(cf.ID, 10)
					id := "bili-fav-" + remoteID
					if seen[id] {
						continue
					}
					seen[id] = true
					out = append(out, source.Playlist{
						ID:       id,
						Source:   source.Bilibili,
						RemoteID: remoteID,
						Title:    cf.Title,
						Count:    cf.MediaCount,
						ReadOnly: true,
					})
				}
				if !hasMore {
					break
				}
			}
		}
		if !seen["bili-watchlater"] {
			out = append(out, source.Playlist{
				ID:       "bili-watchlater",
				Source:   source.Bilibili,
				RemoteID: "watchlater",
				Title:    "稍后再看",
				Count:    0,
				ReadOnly: true,
			})
		}
	}
	return out, nil
}

// PlaylistTracks 实现 source.Source，支持收藏夹、合集、系列与稍后再看，无 300 条硬上限。
func (s *Source) PlaylistTracks(ctx context.Context, remoteID string) ([]source.Track, error) {
	parsed := parseRemotePlaylistID(remoteID)
	switch parsed.kind {
	case remotePlaylistFavorite:
		favs, err := s.client.AllFavorites(ctx, parsed.mediaID, 0)
		if err != nil {
			return nil, err
		}
		return convertFavItems(favs), nil
	case remotePlaylistSeason:
		return s.collectCollectionTracks(ctx, func(pageCtx context.Context, page int) (bili.CollectionPage, error) {
			return s.client.SeasonArchives(pageCtx, parsed.mid, parsed.id, page)
		})
	case remotePlaylistSeries:
		return s.collectCollectionTracks(ctx, func(pageCtx context.Context, page int) (bili.CollectionPage, error) {
			return s.client.SeriesArchives(pageCtx, parsed.mid, parsed.id, page)
		})
	case remotePlaylistWatchLater:
		videos, err := s.client.WatchLater(bili.WithBackground(ctx))
		if err != nil {
			return nil, err
		}
		return convertVideos(videos), nil
	default:
		return nil, fmt.Errorf("bilibili: 歌单 ID 无效: %s", remoteID)
	}
}

func (s *Source) collectCollectionTracks(ctx context.Context, fetch func(context.Context, int) (bili.CollectionPage, error)) ([]source.Track, error) {
	const maxCollectionPages = 500
	bgCtx := bili.WithBackground(ctx)
	var out []source.Track
	for page := 1; page <= maxCollectionPages; page++ {
		if err := bgCtx.Err(); err != nil {
			return out, err
		}
		res, err := fetch(bgCtx, page)
		if err != nil {
			return out, err
		}
		out = append(out, convertVideos(res.Videos)...)
		if !res.HasMore || len(res.Videos) == 0 {
			break
		}
	}
	return out, nil
}

// PlaylistTracksPage 实现 source.PagedPlaylistReader，按页读取远端歌单曲目。
func (s *Source) PlaylistTracksPage(ctx context.Context, remoteID string, page int) (source.PlaylistTrackPage, error) {
	if page <= 0 {
		page = 1
	}
	bgCtx := bili.WithBackground(ctx)
	parsed := parseRemotePlaylistID(remoteID)
	switch parsed.kind {
	case remotePlaylistFavorite:
		res, err := s.client.FavoritePageWithTotal(bgCtx, parsed.mediaID, page)
		if err != nil {
			return source.PlaylistTrackPage{}, err
		}
		return source.PlaylistTrackPage{
			Tracks:  convertFavItems(res.Items),
			Page:    page,
			HasMore: res.HasMore,
			Total:   res.Total,
		}, nil
	case remotePlaylistSeason:
		res, err := s.client.SeasonArchives(bgCtx, parsed.mid, parsed.id, page)
		if err != nil {
			return source.PlaylistTrackPage{}, err
		}
		return source.PlaylistTrackPage{
			Tracks:  convertVideos(res.Videos),
			Page:    page,
			HasMore: res.HasMore,
			Total:   res.Total,
		}, nil
	case remotePlaylistSeries:
		res, err := s.client.SeriesArchives(bgCtx, parsed.mid, parsed.id, page)
		if err != nil {
			return source.PlaylistTrackPage{}, err
		}
		return source.PlaylistTrackPage{
			Tracks:  convertVideos(res.Videos),
			Page:    page,
			HasMore: res.HasMore,
			Total:   res.Total,
		}, nil
	case remotePlaylistWatchLater:
		if page > 1 {
			return source.PlaylistTrackPage{Page: page, HasMore: false}, nil
		}
		videos, err := s.client.WatchLater(bgCtx)
		if err != nil {
			return source.PlaylistTrackPage{}, err
		}
		tracks := convertVideos(videos)
		return source.PlaylistTrackPage{
			Tracks:  tracks,
			Page:    1,
			HasMore: false,
			Total:   len(tracks),
		}, nil
	default:
		return source.PlaylistTrackPage{}, fmt.Errorf("bilibili: 歌单 ID 无效: %s", remoteID)
	}
}

// PlaylistTrackOrder 实现 source.PagedPlaylistReader。
func (s *Source) PlaylistTrackOrder(remoteID string) source.PlaylistOrder {
	if parseRemotePlaylistID(remoteID).kind == remotePlaylistFavorite {
		return source.PlaylistOrderNewest
	}
	return source.PlaylistOrderUnknown
}

func convertFavItems(favs []bili.FavItem) []source.Track {
	out := make([]source.Track, 0, len(favs))
	for _, f := range favs {
		out = append(out, source.Track{
			Source:     source.Bilibili,
			ExternalID: f.BVID,
			Page:       1,
			PartCount:  f.PartCount,
			Title:      f.Title,
			Artist:     f.Artist,
			Duration:   f.Duration,
			Cover:      f.Cover,
		})
	}
	return out
}

func convertVideos(videos []bili.Video) []source.Track {
	out := make([]source.Track, 0, len(videos))
	for _, v := range videos {
		out = append(out, source.Track{
			Source:     source.Bilibili,
			ExternalID: v.BVID,
			Page:       1,
			PartCount:  v.PartCount,
			Title:      v.Title,
			Artist:     v.Owner,
			Duration:   int(v.Duration),
			Cover:      v.Cover,
		})
	}
	return out
}

// Session 实现 source.Source。
func (s *Source) Session() map[string]string { return s.client.Cookies() }

// SetSession 实现 source.Source。
func (s *Source) SetSession(cookies map[string]string) { s.client.SetCookies(cookies) }

// Logout 实现 source.Source。
func (s *Source) Logout() { s.client.Logout() }

// AddToPlaylist 实现 source.PlaylistWriter；仅支持写入纯数字收藏夹 ID。
func (s *Source) AddToPlaylist(ctx context.Context, remoteID string, ref source.Ref) error {
	if ref.Source != source.Bilibili {
		return fmt.Errorf("bilibili: 不能把 %s 的歌曲加入 B 站收藏夹", ref.Source)
	}
	parsed := parseRemotePlaylistID(remoteID)
	switch parsed.kind {
	case remotePlaylistFavorite:
		return s.client.AddFavorite(ctx, parsed.mediaID, ref.ExternalID)
	case remotePlaylistSeason, remotePlaylistSeries, remotePlaylistWatchLater:
		return fmt.Errorf("bilibili: 合集、系列和稍后再看为只读歌单，仅支持写入收藏夹")
	default:
		return fmt.Errorf("bilibili: 收藏夹 ID 无效: %s", remoteID)
	}
}

func mapQuality(q source.Quality) bili.Quality {
	switch q {
	case source.QualityHigh:
		return bili.QualityHigh
	case source.QualityLossless:
		return bili.QualityLossless
	default:
		return bili.QualityAuto
	}
}

func timeMS(ms int64) time.Duration { return time.Duration(ms) * time.Millisecond }
