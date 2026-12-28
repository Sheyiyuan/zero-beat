package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// initialBrowseCursor 在打开视频分 P 浏览页且正在播放同一视频时，
// 自动将初始光标定位到当前正在播放的 Page。
func (m *Model) initialBrowseCursor(ref source.BrowseRef, page source.BrowsePage) int {
	if ref.Kind != source.BrowseVideoParts || m.current == nil || len(page.Entries) == 0 {
		return 0
	}
	cur := store.NormalizeSong(*m.current)
	if source.ID(cur.Source) != ref.Source || strings.TrimSpace(cur.ExternalID()) != strings.TrimSpace(ref.ID) {
		return 0
	}
	curPage := cur.Page
	if curPage <= 0 {
		curPage = 1
	}
	for i, entry := range page.Entries {
		if entry.Track == nil {
			continue
		}
		if cur.CID > 0 && entry.Track.CID == cur.CID {
			return i
		}
		tPage := entry.Track.Page
		if tPage <= 0 {
			tPage = 1
		}
		if tPage == curPage {
			return i
		}
	}
	return 0
}

func (m *Model) isCurrentBrowseTrack(t source.Track) bool {
	if m.current == nil {
		return false
	}
	cur := store.NormalizeSong(*m.current)
	if source.ID(cur.Source) != t.Source || strings.TrimSpace(cur.ExternalID()) != strings.TrimSpace(t.ExternalID) {
		return false
	}
	if cur.CID > 0 && t.CID > 0 {
		return cur.CID == t.CID
	}
	return max(1, cur.Page) == max(1, t.Page)
}

func (m *Model) formatBrowseEntryLine(e source.BrowseEntry, tw int, selected bool) string {
	prefix := "› "
	srcID := e.Ref.Source
	if e.Track != nil {
		if m.isCurrentBrowseTrack(*e.Track) {
			prefix = "▶ "
		} else {
			prefix = "♪ "
		}
		srcID = e.Track.Source
	}
	if mark := m.sourceMark(srcID); mark != "" && mark != "?" {
		prefix += "[" + mark + "] "
	}
	if e.Track != nil && e.Track.PartCount > 1 {
		prefix += fmt.Sprintf("[%dP] ", e.Track.PartCount)
	}
	line := prefix + contentOneLine(e.Title)
	if e.Subtitle != "" {
		line += " · " + contentOneLine(e.Subtitle)
	} else if e.Track != nil && e.Track.Artist != "" {
		line += " · " + contentOneLine(e.Track.Artist)
	}
	line = truncate(line, tw)
	if selected {
		return st.selected.Render(padRight(line, tw))
	}
	return line
}

func (m *Model) browseStatusLine(b *browseState) string {
	status := fmt.Sprintf("第 %d 页 · %d 项", max(1, b.result.Page), len(b.result.Entries))
	if b.result.HasMore {
		status += " · ] 下一页"
	}
	if b.feedback != "" {
		status = b.feedback
	}
	if b.result.Notice != "" {
		status = b.result.Notice
	}
	if b.busy {
		status = "加载中…"
	}
	if b.err != "" {
		status = "加载失败：" + contentOneLine(b.err)
	}
	return status
}

func (m *Model) browsePaletteAction(action paletteAction) (tea.Cmd, bool) {
	raw := string(action)
	if strings.HasPrefix(raw, "browse-root:") {
		parts := strings.SplitN(strings.TrimPrefix(raw, "browse-root:"), ":", 3)
		if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
			ref := source.BrowseRef{Source: source.ID(parts[0]), Kind: source.BrowseKind(parts[1])}
			if len(parts) == 3 {
				ref.ID = parts[2]
			}
			return m.openBrowse(ref), true
		}
	}
	if strings.HasPrefix(raw, "browse-user:") {
		id := source.ID(strings.TrimPrefix(raw, "browse-user:"))
		s := m.sources.Get(id)
		if s != nil {
			return m.openBrowse(source.BrowseRef{Source: id, Kind: source.BrowseUser, ID: s.User().ID}), true
		}
	}
	return nil, false
}
