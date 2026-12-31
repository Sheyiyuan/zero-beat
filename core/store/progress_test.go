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

func TestPlaybackProgressTombstonesSyncHelpersAndIndependentPrune(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// 1. 清除不存在的短曲目不应生成墓碑，且 cleared=false。
	cleared, err := st.ClearPlaybackProgressTracked("netease:short:1")
	if err != nil || cleared {
		t.Fatalf("清除未记录曲目应返回 cleared=false: cleared=%v err=%v", cleared, err)
	}
	syncList, err := st.ListSyncPlaybackProgress()
	if err != nil || len(syncList) != 0 {
		t.Fatalf("不应为短曲目生成墓碑: len=%d err=%v", len(syncList), err)
	}

	// 2. 写入非本地曲目与本地曲目进度。
	if err := st.savePlaybackProgressAt("netease:program:10:1", 120_000, 600_000, 5_000_000); err != nil {
		t.Fatal(err)
	}
	if err := st.savePlaybackProgressAt("local:podcast:1", 80_000, 900_000, 5_000_001); err != nil {
		t.Fatal(err)
	}

	// ListSyncPlaybackProgress 排除 local:。
	syncList, err = st.ListSyncPlaybackProgress()
	if err != nil || len(syncList) != 1 || syncList[0].SongID != "netease:program:10:1" {
		t.Fatalf("ListSyncPlaybackProgress 应仅含非本地曲目: %+v err=%v", syncList, err)
	}

	// 清除非本地活跃进度 -> 转为墓碑（updated_at 单调递增），且再次清除返回 cleared=false。
	cleared, err = st.clearPlaybackProgressAt("netease:program:10:1", 5_000_000)
	if err != nil || !cleared {
		t.Fatalf("首次清除非本地活跃进度应返回 cleared=true: cleared=%v err=%v", cleared, err)
	}
	clearedAgain, err := st.clearPlaybackProgressAt("netease:program:10:1", 5_000_100)
	if err != nil || clearedAgain {
		t.Fatalf("重复清除墓碑应返回 cleared=false: cleared=%v err=%v", clearedAgain, err)
	}

	// GetPlaybackProgress 与 ListPlaybackProgress 隐藏墓碑。
	if _, ok, err := st.GetPlaybackProgress("netease:program:10:1"); err != nil || ok {
		t.Fatalf("墓碑不应被 GetPlaybackProgress 返回: ok=%v err=%v", ok, err)
	}
	activeList, err := st.ListPlaybackProgress(100)
	if err != nil || len(activeList) != 1 || activeList[0].SongID != "local:podcast:1" {
		t.Fatalf("ListPlaybackProgress 应仅返回活跃记录: %+v err=%v", activeList, err)
	}

	// ListSyncPlaybackProgress 与 GetPlaybackProgressSyncBatch 返回墓碑，且 updated_at 严格大于旧值。
	syncList, err = st.ListSyncPlaybackProgress()
	if err != nil || len(syncList) != 1 || syncList[0].PositionMS != 0 || syncList[0].UpdatedAt != 5_000_001 {
		t.Fatalf("墓碑同步字段不符: %+v err=%v", syncList, err)
	}
	batch, err := st.GetPlaybackProgressSyncBatch([]string{"", "netease:program:10:1", "netease:program:10:1", "missing"})
	if err != nil || len(batch) != 1 || batch["netease:program:10:1"].PositionMS != 0 || batch["netease:program:10:1"].UpdatedAt != 5_000_001 {
		t.Fatalf("GetPlaybackProgressSyncBatch 结果不符: %+v err=%v", batch, err)
	}

	// 本地曲目清除为物理删除。
	clearedLocal, err := st.ClearPlaybackProgressTracked("local:podcast:1")
	if err != nil || !clearedLocal {
		t.Fatalf("清除本地曲目应返回 cleared=true: cleared=%v err=%v", clearedLocal, err)
	}
	localBatch, err := st.GetPlaybackProgressSyncBatch([]string{"local:podcast:1"})
	if err != nil || len(localBatch) != 0 {
		t.Fatalf("本地曲目清除后应被物理删除: %+v err=%v", localBatch, err)
	}

	// 3. BatchUpsertPlaybackProgress 保留字段、跳过空/local:、夹断负数，并独立裁剪活跃与墓碑各 500 条。
	var entries []PlaybackProgress
	entries = append(entries,
		PlaybackProgress{SongID: "", PositionMS: 1000, DurationMS: 2000, UpdatedAt: 9_000_000},
		PlaybackProgress{SongID: "local:skip:1", PositionMS: 1000, DurationMS: 2000, UpdatedAt: 9_000_000},
		PlaybackProgress{SongID: "netease:neg:1", PositionMS: -50, DurationMS: -10, UpdatedAt: -5},
	)
	for i := 1; i <= 505; i++ {
		entries = append(entries, PlaybackProgress{
			SongID:     fmt.Sprintf("netease:active:%04d:1", i),
			PositionMS: int64(i * 1000),
			DurationMS: 600_000,
			UpdatedAt:  int64(1_000_000 + i), // 活跃时间较早
		})
	}
	for i := 1; i <= 510; i++ {
		entries = append(entries, PlaybackProgress{
			SongID:     fmt.Sprintf("netease:tomb:%04d:1", i),
			PositionMS: 0,
			DurationMS: 600_000,
			UpdatedAt:  int64(8_000_000 + i), // 墓碑时间远晚于活跃记录，绝不能挤掉活跃记录
		})
	}
	if err := st.BatchUpsertPlaybackProgress(entries); err != nil {
		t.Fatalf("BatchUpsertPlaybackProgress 失败: %v", err)
	}
	if _, ok, _ := st.GetPlaybackProgress("local:skip:1"); ok {
		t.Fatal("BatchUpsertPlaybackProgress 不应写入 local: 曲目")
	}

	activeAfter, err := st.ListPlaybackProgress(600)
	if err != nil {
		t.Fatal(err)
	}
	if len(activeAfter) != maxPlaybackProgressEntries {
		t.Fatalf("活跃记录应独立保留 %d 条，实际 %d", maxPlaybackProgressEntries, len(activeAfter))
	}
	if activeAfter[0].SongID != "netease:active:0505:1" {
		t.Fatalf("最新活跃记录不符: %s", activeAfter[0].SongID)
	}
	if _, ok, _ := st.GetPlaybackProgress("netease:active:0001:1"); ok {
		t.Fatal("最旧活跃记录应被裁剪")
	}
	if _, ok, _ := st.GetPlaybackProgress("netease:active:0006:1"); !ok {
		t.Fatal("第 6 条活跃记录应被保留")
	}

	allSync, err := st.ListSyncPlaybackProgress()
	if err != nil {
		t.Fatal(err)
	}
	activeCount, tombCount := 0, 0
	for _, p := range allSync {
		if p.PositionMS > 0 {
			activeCount++
		} else {
			tombCount++
		}
	}
	if activeCount != maxPlaybackProgressEntries || tombCount != maxPlaybackProgressEntries {
		t.Fatalf("独立裁剪计数不符: active=%d tomb=%d, want %d/%d", activeCount, tombCount, maxPlaybackProgressEntries, maxPlaybackProgressEntries)
	}
}
