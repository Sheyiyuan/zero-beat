package bili

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

func (c *Client) requireFavCSRF() (string, error) {
	if !c.LoggedIn() {
		return "", fmt.Errorf("bilibili: 请先登录后再操作收藏夹")
	}
	csrf := strings.TrimSpace(c.Cookies()["bili_jct"])
	if csrf == "" {
		return "", fmt.Errorf("bilibili: 登录态缺少 bili_jct，请重新登录")
	}
	return csrf, nil
}

func mapFavWriteError(err error, action string) error {
	if err == nil {
		return nil
	}
	var apiErr *APIError
	if asAPIError(err, &apiErr) {
		switch apiErr.Code {
		case 401, 403, 412:
			return fmt.Errorf("bilibili: %s被拒（%d）：登录态失效或触发风控，请重新登录/稍后再试: %w", action, apiErr.Code, apiErr)
		case -101:
			return fmt.Errorf("bilibili: 登录态已失效，请重新登录后再%s: %w", action, apiErr)
		case -111:
			return fmt.Errorf("bilibili: CSRF 校验失败（bili_jct 已失效），请重新登录: %w", apiErr)
		}
	}
	return err
}

func favoriteRemoveForm(aid, mediaID int64, csrf string) url.Values {
	return url.Values{
		"rid":           {strconv.FormatInt(aid, 10)},
		"type":          {"2"},
		"add_media_ids": {""},
		"del_media_ids": {strconv.FormatInt(mediaID, 10)},
		"csrf":          {csrf},
		"platform":      {"web"},
	}
}

// RemoveFavorite 把指定 aid 的视频从收藏夹移出；接口返回 11202（未收藏/已移出）按幂等成功处理。
func (c *Client) RemoveFavorite(ctx context.Context, mediaID, aid int64) error {
	if mediaID <= 0 {
		return fmt.Errorf("bilibili: 收藏夹 ID 无效")
	}
	if aid <= 0 {
		return fmt.Errorf("bilibili: 视频 aid 无效")
	}
	csrf, err := c.requireFavCSRF()
	if err != nil {
		return err
	}
	form := favoriteRemoveForm(aid, mediaID, csrf)
	err = c.postFavoriteDeal(ctx, form)
	if err == nil {
		return nil
	}
	var apiErr *APIError
	if asAPIError(err, &apiErr) && apiErr.Code == 11202 {
		return nil // 视频不在收藏夹中，按幂等成功处理
	}
	return mapFavWriteError(err, "移出收藏夹")
}

// CreateFavFolder 创建新的 B 站收藏夹。
func (c *Client) CreateFavFolder(ctx context.Context, title string, private bool) (FavFolder, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return FavFolder{}, fmt.Errorf("bilibili: 收藏夹名称不能为空")
	}
	csrf, err := c.requireFavCSRF()
	if err != nil {
		return FavFolder{}, err
	}
	privacy := "0"
	if private {
		privacy = "1"
	}
	form := url.Values{
		"title":   {title},
		"intro":   {""},
		"privacy": {privacy},
		"csrf":    {csrf},
	}
	var data struct {
		ID         int64  `json:"id"`
		Title      string `json:"title"`
		MediaCount int    `json:"media_count"`
	}
	if err := c.postForm(ctx, c.apiBase()+"/x/v3/fav/folder/add", "https://www.bilibili.com", form, &data); err != nil {
		return FavFolder{}, mapFavWriteError(err, "创建收藏夹")
	}
	if data.ID <= 0 {
		return FavFolder{}, fmt.Errorf("bilibili: 创建收藏夹响应缺少 media_id")
	}
	name := strings.TrimSpace(data.Title)
	if name == "" {
		name = title
	}
	return FavFolder{
		MediaID: data.ID,
		Title:   name,
		Count:   data.MediaCount,
	}, nil
}

// RenameFavFolder 重命名指定收藏夹；若平台拒绝编辑默认收藏夹，直接透传平台错误消息。
func (c *Client) RenameFavFolder(ctx context.Context, mediaID int64, title string) error {
	if mediaID <= 0 {
		return fmt.Errorf("bilibili: 收藏夹 ID 无效")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return fmt.Errorf("bilibili: 收藏夹名称不能为空")
	}
	csrf, err := c.requireFavCSRF()
	if err != nil {
		return err
	}
	form := url.Values{
		"media_id": {strconv.FormatInt(mediaID, 10)},
		"title":    {title},
		"intro":    {""},
		"csrf":     {csrf},
	}
	if err := c.postForm(ctx, c.apiBase()+"/x/v3/fav/folder/edit", "https://www.bilibili.com", form, nil); err != nil {
		return mapFavWriteError(err, "重命名收藏夹")
	}
	return nil
}

// DeleteFavFolder 删除当前账号创建的收藏夹。
func (c *Client) DeleteFavFolder(ctx context.Context, mediaID int64) error {
	if mediaID <= 0 {
		return fmt.Errorf("bilibili: 收藏夹 ID 无效")
	}
	csrf, err := c.requireFavCSRF()
	if err != nil {
		return err
	}
	form := url.Values{
		"media_ids": {strconv.FormatInt(mediaID, 10)},
		"csrf":      {csrf},
	}
	if err := c.postForm(ctx, c.apiBase()+"/x/v3/fav/folder/del", "https://www.bilibili.com", form, nil); err != nil {
		return mapFavWriteError(err, "删除收藏夹")
	}
	return nil
}

// UnsubscribeFavFolder 取消订阅他人收藏夹。
func (c *Client) UnsubscribeFavFolder(ctx context.Context, mediaID int64) error {
	if mediaID <= 0 {
		return fmt.Errorf("bilibili: 收藏夹 ID 无效")
	}
	csrf, err := c.requireFavCSRF()
	if err != nil {
		return err
	}
	form := url.Values{
		"media_id": {strconv.FormatInt(mediaID, 10)},
		"csrf":     {csrf},
	}
	if err := c.postForm(ctx, c.apiBase()+"/x/v3/fav/folder/unfav", "https://www.bilibili.com", form, nil); err != nil {
		return mapFavWriteError(err, "取消订阅收藏夹")
	}
	return nil
}
