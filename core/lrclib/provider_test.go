package lrclib

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
)

func TestProviderSearchAndFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/search":
			if r.URL.Query().Get("q") != "test query" {
				t.Errorf("查询参数不符: %s", r.URL)
			}
			fmt.Fprint(w, `[
				{"id":4294967297,"trackName":"T","artistName":"A","duration":123.9,"syncedLyrics":"[00:01]test"},
				{"id":8,"trackName":"plain","syncedLyrics":"  ","plainLyrics":"plain"}
			]`)
		case "/api/get/4294967297":
			fmt.Fprint(w, `{"syncedLyrics":"[00:01.25]timed","plainLyrics":"ignored"}`)
		case "/api/get/8":
			fmt.Fprint(w, `{"plainLyrics":"first\r\n\nsecond "}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := NewProvider(NewWithBaseURL(srv.URL))
	want := lyrics.ProviderInfo{ID: "lrclib", Name: "LRCLIB", Mark: "lrclib", Kind: "lrclib", SupportsSearch: true}
	if p.Info() != want {
		t.Fatalf("来源信息不符: %+v", p.Info())
	}
	cands, err := p.Search(t.Context(), "test query")
	if err != nil || len(cands) != 2 || cands[0] != (lyrics.Candidate{
		ProviderID: "lrclib", Kind: "lrclib", Mark: "lrclib", LRCLIBID: 4294967297,
		Title: "T", Artist: "A", Duration: 123, Known: true, HasSynced: true,
	}) || !cands[1].Known || cands[1].HasSynced {
		t.Fatalf("候选字段不符: %+v err=%v", cands, err)
	}
	got, err := p.Fetch(t.Context(), cands[0])
	if err != nil || got.SourceLabel != "LRCLIB" || got.WordSynced || len(got.Lines) != 1 ||
		got.Lines[0].StartMS != 1250 || got.Lines[0].Text != "timed" {
		t.Fatalf("带时间轴的歌词不符: %+v err=%v", got, err)
	}
	got, err = p.Fetch(t.Context(), cands[1])
	if err != nil || len(got.Lines) != 2 || got.Lines[0].Text != "first" || got.Lines[1].Text != "second" {
		t.Fatalf("纯文本歌词不符: %+v err=%v", got, err)
	}
	if _, err := p.Fetch(t.Context(), lyrics.Candidate{LRCLIBID: 9}); err == nil || err.Error() != "LRCLIB 记录不存在" {
		t.Fatalf("记录被删除时错误不符: %v", err)
	}
}
