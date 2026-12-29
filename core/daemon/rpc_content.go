package daemon

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/source"
)

type contentRPCParams struct {
	SongID         string            `json:"song_id"`
	TrackRef       *rpcTrackRef      `json:"track_ref"`
	BrowseRef      *contentBrowseRef `json:"browse_ref"`
	Source         source.ID         `json:"source"`
	Text           string            `json:"text"`
	Page           int               `json:"page"`
	Size           int               `json:"size"`
	Sort           string            `json:"sort"`
	AuthorsOnly    bool              `json:"authors_only"`
	CommentID      string            `json:"comment_id"`
	RootID         string            `json:"root_id"`
	Compact        bool              `json:"compact"`
	IncludeReplies *bool             `json:"include_replies"`
}

type contentBrowseRef struct {
	Source source.ID         `json:"source"`
	Kind   source.BrowseKind `json:"kind"`
	ID     string            `json:"id,omitempty"`
}

func publicBrowseRef(ref source.BrowseRef) *contentBrowseRef {
	if ref.Source == "" || ref.Kind == "" {
		return nil
	}
	return &contentBrowseRef{Source: ref.Source, Kind: ref.Kind, ID: ref.ID}
}

type contentBrowseEntry struct {
	Title     string            `json:"title"`
	Subtitle  string            `json:"subtitle,omitempty"`
	Cover     string            `json:"cover,omitempty"`
	BrowseRef *contentBrowseRef `json:"browse_ref,omitempty"`
	Track     *rpcLibraryTrack  `json:"track,omitempty"`
}

func publicBrowseEntries(entries []source.BrowseEntry) []contentBrowseEntry {
	result := make([]contentBrowseEntry, 0, len(entries))
	for _, entry := range entries {
		item := contentBrowseEntry{Title: entry.Title, Subtitle: entry.Subtitle, Cover: entry.Cover}
		if entry.Track != nil {
			track := libraryTrack(app.SongFromTrack(*entry.Track))
			item.Track = &track
		} else {
			item.BrowseRef = publicBrowseRef(entry.Ref)
		}
		result = append(result, item)
	}
	return result
}

type contentRPCCommentQuote struct {
	ID      string `json:"id,omitempty"`
	Author  string `json:"author,omitempty"`
	Content string `json:"content,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
}

type contentRPCComment struct {
	ID           string                  `json:"id"`
	Author       string                  `json:"author"`
	AuthorRef    *contentBrowseRef       `json:"author_ref,omitempty"`
	Content      string                  `json:"content"`
	Likes        string                  `json:"likes"`
	CreatedAt    string                  `json:"created_at,omitempty"`
	ReplyCount   int                     `json:"reply_count"`
	ParentID     string                  `json:"parent_id,omitempty"`
	RootID       string                  `json:"root_id,omitempty"`
	AuthorLevel  int                     `json:"author_level,omitempty"`
	AuthorBadges []string                `json:"author_badges,omitempty"`
	Location     string                  `json:"location,omitempty"`
	Hot          bool                    `json:"hot,omitempty"`
	Pinned       bool                    `json:"pinned,omitempty"`
	UpLiked      bool                    `json:"up_liked,omitempty"`
	Quoted       *contentRPCCommentQuote `json:"quoted,omitempty"`
	Replies      []contentRPCComment     `json:"replies,omitempty"`
}

func publicContentTrackRef(ref source.Ref) rpcLibrarySong {
	return rpcLibrarySong{
		Source:     ref.Source,
		ExternalID: ref.ExternalID,
		Page:       max(1, ref.Page),
		CID:        rpcLibraryCID(ref.CID),
	}
}

func publicComment(comment source.Comment, compact, includeReplies bool) contentRPCComment {
	item := contentRPCComment{
		ID: comment.ID, Author: comment.Author, Content: comment.Content,
		Likes: strconv.FormatInt(comment.Likes, 10), ReplyCount: comment.ReplyCount,
		ParentID: comment.ParentID, RootID: comment.RootID, AuthorLevel: comment.AuthorLevel,
		AuthorBadges: comment.AuthorBadges, Location: comment.Location,
		Hot: comment.Hot, Pinned: comment.Pinned, UpLiked: comment.UpLiked,
	}
	if !compact {
		item.AuthorRef = publicBrowseRef(comment.AuthorRef)
	}
	if !comment.CreatedAt.IsZero() {
		item.CreatedAt = comment.CreatedAt.UTC().Format(time.RFC3339Nano)
	}
	if q := comment.Quoted; q != nil {
		item.Quoted = &contentRPCCommentQuote{ID: q.ID, Author: q.Author, Deleted: q.Deleted}
		if !q.Deleted {
			item.Quoted.Content = q.Content
		}
	}
	if includeReplies {
		for _, reply := range comment.Replies {
			item.Replies = append(item.Replies, publicComment(reply, compact, false))
		}
	}
	return item
}

func publicComments(ref source.Ref, page source.CommentPage, compact, includeReplies bool) any {
	comments := make([]contentRPCComment, 0, len(page.Comments))
	for _, comment := range page.Comments {
		comments = append(comments, publicComment(comment, compact, includeReplies))
	}
	result := map[string]any{
		"track_ref": publicContentTrackRef(ref),
		"comments":  comments,
		"page":      page.Page,
		"has_more":  page.HasMore,
		"notice":    page.Notice,
	}
	if page.Root != nil {
		result["root_comment"] = publicComment(*page.Root, compact, includeReplies)
	}
	return result
}

type contentRPCRecommendation struct {
	Track     rpcLibraryTrack `json:"track"`
	PlayCount string          `json:"play_count"`
	VIP       bool            `json:"vip"`
}

func publicRecommendations(ref source.Ref, candidates []source.Candidate, size int) any {
	if size > 0 && size < len(candidates) {
		candidates = candidates[:size]
	}
	items := make([]contentRPCRecommendation, 0, len(candidates))
	for _, candidate := range candidates {
		items = append(items, contentRPCRecommendation{
			Track:     libraryTrack(app.SongFromTrack(candidate.Track)),
			PlayCount: strconv.FormatInt(candidate.Play, 10),
			VIP:       candidate.VIP,
		})
	}
	return map[string]any{"track_ref": publicContentTrackRef(ref), "candidates": items}
}

func publicTrackProfiles(ref source.Ref, profiles []source.BrowseEntry, authorsOnly bool) any {
	filtered := make([]source.BrowseEntry, 0, len(profiles))
	seen := make(map[source.BrowseRef]bool, len(profiles))
	for _, profile := range profiles {
		if authorsOnly && profile.Ref.Kind != source.BrowseArtist && profile.Ref.Kind != source.BrowseUser {
			continue
		}
		if !seen[profile.Ref] {
			seen[profile.Ref] = true
			filtered = append(filtered, profile)
		}
	}
	return map[string]any{"track_ref": publicContentTrackRef(ref), "entries": publicBrowseEntries(filtered)}
}

func (d *Daemon) browseSource(id source.ID) source.Browser {
	svc := d.session.Service()
	if svc == nil || svc.Sources() == nil {
		return nil
	}
	src := svc.Sources().Get(id)
	if src == nil || !src.Caps().Has(source.CapBrowse) {
		return nil
	}
	browser, _ := src.(source.Browser)
	return browser
}

func (d *Daemon) contentTrackSnapshot(params contentRPCParams) (source.Ref, *control.RPCError) {
	if params.SongID == "" && params.TrackRef == nil {
		cur := d.session.Snapshot().Player.Current
		if cur == nil {
			return source.Ref{}, control.Conflict("当前没有播放曲目，请提供 song_id 或 track_ref")
		}
		return app.RefFromSong(*cur), nil
	}
	song, err := d.lookupRPCSong(params.SongID, params.TrackRef)
	if err != nil {
		return source.Ref{}, err
	}
	return app.RefFromSong(song), nil
}

func checkedBrowseRef(input *contentBrowseRef) (source.BrowseRef, *control.RPCError) {
	invalid := func() (source.BrowseRef, *control.RPCError) {
		return source.BrowseRef{}, control.InvalidParams("browse_ref 必须是有效的主页、集合或电台引用")
	}
	if input == nil {
		return invalid()
	}
	ref := source.BrowseRef{
		Source: input.Source,
		Kind:   input.Kind,
		ID:     strings.TrimSpace(input.ID),
	}
	if err := source.ValidateBrowseRef(ref); err != nil {
		return invalid()
	}
	return ref, nil
}

func contentRPCUnsupported(message string) *control.RPCError {
	return &control.RPCError{Code: -32010, Message: message, Data: map[string]string{"reason": "unsupported_content"}}
}

func contentRPCError(err error) *control.RPCError {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return control.Failed(context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return control.Failed(context.DeadlineExceeded)
	case errors.Is(err, source.ErrSessionExpired):
		return &control.RPCError{Code: -32000, Message: "音源登录已失效，请在 Zero 重新登录", Data: map[string]string{"reason": "session_expired"}}
	default:
		return control.Failed(errors.New("平台内容暂时不可用"))
	}
}

func (d *Daemon) handleContentRPC(req control.Invocation) {
	var params contentRPCParams
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	if params.Page < 0 || params.Page > math.MaxInt/100 {
		req.Respond(nil, control.InvalidParams("page 必须为有效的正整数"))
		return
	}
	page := max(1, params.Page)

	ctx := req.Context
	if ctx == nil {
		ctx = context.Background()
	}
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(d.ctx, cancel)
	defer stop()

	switch req.Method {
	case "browse.roots":
		if params.Source != "" && d.browseSource(params.Source) == nil {
			req.Respond(nil, contentRPCUnsupported("指定音源不支持内容浏览"))
			return
		}
		var entries []source.BrowseEntry
		if svc := d.session.Service(); svc != nil && svc.Sources() != nil {
			for _, src := range svc.Sources().All() {
				if params.Source == "" || params.Source == src.ID() {
					if browser := d.browseSource(src.ID()); browser != nil {
						entries = append(entries, browser.BrowseRoots()...)
					}
				}
			}
		}
		req.Respond(map[string]any{"entries": publicBrowseEntries(entries)}, nil)
	case "browse.parse":
		ref, err := source.ParseBrowseTarget(params.Text)
		if err != nil {
			req.Respond(nil, control.InvalidParams("不支持此主页或电台链接"))
			return
		}
		req.Respond(map[string]any{"ref": publicBrowseRef(ref)}, nil)
	case "browse.page":
		ref, err := checkedBrowseRef(params.BrowseRef)
		if err != nil {
			req.Respond(nil, err)
			return
		}
		browser := d.browseSource(ref.Source)
		if browser == nil {
			req.Respond(nil, contentRPCUnsupported("指定音源不支持内容浏览"))
			return
		}
		result, browseErr := browser.Browse(callCtx, ref, page)
		if browseErr != nil {
			req.Respond(nil, contentRPCError(browseErr))
			return
		}
		pageRes := map[string]any{
			"browse_ref":  publicBrowseRef(ref),
			"title":       result.Title,
			"description": result.Description,
			"notice":      result.Notice,
			"entries":     publicBrowseEntries(result.Entries),
			"page":        result.Page,
			"has_more":    result.HasMore,
			"importable":  source.CanImportBrowseRef(ref),
		}
		if result.Cover != "" {
			pageRes["cover"] = result.Cover
		}
		req.Respond(pageRes, nil)
	case "content.comments", "content.related", "browse.profiles":
		d.handleTrackContentRPC(callCtx, req, params, page)
	default:
		req.Respond(nil, &control.RPCError{Code: -32601, Message: "未知方法"})
	}
}

func (d *Daemon) handleTrackContentRPC(ctx context.Context, req control.Invocation, params contentRPCParams, page int) {
	ref, err := d.contentTrackSnapshot(params)
	if err != nil {
		req.Respond(nil, err)
		return
	}
	svc := d.session.Service()
	var src source.Source
	if svc != nil && svc.Sources() != nil {
		src = svc.Sources().Get(ref.Source)
	}
	switch req.Method {
	case "content.comments":
		if (params.Sort != "" && params.Sort != "default") || (params.Size != 0 && params.Size != 20) {
			req.Respond(nil, control.InvalidParams("评论使用平台默认排序和分页大小"))
			return
		}
		if src == nil || !src.Caps().Has(source.CapComments) {
			req.Respond(nil, contentRPCUnsupported("此曲目来源不支持评论"))
			return
		}
		var result source.CommentPage
		var qErr error
		rootID := strings.TrimSpace(params.RootID)
		if rootID == "" {
			rootID = strings.TrimSpace(params.CommentID)
		}
		if rootID != "" {
			if _, ok := src.(source.CommentReplyReader); !ok {
				req.Respond(nil, contentRPCUnsupported("此曲目来源不支持楼中楼"))
				return
			}
			if features := d.session.Features(); features != nil {
				result, qErr = features.CommentReplies(ctx, ref, rootID, page)
			} else {
				result, qErr = src.(source.CommentReplyReader).CommentReplies(ctx, ref, rootID, page)
			}
		} else {
			if _, ok := src.(source.CommentReader); !ok {
				req.Respond(nil, contentRPCUnsupported("此曲目来源不支持评论"))
				return
			}
			if features := d.session.Features(); features != nil {
				result, qErr = features.Comments(ctx, ref, page)
			} else {
				result, qErr = src.(source.CommentReader).Comments(ctx, ref, page)
			}
		}
		if qErr != nil {
			req.Respond(nil, contentRPCError(qErr))
			return
		}
		includeReplies := params.IncludeReplies == nil || *params.IncludeReplies
		req.Respond(publicComments(ref, result, params.Compact, includeReplies), nil)
	case "content.related":
		if params.Size < 0 || params.Size > 100 || params.Page > 1 || (params.Sort != "" && params.Sort != "default") {
			req.Respond(nil, control.InvalidParams("相关推荐使用平台默认排序，size 可为 1 到 100"))
			return
		}
		recommender, ok := src.(source.RelatedRecommender)
		if !ok || !src.Caps().Has(source.CapRelated) {
			req.Respond(nil, contentRPCUnsupported("此曲目来源不支持相关推荐"))
			return
		}
		if ref.Source == source.NetEase && strings.HasPrefix(ref.ExternalID, "program:") {
			req.Respond(nil, contentRPCUnsupported("网易云播客节目不支持相关推荐，可查询节目所属电台"))
			return
		}
		result, qErr := recommender.Related(ctx, ref)
		if qErr != nil {
			req.Respond(nil, contentRPCError(qErr))
			return
		}
		req.Respond(publicRecommendations(ref, result, params.Size), nil)
	default: // browse.profiles
		browser := d.browseSource(ref.Source)
		if browser == nil {
			req.Respond(nil, contentRPCUnsupported("此曲目来源不支持主页浏览"))
			return
		}
		result, qErr := browser.TrackProfiles(ctx, ref)
		if qErr != nil {
			req.Respond(nil, contentRPCError(qErr))
			return
		}
		req.Respond(publicTrackProfiles(ref, result, params.AuthorsOnly), nil)
	}
}
