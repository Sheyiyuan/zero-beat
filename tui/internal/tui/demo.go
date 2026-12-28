package tui

import (
	"context"
	"fmt"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	syncpkg "github.com/sheyiyuan/zero-beat/core/sync"
	"github.com/sheyiyuan/zero-beat/tui/internal/audio"
)

// RenderDemo 用示例数据渲染一帧界面，供 `zero demo` 与文档截图使用。
//
// 它走的是真实的 View 代码路径，所以截图与运行时完全一致。
func RenderDemo(name string, width, height int) string {
	p, _ := resolveTheme(nil)
	applyTheme(p)
	songs := []store.Song{
		{ID: "d1", Source: "bilibili", BVID: "BV1", Page: 1, Title: "【官方 MV】Never Gonna Give You Up", Artist: "Rick Astley", Duration: 213},
		{ID: "d2", Source: "bilibili", BVID: "BV2", Page: 1, Title: "夜航星", Artist: "不才", Duration: 287},
		{ID: "d3", Source: "bilibili", BVID: "BV3", Page: 1, Title: "春庭雪", Artist: "等什么君", Duration: 192},
		{ID: "d4", Source: "bilibili", BVID: "BV4", Page: 1, Title: "漠河舞厅", Artist: "柳爽", Duration: 237},
		{ID: "d5", Source: "bilibili", BVID: "BV5", Page: 1, Title: "海底", Artist: "一支榴莲", Duration: 246},
		{ID: "d6", Source: "bilibili", BVID: "BV6", Page: 1, Title: "像风一样", Artist: "薛之谦", Duration: 232},
		{ID: "d7", Source: "bilibili", BVID: "BV7", Page: 1, Title: "光年之外", Artist: "G.E.M. 邓紫棋", Duration: 235},
		{ID: "netease:1431292823:1", Source: "netease", RemoteID: "1431292823", Page: 1, Title: "夜航星 (Night Voyager)", Artist: "蔡明希（不才） / 三体宇宙", Album: "我的三体之章北海传 原声音乐集", Duration: 304},
	}

	m := &Model{
		lyricFocus: -1,
		sources: source.NewRegistry(
			demoSource{id: source.Bilibili, name: "Bilibili", mark: "B", lyric: "B 站字幕", login: "B 站 App"},
			demoSource{id: source.NetEase, name: "网易云", mark: "云", lyric: "网易云歌词", login: "网易云音乐 App"},
		),
		width:       width,
		height:      height,
		view:        viewLibrary,
		volume:      0.76,
		compDB:      2,
		mode:        modeListLoop,
		state:       audio.StatePlaying,
		position:    84 * time.Second,
		duration:    287 * time.Second,
		loginSource: source.Bilibili,
		users: map[source.ID]source.User{
			source.Bilibili: {Name: "Sheyiyuan", LoggedIn: true},
			source.NetEase:  {Name: "云村用户", LoggedIn: true},
		},
	}
	m.playlists = []store.Playlist{
		{ID: app.DailyPlaylistID(source.NetEase), Source: "netease", Title: "每日推荐", Kind: "remote", Count: 30},
		{ID: "bili-fav-1", Source: "bilibili", Title: "我喜欢的音乐", Kind: "remote", Count: 128},
		{ID: "netease-pl-9", Source: "netease", Title: "云村收藏", Kind: "remote", Count: 42},
		{ID: "local-default", Title: "本地歌单", Kind: "local", Count: 7},
		{ID: "folder-1", Title: "本地音乐库", Kind: "folder", RootPath: "/home/user/Music", SyncExcluded: true, ScanStatus: "ok", Count: 64},
		{ID: "local-only-1", Title: "这里只有本机", Kind: "local", SyncExcluded: true, Count: 12},
	}
	m.songs = songs
	m.queue = append([]store.Song(nil), songs...)
	m.current = &songs[1]
	m.songIdx = 1
	m.queueIdx = 1
	m.queueCursor = 1

	m.downloadItems = []downloadItem{
		{entry: store.DownloadEntry{Download: store.Download{SongID: songs[1].ID, Path: "/home/user/Music/zero-beat/不才 - 夜航星.flac", Size: 38 * 1024 * 1024, Codec: "flac"}, Song: songs[1]}},
		{entry: store.DownloadEntry{Download: store.Download{SongID: songs[2].ID, Path: "/home/user/Music/zero-beat/等什么君 - 春庭雪.m4a", Size: 9 * 1024 * 1024, Codec: "aac"}, Song: songs[2]}},
		{entry: store.DownloadEntry{Download: store.Download{SongID: songs[3].ID, Path: "/home/user/Music/zero-beat/柳爽 - 漠河舞厅.m4a", Size: 10 * 1024 * 1024, Codec: "aac"}, Song: songs[3]}, missing: true},
	}

	m.searchKeyword = "周杰伦"
	m.searchPage = 1
	m.searchPages = 5
	m.searchResults = []source.Candidate{
		{Track: source.Track{Source: source.Bilibili, ExternalID: "BV1xx411c7mD", Page: 1, Title: "稻香", Artist: "周杰伦", Duration: 223}, Play: 4839201},
		{Track: source.Track{Source: source.NetEase, ExternalID: "1858094998", Page: 1, Title: "稻香", Artist: "周杰伦", Album: "魔杰座", Duration: 223}},
		{Track: source.Track{Source: source.Bilibili, ExternalID: "BV1fx411N7bU", Page: 1, Title: "晴天", Artist: "周杰伦", Duration: 269}, Play: 3921044},
		{Track: source.Track{Source: source.NetEase, ExternalID: "186016", Page: 1, Title: "晴天", Artist: "周杰伦", Album: "叶惠美", Duration: 269}},
	}
	m.lyricLines = []lyrics.Line{
		{StartMS: 0, Text: "夜航星"},
		{StartMS: 6000, Text: "作词：不才"},
		{StartMS: 11000, Text: "作曲：不才"},
		{StartMS: 18000, Text: "穿过黑夜的航线"},
		{StartMS: 24000, Text: "把星光都点燃"},
		{StartMS: 31000, Text: "我在无人的甲板上"},
		{StartMS: 38000, Text: "数着遥远的灯盏"},
		{StartMS: 46000, Text: "如果风会记得"},
		{StartMS: 52000, Text: "我曾来过这里"},
		{StartMS: 60000, Text: "就让这首歌替我说"},
		{StartMS: 68000, Text: "别害怕 天快亮了"},
		{StartMS: 76000, Text: "夜航星 请带我回家"},
	}
	m.lyricIdx = 10
	m.lyricLoaded = true
	m.demoQuality = "192k"

	switch name {
	case "discover":
		m.view = viewDiscover
		m.discover = &browseState{
			isRoots: true,
			result: source.BrowsePage{
				Title:       "发现 / 电台与热门",
				Description: "聚合全部音源的推荐、榜单、电台与热门分区",
				Page:        1,
				Entries: []source.BrowseEntry{
					{Title: "网易云播客 / 电台", Subtitle: "订阅与热门电台", Ref: source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadios}},
					{Title: "私人漫游 FM", Subtitle: "按口味持续推荐", Ref: source.BrowseRef{Source: source.NetEase, Kind: source.BrowseFM}},
					{Title: "B 站音乐排行榜", Subtitle: "音乐区全站热榜", Ref: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "3"}},
				},
			},
		}
	case "profile", "radio":
		title, desc := "歌手主页 · 示例歌手", "公开作品 · 支持翻页、播放和加入队列"
		if name == "radio" {
			title, desc = "播客电台 · 夜间来信", "关于音乐、生活和远方的声音"
		}
		m.browse = &browseState{result: source.BrowsePage{Title: title, Description: desc, Page: 1, HasMore: true}}
		for i, t := range m.searchResults {
			track := t.Track
			if name == "radio" {
				track.Source = source.NetEase
				track.ExternalID = "program:" + fmt.Sprint(i+1)
				track.Title = "第 " + fmt.Sprint(i+1) + " 期 · " + track.Title
			}
			m.browse.result.Entries = append(m.browse.result.Entries, source.BrowseEntry{Title: track.Title, Subtitle: track.Artist, Track: &track})
		}
	case "comments":
		m.content = &contentPopup{kind: contentComments, song: songs[1], page: 1, hasMore: true,
			comments: []source.Comment{
				{ID: "1", Author: "远航的人", Content: "第一次听见这首歌时还在上学。很多年过去，再听前奏，还是会想起那段在夜里赶路的日子。\n愿每个出发的人都能找到自己的方向。", Likes: 128, CreatedAt: time.Unix(1700000000, 0), ReplyCount: 6},
				{ID: "2", Author: "耳机里的星光", Content: "编曲里的细节很耐听，尤其是鼓点进入之后的那一段。", Likes: 42, CreatedAt: time.Unix(1700000100, 0)},
			}}
	case "related":
		m.content = &contentPopup{kind: contentRelated, song: songs[1], related: m.searchResults}
	case "search":
		m.view = viewSearch
		m.searchMode = searchSource
	case "queue":
		m.view = viewQueue
	case "lyrics":
		m.view = viewLyrics
		m.lyricSource = "B站字幕"
	case "help":
		m.view = viewHelp
	case "login":
		m.view = viewLogin
		m.loginSource = source.NetEase
		m.qrSource = source.NetEase
		m.qrStatus = "等待扫码"
		m.setQRCode("https://music.163.com/login?codekey=8f3c1d2e4b5a69788796a5b4c3d2e1f0")
	case "clip":
		m.setActiveClip(m.current.ID, store.Clip{StartMS: 30000, EndMS: 120000})
		m.position = 84 * time.Second
		m.clip = &clipState{songID: m.current.ID, startMS: 30000, endMS: 120000}
	case "downloads":
		m.view = viewDownloads
		m.downloadIdx = 1
	case "lyricbind":
		m.view = viewLyrics
		m.lyricSource = "B 站字幕"
		m.lyricBind = &lyricBindState{
			song:  *m.current,
			query: "夜航星 不才",
			cands: []app.LyricCandidate{
				{Kind: store.BindingKindSource, Source: source.NetEase, ExternalID: "1431292823", Page: 1, Title: "夜航星 (Night Voyager)", Artist: "蔡明希（不才） / 三体宇宙", Duration: 304, Mark: "netease"},
				{Kind: store.BindingKindLRCLIB, LRCLIBID: 771, Title: "夜航星", Artist: "不才", Duration: 287, HasSynced: true, Known: true, Mark: "lrclib"},
				{Kind: store.BindingKindLRCLIB, LRCLIBID: 772, Title: "夜航星（纯文本）", Artist: "不才", Duration: 287, Known: true, Mark: "lrclib"},
			},
		}
	case "picker":
		m.picker = &targetPickerState{
			mode: targetPickerAddSong,
			song: *m.current,
			items: []playlistTarget{
				{ID: "local-default", Title: "本地歌单", Kind: "local", Count: 7},
				{ID: "mix-1", Title: "通勤合集", Kind: "mixin", Count: 38},
				{ID: "bili-fav-1", Title: "我喜欢的音乐", Kind: "remote", Source: "bilibili", RemoteID: "1", Count: 128, Cloud: true},
				{Title: "＋ 新建本地歌单并加入", Create: true},
			},
		}
	case "menu":
		// 页头「曲库」下方的页面菜单（与 Tab 轮转一致）。
		m.openPageMenu(6, 2)
	case "selection":
		// 批量选择示例：本地歌单里勾选三首，底部提示切换成批量操作。
		m.view = viewLibrary
		m.libraryFocus = focusSongs
		m.playlistIdx = 3
		m.songIdx = 3
		m.selPlaylistID = "local-default"
		m.selAnchor = 1
		m.selectionIDs = map[string]bool{"d2": true, "d3": true, "d4": true}
	case "sync":
		m.view = viewSync
		m.syncAck = true
		m.syncStatus = syncpkg.Status{
			Configured:     true,
			Remote:         "git@github.com:sheyiyuan/zero-beat-sync.git",
			Branch:         "main",
			Auth:           "SSH",
			Auto:           true,
			SyncAccounts:   true,
			KeyCached:      true,
			KeyMatchesRepo: true,
			KeyVersion:     1,
			LastSyncAt:     time.Now().Add(-4 * time.Minute),
			LastResult:     "ok",
			Warnings:       []string{"远端登录态时间戳相同但内容不同（netease），已保留本地"},
		}
	case "conflicts":
		m.view = viewConflicts
		m.syncConflicts = syncpkg.ConflictIndex{
			TxID: "20261101-183000-a1b2c3d4",
			Entities: []syncpkg.ConflictEntity{
				{Index: 0, Entity: "playlist:local-1761980000000000000", Kind: syncpkg.KindPlaylist,
					ID: "local-1761980000000000000", Path: "playlists/local-1761980000000000000.json",
					Local: true, Remote: true, Title: "通勤", LocalTitle: "通勤", RemoteTitle: "通勤",
					LocalCount: 12, RemoteCount: 15, LocalUpdated: 1761980000, RemoteUpdated: 1761983600},
				{Index: 1, Entity: "keymap", Kind: syncpkg.KindKeymap, Path: "keymap.toml",
					Local: true, Remote: true, LocalCount: 4, RemoteCount: 5},
				{Index: 2, Entity: "annotation:bilibili:BV1xx411c7mD:1", Kind: syncpkg.KindAnnotation,
					ID: "bilibili:BV1xx411c7mD:1", Path: "annotations/bilibili%3ABV1xx411c7mD%3A1.json",
					Local: true, Remote: false, DeletedRemote: true, Title: "bilibili:BV1xx411c7mD:1"},
			},
		}
		m.syncChoices = map[string]syncpkg.Choice{
			"playlist:local-1761980000000000000": syncpkg.KeepBoth,
		}
	case "about":
		m.aboutPopup = true
	default:
		m.view = viewLibrary
	}
	return m.View().Content
}

// demoSource 只提供展示信息，保证脚本截图不依赖真实网络客户端。
type demoSource struct {
	id    source.ID
	name  string
	mark  string
	lyric string
	login string
}

func (d demoSource) ID() source.ID           { return d.id }
func (d demoSource) Name() string            { return d.name }
func (d demoSource) Mark() string            { return d.mark }
func (d demoSource) LyricName() string       { return d.lyric }
func (d demoSource) LoginAppName() string    { return d.login }
func (d demoSource) Caps() source.Capability { return 0 }
func (d demoSource) LoggedIn() bool          { return true }
func (d demoSource) User() source.User       { return source.User{Name: d.name, LoggedIn: true} }
func (d demoSource) Account(context.Context) (source.User, error) {
	return d.User(), nil
}
func (d demoSource) StartQRLogin(context.Context) (source.QRCode, error) {
	return source.QRCode{}, nil
}
func (d demoSource) PollQRLogin(context.Context, string) (source.LoginStatus, error) {
	return source.LoginStatus{}, nil
}
func (d demoSource) Search(context.Context, string, int) (source.SearchPage, error) {
	return source.SearchPage{}, nil
}
func (d demoSource) Resolve(context.Context, source.Ref, source.Quality) (source.Resolved, error) {
	return source.Resolved{}, nil
}
func (d demoSource) Lyrics(context.Context, source.Ref) ([]lyrics.Line, string, error) {
	return nil, d.lyric, nil
}
func (d demoSource) RemotePlaylists(context.Context) ([]source.Playlist, error) {
	return nil, nil
}
func (d demoSource) PlaylistTracks(context.Context, string) ([]source.Track, error) {
	return nil, nil
}
func (d demoSource) Session() map[string]string   { return nil }
func (d demoSource) SetSession(map[string]string) {}
func (d demoSource) Logout()                      {}
