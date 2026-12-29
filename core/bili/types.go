package bili

import "time"

// User 是登录用户信息。
type User struct {
	Mid      int64
	Name     string
	Face     string
	LoggedIn bool
}

// VideoPage 是分 P 信息。
type VideoPage struct {
	CID      int64
	Page     int
	Part     string
	Duration int64 // 秒
}

// UGCSeasonEpisode 是合集里的单集视频。
type UGCSeasonEpisode struct {
	Aid      int64
	BVID     string
	CID      int64
	Title    string
	Page     int
	Duration int64 // 秒
	Cover    string
}

// UGCSeasonSection 是合集里的一个小节。
type UGCSeasonSection struct {
	ID       int64
	Title    string
	Episodes []UGCSeasonEpisode
}

// UGCSeason 是视频所属的 B 站合集元数据。
type UGCSeason struct {
	SeasonID int64
	Title    string
	Cover    string
	Intro    string
	Mid      int64
	EpCount  int
	Sections []UGCSeasonSection
}

// Video 是视频元数据。
type Video struct {
	Aid       int64
	BVID      string
	Title     string
	Cover     string
	OwnerID   int64
	Owner     string
	Duration  int64 // 秒
	Play      int64
	Zone      string
	Reason    string
	PartCount int
	Pages     []VideoPage
	Season    *UGCSeason
}

// SearchItem 是搜索结果的视频条目。
type SearchItem struct {
	BVID     string
	Title    string
	Author   string
	Cover    string
	Duration int // 秒
	Play     int64
}

// RelatedItem 是视频相关推荐条目。
type RelatedItem struct {
	BVID      string
	Title     string
	Author    string
	Cover     string
	Duration  int
	Play      int64
	PartCount int
}

// CommentQuote 是楼中楼里被回复的评论摘要。
type CommentQuote struct {
	ID       string
	Author   string
	AuthorID string
	Content  string
	Deleted  bool
}

// Comment 是 B 站评论的统一字段。
type Comment struct {
	ID           string
	Author       string
	AuthorID     string
	Avatar       string
	Content      string
	Likes        int64
	CreatedAt    time.Time
	ReplyCount   int
	ParentID     string
	RootID       string
	Quoted       *CommentQuote
	Replies      []Comment
	AuthorLevel  int
	AuthorBadges []string
	Location     string
	Hot          bool
	Pinned       bool
	UpLiked      bool
}

// CommentPage 是 B 站评论分页结果。
type CommentPage struct {
	Comments []Comment
	Page     int
	HasMore  bool
	Notice   string
	Root     *Comment
}

// AudioTrack 是一条 DASH 音频轨。
type AudioTrack struct {
	ID        int
	URL       string
	BackupURL []string
	Bandwidth int64
	Codecs    string
	MimeType  string
	Quality   string // 展示用档位名，如「192k」/「FLAC」/「Dolby」
}

// Stream 是解析后可播放的音频流。
type Stream struct {
	URL        string
	Headers    map[string]string
	Codec      string
	DurationMS int64
	ExpiresAt  time.Time
	Quality    string
	BVID       string
	CID        int64
}

// Folder 是 B 站收藏夹。
type Folder struct {
	MediaID int64
	Title   string
	Count   int
}

// FavFolder 是 Folder 的别名，供收藏夹写接口使用。
type FavFolder = Folder

// FavItem 是收藏夹里的一条内容。
type FavItem struct {
	BVID      string
	Title     string
	Cover     string
	Artist    string
	Duration  int
	PartCount int
}

// FavoritePageResult 是收藏夹分页结果（含总数与收藏夹元信息）。
type FavoritePageResult struct {
	Title   string
	Cover   string
	Items   []FavItem
	HasMore bool
	Total   int
}

// Collection 是 UP 主主页下的合集（season）或视频列表/系列（series）。
type Collection struct {
	Kind        string // "season" 或 "series"
	ID          int64
	Mid         int64
	Title       string
	Cover       string
	Total       int
	Description string
}

// CollectionPage 是合集或系列内的一页视频列表。
type CollectionPage struct {
	Title       string
	Description string
	Cover       string
	Total       int
	HasMore     bool
	Videos      []Video
}

// CollectedFolder 是当前账号订阅/收藏的他人收藏夹或合集。
type CollectedFolder struct {
	ID         int64
	FID        int64
	Mid        int64
	Attr       int
	Title      string
	Cover      string
	MediaCount int
	Type       int // 21 为合集，11 或其他为收藏夹
	UpperName  string
}

// Quality 是音质偏好。
type Quality int

const (
	// QualityAuto 在可用轨道里取最好的。
	QualityAuto Quality = iota
	// QualityHigh 优先 192k 的 AAC。
	QualityHigh
	// QualityLossless 优先 FLAC（需要大会员）。
	QualityLossless
)
