package source

func asFeature[T any](src Source, feature string) (T, bool) {
	if fc, ok := src.(FeatureChecker); ok && !fc.SupportsFeature(feature) {
		var zero T
		return zero, false
	}
	v, ok := src.(T)
	return v, ok
}

func AsBrowser(src Source) (Browser, bool) {
	return asFeature[Browser](src, FeatureBrowser)
}

func AsBrowseValidator(src Source) (BrowseValidator, bool) {
	return asFeature[BrowseValidator](src, FeatureBrowseValidator)
}

func AsBrowseImporter(src Source) (BrowseImporter, bool) {
	return asFeature[BrowseImporter](src, FeatureBrowseImporter)
}

func AsBrowseTargetParser(src Source) (BrowseTargetParser, bool) {
	return asFeature[BrowseTargetParser](src, FeatureBrowseTargetParser)
}

func AsCommentReader(src Source) (CommentReader, bool) {
	return asFeature[CommentReader](src, FeatureCommentReader)
}

func AsCommentReplyReader(src Source) (CommentReplyReader, bool) {
	return asFeature[CommentReplyReader](src, FeatureCommentReplyReader)
}

func AsRelatedRecommender(src Source) (RelatedRecommender, bool) {
	return asFeature[RelatedRecommender](src, FeatureRelatedRecommender)
}

func AsTypedSearcher(src Source) (TypedSearcher, bool) {
	return asFeature[TypedSearcher](src, FeatureTypedSearcher)
}

func AsFMProvider(src Source) (FMProvider, bool) {
	return asFeature[FMProvider](src, FeatureFMProvider)
}

func AsTrackLiker(src Source) (TrackLiker, bool) {
	return asFeature[TrackLiker](src, FeatureTrackLiker)
}

func AsLikedTracksReader(src Source) (LikedTracksReader, bool) {
	return asFeature[LikedTracksReader](src, FeatureLikedTracksReader)
}

func AsFMTrasher(src Source) (FMTrasher, bool) {
	return asFeature[FMTrasher](src, FeatureFMTrasher)
}

func AsDailyRecommender(src Source) (DailyRecommender, bool) {
	return asFeature[DailyRecommender](src, FeatureDailyRecommender)
}

func AsPlaylistWriter(src Source) (PlaylistWriter, bool) {
	return asFeature[PlaylistWriter](src, FeaturePlaylistWriter)
}

func AsPlaylistRemover(src Source) (PlaylistRemover, bool) {
	return asFeature[PlaylistRemover](src, FeaturePlaylistRemover)
}

func AsCloudPlaylistManager(src Source) (CloudPlaylistManager, bool) {
	return asFeature[CloudPlaylistManager](src, FeatureCloudPlaylistManager)
}

func AsPagedPlaylistReader(src Source) (PagedPlaylistReader, bool) {
	return asFeature[PagedPlaylistReader](src, FeaturePagedPlaylistReader)
}

func AsCoverHeadersProvider(src Source) (CoverHeadersProvider, bool) {
	return asFeature[CoverHeadersProvider](src, FeatureCoverHeadersProvider)
}

func AsTargetParser(src Source) (TargetParser, bool) {
	return asFeature[TargetParser](src, FeatureTargetParser)
}

func AsTrackReader(src Source) (TrackReader, bool) {
	return asFeature[TrackReader](src, FeatureTrackReader)
}

func AsLinkOpener(src Source) (LinkOpener, bool) {
	return asFeature[LinkOpener](src, FeatureLinkOpener)
}

func AsSessionPersister(src Source) (SessionPersister, bool) {
	// Persistence is owned by the Go host, independent of script exports.
	p, ok := src.(SessionPersister)
	return p, ok
}

func AsSessionRefresher(src Source) (SessionRefresher, bool) {
	return asFeature[SessionRefresher](src, FeatureSessionRefresher)
}

func AsTrackClassifier(src Source) (TrackClassifier, bool) {
	return asFeature[TrackClassifier](src, FeatureTrackClassifier)
}

func AsTrackCapabilities(src Source) (TrackCapabilities, bool) {
	return asFeature[TrackCapabilities](src, FeatureTrackCapabilities)
}
