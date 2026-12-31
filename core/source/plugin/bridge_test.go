package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
)

func TestMetadataBudgetAndKindCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := testPool(t, `let count=0; const yes=()=>true;
  return {manifest:{id:"meta"}, trackKind(){count++;return "episode"}, count(){return count},
    supportsPlaylistWrite:yes,supportsFeedback:yes,supportsRelated:yes,validateBrowseRef:yes,
    canImportBrowseRef:yes,parseTarget:yes,parseBrowseTarget:yes,coverHeaders:yes,
    browseRoots:yes,playlistTrackOrder:yes,openTrackLink:yes}`, ManagerOptions{})
		s := &PluginSource{pool: p}
		ref := source.Ref{Source: s.ID(), ExternalID: "a"}
		if s.TrackKind(ref) != source.TrackKindEpisode {
			t.Fatal("initial classification failed")
		}
		for range cap(p.slots) {
			p.slots <- struct{}{}
		}
		start := time.Now()
		if s.TrackKind(ref) != source.TrackKindEpisode || time.Since(start) != 0 {
			t.Fatal("cache hit waited for VM")
		}
		ref.Page = 2
		if s.TrackKind(ref) != source.TrackKindDefault || s.SupportsFeedback(ref) || s.SupportsRelated(ref) || s.SupportsPlaylistWrite(ref) {
			t.Fatal("unexpected metadata result")
		}
		if s.ValidateBrowseRef(source.BrowseRef{}) == nil || s.CanImportBrowseRef(source.BrowseRef{}) {
			t.Fatal("unexpected validation")
		}
		s.ParseTarget("x", 1)
		s.ParseBrowseTarget("x")
		s.OpenTrackLink(ref, 0)
		s.CoverHeaders()
		s.BrowseRoots()
		s.PlaylistTrackOrder("p")
		if elapsed := time.Since(start); elapsed != 12*metadataTimeout {
			t.Fatalf("metadata wait %s", elapsed)
		}
		for range cap(p.slots) {
			<-p.slots
		}
		if s.TrackKind(ref) != source.TrackKindEpisode || s.TrackKind(ref) != source.TrackKindEpisode {
			t.Fatal("timeout cached")
		}
		if calls, err := invoke[int](t.Context(), p, "count"); err != nil || calls != 2 {
			t.Fatal(calls, err)
		}
		for i := range 300 {
			ref.ExternalID = fmt.Sprint(i)
			s.TrackKind(ref)
		}
		if len(s.kinds) > 256 {
			t.Fatal("unbounded cache")
		}
	})
}

func TestMetadataExecutionBudget(t *testing.T) {
	p := testPool(t, `exports.manifest={id:"spin"};exports.trackKind=()=>{for(;;){}}`, ManagerOptions{})
	start := time.Now()
	if _, err := p.metadata("trackKind"); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatal(err, time.Since(start))
	}
}

func TestResolveUnitsAndCID(t *testing.T) {
	s := &PluginSource{pool: testPool(t, `return {manifest:{id:"resolver",network:{allowed_hosts:["127.0.0.1"]}},
 resolve(r){return {track:{...r,title:typeof r.cid,duration:42},stream:{
  url:"http://127.0.0.1/live",headers:{cid:"0123",X_Demo:"ok"},codec:"aac",quality:"high",
  expires_at:"2030-02-03T04:05:06Z",duration_ms:r.page===1?1750:0,duration:2.5}}},
 search(){return {candidates:[{track:{cid:"9223372036854775807",extra:{cid:"0004"}}}]}},
 parseTarget(){return {external_id:"x",cid:"-9223372036854775808"}}
 }`, ManagerOptions{})}
	for _, tc := range []struct {
		cid  int64
		page int
		typ  string
		dur  time.Duration
	}{
		{9007199254740991, 1, "number", 1750 * time.Millisecond},
		{9007199254740993, 2, "string", 2500 * time.Millisecond},
		{-9007199254740993, 1, "string", 1750 * time.Millisecond},
	} {
		ref := source.Ref{ExternalID: "a", CID: tc.cid, Page: tc.page}
		r, err := s.Resolve(t.Context(), ref, 0)
		if err != nil || r.Track.CID != tc.cid || r.Track.Title != tc.typ || r.Track.Duration != 42 ||
			r.Stream.Duration != tc.dur || r.Stream.ExpiresAt.Format(time.RFC3339) != "2030-02-03T04:05:06Z" ||
			r.Stream.Headers["cid"] != "0123" || r.Stream.Headers["X_Demo"] != "ok" || r.Stream.Codec != "aac" || r.Stream.Quality != "high" ||
			r.Stream.URL != "http://127.0.0.1/live" {
			t.Fatalf("%+v %v", r, err)
		}
	}
	page, err := s.Search(t.Context(), "q", 1)
	if err != nil || len(page.Candidates) != 1 || page.Candidates[0].CID != 1<<63-1 || page.Candidates[0].Extra["cid"] != "0004" {
		t.Fatal(page, err)
	}
	if r, ok, err := s.ParseTarget("q", 0); err != nil || !ok || r.CID != -1<<63 {
		t.Fatal(r, ok, err)
	}
	var ref source.Ref
	if err := decodeRecord([]byte(`{"cid":9007199254740993}`), &ref); err != nil || ref.CID != 9007199254740993 {
		t.Fatal(ref, err)
	}
}

func TestAbsentParserRefsAndPlaylistArrays(t *testing.T) {
	s := &PluginSource{pool: testPool(t, `const parse=x=>x==="undefined"?undefined:JSON.parse(x);
 return {manifest:{id:"s"},parseTarget:parse,parseBrowseTarget:parse,playlistTracks:parse,playlistTracksPage:parse}`, ManagerOptions{})}
	for _, input := range []string{"null", "undefined", "{}", "false", `{"ref":null}`, `{"matched":false}`, `{"ref":{"external_id":" ","kind":" "}}`} {
		if _, ok, err := s.ParseTarget(input, 0); ok || err != nil {
			t.Error(input, ok, err)
		}
		if _, ok, err := s.ParseBrowseTarget(input); ok || err != nil {
			t.Error(input, ok, err)
		}
	}
	for _, input := range []string{`{"matched":true,"ref":null}`, `{"matched":true,"ref":{}}`, `{"matched":true}`} {
		if _, ok, err := s.ParseTarget(input, 0); ok && err == nil {
			t.Error(input)
		}
		if _, ok, err := s.ParseBrowseTarget(input); ok && err == nil {
			t.Error(input)
		}
	}
	for _, input := range []string{"null", "undefined", "{}", `{"tracks":null}`, `{"tracks":{}}`} {
		if _, err := s.PlaylistTracks(t.Context(), input); err == nil {
			t.Errorf("accepted playlist %s", input)
		}
		if _, err := s.PlaylistTracksPage(t.Context(), input, 1); err == nil {
			t.Errorf("accepted page %s", input)
		}
	}
	if items, err := s.PlaylistTracks(t.Context(), "[]"); err != nil || items == nil {
		t.Fatal(items, err)
	}
	if page, err := s.PlaylistTracksPage(t.Context(), `{"tracks":[]}`, 1); err != nil || page.Tracks == nil {
		t.Fatal(page, err)
	}
}

func TestIndependentBrowseExports(t *testing.T) {
	validator := &PluginSource{pool: testPool(t, `exports.manifest={id:"validate"};exports.validateBrowseRef=r=>r.id!=="bad"`, ManagerOptions{})}
	importer := &PluginSource{pool: testPool(t, `exports.manifest={id:"import"};exports.browse=()=>({});exports.canImportBrowseRef=r=>r.kind==="special"`, ManagerOptions{})}
	reg := source.NewRegistry(validator, importer)
	if _, ok := source.AsBrowseValidator(importer); ok {
		t.Fatal("unexpected validator")
	}
	if _, ok := source.AsBrowseImporter(validator); ok {
		t.Fatal("unexpected importer")
	}
	for ref, want := range map[source.BrowseRef]bool{
		{Source: "validate", Kind: source.BrowsePlaylist, ID: "one"}: true,
		{Source: "validate", Kind: source.BrowsePlaylist}:            false,
		{Source: "validate", Kind: source.BrowseArtist, ID: "bad"}:   false,
		{Source: "validate", Kind: "special"}:                        false,
		{Source: "import", Kind: "special"}:                          true,
		{Source: "import", Kind: source.BrowseArtist, ID: "1"}:       false,
	} {
		if reg.CanImportBrowseRef(ref) != want || (ref.Source == "validate" && validator.CanImportBrowseRef(ref) != want) {
			t.Error(ref, want)
		}
	}
}

func TestAccountGenerationAndEmptyCookies(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		close(entered)
		select {
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return &http.Response{Request: r, StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	p := testPool(t, `return {manifest:{id:"acct",network:{allowed_hosts:["example.org"]}},
 account(){if(host.session.get().sid==="old"){host.http.request({url:"https://example.org"});return {name:"Old",logged_in:true}}return {logged_in:false}},
 drop(){host.session.delete("sid")}}`, ManagerOptions{AllowLoopbackForTest: true, HTTPClient: &http.Client{Transport: transport}})
	s := &PluginSource{pool: p}
	s.SetSession(map[string]string{"sid": ""})
	if s.LoggedIn() {
		t.Fatal("empty cookie treated as a login")
	}
	s.SetSession(map[string]string{"sid": "old"})
	done := make(chan error, 1)
	go func() { _, err := s.Account(t.Context()); done <- err }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(2 * time.Second):
		t.Fatal("account did not start")
	}
	s.Logout()
	s.SetSession(map[string]string{"sid": "new"})
	close(release)
	if err := <-done; !errors.Is(err, context.Canceled) || s.User().Name != "" || !s.LoggedIn() {
		t.Fatal(err, s.User())
	}
	if _, err := s.Account(t.Context()); !errors.Is(err, source.ErrSessionExpired) {
		t.Fatal(err)
	}
	before := p.state.account.gen
	if err := p.action(t.Context(), "drop"); err != nil || s.LoggedIn() || p.state.account.gen == before {
		t.Fatal(err, s.User())
	}
}

func TestNullishExceptionFields(t *testing.T) {
	p := testPool(t, `exports.manifest={id:"err"};exports.fail=x=>{throw {message:x?undefined:null,code:x?null:undefined,toString(){return "original message"}}}`, ManagerOptions{})
	for _, x := range []bool{true, false} {
		if err := p.action(t.Context(), "fail", x); err == nil || !strings.Contains(err.Error(), "original message") {
			t.Fatal(err)
		}
	}
}

func TestNearestUnusedYRCTranslation(t *testing.T) {
	lines := []lyrics.Line{{StartMS: 900}, {StartMS: 1000}, {StartMS: 1100}, {StartMS: 2000}, {StartMS: 2100}, {StartMS: 3000}}
	translated := []lyrics.Line{{StartMS: 750, Text: "left"}, {StartMS: 900, Text: "exact"}, {StartMS: 1100, Text: "exact2"}, {StartMS: 1260, Text: "right"}, {StartMS: 2100, Text: "exact3"}, {StartMS: 2300, Text: "edge"}, {StartMS: 3301, Text: "outside"}}
	mergeTranslations(lines, translated, true)
	for i, want := range []string{"exact", "left", "exact2", "edge", "exact3", ""} {
		if lines[i].Translation != want {
			t.Errorf("%d: %+v", i, lines[i])
		}
	}
}

func TestResolveStreamPolicy(t *testing.T) {
	const script = `exports.manifest={id:"stream", network:{allowed_hosts:%s}};
	exports.resolve=ref=>({stream:{url:ref.external_id}})`
	for _, tc := range []struct {
		hosts           string
		loopback        bool
		allowed, denied []string
	}{
		{`[]`, false,
			[]string{"https://cdn.example/song", "http://8.8.8.8/song"},
			[]string{"http://127.0.0.1:8080/a.mp3", "http://127.0.0.2/", "http://192.168.1.10/a.mp3", "http://[::1]/", "http://LOCALHOST./", "http://nas.local/", "http://[fc00::1]/", "http://100.64.0.1/", "http://0.0.0.0/", "http://[64:ff9b::a00:1]/", "http://[::ffff:127.0.0.1]/"}},
		{`["192.168.1.10","127.0.0.1","::1","nas.local","*.home.local","169.254.169.254","100.100.100.200","fe80::1"]`, false,
			[]string{"http://192.168.1.10:4533/stream.flac", "http://127.0.0.1:8080/a.mp3", "http://[::1]:8000/", "https://NAS.local/stream", "https://cdn.example/song"},
			[]string{"http://192.168.1.11/", "http://localhost/", "http://box.home.local/"}},
		{`[]`, true, []string{"http://127.0.0.1/", "http://[::1]/"}, []string{"http://10.0.0.1/"}},
	} {
		s := &PluginSource{pool: testPool(t, fmt.Sprintf(script, tc.hosts), ManagerOptions{AllowLoopbackForTest: tc.loopback})}
		for _, raw := range tc.allowed {
			res, err := s.Resolve(t.Context(), source.Ref{ExternalID: raw}, 0)
			if err != nil || res.Stream.URL != raw || res.Stream.Policy == nil {
				t.Errorf("allowed %s with %s: %v", raw, tc.hosts, err)
			}
		}
		for _, raw := range append(tc.denied, "http://169.254.169.254/latest/meta-data/", "https://100.100.100.200/meta", "http://[fe80::1]/", "http://[::ffff:169.254.169.254]/", "https://user@host/", "http:///song", "file:///song") {
			if _, err := s.Resolve(t.Context(), source.Ref{ExternalID: raw}, 0); err == nil {
				t.Errorf("accepted %s with %s", raw, tc.hosts)
			}
		}
	}
}
