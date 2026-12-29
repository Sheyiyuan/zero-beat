package store

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestPlaybackProgressCRUDAndPrune(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, ok, err := st.GetPlaybackProgress("netease:program:1:1"); err != nil || ok {
		t.Fatalf("初始应无记录: ok=%v err=%v", ok, err)
	}

	if err := st.SavePlaybackProgress("netease:program:1:1", 45_000, 300_000); err != nil {
		t.Fatalf("SavePlaybackProgress 失败: %v", err)
	}
	got, ok, err := st.GetPlaybackProgress("netease:program:1:1")
	if err != nil || !ok {
		t.Fatalf("GetPlaybackProgress 失败: ok=%v err=%v", ok, err)
	}
	if got.PositionMS != 45_000 || got.DurationMS != 300_000 || got.UpdatedAt == 0 {
		t.Fatalf("读取结果不符: %+v", got)
	}

	// Upsert 更新同一首曲目。
	if err := st.SavePlaybackProgress("netease:program:1:1", 90_000, 300_000); err != nil {
		t.Fatalf("Upsert 失败: %v", err)
	}
	got, ok, err = st.GetPlaybackProgress("netease:program:1:1")
	if err != nil || !ok || got.PositionMS != 90_000 {
		t.Fatalf("Upsert 后结果不符: %+v ok=%v err=%v", got, ok, err)
	}

	// Clear 删除记录。
	if err := st.ClearPlaybackProgress("netease:program:1:1"); err != nil {
		t.Fatalf("Clear 失败: %v", err)
	}
	if _, ok, err := st.GetPlaybackProgress("netease:program:1:1"); err != nil || ok {
		t.Fatalf("Clear 后应不存在: ok=%v err=%v", ok, err)
	}

	// 写入超过 500 条时应自动裁剪保留最新的 500 条。
	for i := 1; i <= 515; i++ {
		id := fmt.Sprintf("netease:program:%d:1", i)
		if err := st.savePlaybackProgressAt(id, int64(i*1000), 600_000, int64(1_000_000+i)); err != nil {
			t.Fatalf("写入第 %d 条失败: %v", i, err)
		}
	}
	list, err := st.ListPlaybackProgress(600)
	if err != nil {
		t.Fatalf("ListPlaybackProgress 失败: %v", err)
	}
	if len(list) != maxPlaybackProgressEntries {
		t.Fatalf("裁剪后条数 = %d，期望 %d", len(list), maxPlaybackProgressEntries)
	}
	if list[0].SongID != "netease:program:515:1" {
		t.Fatalf("最新条目标识不符: %s", list[0].SongID)
	}
	if _, ok, err := st.GetPlaybackProgress("netease:program:1:1"); err != nil || ok {
		t.Fatalf("最旧条目应已被裁剪: ok=%v err=%v", ok, err)
	}
	if _, ok, err := st.GetPlaybackProgress("netease:program:16:1"); err != nil || !ok {
		t.Fatalf("第 16 条应被保留: ok=%v err=%v", ok, err)
	}
}
