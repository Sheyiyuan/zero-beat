package netease

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	neaservice "github.com/go-musicfox/netease-music/service"
	"github.com/sheyiyuan/zero-beat/core/source"
)

var _ source.Browser = (*Client)(nil)

const browseLimit = 20
const programPrefix = "program:"

type neProfile struct {
	UserID    int64  `json:"userId"`
	Nickname  string `json:"nickname"`
	AvatarURL string `json:"avatarUrl"`
	Signature string `json:"signature"`
}

type neRadio struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Desc         string    `json:"desc"`
	RcmdText     string    `json:"rcmdText"`
	Category     string    `json:"category"`
	PicURL       string    `json:"picUrl"`
	ProgramCount int       `json:"programCount"`
	DJ           neProfile `json:"dj"`
}

type neProgram struct {
	ID       int64     `json:"id"`
	Name     string    `json:"name"`
	CoverURL string    `json:"coverUrl"`
	Duration int64     `json:"duration"`
	MainSong neSong    `json:"mainSong"`
	DJ       neProfile `json:"dj"`
	Radio    neRadio   `json:"radio"`
}

func (p neProgram) track() source.Track {
	title := strings.TrimSpace(p.Name)
	if title == "" {
		title = strings.TrimSpace(p.MainSong.Name)
	}
	artist := strings.TrimSpace(p.DJ.Nickname)
	if artist == "" {
		artist = p.MainSong.artist()
	}
	cover := strings.TrimSpace(p.CoverURL)
	if cover == "" {
		cover = strings.TrimSpace(p.Radio.PicURL)
	}
	if cover == "" {
		cover = p.MainSong.album().picture()
	}
	dur := p.Duration
	if dur == 0 {
		dur = p.MainSong.Duration
	}
	if dur == 0 {
		dur = p.MainSong.DT
	}
	return source.Track{
		Source:     source.NetEase,
		ExternalID: programPrefix + strconv.FormatInt(p.ID, 10),
		Page:       1,
		Title:      title,
		Artist:     artist,
		Album:      strings.TrimSpace(p.Radio.Name),
		Cover:      coverURL(cover),
		Duration:   int((dur + 500) / 1000),
	}
}

type browseResponse struct {
	Code    int  `json:"code"`
	More    bool `json:"more"`
	HasMore bool `json:"hasMore"`
	Count   int  `json:"count"`
	Artist  struct {
		ID        int64  `json:"id"`
		Name      string `json:"name"`
		PicURL    string `json:"picUrl"`
		BriefDesc string `json:"briefDesc"`
	} `json:"artist"`
	Profile  neProfile `json:"profile"`
	Songs    []neSong  `json:"songs"`
	Playlist struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		CoverImgURL string `json:"coverImgUrl"`
		TrackIDs    []struct {
			ID int64 `json:"id"`
		} `json:"trackIds"`
	} `json:"playlist"`
	DJRadio  neRadio     `json:"djRadio"`
	DJRadios []neRadio   `json:"djRadios"`
	Programs []neProgram `json:"programs"`
	Program  neProgram   `json:"program"`
}

// callBrowseBody 在 netguard 池控与风控退避下执行浏览接口调用。
func (c *Client) callBrowseBody(ctx context.Context, path string, call func() (float64, []byte)) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	code, body, err := c.callCodeBody(ctx, "", call)
	if err != nil {
		return nil, err
	}
	return validateBrowseBody(path, code, body)
}

func validateBrowseBody(path string, code float64, body []byte) ([]byte, error) {
	if code != 200 {
		return nil, apiError(int(code), "内容不可用", path)
	}
	var status struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(body, &status); err != nil {
		return nil, fmt.Errorf("netease: 解析 %s: %w", path, err)
	}
	if status.Code != 200 {
		return nil, apiError(status.Code, "内容不可用", path)
	}
	return body, nil
}

// callBrowse 校验返回码后把响应体解码到 out（包内辅助，保留供单测直接验证解析逻辑）。
func callBrowse(ctx context.Context, path string, call func() (float64, []byte), out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	code, body := call()
	if err := ctx.Err(); err != nil {
		return err
	}
	body, err := validateBrowseBody(path, code, body)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("netease: 解析 %s: %w", path, err)
	}
	return nil
}

// callBrowse 校验返回码后把响应体解码到 out。
func (c *Client) callBrowse(ctx context.Context, path string, call func() (float64, []byte), out any) error {
	body, err := c.callBrowseBody(ctx, path, call)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("netease: 解析 %s: %w", path, err)
	}
	return nil
}

func neLink(kind source.BrowseKind, id int64, title, subtitle string) source.BrowseEntry {
	return neCoverLink(kind, id, title, subtitle, "")
}

func neCoverLink(kind source.BrowseKind, id int64, title, subtitle, cover string) source.BrowseEntry {
	return source.BrowseEntry{
		Title:    strings.TrimSpace(title),
		Subtitle: strings.TrimSpace(subtitle),
		Cover:    coverURL(cover),
		Ref:      source.BrowseRef{Source: source.NetEase, Kind: kind, ID: strconv.FormatInt(id, 10)},
	}
}

func neRootLink(kind source.BrowseKind, title, subtitle string) source.BrowseEntry {
	return source.BrowseEntry{
		Title:    title,
		Subtitle: subtitle,
		Ref:      source.BrowseRef{Source: source.NetEase, Kind: kind},
	}
}

func formatRadioSubtitle(r neRadio) string {
	dj := strings.TrimSpace(r.DJ.Nickname)
	switch {
	case dj != "" && r.ProgramCount > 0:
		return fmt.Sprintf("%s · %d 期", dj, r.ProgramCount)
	case dj != "":
		return dj
	case r.ProgramCount > 0:
		return fmt.Sprintf("%d 期", r.ProgramCount)
	default:
		return strings.TrimSpace(r.RcmdText)
	}
}

func programSubtitle(t source.Track) string {
	if t.Artist != "" && t.Album != "" && t.Artist != t.Album {
		return t.Artist + " · " + t.Album
	}
	if t.Artist != "" {
		return t.Artist
	}
	return t.Album
}

func appendSongs(out *source.BrowsePage, songs []neSong) {
	for _, s := range songs {
		if s.ID > 0 {
			t := s.track()
			out.Entries = append(out.Entries, source.BrowseEntry{Title: t.Title, Subtitle: t.Artist, Cover: t.Cover, Track: &t})
		}
	}
}

func appendTracks(out *source.BrowsePage, tracks []source.Track) {
	for _, item := range tracks {
		t := item
		out.Entries = append(out.Entries, source.BrowseEntry{Title: t.Title, Subtitle: t.Artist, Cover: t.Cover, Track: &t})
	}
}

func appendRadios(out *source.BrowsePage, radios []neRadio) {
	for _, r := range radios {
		if r.ID > 0 {
			out.Entries = append(out.Entries, neCoverLink(source.BrowseRadio, r.ID, r.Name, formatRadioSubtitle(r), r.PicURL))
		}
	}
}

func appendPrograms(out *source.BrowsePage, programs []neProgram, withAlbum bool) {
	for _, p := range programs {
		if p.ID > 0 && p.MainSong.ID > 0 {
			t := p.track()
			sub := t.Artist
			if withAlbum {
				sub = programSubtitle(t)
			}
			out.Entries = append(out.Entries, source.BrowseEntry{Title: t.Title, Subtitle: sub, Cover: t.Cover, Track: &t})
		}
	}
}

func (c *Client) BrowseRoots() []source.BrowseEntry {
	return []source.BrowseEntry{
		neRootLink(source.BrowseDaily, "每日推荐", "根据你的听歌口味每日更新"),
		neRootLink(source.BrowseRadar, "雷达与推荐歌单", "私人雷达、时光雷达与精选推荐"),
		neRootLink(source.BrowseToplist, "网易云排行榜", "飙升榜、新歌榜、热歌榜与全部榜单"),
		neRootLink(source.BrowseFM, "私人漫游 FM", "个性化流式电台，播完自动续播"),
		neRootLink(source.BrowseRadios, "网易云播客 / 电台", "订阅播客、热门电台、分类与推荐节目"),
	}
}

func (c *Client) TrackProfiles(ctx context.Context, ref source.Ref) ([]source.BrowseEntry, error) {
	if ref.Source != source.NetEase {
		return nil, fmt.Errorf("netease: 引用来源错误")
	}
	if strings.HasPrefix(ref.ExternalID, programPrefix) {
		p, err := c.fetchProgram(ctx, ref.ExternalID)
		if err != nil {
			return nil, err
		}
		var out []source.BrowseEntry
		if p.Radio.ID > 0 {
			out = append(out, neCoverLink(source.BrowseRadio, p.Radio.ID, p.Radio.Name, "所属电台", p.Radio.PicURL))
		}
		if p.DJ.UserID > 0 {
			out = append(out, neCoverLink(source.BrowseUser, p.DJ.UserID, p.DJ.Nickname, "主播主页", p.DJ.AvatarURL))
		}
		return out, nil
	}
	if err := validateContentID(ref.ExternalID); err != nil {
		return nil, err
	}
	var d browseResponse
	svc := &neaservice.SongDetailService{Ids: ref.ExternalID}
	if err := c.callBrowse(ctx, "song/detail", svc.SongDetail, &d); err != nil {
		return nil, err
	}
	var out []source.BrowseEntry
	seen := map[int64]bool{}
	for _, song := range d.Songs {
		artists := song.Ar
		if len(artists) == 0 {
			artists = song.Artists
		}
		for _, a := range artists {
			if a.ID > 0 && !seen[a.ID] {
				out = append(out, neLink(source.BrowseArtist, a.ID, a.Name, "歌手主页"))
				seen[a.ID] = true
			}
		}
	}
	return out, nil
}

func (c *Client) Browse(ctx context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
	out := source.BrowsePage{Page: max(1, page)}
	page = out.Page
	if ref.Source != source.NetEase {
		return out, fmt.Errorf("netease: 页面来源错误")
	}
	if err := source.ValidateBrowseRef(ref); err != nil {
		return out, err
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	limit, offset := strconv.Itoa(browseLimit), strconv.Itoa((page-1)*browseLimit)
	var d browseResponse
	switch ref.Kind {
	case source.BrowseDaily:
		out.Title = "每日推荐"
		if !c.LoggedIn() {
			out.Notice = "请先登录网易云音乐查看每日推荐"
			return out, nil
		}
		if page > 1 {
			return out, nil
		}
		tracks, err := c.fetchDailyRecommendations(ctx)
		if err != nil {
			return out, err
		}
		appendTracks(&out, tracks)
	case source.BrowseRadar:
		out.Title = "雷达与推荐歌单"
		if page > 1 {
			return out, nil
		}
		if err := c.browseRadar(ctx, &out); err != nil {
			return out, err
		}
	case source.BrowseToplist:
		out.Title = "网易云排行榜"
		if page > 1 {
			return out, nil
		}
		// 协议库的 ToplistService 走旧 linuxapi（/api/linux/forward 易返回 502），
		// 改用同样返回全量 list 的 weapi 接口 ToplistDetailService。
		svc := &neaservice.ToplistDetailService{}
		body, err := c.callBrowseBody(ctx, "toplist/detail", svc.ToplistDetail)
		if err != nil {
			return out, err
		}
		entries, err := parseToplist(body)
		if err != nil {
			return out, err
		}
		out.Entries = entries
	case source.BrowseFM:
		out.Title = "私人漫游 FM"
		if !c.LoggedIn() {
			out.Notice = "请先登录网易云音乐开启私人漫游"
			return out, nil
		}
		tracks, err := c.fetchPersonalFM(ctx)
		if err != nil {
			return out, err
		}
		appendTracks(&out, tracks)
		out.HasMore = len(tracks) > 0
	case source.BrowseArtist:
		svc := &neaservice.ArtistsService{ID: ref.ID}
		if err := c.callBrowse(ctx, "artist", svc.Artists, &d); err != nil {
			return out, err
		}
		out.Title, out.Description, out.Cover = d.Artist.Name, d.Artist.BriefDesc, coverURL(d.Artist.PicURL)
		songs := &neaservice.ArtistSongsService{ID: ref.ID, Limit: limit, Offset: offset, Order: "hot"}
		if err := c.callBrowse(ctx, "artist/songs", songs.ArtistSongs, &d); err != nil {
			return out, err
		}
		appendSongs(&out, d.Songs)
		out.HasMore = d.More
	case source.BrowseUser:
		svc := &neaservice.UserDetailService{Uid: ref.ID}
		if err := c.callBrowse(ctx, "user/detail", svc.UserDetail, &d); err != nil {
			return out, err
		}
		out.Title, out.Description, out.Cover = d.Profile.Nickname, d.Profile.Signature, coverURL(d.Profile.AvatarURL)
		if page == 1 {
			out.Entries = append(out.Entries, source.BrowseEntry{Title: "TA 的播客节目", Ref: source.BrowseRef{Source: source.NetEase, Kind: source.BrowseUserPrograms, ID: ref.ID}})
		}
		// playlist 在用户列表中为数组，在歌单详情中为对象，分开解码。
		var list struct {
			More      bool `json:"more"`
			Playlists []struct {
				ID          int64  `json:"id"`
				Name        string `json:"name"`
				CoverImgURL string `json:"coverImgUrl"`
				TrackCount  int    `json:"trackCount"`
			} `json:"playlist"`
		}
		lists := &neaservice.UserPlaylistService{Uid: ref.ID, Limit: limit, Offset: offset}
		if err := c.callBrowse(ctx, "user/playlist", lists.UserPlaylist, &list); err != nil {
			return out, err
		}
		for _, p := range list.Playlists {
			if p.ID > 0 {
				out.Entries = append(out.Entries, neCoverLink(source.BrowsePlaylist, p.ID, p.Name, fmt.Sprintf("%d 首", p.TrackCount), p.CoverImgURL))
			}
		}
		out.HasMore = list.More
	case source.BrowseRadios:
		out.Title = "网易云播客 / 电台"
		svc := &neaservice.DjHotService{Limit: limit, Offset: offset}
		if err := c.callBrowse(ctx, "djradio/hot", svc.DjHot, &d); err != nil {
			return out, err
		}
		if page == 1 {
			out.Entries = append(out.Entries,
				neRootLink(source.BrowseRadioSub, "我的订阅播客", "已订阅的播客与电台"),
				neRootLink(source.BrowseRadioRecommend, "推荐播客", "精选播客与电台推荐"),
				neRootLink(source.BrowseRadioCategories, "播客分类", "按主题分类浏览播客与电台"),
				neRootLink(source.BrowseRadioPrograms, "推荐声音节目", "精选单期声音节目，直接播放"),
			)
		}
		before := len(out.Entries)
		appendRadios(&out, d.DJRadios)
		out.HasMore = len(out.Entries) > before && d.HasMore
	case source.BrowseRadioSub:
		out.Title = "我的订阅播客"
		if !c.LoggedIn() {
			out.Notice = "请先登录网易云音乐查看订阅播客"
			return out, nil
		}
		svc := &neaservice.DjSublistService{Limit: limit, Offset: offset}
		if err := c.callBrowse(ctx, "djradio/get/subed", svc.DjSublist, &d); err != nil {
			return out, err
		}
		before := len(out.Entries)
		appendRadios(&out, d.DJRadios)
		out.HasMore = len(out.Entries) > before && d.HasMore || d.Count > page*browseLimit
	case source.BrowseRadioRecommend:
		out.Title = "推荐播客"
		if page > 1 {
			return out, nil
		}
		svc := &neaservice.DjRecommendService{}
		if err := c.callBrowse(ctx, "djradio/recommend", svc.DjRecommend, &d); err != nil {
			return out, err
		}
		appendRadios(&out, d.DJRadios)
	case source.BrowseRadioCategories:
		out.Title = "播客分类"
		if page > 1 {
			return out, nil
		}
		svc := &neaservice.DjCatelistService{}
		body, err := c.callBrowseBody(ctx, "djradio/category/get", svc.DjCatelist)
		if err != nil {
			return out, err
		}
		entries, err := parseRadioCategories(body)
		if err != nil {
			return out, err
		}
		out.Entries = entries
	case source.BrowseRadioCategory:
		out.Title = "分类播客"
		svc := &neaservice.DjRadioHotService{CateId: ref.ID, Limit: limit, Offset: offset}
		if err := c.callBrowse(ctx, "djradio/hot/category", svc.DjRadioHot, &d); err != nil {
			return out, err
		}
		if len(d.DJRadios) > 0 && strings.TrimSpace(d.DJRadios[0].Category) != "" {
			out.Title = strings.TrimSpace(d.DJRadios[0].Category)
		}
		before := len(out.Entries)
		appendRadios(&out, d.DJRadios)
		out.HasMore = len(out.Entries) > before && d.HasMore || d.Count > page*browseLimit
	case source.BrowseRadioPrograms:
		out.Title = "推荐声音节目"
		svc := &neaservice.ProgramRecommendService{Limit: limit, Offset: offset}
		if err := c.callBrowse(ctx, "program/recommend", svc.ProgramRecommend, &d); err != nil {
			return out, err
		}
		before := len(out.Entries)
		appendPrograms(&out, d.Programs, true)
		out.HasMore = len(out.Entries) > before && (d.More || d.HasMore)
	case source.BrowseRadio, source.BrowseUserPrograms:
		if ref.Kind == source.BrowseRadio {
			svc := &neaservice.DjDetailService{ID: ref.ID}
			if err := c.callBrowse(ctx, "djradio/get", svc.DjDetail, &d); err != nil {
				return out, err
			}
			r := d.DJRadio
			out.Title, out.Description, out.Cover = r.Name, r.Desc, coverURL(r.PicURL)
			if page == 1 && r.DJ.UserID > 0 {
				out.Entries = append(out.Entries, neCoverLink(source.BrowseUser, r.DJ.UserID, r.DJ.Nickname, "主播主页", r.DJ.AvatarURL))
			}
			programs := &neaservice.DjProgramService{RID: ref.ID, Limit: limit, Offset: offset, Asc: "false"}
			if err := c.callBrowse(ctx, "dj/program/byradio", programs.DjProgram, &d); err != nil {
				return out, err
			}
		} else {
			out.Title = "TA 的播客节目"
			svc := &neaservice.UserDjService{Uid: ref.ID, Limit: limit, Offset: offset}
			if err := c.callBrowse(ctx, "dj/program/user", svc.UserDj, &d); err != nil {
				return out, err
			}
		}
		appendPrograms(&out, d.Programs, false)
		out.HasMore = d.More || d.Count > page*browseLimit
	case source.BrowsePlaylist:
		if err := c.callBrowse(ctx, "playlist/detail", func() (float64, []byte) {
			return requestPlaylistDetail(ref.ID)
		}, &d); err != nil {
			return out, err
		}
		p := d.Playlist
		out.Title, out.Description, out.Cover = p.Name, p.Description, coverURL(p.CoverImgURL)
		start := min((page-1)*browseLimit, len(p.TrackIDs))
		end := min(start+browseLimit, len(p.TrackIDs))
		out.HasMore = end < len(p.TrackIDs)
		var ids []string
		for _, id := range p.TrackIDs[start:end] {
			ids = append(ids, strconv.FormatInt(id.ID, 10))
		}
		if len(ids) > 0 {
			svc := &neaservice.SongDetailService{Ids: strings.Join(ids, ",")}
			if err := c.callBrowse(ctx, "song/detail", svc.SongDetail, &d); err != nil {
				return out, err
			}
			appendSongs(&out, d.Songs)
		}
	default:
		return out, fmt.Errorf("netease: 不支持的页面类型 %s", ref.Kind)
	}
	if len(out.Entries) == 0 {
		out.HasMore = false
	}
	return out, nil
}

// fetchProgram 把节目 ID 转换成 mainSong，同时保持上层节目身份稳定。
func (c *Client) fetchProgram(ctx context.Context, raw string) (neProgram, error) {
	id := strings.TrimPrefix(raw, programPrefix)
	if err := validateContentID(id); err != nil {
		return neProgram{}, err
	}
	svc := &neaservice.DjProgramDetailService{ID: id}
	var d browseResponse
	if err := c.callBrowse(ctx, "dj/program/detail", svc.DjProgramDetail, &d); err != nil {
		return neProgram{}, err
	}
	if d.Program.ID <= 0 || d.Program.MainSong.ID <= 0 {
		return neProgram{}, fmt.Errorf("netease: 节目不存在或无可用音频")
	}
	return d.Program, nil
}
