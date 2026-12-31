// Package source 定义播放器的多音源契约。
//
// 第一版只有一个 B 站实现时故意没有抽接口（见 ADR-0009）。现在第二个音源
// 网易云落地，接口由两个真实实现共同约束：登录、搜索、取流、歌词、远端歌单。
package source

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/netguard"
)

// ErrSessionExpired 表示本地保存的登录态仍存在，但平台已判定失效。
// 调用方应清除该音源的账号、冻结其远端歌单，并提示用户重新登录。
var ErrSessionExpired = errors.New("source: 登录态已过期")

// ID 是音源的稳定标识，同时会写进歌曲的 source 字段。
type ID string

const (
	Bilibili ID = "bilibili"
	NetEase  ID = "netease"
	// Local 是本机文件音源；它不需要登录，也不参与远端歌单。
	Local ID = "local"
)

// Capability 是音源能力位，UI 只按能力显隐，不按平台名分支。
type Capability uint32

const (
	CapSearch Capability = 1 << iota
	CapMultiPart
	CapRemotePlaylists
	CapOfficialLyrics
	CapQualitySelect
	CapLossless
	// CapDailyRecommendations 表示音源提供「每日推荐」列表。
	CapDailyRecommendations
	// CapPlaylistWrite 表示可以把歌曲写入该音源的云端歌单。
	CapPlaylistWrite
	// CapAccount 表示音源有登录态，需要出现在登录页与账号摘要里。
	// 本地源不置位，避免把「本机」渲染成需要扫码的音源。
	CapAccount
	// CapComments 表示音源支持读取歌曲/视频评论。
	CapComments
	// CapRelated 表示音源支持读取当前曲目的相关推荐。
	CapRelated
	// CapBrowse 表示可浏览主页与内容集合。
	CapBrowse
)

// Has 判断是否具备某项能力。
func (c Capability) Has(want Capability) bool { return c&want != 0 }

// Quality 是跨音源的音质偏好。
type Quality int

const (
	QualityAuto Quality = iota
	QualityHigh
	QualityLossless
)

// Label 返回界面用的档位名。
func (q Quality) Label() string {
	switch q {
	case QualityHigh:
		return "高音质"
	case QualityLossless:
		return "无损"
	default:
		return "自动"
	}
}

// ParseQuality 把设置里的整数夹到合法范围。
func ParseQuality(v int) Quality {
	if v < 0 || v > 2 {
		return QualityAuto
	}
	return Quality(v)
}

// Ref 定位一首歌在某个音源里的版本。
type Ref struct {
	Source     ID
	ExternalID string // 音源内的稳定 ID
	Page       int
	CID        int64 // 平台扩展字段；B 站分 P 为 cid，其他音源为 0
	// 使用指针保持 Ref 可比较，扩展信息不参与 Key。
	Extra *map[string]any `json:"extra,omitempty"`
}

// CloneExtra copies the JSON object carried by a plugin reference, including
// nested dictionaries and arrays. Empty metadata is equivalent to omission.
func CloneExtra(extra map[string]any) map[string]any {
	if len(extra) == 0 {
		return nil
	}
	return cloneJSON(extra).(map[string]any)
}

func cloneJSON(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = cloneJSON(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = cloneJSON(item)
		}
		return out
	default:
		return v
	}
}

func (r Ref) CloneExtra() map[string]any {
	if r.Extra == nil {
		return nil
	}
	return CloneExtra(*r.Extra)
}

// Key 返回稳定 ID，格式与 store.SongID 保持一致。
func (r Ref) Key() string {
	page := r.Page
	if page <= 0 {
		page = 1
	}
	return fmt.Sprintf("%s:%s:%d", r.Source, r.ExternalID, page)
}

// Track 是音源返回的曲目元数据。
type Track struct {
	Source     ID
	ExternalID string
	Page       int
	CID        int64
	PartCount  int // 视频总分 P 数；0 或 1 表示单 P 或未知
	Title      string
	Artist     string
	Album      string
	Duration   int // 秒
	Cover      string
	Kind       TrackKind      `json:"kind,omitempty"`
	Extra      map[string]any `json:"extra,omitempty"`
}

// Ref 返回曲目的定位信息。
func (t Track) Ref() Ref {
	ref := Ref{Source: t.Source, ExternalID: t.ExternalID, Page: t.Page, CID: t.CID}
	if extra := CloneExtra(t.Extra); extra != nil {
		ref.Extra = &extra
	}
	return ref
}

// Key 返回稳定 ID。
func (t Track) Key() string {
	return (Ref{Source: t.Source, ExternalID: t.ExternalID, Page: t.Page}).Key()
}

// TrackReader 只读取曲目元数据，不请求播放流。
type TrackReader interface {
	Track(ctx context.Context, ref Ref) (Track, error)
}

// Candidate 是搜索结果条目。
type Candidate struct {
	Track
	Play int64 // 播放量，未知为 0
	VIP  bool  // 平台标记为会员/付费才能完整播放
}

// CommentQuote 是被回复评论的摘要。原文已删除时仍可保留作者和 ID。
type CommentQuote struct {
	ID        string
	Author    string
	AuthorRef BrowseRef
	Content   string
	Deleted   bool
}

// Comment 是音源返回的一条只读评论。评论内容保持纯文本，UI 不需要了解平台 JSON。
type Comment struct {
	ID           string
	Author       string
	AuthorRef    BrowseRef // 评论作者主页，未知时为空
	Avatar       string
	Content      string
	Likes        int64
	CreatedAt    time.Time
	ReplyCount   int
	ParentID     string // 直接回复的评论
	RootID       string // 所属楼层的根评论
	Quoted       *CommentQuote
	Replies      []Comment // 仅预览一层，完整回复通过 CommentReplyReader 分页读取
	AuthorLevel  int
	AuthorBadges []string
	Location     string
	Hot          bool
	Pinned       bool
	UpLiked      bool
}

// CommentPage 是一页评论；Page 从 1 开始，HasMore 表示仍可继续请求。
type CommentPage struct {
	Comments []Comment
	Page     int
	HasMore  bool
	Notice   string   // 如平台仅提供未登录预览；不影响本页展示
	Root     *Comment // 读取楼中楼时的根评论
}

// CommentReader 是可选能力：读取一页评论，不要求所有音源实现。
type CommentReader interface {
	Comments(ctx context.Context, ref Ref, page int) (CommentPage, error)
}

// CommentReplyReader 是可选能力，按根评论 ID 分页读取楼中楼。
type CommentReplyReader interface {
	CommentReplies(ctx context.Context, ref Ref, rootID string, page int) (CommentPage, error)
}

// RelatedRecommender 是可选能力：读取当前曲目的相关推荐。
type RelatedRecommender interface {
	Related(ctx context.Context, ref Ref) ([]Candidate, error)
}

// SearchPage 是一页搜索结果。
type SearchPage struct {
	Candidates []Candidate
	Page       int
	Pages      int
}

// SearchKind 区分音源搜索的内容类型；空值或 "track" 表示常规歌曲/视频搜索。
type SearchKind string

const (
	SearchTracks   SearchKind = "track"
	SearchRadios   SearchKind = "radio"
	SearchPrograms SearchKind = "program"
)

// ParseSearchKind 规范化搜索类型，未知值回退为歌曲搜索。
func ParseSearchKind(raw string) SearchKind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(SearchRadios), "podcast", "podcasts", "djradio":
		return SearchRadios
	case string(SearchPrograms), "voice", "voices", "dj":
		return SearchPrograms
	default:
		return SearchTracks
	}
}

// TypedSearchResult 是按内容类型搜索（如播客/声音）的结果页。
type TypedSearchResult struct {
	Entries []BrowseEntry
	HasMore bool
}

// TypedSearcher 是可选能力：支持按类型搜索播客电台或声音单集的音源实现它。
type TypedSearcher interface {
	SearchTyped(ctx context.Context, keyword string, kind SearchKind, page int) (TypedSearchResult, error)
}

// FMProvider 是可选能力：提供个性化流式私人 FM / 私人漫游的音源实现它。
type FMProvider interface {
	PersonalFM(ctx context.Context) ([]Track, error)
}

// TrackLiker 是可选能力：将曲目标记为红心喜欢或取消喜欢。
type TrackLiker interface {
	LikeTrack(ctx context.Context, ref Ref, like bool) error
}

// LikedTracksReader 是可选能力：返回当前账号已红心喜欢的曲目原始 ID 集合
// （键为音源原始曲目 ID 字符串，例如 "123456"）。
type LikedTracksReader interface {
	LikedTrackIDs(ctx context.Context) (map[string]bool, error)
}

// FMTrasher 是可选能力：在私人 FM / 私人漫游中将曲目移入垃圾桶（不喜欢），
// 用于向平台推荐算法反馈负向信号。
type FMTrasher interface {
	TrashFMTrack(ctx context.Context, ref Ref, playedSeconds int) error
}

// DailyRecommender 是可选能力：支持每日推荐的音源实现它。
// UI 只在 CapDailyRecommendations 置位时调用，不要求所有音源都实现。
type DailyRecommender interface {
	DailyRecommendations(ctx context.Context) ([]Track, error)
}

// PlaylistWriter 是可选能力：把一首歌写入该音源的云端歌单。
// 目标歌单必须属于同一音源；歌曲平台由 ref.Source 约束。
type PlaylistWriter interface {
	AddToPlaylist(ctx context.Context, remoteID string, ref Ref) error
}

// PlaylistRemover 是可选能力：从该音源的云端歌单移除一首歌。
// 目标歌单必须属于同一音源；歌曲平台由 ref.Source 约束。
type PlaylistRemover interface {
	RemoveFromPlaylist(ctx context.Context, remoteID string, ref Ref) error
}

// CloudPlaylistManager 是可选能力：管理该音源的云端歌单（新建、重命名、删除、取消收藏）。
type CloudPlaylistManager interface {
	CreatePlaylist(ctx context.Context, title string, private bool) (Playlist, error)
	RenamePlaylist(ctx context.Context, remoteID, title string) error
	DeletePlaylist(ctx context.Context, remoteID string) error
	UnsubscribePlaylist(ctx context.Context, remoteID string) error
}

// PlaylistOrder 描述远端歌单分页的排序方向，供增量同步决定提前终止策略。
type PlaylistOrder string

const (
	PlaylistOrderUnknown PlaylistOrder = ""
	PlaylistOrderNewest  PlaylistOrder = "newest_first"
)

// PlaylistTrackPage 是远端歌单的一页曲目。
type PlaylistTrackPage struct {
	Tracks  []Track
	Page    int
	HasMore bool
	Total   int
}

// PagedPlaylistReader 是可选能力：支持按页读取远端歌单曲目。
type PagedPlaylistReader interface {
	PlaylistTracksPage(ctx context.Context, remoteID string, page int) (PlaylistTrackPage, error)
	PlaylistTrackOrder(remoteID string) PlaylistOrder
}

// CoverHeadersProvider 是可选能力：封面图片请求需要额外请求头（如防盗链 Referer）。
type CoverHeadersProvider interface {
	CoverHeaders() map[string]string
}

// Aliased 是可选能力：音源声明命令行里可接受的别名（ID 与 Name 自动包含）。
type Aliased interface {
	Aliases() []string
}

// TargetParser 是可选能力：把用户输入的链接/编号解析成本音源的 Ref。
// 返回 ok=false 表示输入不属于该音源，注册表会继续尝试下一个。
type TargetParser interface {
	ParseTarget(input string, pageOverride int) (Ref, bool, error)
}

// LyricNamer 是可选能力：歌词来源在界面上的展示名，如「B 站字幕」。
type LyricNamer interface {
	LyricName() string
}

// LoginNamer 是可选能力：扫码登录页里提示使用的 App 名称。
type LoginNamer interface {
	LoginAppName() string
}

// Stream 是音源交给播放引擎的最终音频地址。
type Stream struct {
	Policy    *netguard.StreamPolicy `json:"-"` // 非空时所有 HTTP 请求都必须执行该策略。
	URL       string
	Headers   map[string]string
	Codec     string
	Duration  time.Duration
	ExpiresAt time.Time
	Quality   string
}

// Resolved 是取流结果，Track 会回写队列以补齐 CID/标题等元数据。
type Resolved struct {
	Track  Track
	Stream Stream
}

// Playlist 是音源侧的远端歌单/收藏夹镜像。
type Playlist struct {
	ID       string // store 里的歌单 ID
	Source   ID
	RemoteID string
	Title    string
	Count    int
	ReadOnly bool // 只读远端列表（如订阅歌单/收藏夹、合集、稍后再看），可导入同步但不可写入歌曲
}

// User 是音源账号。
type User struct {
	ID       string
	Name     string
	Avatar   string
	LoggedIn bool
}

// QRCode 是一次扫码登录会话。
type QRCode struct {
	Key string
	URL string
}

// LoginStatus 是二维码轮询结果。
type LoginStatus struct {
	Code     int
	Message  string
	LoggedIn bool
	Expired  bool
}

// Source 是播放器需要音源提供的全部能力。
//
// 登录流程由 UI 驱动：Source 只负责申请二维码和轮询状态，二维码渲染留在 TUI。
type Source interface {
	ID() ID
	Name() string
	// Mark 是列表行里用的极短标记，属于平台展示信息，不再由核心包穷举。
	Mark() string
	Caps() Capability
	LoggedIn() bool
	User() User
	Account(ctx context.Context) (User, error)
	StartQRLogin(ctx context.Context) (QRCode, error)
	PollQRLogin(ctx context.Context, key string) (LoginStatus, error)
	Search(ctx context.Context, keyword string, page int) (SearchPage, error)
	Resolve(ctx context.Context, ref Ref, quality Quality) (Resolved, error)
	Lyrics(ctx context.Context, ref Ref) ([]lyrics.Line, string, error)
	RemotePlaylists(ctx context.Context) ([]Playlist, error)
	PlaylistTracks(ctx context.Context, remoteID string) ([]Track, error)
	Session() map[string]string
	SetSession(map[string]string)
	Logout()
}

// SessionRefresher 是支持续期登录态的音源。
//
// 续期成功后，调用方应尽快把 Session() 的最新值写回持久化存储：平台可能
// 换发 MUSIC_U 一类的 token，只留旧值会在下次启动时被判定失效。平台明确
// 拒绝续期时返回包装了 ErrSessionExpired 的错误；网络错误原样返回，调用方
// 不应据此清理账号。
type SessionRefresher interface {
	RefreshSession(ctx context.Context) error
}

// AccountStore is the writable account state used by dynamic sources.
type AccountStore interface {
	LoadAccount(string) ([]byte, error)
	SaveAccount(string, []byte) error
	DeleteAccount(string) error
}

// SessionPersister lets a source distinguish an explicit cookie deletion from
// an uninitialized session, and serialize writes with its own retirement.
type SessionPersister interface {
	PersistSession(AccountStore) (bool, error)
}

// Registry 保存按 ID 索引的音源，顺序决定界面展示顺序。
type Registry struct {
	mu             sync.RWMutex
	order          []ID
	byID           map[ID]registration
	nextGeneration uint64
	aliases        map[string]ID
	manifests      map[ID]SourceManifest
}

type registration struct {
	src        Source
	generation uint64
}

// SourceInfo pairs a source with its manifest from the same registration.
type SourceInfo struct {
	Source   Source
	Manifest SourceManifest
}

func (r *Registry) Snapshot() []SourceInfo {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]SourceInfo, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, SourceInfo{Source: r.byID[id].src, Manifest: r.manifests[id].clone()})
	}
	return out
}

// Lookup returns a token that changes even if the same ID is re-registered.
func (r *Registry) Lookup(id ID) (Source, uint64) {
	if r == nil {
		return nil, 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	item := r.byID[id]
	return item.src, item.generation
}

// NewRegistry 创建注册表；nil 音源会被忽略。
func NewRegistry(sources ...Source) *Registry {
	r := &Registry{}
	for _, src := range sources {
		r.Register(src)
	}
	return r
}

// Register 原位替换相同 ID 的音源。调用音源代码时不持有注册表锁。
func (r *Registry) Register(src Source) {
	if r == nil || src == nil {
		return
	}
	m := manifestFor(src)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byID == nil {
		r.byID = make(map[ID]registration)
		r.manifests = make(map[ID]SourceManifest)
	}
	if _, ok := r.byID[m.ID]; !ok {
		r.order = append(r.order, m.ID)
	}
	r.nextGeneration++
	r.byID[m.ID] = registration{src: src, generation: r.nextGeneration}
	r.manifests[m.ID] = m
	r.rebuildAliases()
}

func (r *Registry) Unregister(id ID) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	i := slices.Index(r.order, id)
	if i < 0 {
		return false
	}
	r.order = slices.Delete(r.order, i, i+1)
	delete(r.byID, id)
	delete(r.manifests, id)
	r.rebuildAliases()
	return true
}

// 按原顺序恢复被覆盖的别名，保证 ID 本身始终可查。
func (r *Registry) rebuildAliases() {
	r.aliases = make(map[string]ID)
	for _, id := range r.order {
		m := r.manifests[id]
		r.bindAlias(m.Name, id)
		for _, alias := range m.Aliases {
			r.bindAlias(alias, id)
		}
	}
	for _, id := range r.order {
		r.bindAlias(string(id), id)
	}
}

// 缓存清单只在注册时写入，内部只读访问不需要复制整个清单。
func (r *Registry) metadata(id ID) SourceManifest {
	if r == nil {
		return SourceManifest{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.manifests[id]
}

func (r *Registry) bindAlias(alias string, id ID) {
	if r == nil {
		return
	}
	key := normalizeName(alias)
	if key == "" {
		return
	}
	r.aliases[key] = id
}

func normalizeName(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// All 按注册顺序返回全部音源。
func (r *Registry) All() []Source {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Source, len(r.order))
	for i, id := range r.order {
		out[i] = r.byID[id].src
	}
	return out
}

// Get 按 ID 查找音源。
func (r *Registry) Get(id ID) Source {
	src, _ := r.Lookup(id)
	return src
}

// GetString 按字符串查找音源，便于从数据库字段直接取。
func (r *Registry) GetString(id string) Source {
	return r.Get(ID(strings.TrimSpace(id)))
}

// GetByName 按 ID、显示名或平台别名查找音源。
func (r *Registry) GetByName(name string) Source {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.aliases[normalizeName(name)]
	if !ok {
		return nil
	}
	return r.byID[id].src
}

// Name 返回音源显示名；未注册时退回原始 ID。
func (r *Registry) Name(id ID) string {
	if src := r.Get(id); src != nil {
		return src.Name()
	}
	return string(id)
}

// Mark 返回音源短标记；未注册时返回 ?。
func (r *Registry) Mark(id ID) string {
	if src := r.Get(id); src != nil && src.Mark() != "" {
		return src.Mark()
	}
	return "?"
}

// LyricName 返回歌词来源展示名。
func (r *Registry) LyricName(id ID) string {
	if name := r.metadata(id).LyricName; name != "" {
		return name
	}
	return "平台歌词"
}

func lyricName(src Source) string {
	if n, ok := src.(LyricNamer); ok && strings.TrimSpace(n.LyricName()) != "" {
		return n.LyricName()
	}
	return src.Name() + "歌词"
}

// LoginAppName 返回扫码登录页提示的 App 名称。
func (r *Registry) LoginAppName(id ID) string {
	if name := r.metadata(id).LoginAppName; name != "" {
		return name
	}
	return "手机 App"
}

func loginAppName(src Source) string {
	if n, ok := src.(LoginNamer); ok && strings.TrimSpace(n.LoginAppName()) != "" {
		return n.LoginAppName()
	}
	return src.Name() + " App"
}

// ParseTarget 让各音源依次尝试解析用户输入的链接/编号。
func (r *Registry) ParseTarget(input string, pageOverride int) (Ref, bool, error) {
	if r == nil {
		return Ref{}, false, nil
	}
	input = strings.TrimSpace(input)
	if input == "" {
		return Ref{}, false, nil
	}
	for _, src := range r.All() {
		p, ok := AsTargetParser(src)
		if !ok {
			continue
		}
		ref, matched, err := p.ParseTarget(input, pageOverride)
		if !matched {
			continue
		}
		if err != nil {
			return Ref{}, true, err
		}
		return ref, true, nil
	}
	return Ref{}, false, nil
}

// AccountIDs 返回需要登录的音源 ID，顺序与注册顺序一致。
// 登录页、二维码轮换与账号摘要都只遍历这些源。
func (r *Registry) AccountIDs() []ID {
	if r == nil {
		return nil
	}
	sources := r.All()
	out := make([]ID, 0, len(sources))
	for _, s := range sources {
		if s.Caps().Has(CapAccount) {
			out = append(out, s.ID())
		}
	}
	return out
}

// AccountSources 返回需要登录的音源，供需要 Source 实例的登录流程使用。
func (r *Registry) AccountSources() []Source {
	if r == nil {
		return nil
	}
	var out []Source
	for _, s := range r.All() {
		if s.Caps().Has(CapAccount) {
			out = append(out, s)
		}
	}
	return out
}

// IDs 返回全部音源 ID。
func (r *Registry) IDs() []ID {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]ID{}, r.order...)
}
