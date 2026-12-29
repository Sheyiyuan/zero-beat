package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

func (m *Model) handleQueueKey(key tea.Key) (tea.Model, tea.Cmd) {
	switch {
	case m.match(keymap.Up, key):
		if m.queueCursor > 0 {
			m.queueCursor--
		}
		return m, nil
	case m.match(keymap.Down, key):
		if m.queueCursor < len(m.queue)-1 {
			m.queueCursor++
		}
		return m, nil
	case key.Code == tea.KeyEnter || m.match(keymap.PlaySelected, key):
		if m.queueCursor >= 0 && m.queueCursor < len(m.queue) {
			return m, m.playQueueIndex(m.queueCursor)
		}
		return m, nil
	case m.match(keymap.QueueDown, key):
		return m, m.moveQueueItem(1)
	case m.match(keymap.QueueUp, key):
		return m, m.moveQueueItem(-1)
	case m.match(keymap.PlayNext, key):
		return m, m.playQueueItemNext()
	case m.match(keymap.Enqueue, key):
		if m.queueCursor >= 0 && m.queueCursor < len(m.queue) {
			return m, m.enqueueSong(m.queue[m.queueCursor])
		}
		return m, nil
	case m.match(keymap.Delete, key):
		if len(m.queue) == 0 {
			return m, nil
		}
		m.beginPrompt(promptClearQueue)
		return m, nil
	case m.match(keymap.Remove, key):
		return m, m.removeQueueItem()
	}
	return m.handleCommonPlaybackKey(key)
}

func (m *Model) playQueueIndex(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.queue) {
		return nil
	}
	if m.isDaemonClient() {
		return m.daemonPlayQueueIndex(idx)
	}
	m.withController(func(c *player.Controller) { c.SetIndex(idx) })
	m.queueCursor = m.queueIdx
	return m.playSong(m.queue[m.queueIdx])
}

// startShuffleQueue 按当前随机模式重排队列；恢复会话时用。
func (m *Model) startShuffleQueue() {
	m.withController(func(c *player.Controller) {
		c.LoadQueue(m.queue, m.queueIdx)
	})
	m.persistQueue()
}

// loadQueue 用新歌单/新搜索结果替换队列；随机模式下保存原始顺序并洗牌。
func (m *Model) loadQueue(queue []store.Song, idx int) {
	m.fmSource = ""
	m.withQueueChange("replace", func(c *player.Controller) {
		c.LoadQueue(queue, idx)
	})
	m.queueCursor = m.queueIdx
}

func (m *Model) enqueueCurrent() tea.Cmd {
	if m.songIdx < 0 || m.songIdx >= len(m.songs) {
		return nil
	}
	return m.enqueueSong(m.songs[m.songIdx])
}

func (m *Model) enqueueSong(song store.Song) tea.Cmd {
	if m.isDaemonClient() {
		return m.daemonRPCCmd("player.enqueue", m.daemonSongParam(song), "已加入队列："+song.Title)
	}
	song = m.ensureStored(song)
	m.withQueueChange("enqueue", func(c *player.Controller) {
		_ = c.Enqueue(song)
	})
	m.queueCursor = len(m.queue) - 1
	m.activityQueueAdd("enqueue", song, m.queueCursor)
	m.persistQueue()
	m.setNotice("已加入队列："+song.Title, false)
	return nil
}

// insertNext 把一首歌插到当前曲目之后；已存在时会先移除旧位置，避免重复。
func (m *Model) insertNext(song store.Song) tea.Cmd {
	if m.isDaemonClient() {
		song = store.NormalizeSong(song)
		if m.current != nil && song.ID == m.current.ID {
			m.setNotice("这首歌正在播放", false)
			return nil
		}
		return m.daemonRPCCmd("player.insert_next", m.daemonSongParam(song), "下一首播放："+song.Title)
	}
	song = m.ensureStored(song)
	if m.current != nil && song.ID == m.current.ID {
		m.setNotice("这首歌正在播放", false)
		return nil
	}
	m.withQueueChange("insert_next", func(c *player.Controller) {
		m.queueCursor = c.InsertNext(song)
	})
	m.activityQueueAdd("insert_next", song, m.queueCursor)
	m.persistQueue()
	m.setNotice("下一首播放："+song.Title, false)
	return nil
}

func (m *Model) moveQueueItem(delta int) tea.Cmd {
	if m.isDaemonClient() {
		oldCursor := m.queueCursor
		if oldCursor < 0 || oldCursor >= len(m.queue) {
			return nil
		}
		target := oldCursor + delta
		if target < 0 || target >= len(m.queue) || target == oldCursor {
			return nil
		}
		m.queueCursor = target
		return m.daemonRPCCmd("player.queue_move", map[string]any{
			"index":          oldCursor,
			"delta":          delta,
			"queue_revision": m.daemonQueueRev,
		}, "")
	}
	oldCursor := m.queueCursor
	m.withQueueChange("reorder", func(c *player.Controller) {
		m.queueCursor = c.MoveItem(oldCursor, delta)
	})
	if m.queueCursor == oldCursor {
		return nil
	}
	if m.queueCursor >= 0 && m.queueCursor < len(m.queue) {
		m.activityQueueReorder(m.queue[m.queueCursor], oldCursor, delta, m.queueCursor)
	}
	m.persistQueue()
	return nil
}

// playQueueItemNext 把队列里选中的条目移动到当前曲目之后。
func (m *Model) playQueueItemNext() tea.Cmd {
	cursor := m.queueCursor
	if cursor < 0 || cursor >= len(m.queue) {
		return nil
	}
	if m.current != nil && cursor == m.queueIdx {
		m.setNotice("这首歌正在播放", false)
		return nil
	}
	item := m.queue[cursor]
	if m.isDaemonClient() {
		target := m.queueIdx + 1
		if cursor < m.queueIdx {
			target = m.queueIdx
		}
		delta := target - cursor
		if delta == 0 {
			m.setNotice("下一首播放："+item.Title, false)
			return nil
		}
		m.queueCursor = target
		return m.daemonRPCCmd("player.queue_move", map[string]any{
			"index":          cursor,
			"delta":          delta,
			"queue_revision": m.daemonQueueRev,
		}, "下一首播放："+item.Title)
	}
	m.withQueueChange("reorder", func(c *player.Controller) {
		m.queueCursor = c.MoveToNext(cursor)
	})
	m.activityQueueReorder(item, cursor, m.queueCursor-cursor, m.queueCursor)
	m.persistQueue()
	m.setNotice("下一首播放："+item.Title, false)
	return nil
}

func (m *Model) removeQueueItem() tea.Cmd {
	if m.isDaemonClient() {
		if m.queueCursor < 0 || m.queueCursor >= len(m.queue) {
			return nil
		}
		removed := m.queue[m.queueCursor]
		return m.daemonRPCCmd("player.queue_remove", map[string]any{
			"index":          m.queueCursor,
			"queue_revision": m.daemonQueueRev,
		}, "已从队列移除："+removed.Title)
	}
	oldLen := len(m.queue)
	oldCursor := m.queueCursor
	var res player.RemoveResult
	m.withQueueChange("remove", func(c *player.Controller) {
		res, m.queueCursor = c.RemoveItem(m.queueCursor)
	})
	if len(m.queue) == oldLen {
		return nil
	}
	m.activityQueueRemove(res.Removed, oldCursor, res.RemovingCurrent)

	if res.RemovingCurrent {
		if res.Empty {
			m.stopPlayback("queue_empty")
			m.clearLyrics()
			m.queueCursor = 0
			m.setPlayingPlaylist("")
			m.setNotice("已移除当前曲目，队列已空", false)
			return nil
		}
		m.persistQueue()
		m.setNotice("已移除当前曲目，播放下一首", false)
		return m.playSong(m.queue[m.queueIdx])
	}

	m.persistQueue()
	m.setNotice("已从队列移除："+res.Removed.Title, false)
	return nil
}

// clearQueue 清空待播队列，但保留正在播放/暂停的当前曲目，避免「清空即静音」的意外。
func (m *Model) clearQueue() tea.Cmd {
	if m.isDaemonClient() {
		notice := "已清空队列"
		if m.current != nil {
			notice = "已清空队列（保留当前曲目）"
		}
		return m.daemonRPCCmd("player.queue_clear", nil, notice)
	}
	beforeLen := len(m.queue)
	m.withQueueChange("clear", func(c *player.Controller) { c.Clear() })
	m.queueCursor = 0
	if removed := beforeLen - len(m.queue); removed > 0 {
		m.activityQueueClear(removed)
	}
	m.persistQueue()
	if m.current != nil {
		m.setNotice("已清空队列（保留当前曲目）", false)
	} else {
		m.setNotice("已清空队列", false)
	}
	return nil
}

func (m *Model) takePrefetch(song store.Song) (source.Stream, bool) {
	song = store.NormalizeSong(song)
	var stream source.Stream
	var ok bool
	m.withController(func(c *player.Controller) {
		stream, ok = c.PrefetchCache().Take(song.ID, time.Now())
	})
	return stream, ok
}

func (m *Model) invalidatePrefetch() {
	m.withController(func(c *player.Controller) { c.PrefetchCache().Clear() })
}

// nextQueueIndex 返回可预取的下一首队列索引；不预取的模式或顺序模式到队尾时返回 -1。
// 直接读镜像，避免为了算索引走一遍 Controller.Load/Export。
func (m *Model) nextQueueIndex() int {
	return player.NextPlayableIndex(m.mode, m.queueIdx, len(m.queue))
}

func (m *Model) nextQueueSongID() string {
	idx := m.nextQueueIndex()
	if idx < 0 {
		return ""
	}
	return store.NormalizeSong(m.queue[idx]).ID
}

// prefetchNextCmd 提前解析下一首，缩短切歌时「已缓冲」的等待。
func (m *Model) prefetchNextCmd() tea.Cmd {
	if m.engine == nil || m.sources == nil || m.store == nil {
		return nil
	}
	idx := m.nextQueueIndex()
	if idx < 0 {
		return nil
	}
	song := store.NormalizeSong(m.queue[idx])
	if m.prefetch.Matches(song.ID, time.Now()) {
		return nil
	}
	svc, quality := m.service(), m.quality
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resolved, stream, err := svc.Resolve(ctx, song, quality)
		return prefetchMsg{songID: song.ID, song: resolved, stream: stream, err: err}
	}
}

func (m *Model) persistQueue() {
	m.withController(func(c *player.Controller) { c.Persist() })
}

func (m *Model) needsPersist() bool {
	return m.withControllerBool(func(c *player.Controller) bool { return c.NeedsPersist() })
}
