package local

import (
	"fmt"

	"github.com/sheyiyuan/zero-beat/core/source"
)

func (s *Source) Manifest() source.SourceManifest {
	m := source.DefaultManifest(s)
	m.Brand = source.BrandMeta{BadgeText: s.Mark(), IconKey: string(s.ID())}
	return m
}

func (*Source) TrackKind(source.Ref) source.TrackKind { return source.TrackKindMusic }

// 本地曲目的标识不一定是路径，文件位置由客户端通过本地库解析。
func (*Source) OpenTrackLink(source.Ref, int) (source.ExternalLink, bool) {
	return source.ExternalLink{}, false
}

func (*Source) ValidateBrowseRef(source.BrowseRef) error {
	return fmt.Errorf("本地音乐库不支持内容浏览")
}

func (*Source) CanImportBrowseRef(source.BrowseRef) bool { return false }

func (*Source) ParseBrowseTarget(string) (source.BrowseRef, bool, error) {
	return source.BrowseRef{}, false, nil
}
