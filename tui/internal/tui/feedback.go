package tui

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

type daemonLikeResult struct {
	SongID string `json:"song_id"`
	Liked  bool   `json:"liked"`
}

type daemonLikeStatusResult struct {
	SongID    string `json:"song_id"`
	Liked     bool   `json:"liked"`
	Supported bool   `json:"supported"`
}

type daemonFMTrashResult struct {
	SongID    string `json:"song_id"`
	Trashed   bool   `json:"trashed"`
	Skipped   bool   `json:"skipped"`
	Started   bool   `json:"started"`
	RequestID int    `json:"request_id,omitempty"`
}

type likeStatusMsg struct {
	songID    string
	liked     bool
	supported bool
	err       error
}

type likeTrackMsg struct {
	song  store.Song
	liked bool
	err   error
}

type fmTrashMsg struct {
	song    store.Song
	skip    bool
	skipped bool
	started bool
	err     error
}

func daemonFeedbackSongParams(song *store.Song) map[string]any {
	params := map[string]any{}
	if song == nil {
		return params
	}
	s := store.NormalizeSong(*song)
	if s.Source != "" && s.Source != string(source.Local) && s.ExternalID() != "" {
		params["track_ref"] = daemonTrackRefParam(s)
	} else if s.ID != "" {
		params["song_id"] = s.ID
	}
	return params
}

// LikeTrack 通过 daemon RPC player.like 将当前或指定曲目标记为红心喜欢或取消喜欢。
func (c *DaemonClient) LikeTrack(ctx context.Context, song *store.Song, like bool) (daemonLikeResult, error) {
	params := daemonFeedbackSongParams(song)
	params["like"] = like
	var out daemonLikeResult
	err := c.Call(ctx, "player.like", params, &out)
	return out, err
}

// LikeStatus 通过 daemon RPC player.like_status 查询当前或指定曲目的红心喜欢状态。
func (c *DaemonClient) LikeStatus(ctx context.Context, song *store.Song) (daemonLikeStatusResult, error) {
	params := daemonFeedbackSongParams(song)
	var out daemonLikeStatusResult
	err := c.Call(ctx, "player.like_status", params, &out)
	return out, err
}

// TrashFMTrack 通过 daemon RPC player.fm_trash 将当前或指定曲目移入私人 FM 垃圾桶。
func (c *DaemonClient) TrashFMTrack(ctx context.Context, song *store.Song, skip bool) (daemonFMTrashResult, error) {
	params := daemonFeedbackSongParams(song)
	params["skip"] = skip
	var out daemonFMTrashResult
	err := c.Call(ctx, "player.fm_trash", params, &out)
	return out, err
}

// 红心和私人 FM 不喜欢是两个独立能力。薄客户端没有本地适配器时，
// 逐曲限制最终由 daemon 在执行操作时校验。
func (m *Model) feedbackCapabilities(song store.Song) (like, trash bool) {
	ref := app.RefFromSong(store.NormalizeSong(song))
	info, ok := m.sourceInfo(ref.Source)
	if !ok || strings.TrimSpace(ref.ExternalID) == "" || !m.sources.SupportsFeedback(ref) {
		return false, false
	}
	return info.SupportsLike, info.SupportsFMTrash
}

func (m *Model) unsupportedFeedback(song store.Song) {
	if m.sources.IsEpisode(app.RefFromSong(song)) {
		m.setFeedbackNotice("该播客节目不支持此操作", true)
	} else {
		m.setFeedbackNotice("当前曲目不支持此操作", true)
	}
}

func (m *Model) isCurrentSong(song store.Song) bool {
	if m.current == nil {
		return false
	}
	cur := store.NormalizeSong(*m.current)
	target := store.NormalizeSong(song)
	return cur.ID != "" && cur.ID == target.ID
}

func (m *Model) isSongLiked(song store.Song) bool {
	if len(m.likedCache) == 0 {
		return false
	}
	song = store.NormalizeSong(song)
	if song.ID == "" {
		return false
	}
	return m.likedCache[song.ID]
}

func (m *Model) setSongLikedByID(songID string, liked bool) {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return
	}
	if m.likedCache == nil {
		m.likedCache = map[string]bool{}
	}
	m.likedCache[songID] = liked
}

func (m *Model) setSongLiked(song store.Song, liked bool) {
	song = store.NormalizeSong(song)
	m.setSongLikedByID(song.ID, liked)
}

func (m *Model) clearLikedCache() {
	m.likedCache = nil
}

// feedbackMenuItems 为歌曲或歌词右键菜单生成红心喜欢与私人漫游不喜欢操作项。
func (m *Model) feedbackMenuItems(song store.Song, inBrowseFM bool) []menuItem {
	like, trash := m.feedbackCapabilities(song)
	var items []menuItem
	if like {
		label := "红心喜欢"
		if m.isSongLiked(song) {
			label = "取消红心"
		}
		items = append(items, menuItem{label: label, hint: m.firstKey(keymap.LikeTrack), act: actLikeTrack})
	}
	isCurrent := m.isCurrentSong(song)
	if trash && ((m.fmSource == song.Source && isCurrent) || inBrowseFM) {
		trashLabel := "不喜欢（移出私人漫游）"
		if isCurrent {
			trashLabel = "不喜欢并跳过（私人漫游）"
		}
		items = append(items, menuItem{
			label: trashLabel,
			hint:  m.firstKey(keymap.FMTrash),
			act:   actFMTrash,
		})
	}
	return items
}

func (m *Model) likeTargetSong() (store.Song, bool) {
	if m.view == viewLyrics {
		if m.current != nil {
			return *m.current, true
		}
		return store.Song{}, false
	}
	if m.browse != nil && !m.browse.busy && m.browse.err == "" &&
		m.browse.cursor >= 0 && m.browse.cursor < len(m.browse.result.Entries) {
		if entry := m.browse.result.Entries[m.browse.cursor]; entry.Track != nil {
			return app.SongFromTrack(*entry.Track), true
		}
	}
	return m.actionSong()
}

func (m *Model) fmTrashTargetSong() (store.Song, bool, bool) {
	if b := m.activeBrowseState(); b != nil && b.ref.Kind == source.BrowseFM && !b.busy && b.err == "" &&
		b.cursor >= 0 && b.cursor < len(b.result.Entries) {
		if entry := b.result.Entries[b.cursor]; entry.Track != nil {
			song := app.SongFromTrack(*entry.Track)
			return song, m.isCurrentSong(song), true
		}
	}
	if m.current != nil {
		return *m.current, true, true
	}
	return store.Song{}, false, false
}

// refreshLikeStatusCmd 只为支持红心的曲目异步刷新状态。
func (m *Model) refreshLikeStatusCmd(song store.Song) tea.Cmd {
	song = store.NormalizeSong(song)
	if like, _ := m.feedbackCapabilities(song); !like || song.ID == "" {
		return nil
	}
	if m.isDaemonClient() {
		client := m.daemon
		target := song
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
			defer cancel()
			res, err := client.LikeStatus(ctx, &target)
			songID := target.ID
			if res.SongID != "" {
				songID = res.SongID
			}
			return likeStatusMsg{
				songID:    songID,
				liked:     res.Liked,
				supported: res.Supported,
				err:       err,
			}
		}
	}
	if m.sources == nil {
		return nil
	}
	src := m.sources.GetString(song.Source)
	if src == nil || !src.LoggedIn() {
		return nil
	}
	if _, ok := source.AsLikedTracksReader(src); !ok {
		return nil
	}
	svc := m.service()
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	target := song
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, 15*time.Second)
		defer cancel()
		liked, supported, err := svc.IsTrackLiked(ctx, target)
		return likeStatusMsg{
			songID:    target.ID,
			liked:     liked,
			supported: supported,
			err:       err,
		}
	}
}

func (m *Model) handleLikeKey() tea.Cmd {
	song, ok := m.likeTargetSong()
	if !ok {
		m.setNotice("当前没有可操作的曲目", true)
		return nil
	}
	return m.toggleLikeSong(song)
}

func (m *Model) handleFMTrashKey() tea.Cmd {
	song, skip, ok := m.fmTrashTargetSong()
	if !ok {
		m.setNotice("当前没有可操作的曲目", true)
		return nil
	}
	return m.trashFMSong(&song, skip)
}

func (m *Model) toggleLikeSong(song store.Song) tea.Cmd {
	song = store.NormalizeSong(song)
	if like, _ := m.feedbackCapabilities(song); !like {
		m.unsupportedFeedback(song)
		return nil
	}
	nextLike := !m.isSongLiked(song)
	return m.likeTrackCmd(song, nextLike)
}

func (m *Model) likeTrackCmd(song store.Song, like bool) tea.Cmd {
	song = store.NormalizeSong(song)
	if m.isDaemonClient() {
		client := m.daemon
		target := song
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
			defer cancel()
			res, err := client.LikeTrack(ctx, &target, like)
			if res.SongID != "" && target.ID == "" {
				target.ID = res.SongID
			}
			return likeTrackMsg{song: target, liked: like, err: err}
		}
	}
	svc := m.service()
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	target := song
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, 15*time.Second)
		defer cancel()
		err := svc.LikeTrack(ctx, target, like)
		return likeTrackMsg{song: target, liked: like, err: err}
	}
}

func (m *Model) trashFMSong(song *store.Song, skip bool) tea.Cmd {
	var target store.Song
	if song != nil {
		target = store.NormalizeSong(*song)
	} else if m.current != nil {
		target = store.NormalizeSong(*m.current)
	} else {
		m.setNotice("当前没有可操作的曲目", true)
		return nil
	}
	if _, trash := m.feedbackCapabilities(target); !trash {
		m.unsupportedFeedback(target)
		return nil
	}
	if m.isDaemonClient() {
		client := m.daemon
		t := target
		var arg *store.Song
		if song != nil {
			arg = &t
		}
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
			defer cancel()
			res, err := client.TrashFMTrack(ctx, arg, skip)
			if res.SongID != "" && t.ID == "" {
				t.ID = res.SongID
			}
			return fmTrashMsg{
				song:    t,
				skip:    skip,
				skipped: res.Skipped,
				started: res.Started,
				err:     err,
			}
		}
	}
	playedSeconds := 0
	if m.isCurrentSong(target) {
		playedSeconds = int(m.position / time.Second)
	}
	svc := m.service()
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	t := target
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, 15*time.Second)
		defer cancel()
		err := svc.TrashFMTrack(ctx, t, playedSeconds)
		return fmTrashMsg{song: t, skip: skip, err: err}
	}
}

func (m *Model) setFeedbackNotice(text string, isErr bool) {
	m.setNotice(text, isErr)
	if b := m.activeBrowseState(); b != nil {
		b.feedback = contentOneLine(text)
	}
}

func (m *Model) handleFeedbackMsg(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case likeStatusMsg:
		if msg.err == nil && msg.supported {
			m.setSongLikedByID(msg.songID, msg.liked)
		}
		return nil, true

	case likeTrackMsg:
		if msg.err != nil {
			m.setFeedbackNotice(msg.err.Error(), true)
			return m.sessionCheckCmd(msg.err), true
		}
		m.setSongLiked(msg.song, msg.liked)
		label := "已红心喜欢：" + msg.song.DisplayTitle()
		if !msg.liked {
			label = "已取消红心：" + msg.song.DisplayTitle()
		}
		m.setFeedbackNotice(label, false)
		return nil, true

	case fmTrashMsg:
		if msg.err != nil {
			m.setFeedbackNotice(msg.err.Error(), true)
			return m.sessionCheckCmd(msg.err), true
		}
		if m.isDaemonClient() {
			if msg.skipped {
				m.setFeedbackNotice("已移出私人漫游并跳过", false)
			} else {
				m.setFeedbackNotice("已标记不喜欢", false)
			}
			return nil, true
		}
		return m.finishDirectFMTrash(msg), true
	}
	return nil, false
}

func (m *Model) finishDirectFMTrash(msg fmTrashMsg) tea.Cmd {
	isCurrent := m.isCurrentSong(msg.song)
	if msg.skip && isCurrent {
		removeIdx := -1
		if m.queueIdx >= 0 && m.queueIdx < len(m.queue) && m.queue[m.queueIdx].ID == msg.song.ID {
			removeIdx = m.queueIdx
		} else {
			for i, item := range m.queue {
				if item.ID == msg.song.ID {
					removeIdx = i
					break
				}
			}
		}
		if removeIdx >= 0 {
			wasAtEnd := removeIdx >= len(m.queue)-1
			var res player.RemoveResult
			m.withQueueMutation(func(c *player.Controller) {
				res, m.queueCursor = c.RemoveItem(removeIdx)
			})
			if !res.Empty && !wasAtEnd {
				m.persistQueue()
				m.setFeedbackNotice("已移出私人漫游并跳过", false)
				return m.playSong(m.queue[m.queueIdx])
			}
			if m.fmSource != "" {
				fmSrc := source.ID(m.fmSource)
				m.stopPlayback()
				m.clearLyrics()
				m.persistQueue()
				m.setFeedbackNotice("已移出私人漫游并跳过", false)
				return m.startPersonalFMIn(fmSrc, false)
			}
			if res.Empty || m.mode == modeOrdered {
				m.stopPlayback()
				m.clearLyrics()
				m.persistQueue()
				m.setFeedbackNotice("已移出私人漫游并跳过", false)
				return nil
			}
			m.withController(func(c *player.Controller) { c.SetIndex(0) })
			m.queueCursor = 0
			m.persistQueue()
			m.setFeedbackNotice("已移出私人漫游并跳过", false)
			return m.playSong(m.queue[0])
		}
		if m.fmSource != "" {
			fmSrc := source.ID(m.fmSource)
			m.stopPlayback()
			m.clearLyrics()
			m.setFeedbackNotice("已移出私人漫游并跳过", false)
			return m.startPersonalFMIn(fmSrc, false)
		}
		m.stopPlayback()
		m.clearLyrics()
		m.setFeedbackNotice("已移出私人漫游并跳过", false)
		return nil
	}

	if !isCurrent {
		removedAny := false
		for i := len(m.queue) - 1; i >= 0; i-- {
			if m.queue[i].ID == msg.song.ID && i != m.queueIdx {
				idx := i
				m.withQueueMutation(func(c *player.Controller) {
					_, m.queueCursor = c.RemoveItem(idx)
				})
				removedAny = true
			}
		}
		if removedAny {
			m.persistQueue()
		}
	}
	m.setFeedbackNotice("已标记不喜欢", false)
	return nil
}
