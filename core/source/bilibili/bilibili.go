// Package bilibili 把 B 站客户端适配成统一的 source.Source。
package bilibili

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/sheyiyuan/zero-beat/core/bili"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
)

// Source 是 B 站音源。
var (
	_ source.PlaylistWriter       = (*Source)(nil)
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
		track.Title = info.Title
		if chosen.Page > 1 && chosen.Part != "" {
			track.Title = info.Title + " · " + chosen.Part
		}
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
			Source: source.Bilibili, ExternalID: item.BVID, Page: 1,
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

// RemotePlaylists 实现 source.Source。
func (s *Source) RemotePlaylists(ctx context.Context) ([]source.Playlist, error) {
	folders, err := s.client.FavoriteFolders(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]source.Playlist, 0, len(folders))
	for _, f := range folders {
		remoteID := strconv.FormatInt(f.MediaID, 10)
		out = append(out, source.Playlist{
			ID:       "bili-fav-" + remoteID,
			Source:   source.Bilibili,
			RemoteID: remoteID,
			Title:    f.Title,
			Count:    f.Count,
		})
	}
	return out, nil
}

// PlaylistTracks 实现 source.Source。
func (s *Source) PlaylistTracks(ctx context.Context, remoteID string) ([]source.Track, error) {
	mediaID, err := strconv.ParseInt(remoteID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("bilibili: 收藏夹 ID 无效: %s", remoteID)
	}
	favs, err := s.client.AllFavorites(ctx, mediaID, 300)
	if err != nil {
		return nil, err
	}
	out := make([]source.Track, 0, len(favs))
	for _, f := range favs {
		out = append(out, source.Track{
			Source:     source.Bilibili,
			ExternalID: f.BVID,
			Page:       1,
			Title:      f.Title,
			Artist:     f.Artist,
			Duration:   f.Duration,
			Cover:      f.Cover,
		})
	}
	return out, nil
}

// Session 实现 source.Source。
func (s *Source) Session() map[string]string { return s.client.Cookies() }

// SetSession 实现 source.Source。
func (s *Source) SetSession(cookies map[string]string) { s.client.SetCookies(cookies) }

// Logout 实现 source.Source。
func (s *Source) Logout() { s.client.Logout() }

// AddToPlaylist 实现 source.PlaylistWriter；B 站只有收藏夹这一种云端歌单。
func (s *Source) AddToPlaylist(ctx context.Context, remoteID string, ref source.Ref) error {
	if ref.Source != source.Bilibili {
		return fmt.Errorf("bilibili: 不能把 %s 的歌曲加入 B 站收藏夹", ref.Source)
	}
	mediaID, err := strconv.ParseInt(remoteID, 10, 64)
	if err != nil {
		return fmt.Errorf("bilibili: 收藏夹 ID 无效: %s", remoteID)
	}
	return s.client.AddFavorite(ctx, mediaID, ref.ExternalID)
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
