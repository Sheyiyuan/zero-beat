package lyrics

import (
	"reflect"
	"testing"
)

func TestParseYRCBasicAndCredits(t *testing.T) {
	raw := "\uFEFF" +
		`{"t":0,"c":[{"tx":"作词: "},{"tx":"唐恬","li":"http://p1.music.126.net/x","or":"OR"}]}` + "\r\n" +
		`{"t":1000,"c":[{"tx":"作曲: "},{"tx":"钱雷"}]}` + "\r\n" +
		`[12340,3450](12340,210,0)你(12550,320,0)好(12870,500,1)世(13370,400,-1)界` + "\r\n" +
		`[20000,2500](20000,600,0)再(20600,700,0)见` + "\n"

	lines := ParseYRC(raw)
	if len(lines) != 4 {
		t.Fatalf("期望 4 行，实际 %d: %+v", len(lines), lines)
	}

	if lines[0].StartMS != 0 || lines[0].EndMS != 0 || lines[0].Text != "作词: 唐恬" || len(lines[0].Words) != 0 {
		t.Fatalf("第 0 行制作信息解析错误: %+v", lines[0])
	}
	if lines[1].StartMS != 1000 || lines[1].Text != "作曲: 钱雷" {
		t.Fatalf("第 1 行制作信息解析错误: %+v", lines[1])
	}

	wantLine2 := Line{
		StartMS: 12340,
		EndMS:   15790,
		Text:    "你好世界",
		Words: []Word{
			{StartMS: 12340, DurationMS: 210, Text: "你"},
			{StartMS: 12550, DurationMS: 320, Text: "好"},
			{StartMS: 12870, DurationMS: 500, Text: "世"},
			{StartMS: 13370, DurationMS: 400, Text: "界"},
		},
	}
	if !reflect.DeepEqual(lines[2], wantLine2) {
		t.Fatalf("第 2 行 YRC 解析错误:\n got=%+v\nwant=%+v", lines[2], wantLine2)
	}
	if lines[3].StartMS != 20000 || lines[3].EndMS != 22500 || lines[3].Text != "再见" || len(lines[3].Words) != 2 {
		t.Fatalf("第 3 行 YRC 解析错误: %+v", lines[3])
	}
}

func TestParseYRCEnglishSpacingAndParentheses(t *testing.T) {
	raw := `[15000,3200](15000,400,0)Hello (15400,500,0)world!(15900,0,0)` + "\n" +
		`[19000,2400](19000,500,0)Oh (19500,600,0)(yeah)(20100,100,0) (20200,800,0)baby`

	lines := ParseYRC(raw)
	if len(lines) != 2 {
		t.Fatalf("期望 2 行，实际 %d: %+v", len(lines), lines)
	}

	want0 := Line{
		StartMS: 15000,
		EndMS:   18200,
		Text:    "Hello world!",
		Words: []Word{
			{StartMS: 15000, DurationMS: 400, Text: "Hello "},
			{StartMS: 15400, DurationMS: 500, Text: "world!"},
		},
	}
	if !reflect.DeepEqual(lines[0], want0) {
		t.Fatalf("英文空格行解析错误:\n got=%+v\nwant=%+v", lines[0], want0)
	}

	want1 := Line{
		StartMS: 19000,
		EndMS:   21400,
		Text:    "Oh (yeah) baby",
		Words: []Word{
			{StartMS: 19000, DurationMS: 500, Text: "Oh "},
			{StartMS: 19500, DurationMS: 600, Text: "(yeah)"},
			{StartMS: 20100, DurationMS: 100, Text: " "},
			{StartMS: 20200, DurationMS: 800, Text: "baby"},
		},
	}
	if !reflect.DeepEqual(lines[1], want1) {
		t.Fatalf("含括号与独立空格 token 解析错误:\n got=%+v\nwant=%+v", lines[1], want1)
	}
}

func TestParseYRCSortsStablyAndSkipsMalformed(t *testing.T) {
	raw := `
not a lyric line
{invalid json
{"t":0,"c":[]}
{"t":0,"c":[{"tx":"   "}]}
[abc,100](0,100,0)bad
[1000,500]
[2000,500](2000,500,0)   
[00:05.00]plain LRC line should be ignored
[5000,1000](5000,500,0)后句
[3000,1000](3000,500,0)同时间A
[3000,800](3000,400,0)同时间B
{"t":1000,"c":[{"tx":"制作人: 测试"}]}
`
	lines := ParseYRC(raw)
	if len(lines) != 4 {
		t.Fatalf("期望 4 行有效歌词，实际 %d: %+v", len(lines), lines)
	}
	gotTexts := []string{lines[0].Text, lines[1].Text, lines[2].Text, lines[3].Text}
	wantTexts := []string{"制作人: 测试", "同时间A", "同时间B", "后句"}
	if !reflect.DeepEqual(gotTexts, wantTexts) {
		t.Fatalf("稳定排序或过滤错误:\n got=%v\nwant=%v", gotTexts, wantTexts)
	}
}

func TestParseLRCBackwardsCompatibility(t *testing.T) {
	lines := ParseLRC("[00:01.20]第一行\n[00:03.50]第二行")
	if len(lines) != 2 {
		t.Fatalf("期望 2 行，实际 %d", len(lines))
	}
	for i, l := range lines {
		if l.EndMS != 0 || len(l.Words) != 0 {
			t.Fatalf("LRC 第 %d 行不应填充 EndMS 或 Words: %+v", i, l)
		}
	}
}
