package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/source"
)

func TestOptionalMethods(t *testing.T) {
	p := testPool(t, `
 return {
 manifest:{id:"optional",capabilities:["playlist_write","daily_recommendations","comments","related"]},
 track(r){return {...r,title:"track"}},
 trackKind(r){return r.external_id==="episode"?"episode":"track"},
 supportsPlaylistWrite(r){return false},
 refreshSession(){host.session.set({refreshed:"yes"})},
 comments(r,page){return {page,has_more:true,comments:[{author_ref:{kind:"user",id:"u"},reply_count:2,quoted:{author_ref:{kind:"user",id:"q"}}}]}},
 commentReplies(r,id,page){return {page,root:{id},comments:[{parent_id:id}]}},
 searchTyped(q,k,p){return {entries:[{ref:{kind:k,id:q}}]}},
 personalFM(){return [{external_id:"fm"}]},
 dailyRecommendations(){return [{external_id:"daily"}]},
 related(r){return [{external_id:"related"}]},
 likeTrack(r,like){host.cache.set("liked",like)},
 likedTrackIDs(){return {song_key:host.cache.get("liked")}},
 trashFMTrack(r,sec){if(sec!==15)throw Error("trash")},
 addToPlaylist(id,r){if(id!=="list"||r.external_id!=="song")throw Error("add")},
 removeFromPlaylist(id,r){if(id!=="list"||r.external_id!=="song")throw Error("remove")},
 createPlaylist(title,priv){return {id:"unscoped",remote_id:"list",title}},
 renamePlaylist(id,title){if(title!=="new")throw Error("rename")},
 unsubscribePlaylist(id){if(id!=="list")throw Error("unsubscribe")},
 deletePlaylist(id){if(id!=="list")throw Error("delete")},
 playlistTracksPage(id,page){return {tracks:[{external_id:id}],page,total:30,has_more:true}},
 playlistTrackOrder(){return "newest_first"},
 coverHeaders(){return {"X_Demo":"test"}}
 }`, ManagerOptions{})
	s := &PluginSource{pool: p}
	reg := source.NewRegistry(s)
	m := reg.Manifest("optional")
	if !m.SupportsTypedSearch || !m.SupportsFM || !m.SupportsLike || !m.SupportsFMTrash || !m.SupportsPlaylistManage {
		t.Fatal(m)
	}
	if _, ok := source.AsBrowser(s); ok {
		t.Fatal("unexpected browser")
	}
	ctx := t.Context()
	ref := source.Ref{Source: s.ID(), ExternalID: "song"}
	if reg.CanWriteTrack(ref) || !reg.SupportsFeedback(ref) || reg.SupportsRelated(source.Ref{Source: s.ID(), ExternalID: "episode"}) {
		t.Fatal("wrong track policy")
	}
	reader, _ := source.AsTrackReader(s)
	if tr, err := reader.Track(ctx, ref); err != nil || tr.Source != s.ID() || tr.Title != "track" {
		t.Fatal(tr, err)
	}
	if reg.CoverHeaders(s.ID(), "")["X_Demo"] != "test" {
		t.Fatal("cover header")
	}
	comments, _ := source.AsCommentReader(s)
	c, err := comments.Comments(ctx, ref, 2)
	if err != nil || !c.HasMore || len(c.Comments) != 1 || c.Comments[0].AuthorRef.Source != s.ID() || c.Comments[0].Quoted.AuthorRef.Source != s.ID() || c.Comments[0].ReplyCount != 2 {
		t.Fatal(c, err)
	}
	replies, _ := source.AsCommentReplyReader(s)
	c, err = replies.CommentReplies(ctx, ref, "root", 1)
	if err != nil || c.Root.ID != "root" || c.Comments[0].ParentID != "root" {
		t.Fatal(c, err)
	}
	typed, _ := source.AsTypedSearcher(s)
	results, err := typed.SearchTyped(ctx, "news", source.SearchRadios, 1)
	if err != nil || results.Entries[0].Ref.Source != s.ID() || results.Entries[0].Ref.ID != "news" {
		t.Fatal(results, err)
	}
	fm, _ := source.AsFMProvider(s)
	if tracks, err := fm.PersonalFM(ctx); err != nil || tracks[0].ExternalID != "fm" {
		t.Fatal(tracks, err)
	}
	daily, _ := source.AsDailyRecommender(s)
	if tracks, err := daily.DailyRecommendations(ctx); err != nil || tracks[0].ExternalID != "daily" {
		t.Fatal(tracks, err)
	}
	related, _ := source.AsRelatedRecommender(s)
	if items, err := related.Related(ctx, ref); err != nil || items[0].ExternalID != "related" {
		t.Fatal(items, err)
	}
	cloud, _ := source.AsCloudPlaylistManager(s)
	list, err := cloud.CreatePlaylist(ctx, "Songs", true)
	if err != nil || list.ID != "plugin:optional:list" || list.Source != s.ID() {
		t.Fatal(list, err)
	}
	paged, _ := source.AsPagedPlaylistReader(s)
	page, err := paged.PlaylistTracksPage(ctx, "list", 2)
	if err != nil || page.Tracks[0].Source != s.ID() || page.Page != 2 || !page.HasMore || paged.PlaylistTrackOrder("list") != source.PlaylistOrderNewest {
		t.Fatal(page, err)
	}
	liker, _ := source.AsTrackLiker(s)
	trash, _ := source.AsFMTrasher(s)
	writer, _ := source.AsPlaylistWriter(s)
	remover, _ := source.AsPlaylistRemover(s)
	refresh, _ := source.AsSessionRefresher(s)
	for _, err := range []error{
		liker.LikeTrack(ctx, ref, true), trash.TrashFMTrack(ctx, ref, 15), writer.AddToPlaylist(ctx, "list", ref),
		remover.RemoveFromPlaylist(ctx, "list", ref), cloud.RenamePlaylist(ctx, "list", "new"),
		cloud.UnsubscribePlaylist(ctx, "list"), cloud.DeletePlaylist(ctx, "list"), refresh.RefreshSession(ctx),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	liked, _ := source.AsLikedTracksReader(s)
	if ids, err := liked.LikedTrackIDs(ctx); err != nil || !ids["song_key"] || s.Session()["refreshed"] != "yes" {
		t.Fatal(ids, err)
	}
}

func TestDuplicateOwnershipAndReloadSession(t *testing.T) {
	dir := t.TempDir()
	reg := source.NewRegistry()
	m := NewManager(ManagerOptions{Dir: dir, Sources: reg})
	code := []byte(`exports.manifest={id:"demo",name:"First"}`)
	if _, err := m.InstallFromBytes(t.Context(), "../bad.js", code, ""); err == nil {
		t.Fatal("accepted traversal")
	}
	status, err := m.InstallFromBytes(t.Context(), "z.js", code, "")
	if err != nil {
		t.Fatal(err)
	}
	old := reg.Get("demo")
	old.SetSession(map[string]string{"id": "first"})
	if err = os.WriteFile(filepath.Join(dir, "a.js"), []byte(`exports.manifest={id:"demo",name:"Second"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err = m.LoadAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	list := m.List()
	if len(list) != 2 || list[0].Error == "" || reg.Get("demo").Name() != "First" || reg.Get("demo").Session()["id"] != "first" {
		t.Fatal(list)
	}
	old.Logout()
	if reg.Get("demo").LoggedIn() {
		t.Fatal("missed logout across hot swap")
	}
	if err = os.Remove(status.Path); err != nil {
		t.Fatal(err)
	}
	if _, err = m.InstallFromBytes(t.Context(), "z.js", []byte(`exports.manifest={id:"other"}`), ""); err == nil {
		t.Fatal("reused active path")
	}
}
