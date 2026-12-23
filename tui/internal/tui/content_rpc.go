package tui

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/tui/internal/control"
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
	BrowseRef *contentBrowseRef `json:"browse_ref,omitempty"`
	Track     *rpcLibraryTrack  `json:"track,omitempty"`
}

func publicBrowseEntries(entries []source.BrowseEntry) []contentBrowseEntry {
	result := make([]contentBrowseEntry, 0, len(entries))
	for _, entry := range entries {
		item := contentBrowseEntry{Title: entry.Title, Subtitle: entry.Subtitle}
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
	return rpcLibrarySong{Source: ref.Source, ExternalID: ref.ExternalID, Page: max(1, ref.Page), CID: rpcLibraryCID(ref.CID)}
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
			Track: libraryTrack(app.SongFromTrack(candidate.Track)), PlayCount: strconv.FormatInt(candidate.Play, 10), VIP: candidate.VIP,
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

func (m *Model) contentTrackSnapshot(params contentRPCParams) (source.Ref, *control.RPCError) {
	if params.SongID == "" && params.TrackRef == nil {
		if m.current == nil {
			return source.Ref{}, control.Conflict("当前没有播放曲目，请提供 song_id 或 track_ref")
		}
		return app.RefFromSong(*m.current), nil
	}
	song, err := m.lookupRPCSong(params.SongID, params.TrackRef)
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
	ref := source.BrowseRef{Source: input.Source, Kind: input.Kind, ID: input.ID}
	// The typed references include two provider-returned collection kinds in
	// addition to the user-facing link forms accepted by ParseBrowseTarget.
	if ref.Kind == source.BrowseRadios {
		if ref.Source == source.NetEase && ref.ID == "" {
			return ref, nil
		}
		return invalid()
	}
	if ref.Kind == source.BrowseUserPrograms {
		id, err := strconv.ParseInt(ref.ID, 10, 64)
		if ref.Source == source.NetEase && err == nil && id > 0 {
			return ref, nil
		}
		return invalid()
	}
	checked, err := source.ParseBrowseTarget(string(ref.Source) + ":" + string(ref.Kind) + ":" + ref.ID)
	if err != nil || checked != ref {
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

func runContentRPC(req control.Invocation, lifetime context.Context, query func(context.Context) (any, error)) tea.Cmd {
	return func() tea.Msg {
		parent := req.Context
		if parent == nil {
			parent = context.Background()
		}
		ctx, cancel := context.WithCancel(parent)
		defer cancel()
		if lifetime != nil {
			if err := lifetime.Err(); err != nil {
				req.Respond(nil, contentRPCError(err))
				return nil
			}
			stop := context.AfterFunc(lifetime, cancel)
			defer stop()
		}
		if err := ctx.Err(); err != nil {
			req.Respond(nil, contentRPCError(err))
			return nil
		}
		result, err := query(ctx)
		if canceled := ctx.Err(); canceled != nil {
			req.Respond(nil, contentRPCError(canceled))
		} else {
			req.Respond(result, contentRPCError(err))
		}
		return nil
	}
}

func (m *Model) handleContentRPC(req control.Invocation) tea.Cmd {
	var params contentRPCParams
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return nil
	}
	// Provider paging multiplies the page index by its fixed page size.
	if params.Page < 0 || params.Page > math.MaxInt/100 {
		req.Respond(nil, control.InvalidParams("page 必须为有效的正整数"))
		return nil
	}
	page := max(1, params.Page)
	switch req.Method {
	case "browse.roots":
		if params.Source != "" && m.browseSource(params.Source) == nil {
			req.Respond(nil, contentRPCUnsupported("指定音源不支持内容浏览"))
			return nil
		}
		var entries []source.BrowseEntry
		for _, src := range m.sources.All() {
			if params.Source == "" || params.Source == src.ID() {
				if browser := m.browseSource(src.ID()); browser != nil {
					entries = append(entries, browser.BrowseRoots()...)
				}
			}
		}
		req.Respond(map[string]any{"entries": publicBrowseEntries(entries)}, nil)
	case "browse.parse":
		ref, err := source.ParseBrowseTarget(params.Text)
		if err != nil {
			req.Respond(nil, control.InvalidParams("不支持此主页或电台链接"))
			return nil
		}
		req.Respond(map[string]any{"ref": publicBrowseRef(ref)}, nil)
	case "browse.page":
		ref, err := checkedBrowseRef(params.BrowseRef)
		if err != nil {
			req.Respond(nil, err)
			return nil
		}
		browser := m.browseSource(ref.Source)
		if browser == nil {
			req.Respond(nil, contentRPCUnsupported("指定音源不支持内容浏览"))
			return nil
		}
		return runContentRPC(req, m.ctx, func(ctx context.Context) (any, error) {
			result, err := browser.Browse(ctx, ref, page)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"browse_ref": publicBrowseRef(ref), "title": result.Title, "description": result.Description,
				"notice": result.Notice, "entries": publicBrowseEntries(result.Entries),
				"page": result.Page, "has_more": result.HasMore,
			}, nil
		})
	case "content.comments", "content.related", "browse.profiles":
		return m.handleTrackContentRPC(req, params, page)
	default:
		req.Respond(nil, &control.RPCError{Code: -32601, Message: "未知方法"})
	}
	return nil
}

func (m *Model) handleTrackContentRPC(req control.Invocation, params contentRPCParams, page int) tea.Cmd {
	ref, err := m.contentTrackSnapshot(params)
	if err != nil {
		req.Respond(nil, err)
		return nil
	}
	src := m.sources.Get(ref.Source)
	switch req.Method {
	case "content.comments":
		if (params.Sort != "" && params.Sort != "default") || (params.Size != 0 && params.Size != 20) {
			req.Respond(nil, control.InvalidParams("评论使用平台默认排序和分页大小"))
			return nil
		}
		if src == nil || !src.Caps().Has(source.CapComments) {
			req.Respond(nil, contentRPCUnsupported("此曲目来源不支持评论"))
			return nil
		}
		var read func(context.Context) (source.CommentPage, error)
		if rootID := strings.TrimSpace(params.CommentID); rootID != "" {
			reader, ok := src.(source.CommentReplyReader)
			if !ok {
				req.Respond(nil, contentRPCUnsupported("此曲目来源不支持楼中楼"))
				return nil
			}
			read = func(ctx context.Context) (source.CommentPage, error) {
				return reader.CommentReplies(ctx, ref, rootID, page)
			}
		} else {
			reader, ok := src.(source.CommentReader)
			if !ok {
				req.Respond(nil, contentRPCUnsupported("此曲目来源不支持评论"))
				return nil
			}
			read = func(ctx context.Context) (source.CommentPage, error) {
				return reader.Comments(ctx, ref, page)
			}
		}
		return runContentRPC(req, m.ctx, func(ctx context.Context) (any, error) {
			result, err := read(ctx)
			if err != nil {
				return nil, err
			}
			includeReplies := params.IncludeReplies == nil || *params.IncludeReplies
			return publicComments(ref, result, params.Compact, includeReplies), nil
		})
	case "content.related":
		if params.Size < 0 || params.Size > 100 || params.Page > 1 || (params.Sort != "" && params.Sort != "default") {
			req.Respond(nil, control.InvalidParams("相关推荐使用平台默认排序，size 可为 1 到 100"))
			return nil
		}
		recommender, ok := src.(source.RelatedRecommender)
		if !ok || !src.Caps().Has(source.CapRelated) {
			req.Respond(nil, contentRPCUnsupported("此曲目来源不支持相关推荐"))
			return nil
		}
		if ref.Source == source.NetEase && strings.HasPrefix(ref.ExternalID, "program:") {
			req.Respond(nil, contentRPCUnsupported("网易云播客节目不支持相关推荐，可查询节目所属电台"))
			return nil
		}
		return runContentRPC(req, m.ctx, func(ctx context.Context) (any, error) {
			result, err := recommender.Related(ctx, ref)
			if err != nil {
				return nil, err
			}
			return publicRecommendations(ref, result, params.Size), nil
		})
	default: // browse.profiles
		browser := m.browseSource(ref.Source)
		if browser == nil {
			req.Respond(nil, contentRPCUnsupported("此曲目来源不支持主页浏览"))
			return nil
		}
		return runContentRPC(req, m.ctx, func(ctx context.Context) (any, error) {
			result, err := browser.TrackProfiles(ctx, ref)
			if err != nil {
				return nil, err
			}
			return publicTrackProfiles(ref, result, params.AuthorsOnly), nil
		})
	}
}
