package music2bb

import (
	"github.com/bagags/music2bb-go/internal/model"
	"github.com/bagags/music2bb-go/internal/service"
)

func songFromInternal(song model.Song) Song {
	return Song{Name: song.Name, Artist: song.Artist, Album: song.Album, Duration: song.Duration, Hash: song.Hash, SourceID: song.SourceID}
}

func songToInternal(song Song) model.Song {
	return model.Song{Name: song.Name, Artist: song.Artist, Album: song.Album, Duration: song.Duration, Hash: song.Hash, SourceID: song.SourceID}
}

func songsFromInternal(songs []model.Song) []Song {
	result := make([]Song, len(songs))
	for index, song := range songs {
		result[index] = songFromInternal(song)
	}
	return result
}

func songsToInternal(songs []Song) []model.Song {
	result := make([]model.Song, len(songs))
	for index, song := range songs {
		result[index] = songToInternal(song)
	}
	return result
}

func videoFromInternal(video model.Video) Video {
	return Video{
		Platform: TargetBilibili, BVID: video.BVID, AID: video.AID, Title: video.Title, Uploader: video.Uploader,
		Duration: video.Duration, PlayCount: video.PlayCount, FavoriteCount: video.FavoriteCount,
		DanmakuCount: video.DanmakuCount, Description: video.Description,
		Tags: append([]string(nil), video.Tags...), IsVerified: video.IsVerified,
	}
}

func videoToInternal(video Video) model.Video {
	return model.Video{
		BVID: video.BVID, AID: video.AID, Title: video.Title, Uploader: video.Uploader,
		Duration: video.Duration, PlayCount: video.PlayCount, FavoriteCount: video.FavoriteCount,
		DanmakuCount: video.DanmakuCount, Description: video.Description,
		Tags: append([]string(nil), video.Tags...), IsVerified: video.IsVerified,
	}
}

func videosFromInternal(videos []model.Video) []Video {
	result := make([]Video, len(videos))
	for index, video := range videos {
		result[index] = videoFromInternal(video)
	}
	return result
}

func videosToInternal(videos []Video) []model.Video {
	result := make([]model.Video, len(videos))
	for index, video := range videos {
		result[index] = videoToInternal(video)
	}
	return result
}

func candidateFromInternal(match model.MatchResult) MatchResult {
	result := MatchResult{
		Song: songFromInternal(match.Song), Score: match.Score,
		TitleScore: match.TitleScore, ArtistScore: match.ArtistScore,
		PreferenceScore: match.PreferenceScore, PopularityScore: match.PopularityScore,
		UploaderScore: match.UploaderScore, Matched: match.Matched,
		HasSelection: match.Video != nil, ManualOverride: match.ManualOverride,
		ReviewReason: ReviewReason(match.ReviewReason),
	}
	if match.Video != nil {
		video := videoFromInternal(*match.Video)
		result.Video = &video
	}
	return result
}

func candidateToInternal(match MatchResult) model.MatchResult {
	result := model.MatchResult{
		Song: songToInternal(match.Song), Score: match.Score,
		TitleScore: match.TitleScore, ArtistScore: match.ArtistScore,
		PreferenceScore: match.PreferenceScore, PopularityScore: match.PopularityScore,
		UploaderScore: match.UploaderScore, Matched: match.Matched,
		ManualOverride: match.ManualOverride, ReviewReason: model.ReviewReason(match.ReviewReason),
	}
	if match.Video != nil {
		video := videoToInternal(*match.Video)
		result.Video = &video
	}
	return result
}

func candidatesFromInternal(matches []model.MatchResult) []MatchResult {
	result := make([]MatchResult, len(matches))
	for index, match := range matches {
		result[index] = candidateFromInternal(match)
	}
	return result
}

func outcomesFromInternal(outcomes []service.MatchOutcome) []MatchResult {
	result := make([]MatchResult, len(outcomes))
	for index, outcome := range outcomes {
		converted := candidateFromInternal(outcome.Selected)
		converted.Song = songFromInternal(outcome.Song)
		converted.HasSelection = outcome.HasSelection
		converted.ManualOverride = outcome.ManualOverride || converted.ManualOverride
		converted.NeedsReview = outcome.NeedsReview
		converted.ReviewReason = ReviewReason(outcome.ReviewReason)
		converted.SearchIdentity = SearchIdentity(outcome.SearchIdentity)
		converted.SearchStatus = SearchStatus(outcome.SearchStatus)
		converted.RemoteRequests = outcome.RemoteRequests
		converted.CacheHits = outcome.CacheHits
		converted.RiskReason = RiskControlReason(outcome.RiskReason)
		converted.Candidates = candidatesFromInternal(outcome.Candidates)
		if outcome.Failure != nil {
			converted.Failure = &ItemFailure{Index: outcome.Failure.Index, Operation: outcome.Failure.Operation, Item: outcome.Failure.Item, Reason: outcome.Failure.Reason}
		}
		result[index] = converted
	}
	return result
}

func outcomeToInternal(match MatchResult) service.MatchOutcome {
	candidate := candidateToInternal(match)
	outcome := service.MatchOutcome{
		Song: songToInternal(match.Song), Selected: candidate,
		HasSelection: match.HasSelection, ManualOverride: match.ManualOverride,
		NeedsReview:    match.NeedsReview,
		ReviewReason:   model.ReviewReason(match.ReviewReason),
		SearchIdentity: service.SearchIdentity(match.SearchIdentity),
		SearchStatus:   service.SearchStatus(match.SearchStatus),
		RemoteRequests: match.RemoteRequests, CacheHits: match.CacheHits,
		RiskReason: service.RiskControlReason(match.RiskReason),
	}
	if match.Failure != nil {
		outcome.Failure = &service.ItemFailure{Index: match.Failure.Index, Operation: match.Failure.Operation, Item: match.Failure.Item, Reason: match.Failure.Reason}
	}
	for _, publicCandidate := range match.Candidates {
		outcome.Candidates = append(outcome.Candidates, candidateToInternal(publicCandidate))
	}
	return outcome
}

func favoriteFromInternal(favorite model.Favorite) Favorite {
	return Favorite{ID: favorite.ID, Title: favorite.Title, Count: favorite.Count, MediaCount: favorite.MediaCount}
}

func favoritesFromInternal(favorites []model.Favorite) []Favorite {
	result := make([]Favorite, len(favorites))
	for index, favorite := range favorites {
		result[index] = favoriteFromInternal(favorite)
	}
	return result
}

func observerAdapter(observer Observer) service.Observer {
	if observer == nil {
		return nil
	}
	return service.ObserverFunc(func(event service.ProgressEvent) {
		converted := ProgressEvent{
			Kind: EventKind(event.Kind), Operation: event.Operation, Message: event.Message,
			Current: event.Current, Total: event.Total, QRPayload: event.QRPayload, At: event.At,
		}
		if event.Song != nil {
			song := songFromInternal(*event.Song)
			converted.Song = &song
		}
		if event.Match != nil {
			match := candidateFromInternal(*event.Match)
			converted.Match = &match
		}
		if event.Outcome != nil {
			match := outcomesFromInternal([]service.MatchOutcome{*event.Outcome})[0]
			converted.Outcome = &match
		}
		if event.WriteReceipt != nil {
			receipt := WriteReceipt{
				FavoriteID: event.WriteReceipt.FavoriteID,
				BVID:       event.WriteReceipt.BVID,
				Succeeded:  event.WriteReceipt.Succeeded,
				Reason:     event.WriteReceipt.Reason,
			}
			converted.WriteReceipt = &receipt
		}
		observer.Observe(converted)
	})
}

func targetItemFromInternal(item service.TargetItem) TargetItem {
	return TargetItem{
		Platform: TargetPlatform(item.Platform), ID: item.ID, NativeID: item.NativeID,
		Title: item.Title, Creator: item.Creator, Duration: item.Duration,
		PlayCount: item.PlayCount, FavoriteCount: item.FavoriteCount, DanmakuCount: item.DanmakuCount,
		ChannelID: item.ChannelID, LikeCount: item.LikeCount, CommentCount: item.CommentCount,
		Description: item.Description, Tags: append([]string(nil), item.Tags...), IsVerified: item.IsVerified,
	}
}

func targetItemToInternal(item TargetItem) service.TargetItem {
	return service.TargetItem{
		Platform: service.TargetPlatform(item.Platform), ID: item.ID, NativeID: item.NativeID,
		Title: item.Title, Creator: item.Creator, Duration: item.Duration,
		PlayCount: item.PlayCount, FavoriteCount: item.FavoriteCount, DanmakuCount: item.DanmakuCount,
		ChannelID: item.ChannelID, LikeCount: item.LikeCount, CommentCount: item.CommentCount,
		Description: item.Description, Tags: append([]string(nil), item.Tags...), IsVerified: item.IsVerified,
	}
}

func targetCandidateFromInternal(match service.TargetMatchResult) TargetMatchResult {
	result := TargetMatchResult{
		Song: songFromInternal(match.Song), Score: match.Score, TitleScore: match.TitleScore,
		ArtistScore: match.ArtistScore, PreferenceScore: match.PreferenceScore,
		PopularityScore: match.PopularityScore, CreatorScore: match.CreatorScore,
		Matched: match.Matched, HasSelection: match.Item != nil, ManualOverride: match.ManualOverride,
		ReviewReason: ReviewReason(match.ReviewReason),
	}
	if match.Item != nil {
		item := targetItemFromInternal(*match.Item)
		result.Item = &item
	}
	return result
}

func targetCandidatesFromInternal(matches []service.TargetMatchResult) []TargetMatchResult {
	result := make([]TargetMatchResult, len(matches))
	for index := range matches {
		result[index] = targetCandidateFromInternal(matches[index])
	}
	return result
}

func targetOutcomesFromInternal(outcomes []service.TargetMatchOutcome) []TargetMatchResult {
	result := make([]TargetMatchResult, len(outcomes))
	for index, outcome := range outcomes {
		converted := targetCandidateFromInternal(outcome.Selected)
		converted.Song = songFromInternal(outcome.Song)
		converted.HasSelection = outcome.HasSelection
		converted.ManualOverride = outcome.ManualOverride || converted.ManualOverride
		converted.NeedsReview = outcome.NeedsReview
		converted.ReviewReason = ReviewReason(outcome.ReviewReason)
		converted.SearchIdentity = SearchIdentity(outcome.SearchIdentity)
		converted.SearchStatus = SearchStatus(outcome.SearchStatus)
		converted.RemoteRequests, converted.CacheHits = outcome.RemoteRequests, outcome.CacheHits
		converted.RiskReason = RiskControlReason(outcome.RiskReason)
		converted.Candidates = targetCandidatesFromInternal(outcome.Candidates)
		if outcome.Failure != nil {
			converted.Failure = &ItemFailure{Index: outcome.Failure.Index, Operation: outcome.Failure.Operation, Item: outcome.Failure.Item, Reason: outcome.Failure.Reason}
		}
		result[index] = converted
	}
	return result
}

func targetOutcomeToInternal(match TargetMatchResult) service.TargetMatchOutcome {
	candidate := service.TargetMatchResult{
		Song: songToInternal(match.Song), Score: match.Score, TitleScore: match.TitleScore,
		ArtistScore: match.ArtistScore, PreferenceScore: match.PreferenceScore,
		PopularityScore: match.PopularityScore, CreatorScore: match.CreatorScore,
		Matched: match.Matched, ManualOverride: match.ManualOverride,
		ReviewReason: model.ReviewReason(match.ReviewReason),
	}
	if match.Item != nil {
		item := targetItemToInternal(*match.Item)
		candidate.Item = &item
	}
	outcome := service.TargetMatchOutcome{
		Song: songToInternal(match.Song), Selected: candidate, HasSelection: match.HasSelection,
		ManualOverride: match.ManualOverride, NeedsReview: match.NeedsReview,
		ReviewReason: model.ReviewReason(match.ReviewReason), SearchIdentity: service.SearchIdentity(match.SearchIdentity),
		SearchStatus: service.SearchStatus(match.SearchStatus), RemoteRequests: match.RemoteRequests,
		CacheHits: match.CacheHits, RiskReason: service.RiskControlReason(match.RiskReason),
	}
	if match.Failure != nil {
		outcome.Failure = &service.ItemFailure{Index: match.Failure.Index, Operation: match.Failure.Operation, Item: match.Failure.Item, Reason: match.Failure.Reason}
	}
	for _, value := range match.Candidates {
		child := targetOutcomeToInternal(value).Selected
		outcome.Candidates = append(outcome.Candidates, child)
	}
	return outcome
}

func targetCollectionFromInternal(collection service.TargetCollection) TargetCollection {
	return TargetCollection{Platform: TargetPlatform(collection.Platform), ID: collection.ID, Title: collection.Title, Count: collection.Count, ItemCount: collection.ItemCount, Privacy: CollectionPrivacy(collection.Privacy)}
}

func targetCollectionsFromInternal(collections []service.TargetCollection) []TargetCollection {
	result := make([]TargetCollection, len(collections))
	for index := range collections {
		result[index] = targetCollectionFromInternal(collections[index])
	}
	return result
}

func targetWriteResultFromInternal(value service.TargetWriteResult) TargetWriteResult {
	result := TargetWriteResult{Platform: TargetPlatform(value.Platform), CollectionID: value.CollectionID, Succeeded: append([]string(nil), value.Succeeded...), Skipped: append([]string(nil), value.Skipped...)}
	for _, failure := range value.Failed {
		result.Failed = append(result.Failed, TargetWriteFailure{ItemID: failure.ItemID, Reason: failure.Reason})
	}
	return result
}

func genericObserverAdapter(observer Observer) service.Observer {
	if observer == nil {
		return nil
	}
	return service.ObserverFunc(func(event service.ProgressEvent) {
		converted := ProgressEvent{Kind: EventKind(event.Kind), Operation: event.Operation, Message: event.Message, Current: event.Current, Total: event.Total, QRPayload: event.QRPayload, AuthorizationURL: event.AuthorizationURL, At: event.At, Platform: TargetPlatform(event.Platform)}
		if event.Song != nil {
			song := songFromInternal(*event.Song)
			converted.Song = &song
		}
		if event.Item != nil {
			item := targetItemFromInternal(*event.Item)
			converted.Item = &item
		}
		if event.TargetOutcome != nil {
			outcome := targetOutcomesFromInternal([]service.TargetMatchOutcome{*event.TargetOutcome})[0]
			converted.TargetOutcome = &outcome
		}
		if event.Collection != nil {
			collection := targetCollectionFromInternal(*event.Collection)
			converted.Collection = &collection
		}
		if event.TargetWriteReceipt != nil {
			receipt := TargetWriteReceipt{Platform: TargetPlatform(event.TargetWriteReceipt.Platform), CollectionID: event.TargetWriteReceipt.CollectionID, ItemID: event.TargetWriteReceipt.ItemID, Succeeded: event.TargetWriteReceipt.Succeeded, Status: TargetWriteStatus(event.TargetWriteReceipt.Status), Reason: event.TargetWriteReceipt.Reason}
			converted.TargetWriteReceipt = &receipt
		}
		observer.Observe(converted)
	})
}
