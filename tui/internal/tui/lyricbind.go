package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/lrclib"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

// lyricBindStage 是歌词来源浮层的三个步骤：搜索候选 → 预览确认 → 落库。
type lyricBindStage int

const (
	bindStageSearch lyricBindStage = iota
	bindStagePreview
	bindStageInput
	bindStageLocalSongs
)

// lyricBindState 是浮层的临时状态；绑定成功前不改库。
type lyricBindState struct {
	song  store.Song
	stage lyricBindStage

	query   string
	editing bool // 搜索框正在输入；此时字母进 query 而不是当快捷键
	// cursor 是 query 的光标位置（rune 下标）；编辑时保留，便于改中间的字。
	cursor           int
	filter           string
	cands            []app.LyricCandidate
	idx              int
	busy             bool
	err              string
	preview          app.LyricPreview
	previewCandidate app.LyricCandidate
	previewPending   bool

	input     string
	inputHint string

	localSongs []store.Song
	localIdx   int
}

// lyricCandidatesMsg 是一次候选搜索的结果。
type lyricCandidatesMsg struct {
	request    int
	songID     string
	query      string
	filter     string
	candidates []app.LyricCandidate
	err        error
}

// lyricPreviewMsg 是候选的预览结果；确认后才会绑定。
type lyricPreviewMsg struct {
	request int
	songID  string
	cand    app.LyricCandidate
	preview app.LyricPreview
	err     error
}

// lyricBindDoneMsg 表示绑定或解除已经完成。
type lyricBindDoneMsg struct {
	songID  string
	label   string
	cleared bool
	err     error
}

// 旧 daemon 缺少 lyrics.providers 时，按音源顺序恢复平台歌词与内置来源。
func (m *Model) lyricProviderInfos() []lyrics.ProviderInfo {
	if m.lyricProviders != nil {
		return m.lyricProviders
	}
	if !m.isDaemonClient() {
		return m.service().LyricProviders()
	}
	var providers []lyrics.ProviderInfo
	for _, info := range m.allSourceInfos() {
		if info.SupportsOfficialLyrics || info.CapsMask.Has(source.CapOfficialLyrics) {
			id := string(info.ID)
			providers = append(providers, lyrics.ProviderInfo{
				ID: id, Name: info.Name, Mark: id, Kind: store.BindingKindSource,
				SupportsSearch: info.CapsMask == 0 || info.CapsMask.Has(source.CapSearch),
			})
		}
	}
	return append(providers, lrclib.NewProvider(m.lrclib).Info())
}

func (m *Model) lyricFilters() []lyrics.ProviderInfo {
	filters := []lyrics.ProviderInfo{{Name: "全部"}}
	for _, p := range m.lyricProviderInfos() {
		if p.ID != "" && p.SupportsSearch {
			if p.Name == "" {
				p.Name = p.ID
			}
			filters = append(filters, p)
		}
	}
	return filters
}

// openLyricBind 打开当前歌曲的歌词来源浮层。
func (m *Model) openLyricBind() tea.Cmd {
	if m.current == nil {
		m.setNotice("当前没有正在播放的歌曲", true)
		return nil
	}
	song := store.NormalizeSong(*m.current)
	m.lyricBind = &lyricBindState{
		song:    song,
		query:   lrclib.CleanTitle(song.Title),
		editing: false,
	}
	m.lyricProviders = m.lyricProviderInfos()
	return m.searchLyricCandidatesCmd(song, m.lyricBind.query, "")
}

func (m *Model) searchLyricCandidatesCmd(song store.Song, query, filter string) tea.Cmd {
	m.lyricBindRequest++
	request := m.lyricBindRequest
	state := m.lyricBind
	if state != nil {
		state.previewPending = false
		state.busy = true
		state.err = ""
	}
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cands, err := client.LyricCandidates(ctx, song, query, filter)
			return lyricCandidatesMsg{request: request, songID: song.ID, query: query, filter: filter, candidates: cands, err: err}
		}
	}
	svc := m.service()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cands, err := svc.SearchLyricCandidates(ctx, song, query, filter)
		return lyricCandidatesMsg{request: request, songID: song.ID, query: query, filter: filter, candidates: cands, err: err}
	}
}

func (m *Model) previewLyricBindingCmd(song store.Song, cand app.LyricCandidate) tea.Cmd {
	if cand.Known && !cand.HasSynced {
		m.lyricBind.err = "这条歌词没有时间轴，不能绑定"
		return nil
	}
	return m.previewLyricsCmd(song, cand, "")
}

func (m *Model) previewLyricsCmd(song store.Song, cand app.LyricCandidate, target string) tea.Cmd {
	m.lyricBindRequest++
	request := m.lyricBindRequest
	if m.lyricBind != nil {
		m.lyricBind.previewPending = true
		m.lyricBind.busy = true
		m.lyricBind.err = ""
	}
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if target != "" {
				res, err := client.OpenLink(ctx, target)
				if err != nil {
					return lyricPreviewMsg{request: request, songID: song.ID, err: err}
				}
				if !res.Matched || res.Kind != "track" || res.Song == nil {
					return lyricPreviewMsg{request: request, songID: song.ID, err: fmt.Errorf("无法识别的曲目链接或 ID")}
				}
				cand = lyricCandidateFromRef(app.RefFromSong(res.Song.toSong()))
			}
			preview, err := client.PreviewLyrics(ctx, song, cand)
			return lyricPreviewMsg{request: request, songID: song.ID, cand: cand, preview: preview, err: err}
		}
	}
	svc := m.service()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		preview, err := svc.PreviewLyricBinding(ctx, song, cand)
		return lyricPreviewMsg{request: request, songID: song.ID, cand: cand, preview: preview, err: err}
	}
}

func (m *Model) bindLyricsCmd(song store.Song, cand app.LyricCandidate) tea.Cmd {
	if m.lyricBind != nil {
		m.lyricBind.busy = true
		m.lyricBind.err = ""
	}
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, err := client.BindLyrics(ctx, song, cand)
			label := candidateLabel(cand)
			return lyricBindDoneMsg{songID: song.ID, label: label, cleared: false, err: err}
		}
	}
	svc := m.service()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, cleared, err := svc.BindLyrics(ctx, song, cand)
		label := candidateLabel(cand)
		return lyricBindDoneMsg{songID: song.ID, label: label, cleared: cleared, err: err}
	}
}

func (m *Model) clearLyricBindingCmd(song store.Song) tea.Cmd {
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			err := client.UnbindLyrics(ctx, song)
			return lyricBindDoneMsg{songID: song.ID, cleared: true, err: err}
		}
	}
	svc := m.service()
	return func() tea.Msg {
		err := svc.ClearLyricBinding(song.ID)
		return lyricBindDoneMsg{songID: song.ID, cleared: true, err: err}
	}
}

func (m *Model) localSongsCmd() tea.Cmd {
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			songs, err := client.LocalSongs(ctx)
			return bindLocalSongsMsg{songs: songs, err: err}
		}
	}
	svc := m.service()
	return func() tea.Msg {
		songs, err := svc.LocalSongs()
		return bindLocalSongsMsg{songs: songs, err: err}
	}
}

// candidateLabel 是候选在提示与来源标签里的短名。
func candidateLabel(c app.LyricCandidate) string {
	switch c.Kind {
	case store.BindingKindSource:
		if c.Title == "" {
			return string(c.Source) + ":" + c.ExternalID
		}
		return string(c.Source) + " · " + c.Title
	case store.BindingKindLRCLIB:
		if c.Title == "" {
			return fmt.Sprintf("LRCLIB:%d", c.LRCLIBID)
		}
		return "LRCLIB · " + c.Title
	case store.BindingKindLocalFile:
		return "本地 LRC · " + fileName(c.Path)
	case store.BindingKindLocalSong:
		return "本机曲目 · " + c.Title
	case store.BindingKindNone:
		return "已关闭歌词"
	}
	return c.Title
}

func fileName(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 && i+1 < len(path) {
		return path[i+1:]
	}
	return path
}

// handleLyricBindKey 处理歌词来源浮层的按键。
func (m *Model) handleLyricBindKey(key tea.Key) (tea.Model, tea.Cmd) {
	b := m.lyricBind
	if b == nil {
		return m, nil
	}
	if isCtrl(key, 'c') {
		m.shutdown()
		return m, tea.Quit
	}
	// 再按一次 B 关掉浮层；输入态下 B 仍然当作字符。
	if !b.editing && b.stage == bindStageSearch && m.match(keymap.BindLyrics, key) {
		m.lyricBind = nil
		return m, nil
	}
	if key.Code == tea.KeyEscape {
		switch {
		case b.editing:
			// esc 先退出输入态：关键字保留，浮层不关，避免打一半全丢。
			b.editing = false
		case b.stage == bindStageInput || b.stage == bindStageLocalSongs || b.stage == bindStagePreview:
			if b.previewPending {
				m.lyricBindRequest++
				b.previewPending, b.busy = false, false
			}
			b.stage, b.err = bindStageSearch, ""
		default:
			m.lyricBind = nil
		}
		return m, nil
	}
	switch b.stage {
	case bindStageInput:
		return m.handleLyricBindInput(key)
	case bindStageLocalSongs:
		return m.handleLyricBindLocalSongs(key)
	case bindStagePreview:
		return m.handleLyricBindPreview(key)
	}
	return m.handleLyricBindSearch(key)
}

func (m *Model) handleLyricBindSearch(key tea.Key) (tea.Model, tea.Cmd) {
	b := m.lyricBind
	if b.editing {
		runes := []rune(b.query)
		if b.cursor < 0 || b.cursor > len(runes) {
			b.cursor = len(runes)
		}
		switch key.Code {
		case tea.KeyEnter:
			b.editing = false
			return m, m.searchLyricCandidatesCmd(b.song, b.query, b.filter)
		case tea.KeyBackspace:
			if b.cursor > 0 {
				b.query = string(append(runes[:b.cursor-1], runes[b.cursor:]...))
				b.cursor--
			}
			return m, nil
		case tea.KeyDelete:
			if b.cursor < len(runes) {
				b.query = string(append(runes[:b.cursor], runes[b.cursor+1:]...))
			}
			return m, nil
		case tea.KeyLeft:
			if b.cursor > 0 {
				b.cursor--
			}
			return m, nil
		case tea.KeyRight:
			if b.cursor < len(runes) {
				b.cursor++
			}
			return m, nil
		case tea.KeyHome:
			b.cursor = 0
			return m, nil
		case tea.KeyEnd:
			b.cursor = len(runes)
			return m, nil
		case tea.KeyTab:
			return m.cycleLyricBindFilter()
		}
		if isCtrl(key, 'u') {
			b.query = ""
			b.cursor = 0
			return m, nil
		}
		if key.Text != "" && key.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) == 0 {
			text := []rune(key.Text)
			merged := append(append(append([]rune(nil), runes[:b.cursor]...), text...), runes[b.cursor:]...)
			b.query = string(merged)
			b.cursor += len(text)
			return m, nil
		}
		return m, nil
	}
	switch {
	case key.Code == tea.KeyTab:
		return m.cycleLyricBindFilter()
	case isKey(key, "l"):
		b.stage = bindStageLocalSongs
		b.localIdx = 0
		b.err = ""
		return m, m.localSongsCmd()
	case isKey(key, "u"):
		b.stage = bindStageInput
		b.input = ""
		b.inputHint = "输入 来源:ID、曲目链接，或以 / ~ . 开头的本地路径"
		b.err = ""
		return m, nil
	case isKey(key, "n"):
		return m, m.bindLyricsCmd(b.song, app.LyricCandidate{Kind: store.BindingKindNone})
	case isKey(key, "x"):
		return m, m.clearLyricBindingCmd(b.song)
	case isKey(key, "/"):
		b.editing = true
		b.cursor = len([]rune(b.query))
		return m, nil
	case key.Code == tea.KeyUp:
		if len(b.cands) > 0 {
			b.idx = (b.idx + len(b.cands) - 1) % len(b.cands)
		}
		return m, nil
	case key.Code == tea.KeyDown:
		if len(b.cands) > 0 {
			b.idx = (b.idx + 1) % len(b.cands)
		}
		return m, nil
	case key.Code == tea.KeyEnter:
		if b.busy {
			return m, nil
		}
		cand, ok := b.selected()
		if !ok {
			return m, nil
		}
		return m, m.previewLyricBindingCmd(b.song, cand)
	}
	return m, nil
}

func (m *Model) handleLyricBindPreview(key tea.Key) (tea.Model, tea.Cmd) {
	b := m.lyricBind
	switch key.Code {
	case tea.KeyEnter:
		if b.busy {
			return m, nil
		}
		return m, m.bindLyricsCmd(b.song, b.previewCandidate)
	case tea.KeyTab:
		return m.cycleLyricBindFilter()
	}
	return m, nil
}

func (m *Model) handleLyricBindInput(key tea.Key) (tea.Model, tea.Cmd) {
	b := m.lyricBind
	if b.previewPending {
		return m, nil
	}
	switch key.Code {
	case tea.KeyEnter:
		cand, err := m.candidateFromInput(b.input)
		if err != "" {
			b.err = err
			return m, nil
		}
		if cand.Kind == "" {
			return m, m.previewLyricsCmd(b.song, cand, strings.TrimSpace(b.input))
		}
		return m, m.previewLyricBindingCmd(b.song, cand)
	case tea.KeyBackspace:
		if r := []rune(b.input); len(r) > 0 {
			b.input = string(r[:len(r)-1])
		}
		return m, nil
	}
	if isCtrl(key, 'u') {
		b.input = ""
		return m, nil
	}
	if key.Text != "" && key.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) == 0 {
		b.input += key.Text
	}
	return m, nil
}

func (m *Model) handleLyricBindLocalSongs(key tea.Key) (tea.Model, tea.Cmd) {
	b := m.lyricBind
	if isKey(key, "u") || isKey(key, "p") {
		b.stage = bindStageInput
		b.input = ""
		b.inputHint = "输入本地 .lrc 路径（支持 ~ 与相对路径）"
		b.err = ""
		return m, nil
	}
	switch key.Code {
	case tea.KeyUp:
		if len(b.localSongs) > 0 {
			b.localIdx = (b.localIdx + len(b.localSongs) - 1) % len(b.localSongs)
		}
		return m, nil
	case tea.KeyDown:
		if len(b.localSongs) > 0 {
			b.localIdx = (b.localIdx + 1) % len(b.localSongs)
		}
		return m, nil
	case tea.KeyEnter:
		if b.localIdx < 0 || b.localIdx >= len(b.localSongs) {
			return m, nil
		}
		target := b.localSongs[b.localIdx]
		cand := app.LyricCandidate{
			Kind:   store.BindingKindLocalSong,
			SongID: target.ID,
			Title:  target.Title,
			Artist: target.Artist,
		}
		return m, m.previewLyricBindingCmd(b.song, cand)
	}
	return m, nil
}

func lyricCandidateFromRef(ref source.Ref) app.LyricCandidate {
	return app.LyricCandidate{
		Kind: store.BindingKindSource, Source: ref.Source, ExternalID: ref.ExternalID,
		Page: max(1, ref.Page), CID: ref.CID, Mark: string(ref.Source),
	}
}

// candidateFromInput 先识别本地路径和显式来源。薄客户端返回空候选时，
// 预览命令再通过 source.open_link 解析链接或裸 ID，避免阻塞界面。
func (m *Model) candidateFromInput(input string) (app.LyricCandidate, string) {
	target := strings.TrimSpace(input)
	if target == "" {
		return app.LyricCandidate{}, "请输入链接、ID 或本地路径"
	}
	if strings.HasPrefix(target, "/") || strings.HasPrefix(target, "~") || strings.HasPrefix(target, ".") {
		path, err := app.ExpandPath(target)
		if err != nil {
			return app.LyricCandidate{}, err.Error()
		}
		return app.LyricCandidate{Kind: store.BindingKindLocalFile, Path: path}, ""
	}
	if prefix, id, ok := strings.Cut(target, ":"); ok && !strings.HasPrefix(id, "//") {
		id = strings.TrimSpace(id)
		if id == "" {
			return app.LyricCandidate{}, "请输入来源的曲目 ID"
		}
		for _, p := range m.lyricProviderInfos() {
			if !strings.EqualFold(prefix, p.ID) {
				continue
			}
			if p.Kind == store.BindingKindLRCLIB {
				n, err := parsePositiveInt(id)
				if err != nil {
					return app.LyricCandidate{}, "LRCLIB 记录 ID 无效"
				}
				return app.LyricCandidate{Kind: store.BindingKindLRCLIB, LRCLIBID: n, Mark: p.Mark}, ""
			}
			cand := lyricCandidateFromRef(source.Ref{Source: source.ID(p.ID), ExternalID: id})
			if p.Mark != "" {
				cand.Mark = p.Mark
			}
			return cand, ""
		}
		for _, info := range m.allSourceInfos() {
			if strings.EqualFold(prefix, string(info.ID)) {
				return lyricCandidateFromRef(source.Ref{Source: info.ID, ExternalID: id}), ""
			}
		}
	}
	if m.isDaemonClient() {
		return app.LyricCandidate{}, ""
	}
	if ref, matched, err := m.sources.ParseTarget(target, 0); matched {
		if err != nil {
			return app.LyricCandidate{}, err.Error()
		}
		return lyricCandidateFromRef(ref), ""
	}
	return app.LyricCandidate{}, "无法识别的输入，请输入来源:ID、曲目链接或本地路径"
}

func parsePositiveInt(s string) (int64, error) {
	var v int64
	for _, r := range strings.TrimSpace(s) {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("not a number")
		}
		v = v*10 + int64(r-'0')
		if v > 1<<40 {
			return 0, fmt.Errorf("too large")
		}
	}
	if v <= 0 {
		return 0, fmt.Errorf("not a number")
	}
	return v, nil
}

// selected 返回当前聚焦的候选。
func (b *lyricBindState) selected() (app.LyricCandidate, bool) {
	if b.idx < 0 || b.idx >= len(b.cands) {
		return app.LyricCandidate{}, false
	}
	return b.cands[b.idx], true
}

// cycleLyricBindFilter 按注册顺序切换可搜索的来源。
func (m *Model) cycleLyricBindFilter() (tea.Model, tea.Cmd) {
	b := m.lyricBind
	filters := m.lyricFilters()
	next := ""
	for i, filter := range filters {
		if filter.ID == b.filter {
			next = filters[(i+1)%len(filters)].ID
			break
		}
	}
	b.filter = next
	b.cands = nil
	b.idx = 0
	// 切源后回到候选列表：否则会停在旧的预览上，enter 绑的还是上一个来源。
	b.stage = bindStageSearch
	return m, m.searchLyricCandidatesCmd(b.song, b.query, b.filter)
}

// handleLyricBindMsg 处理浮层相关的异步消息；返回 handled=false 表示不是它的消息。
func (m *Model) handleLyricBindMsg(msg tea.Msg) (tea.Cmd, bool) {
	b := m.lyricBind
	switch v := msg.(type) {
	case lyricCandidatesMsg:
		if b == nil || b.song.ID != v.songID || v.request != m.lyricBindRequest {
			return nil, true
		}
		b.busy = false
		b.cands = v.candidates
		// 用户可能已经在改搜索词：迟到的响应只更新候选，不覆盖正在编辑的输入。
		if !b.editing {
			b.query = v.query
			b.cursor = len([]rune(v.query))
		}
		b.filter = v.filter
		if b.idx >= len(b.cands) {
			b.idx = 0
		}
		b.err = ""
		if v.err != nil {
			b.err = v.err.Error()
		}
		return nil, true
	case lyricPreviewMsg:
		if b == nil || b.song.ID != v.songID || v.request != m.lyricBindRequest {
			return nil, true
		}
		b.previewPending, b.busy = false, false
		if v.err != nil {
			b.err = v.err.Error()
			return nil, true
		}
		b.previewCandidate = v.cand
		b.preview = v.preview
		b.stage = bindStagePreview
		b.err = ""
		return nil, true
	case lyricBindDoneMsg:
		if b != nil && b.song.ID == v.songID {
			b.busy = false
		}
		if v.err != nil {
			if b != nil {
				b.err = v.err.Error()
			} else {
				m.setError(v.err)
			}
			return nil, true
		}
		m.lyricBind = nil
		if v.cleared {
			m.setNotice("已解除歌词绑定，回到自动来源", false)
		} else if v.label == "已关闭歌词" {
			m.setNotice("已关闭此歌曲歌词", false)
		} else {
			m.setNotice("已绑定歌词来源："+v.label, false)
		}
		if m.current != nil && m.current.ID == v.songID {
			return m.lyricsCmd(*m.current), true
		}
		return nil, true
	}
	return nil, false
}

// bindLocalSongsMsg 是「选本机曲目」列表的异步结果。
type bindLocalSongsMsg struct {
	songs []store.Song
	err   error
}

// scrollLyricBind 响应鼠标滚轮，在候选列表或本机曲目列表间移动光标。
func (m *Model) scrollLyricBind(dir int) {
	b := m.lyricBind
	if b == nil {
		return
	}
	switch b.stage {
	case bindStageSearch:
		if len(b.cands) > 0 {
			b.idx = clampInt(b.idx+dir, 0, len(b.cands)-1)
		}
	case bindStageLocalSongs:
		if len(b.localSongs) > 0 {
			b.localIdx = clampInt(b.localIdx+dir, 0, len(b.localSongs)-1)
		}
	}
}

// pasteLyricBind 将粘贴文本写入歌词绑定浮层当前激活的输入框。
func (m *Model) pasteLyricBind(text string) {
	b := m.lyricBind
	if b == nil || text == "" {
		return
	}
	switch b.stage {
	case bindStageInput:
		b.input = appendInput(b.input, text)
	case bindStageSearch:
		if b.editing {
			runes := []rune(b.query)
			pos := clampInt(b.cursor, 0, len(runes))
			room := maxPasteRunes - len(runes)
			if room <= 0 {
				return
			}
			add := []rune(text)
			if len(add) > room {
				add = add[:room]
			}
			merged := append(append(append([]rune(nil), runes[:pos]...), add...), runes[pos:]...)
			b.query = string(merged)
			b.cursor = pos + len(add)
		}
	}
}
