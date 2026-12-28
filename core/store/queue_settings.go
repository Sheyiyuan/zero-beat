package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// QueueState 是播放队列的持久化状态。
type QueueState struct {
	IDs      []string
	Index    int
	Position int64 // 毫秒
}

// SaveQueue 保存队列。
func (s *Store) SaveQueue(q QueueState) error {
	data, err := json.Marshal(q.IDs)
	if err != nil {
		return fmt.Errorf("store: 序列化队列: %w", err)
	}
	_, err = s.db.Exec(`
INSERT INTO queue (id, data, position, queue_index, updated) VALUES (1, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET data = excluded.data, position = excluded.position,
	queue_index = excluded.queue_index, updated = excluded.updated`,
		string(data), q.Position, q.Index, time.Now().Unix())
	if err != nil {
		return fmt.Errorf("store: 保存队列: %w", err)
	}
	return nil
}

// LoadQueue 读取队列；没有记录时返回空队列。
func (s *Store) LoadQueue() (QueueState, error) {
	var (
		raw   string
		state QueueState
	)
	err := s.db.QueryRow(`SELECT data, position, queue_index FROM queue WHERE id = 1`).Scan(&raw, &state.Position, &state.Index)
	if errors.Is(err, sql.ErrNoRows) {
		return QueueState{}, nil
	}
	if err != nil {
		return QueueState{}, fmt.Errorf("store: 读取队列: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &state.IDs); err != nil {
		return QueueState{}, fmt.Errorf("store: 解析队列: %w", err)
	}
	return state, nil
}

// Setting 读取设置项，缺失时返回 fallback。
func (s *Store) Setting(key, fallback string) string {
	var v string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v); err != nil {
		return fallback
	}
	return v
}

// SettingInt 读取整数设置项；缺失或格式错误时返回 fallback。
func (s *Store) SettingInt(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(s.Setting(key, ""))
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback, fmt.Errorf("store: 设置 %s 不是整数: %w", key, err)
	}
	return n, nil
}

// SetSetting 写入设置项。
func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	if err != nil {
		return fmt.Errorf("store: 写入设置: %w", err)
	}
	return nil
}

// Clip 是一首歌的播放区间，单位毫秒；EndMS 为 0 表示播放到结尾。
type Clip struct {
	StartMS int64 `json:"start_ms"`
	EndMS   int64 `json:"end_ms"`
}

// Active 判断区间是否真的限制了播放范围。
func (c Clip) Active() bool { return c.StartMS > 0 || c.EndMS > 0 }

// Clip 读取一首歌的播放区间；没有设置时返回零值。
func (s *Store) Clip(songID string) (Clip, error) {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return Clip{}, nil
	}
	raw := s.Setting("clip:"+songID, "")
	if raw == "" {
		return Clip{}, nil
	}
	var c Clip
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return Clip{}, fmt.Errorf("store: 解析播放区间: %w", err)
	}
	return c.normalized(), nil
}

// SetClip 写入播放区间；start/end 都为 0 时等价于清除。
func (s *Store) SetClip(songID string, c Clip) error {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return fmt.Errorf("store: 歌曲 ID 不能为空")
	}
	c = c.normalized()
	if c.StartMS < 0 {
		return fmt.Errorf("store: 片段起点不能为负")
	}
	if c.EndMS > 0 && c.EndMS <= c.StartMS {
		return fmt.Errorf("store: 片段终点必须大于起点")
	}
	if !c.Active() {
		return s.ClearClip(songID)
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return fmt.Errorf("store: 编码播放区间: %w", err)
	}
	return s.SetSetting("clip:"+songID, string(raw))
}

// ClearClip 删除一首歌的播放区间。
func (s *Store) ClearClip(songID string) error {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return nil
	}
	_, err := s.db.Exec(`DELETE FROM settings WHERE key = ?`, "clip:"+songID)
	if err != nil {
		return fmt.Errorf("store: 清除播放区间: %w", err)
	}
	return nil
}

// SongCompDB 读取一首歌的额外音量补偿（dB，相对全局）；没有设置时返回 0。
func (s *Store) SongCompDB(songID string) (float64, error) {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return 0, nil
	}
	raw := strings.TrimSpace(s.Setting("song_comp:"+songID, ""))
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, fmt.Errorf("store: 解析单曲音量补偿: %w", err)
	}
	return v, nil
}

// SetSongCompDB 写入一首歌的额外音量补偿；0 dB 等价于清除，范围 ±12 dB。
func (s *Store) SetSongCompDB(songID string, db float64) error {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return fmt.Errorf("store: 歌曲 ID 不能为空")
	}
	if db < -12 {
		db = -12
	}
	if db > 12 {
		db = 12
	}
	if db == 0 {
		_, err := s.db.Exec(`DELETE FROM settings WHERE key = ?`, "song_comp:"+songID)
		if err != nil {
			return fmt.Errorf("store: 清除单曲音量补偿: %w", err)
		}
		return nil
	}
	return s.SetSetting("song_comp:"+songID, strconv.FormatFloat(db, 'f', 1, 64))
}

func (c Clip) normalized() Clip {
	if c.StartMS < 0 {
		c.StartMS = 0
	}
	if c.EndMS < 0 {
		c.EndMS = 0
	}
	return c
}

// SaveAccount 保存音源登录态（JSON）。拿到新登录态意味着该音源重新可用，
// 顺带解冻它的远端歌单镜像，让下次刷新恢复同步。
func (s *Store) SaveAccount(source string, payload []byte) error {
	_, err := s.db.Exec(`INSERT INTO accounts (source, payload, updated_at) VALUES (?, ?, ?)
ON CONFLICT(source) DO UPDATE SET payload = excluded.payload, updated_at = excluded.updated_at`,
		source, string(payload), time.Now().Unix())
	if err != nil {
		return fmt.Errorf("store: 保存登录态: %w", err)
	}
	s.unfreezeSource(source)
	return nil
}

// LoadAccount 读取音源登录态。
func (s *Store) LoadAccount(source string) ([]byte, error) {
	var payload string
	err := s.db.QueryRow(`SELECT payload FROM accounts WHERE source = ?`, source).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: 读取登录态: %w", err)
	}
	return []byte(payload), nil
}

// DeleteAccount 清除音源登录态。
func (s *Store) DeleteAccount(source string) error {
	if _, err := s.db.Exec(`DELETE FROM accounts WHERE source = ?`, source); err != nil {
		return fmt.Errorf("store: 清除登录态: %w", err)
	}
	return nil
}

// AccountInfo 是音源登录态的元信息，不含 payload。
type AccountInfo struct {
	Source    string
	UpdatedAt int64
}

// ListAccounts 列出本地保存了登录态的音源。
func (s *Store) ListAccounts() ([]AccountInfo, error) {
	rows, err := s.db.Query(`SELECT source, updated_at FROM accounts ORDER BY source`)
	if err != nil {
		return nil, fmt.Errorf("store: 列出登录态: %w", err)
	}
	defer rows.Close()
	var out []AccountInfo
	for rows.Next() {
		var a AccountInfo
		if err := rows.Scan(&a.Source, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AccountUpdatedAt 返回音源登录态的最后修改时间；没有记录时返回 ErrNotFound。
func (s *Store) AccountUpdatedAt(source string) (int64, error) {
	var updated int64
	err := s.db.QueryRow(`SELECT updated_at FROM accounts WHERE source = ?`, source).Scan(&updated)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("store: 读取登录态时间: %w", err)
	}
	return updated, nil
}

// LoadAccountAt 读取登录态及其最后修改时间。
func (s *Store) LoadAccountAt(source string) ([]byte, int64, error) {
	var (
		payload string
		updated int64
	)
	err := s.db.QueryRow(`SELECT payload, updated_at FROM accounts WHERE source = ?`, source).Scan(&payload, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, fmt.Errorf("store: 读取登录态: %w", err)
	}
	return []byte(payload), updated, nil
}

// SaveAccountAt 保存登录态并保留给定的修改时间；updatedAt 为 0 时使用当前时间。
// 同步导入用它保留远端时间戳，让 LWW 比较有稳定基准。
func (s *Store) SaveAccountAt(source string, payload []byte, updatedAt int64) error {
	if updatedAt <= 0 {
		updatedAt = time.Now().Unix()
	}
	_, err := s.db.Exec(`INSERT INTO accounts (source, payload, updated_at) VALUES (?, ?, ?)
ON CONFLICT(source) DO UPDATE SET payload = excluded.payload, updated_at = excluded.updated_at`,
		source, string(payload), updatedAt)
	if err != nil {
		return fmt.Errorf("store: 保存登录态: %w", err)
	}
	s.unfreezeSource(source)
	return nil
}
