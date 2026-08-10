package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"sort"
	"strconv"
	"strings"

	music2bb "github.com/bagags/music2bb-go"
)

type convertOptions struct {
	searchPages       int
	topK              int
	workers           int
	classical         bool
	keywordProfile    string
	searchIdentity    string
	searchBudget      int
	target            music2bb.TargetPlatform
	collection        string
	favorite          string
	yes               bool
	browser           string
	browserExecutable string
	configDir         string
	verbose           bool
	manual            bool
	manualReview      bool
	qrLogin           bool
	noTUI             bool
	fresh             bool
	refreshSearch     bool
}

func (a *App) runConvert(ctx context.Context, args []string) int {
	set := newFlagSet("convert", a.IO.Err)
	set.Usage = func() {
		fmt.Fprintln(a.IO.Err, "用法: music2bb convert <playlist-url> [options]")
		fmt.Fprintln(a.IO.Err, "交互终端默认启动全屏审核工作区；使用 --no-tui 强制文本界面。")
		set.PrintDefaults()
	}
	options := convertOptions{
		searchPages: 3, topK: 5, workers: 2, keywordProfile: string(music2bb.KeywordProfileDefault),
		searchIdentity: "auto", searchBudget: 4, browser: string(music2bb.BrowserAuto), qrLogin: true,
		target: music2bb.TargetBilibili,
	}
	set.IntVar(&options.searchPages, "search-pages", options.searchPages, "每个自适应查询最多搜索页数")
	set.IntVar(&options.topK, "top-k", options.topK, "保留候选数量（不增加请求）")
	set.IntVar(&options.workers, "workers", options.workers, "并发匹配数量")
	set.BoolVar(&options.classical, "classical", false, "使用古典作品导向匹配模式")
	set.StringVar(&options.keywordProfile, "profile", options.keywordProfile, "关键词 profile 名称（不含 .toml）")
	set.StringVar(&options.searchIdentity, "search-identity", options.searchIdentity, "auto|anonymous|session")
	set.IntVar(&options.searchBudget, "search-budget", options.searchBudget, "每首歌曲最多远程搜索请求数")
	set.Var((*targetPlatformValue)(&options.target), "target", "目标平台")
	set.StringVar(&options.collection, "collection", "", "目标集合 ID 或完整名称")
	set.StringVar(&options.favorite, "favorite", "", "收藏夹 ID 或完整名称")
	set.BoolVar(&options.yes, "yes", false, "无需确认")
	set.StringVar(&options.browser, "browser", options.browser, "auto|never|always")
	set.StringVar(&options.browserExecutable, "browser-executable", "", "Chromium 或 Google Chrome 可执行文件路径")
	set.StringVar(&options.configDir, "config-dir", "", "配置目录")
	set.BoolVar(&options.verbose, "verbose", false, "输出缓存、身份、预算和停止原因")
	set.BoolVar(&options.verbose, "v", false, "输出缓存、身份、预算和停止原因")
	set.BoolVar(&options.manualReview, "manual-review", false, "手动审核自动匹配")
	set.BoolVar(&options.manual, "manual", false, "完全手动匹配")
	set.BoolVar(&options.qrLogin, "qr-login", true, "允许扫码登录")
	set.BoolVar(&options.noTUI, "no-tui", false, "使用引导式文本界面")
	set.BoolVar(&options.fresh, "fresh", false, "忽略转换 checkpoint 和历史人工决定")
	set.BoolVar(&options.refreshSearch, "refresh-search", false, "刷新搜索缓存并重置匿名设备状态")
	noQR := false
	set.BoolVar(&noQR, "no-qr-login", false, "禁止扫码登录")
	valueFlags := map[string]bool{
		"--search-pages": true, "--top-k": true, "--workers": true, "--profile": true,
		"--search-identity": true, "--search-budget": true, "--target": true, "--collection": true, "--favorite": true, "--browser": true,
		"--browser-executable": true, "--config-dir": true,
	}
	if err := set.Parse(interspersed(args, valueFlags)); err != nil {
		if err == flag.ErrHelp {
			return ExitSuccess
		}
		return ExitInvalidInput
	}
	if noQR {
		options.qrLogin = false
	}
	if options.target != music2bb.TargetBilibili && options.target != music2bb.TargetYouTube {
		fmt.Fprintf(a.IO.Err, "未知目标平台: %s\n", options.target)
		return ExitInvalidInput
	}
	if options.target == music2bb.TargetYouTube && options.favorite != "" {
		fmt.Fprintln(a.IO.Err, "--favorite 仅适用于 Bilibili；YouTube 请使用 --collection")
		return ExitInvalidInput
	}
	if options.collection != "" && options.favorite != "" {
		fmt.Fprintln(a.IO.Err, "--collection 与 --favorite 不能同时指定")
		return ExitInvalidInput
	}
	if options.collection != "" {
		options.favorite = options.collection
	}
	if set.NArg() != 1 || options.searchPages < 1 || options.topK < 1 || options.workers < 1 || options.searchBudget < 1 {
		fmt.Fprintln(a.IO.Err, "用法: music2bb convert <playlist-url> [options]")
		return ExitInvalidInput
	}
	policy := music2bb.BrowserPolicy(options.browser)
	if policy != music2bb.BrowserAuto && policy != music2bb.BrowserNever && policy != music2bb.BrowserAlways {
		fmt.Fprintln(a.IO.Err, "--browser 必须是 auto、never 或 always")
		return ExitInvalidInput
	}
	if options.searchIdentity != "auto" && options.searchIdentity != string(music2bb.SearchIdentityAnonymous) && options.searchIdentity != string(music2bb.SearchIdentitySession) && options.searchIdentity != string(music2bb.SearchIdentityPublic) {
		fmt.Fprintln(a.IO.Err, "--search-identity 必须是 auto、anonymous、session 或 public")
		return ExitInvalidInput
	}
	if options.target == music2bb.TargetYouTube && options.searchIdentity != "auto" && options.searchIdentity != string(music2bb.SearchIdentityPublic) {
		fmt.Fprintln(a.IO.Err, "YouTube 搜索仅支持 public identity")
		return ExitInvalidInput
	}
	if options.target == music2bb.TargetBilibili && options.searchIdentity == string(music2bb.SearchIdentityPublic) {
		fmt.Fprintln(a.IO.Err, "Bilibili 搜索不支持 public identity")
		return ExitInvalidInput
	}
	if a.Backend == nil {
		fmt.Fprintln(a.IO.Err, "后端未配置")
		return ExitInternal
	}
	canonicalProfile, profileSHA, err := a.Backend.ResolveKeywordProfile(music2bb.KeywordProfile(options.keywordProfile))
	if err != nil {
		fmt.Fprintf(a.IO.Err, "关键词 profile 无效: %v\n", err)
		return exitFor(err)
	}
	options.keywordProfile = string(canonicalProfile)
	if options.refreshSearch && a.IO.Interactive {
		fmt.Fprintln(a.IO.Err, "警告：--refresh-search 会重置匿名设备状态并增加远程请求，可能提高触发平台风控的概率。")
	}
	rawURL := set.Arg(0)
	session := newConversionSession(a.Backend, a.Browser, rawURL, options, policy)
	session.setMatchFingerprint(matchFingerprint{Mode: options.matchMode(), Profile: canonicalProfile, SHA256: profileSHA})
	if shouldUseTUI(a.IO, options.noTUI) {
		code, initialized := a.runTUI(ctx, session)
		if initialized {
			return code
		}
		fmt.Fprintln(a.IO.Err, "全屏界面初始化失败，已切换到文本界面。")
	}
	return a.runPlainConvert(ctx, session)
}

type targetPlatformValue music2bb.TargetPlatform

func (v *targetPlatformValue) String() string { return string(*v) }
func (v *targetPlatformValue) Set(value string) error {
	*v = targetPlatformValue(strings.TrimSpace(value))
	return nil
}

func (a *App) runPlainConvert(ctx context.Context, session *conversionSession) int {
	options := session.options
	baseObserver := a.observer(options.verbose)
	observer := music2bb.ObserverFunc(func(event music2bb.ProgressEvent) {
		// Match workers finish out of playlist order. The plain renderer prints
		// one ordered summary after matching instead of interleaving statuses.
		if event.Kind != music2bb.EventSong || event.Operation != "match" {
			baseObserver.Observe(event)
		}
	})
	songs, err := session.parse(ctx, observer)
	if err != nil && a.IO.Interactive {
		fmt.Fprintf(a.IO.Err, "自动解析失败: %v\n", err)
		songs = a.readManualSongs()
		err = nil
	}
	if err != nil {
		fmt.Fprintf(a.IO.Err, "解析失败: %v\n", err)
		return exitFor(err)
	}
	if len(songs) == 0 {
		fmt.Fprintln(a.IO.Err, "没有获取到歌曲")
		return ExitExtraction
	}
	fmt.Fprintf(a.IO.Out, "获取到 %d 首歌曲\n", len(songs))

	var outcomes []music2bb.MatchResult
	if options.manual {
		outcomes = a.manualMatchAll(ctx, session, songs, observer)
	} else {
		outcomes, err = session.match(ctx, songs, observer)
		if err != nil {
			fmt.Fprintf(a.IO.Err, "部分匹配请求失败: %v\n", err)
			if exitFor(err) == ExitCancelled {
				return ExitCancelled
			}
		}
		needsReview := hasRequiredReviews(outcomes)
		if options.manualReview || needsReview {
			if !a.IO.Interactive {
				a.printOrderedMatchSummary(outcomes, options.matchMode(), music2bb.KeywordProfile(options.keywordProfile))
				fmt.Fprintln(a.IO.Err, "存在需要处理的歌曲；请在交互终端运行，或调整输入使所有歌曲可自动选择")
				return ExitInvalidInput
			} else {
				outcomes = a.reviewMatches(ctx, session, outcomes, options.manualReview, observer)
			}
		}
	}
	a.printOrderedMatchSummary(outcomes, options.matchMode(), music2bb.KeywordProfile(options.keywordProfile))

	matchedTracks, uniqueVideos := selectedOutcomeCounts(outcomes)
	if matchedTracks == 0 {
		fmt.Fprintln(a.IO.Err, "没有匹配到任何歌曲")
		return ExitNoMatches
	}
	fmt.Fprintf(a.IO.Out, "匹配成功: %d/%d 首曲目，%d 个唯一视频\n", matchedTracks, len(outcomes), uniqueVideos)
	account, err := session.prepareWrite(ctx, observer, outcomes)
	if err != nil {
		fmt.Fprintf(a.IO.Err, "登录失败: %v\n", err)
		return exitFor(err)
	}
	if options.verbose {
		fmt.Fprintf(a.IO.Err, "已登录: %s\n", account.Name)
	}

	collection, err := a.selectCollection(ctx, session, options.favorite)
	if err != nil {
		if errors.Is(err, errFavoriteSelectionCancelled) {
			fmt.Fprintln(a.IO.Out, "已取消")
			return ExitSuccess
		}
		fmt.Fprintf(a.IO.Err, "选择收藏夹失败: %v\n", err)
		return exitFor(err)
	}
	if !options.yes {
		if !a.IO.Interactive {
			fmt.Fprintln(a.IO.Err, "非交互模式需要 --yes")
			return ExitInvalidInput
		}
		answer, askErr := a.ask(fmt.Sprintf("确认将 %d 个唯一视频添加到「%s」? [y/N] ", uniqueVideos, collection.Title))
		if askErr != nil || !strings.EqualFold(answer, "y") {
			fmt.Fprintln(a.IO.Out, "已取消")
			return ExitSuccess
		}
	}
	result, err := session.writeCollection(ctx, collection.ID, outcomes, observer)
	fmt.Fprintf(a.IO.Out, "成功: %d | 失败: %d | 已存在: %d\n", len(result.Succeeded), len(result.Failed), len(result.Skipped))
	for _, failure := range result.Failed {
		fmt.Fprintf(a.IO.Err, "✗ %s: %s\n", failure.ItemID, failure.Reason)
	}
	if err != nil {
		return exitFor(err)
	}
	return ExitSuccess
}

func (a *App) readManualSongs() []music2bb.Song {
	fmt.Fprintln(a.IO.Out, "请输入歌曲（每行格式：歌名 - 歌手，空行结束）:")
	songs := make([]music2bb.Song, 0)
	for {
		line, err := a.reader.ReadString('\n')
		if err != nil && line == "" {
			break
		}
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		parts := strings.SplitN(line, " - ", 2)
		song := music2bb.Song{Name: strings.TrimSpace(parts[0])}
		if len(parts) == 2 {
			song.Artist = strings.TrimSpace(parts[1])
		}
		if song.Name != "" {
			songs = append(songs, song)
		}
	}
	return songs
}

func (a *App) manualMatchAll(ctx context.Context, session *conversionSession, songs []music2bb.Song, observer music2bb.Observer) []music2bb.MatchResult {
	outcomes := make([]music2bb.MatchResult, len(songs))
	for index, song := range songs {
		outcomes[index] = a.manualMatch(ctx, session, song, observer)
	}
	return outcomes
}

func (a *App) manualMatch(ctx context.Context, session *conversionSession, song music2bb.Song, observer music2bb.Observer) music2bb.MatchResult {
	outcome := music2bb.MatchResult{Song: song, NeedsReview: true, ReviewReason: music2bb.ReviewNotSearched, SearchStatus: music2bb.SearchStatusNotSearched}
	if !a.IO.Interactive {
		return outcome
	}
	query, _ := a.ask(fmt.Sprintf("手动匹配 %s - %s，搜索关键词 [%s]: ", song.Name, song.Artist, song.SearchKeywordFull()))
	if query == "" {
		query = song.SearchKeywordFull()
	}
	candidates, err := session.search(ctx, song, query, observer)
	if err != nil {
		fmt.Fprintf(a.IO.Err, "搜索失败: %v\n", err)
		return outcome
	}
	for index, candidate := range candidates {
		if candidate.Video != nil {
			fmt.Fprintf(a.IO.Out, "%d. %s - %s (总分 %.1f 标题 %.1f 歌手 %.1f)\n", index+1, candidate.Video.Title, candidate.Video.Uploader, candidate.Score, candidate.TitleScore, candidate.ArtistScore)
		}
	}
	choice, _ := a.ask("选择候选序号、输入目标视频 ID，或 x 跳过: ")
	if choice != "" && !strings.EqualFold(choice, "x") {
		if selected, parseErr := strconv.Atoi(choice); parseErr == nil && selected > 0 && selected <= len(candidates) {
			outcome = candidates[selected-1]
			outcome.Song = song
			outcome.Matched = true
			outcome.HasSelection = true
			outcome.ManualOverride = true
			outcome.Candidates = candidates
			if saveErr := session.recordDecision(outcome, false); saveErr != nil {
				fmt.Fprintf(a.IO.Err, "保存人工决定失败: %v\n", saveErr)
			}
			return outcome
		}
		video, detailErr := session.videoDetail(ctx, choice)
		if detailErr == nil {
			outcome.Video = &video
			outcome.Score = 999
			outcome.Matched = true
			outcome.HasSelection = true
			outcome.ManualOverride = true
			if saveErr := session.recordDecision(outcome, false); saveErr != nil {
				fmt.Fprintf(a.IO.Err, "保存人工决定失败: %v\n", saveErr)
			}
		}
		return outcome
	}
	if strings.EqualFold(choice, "x") {
		outcome.NeedsReview = false
		outcome.ReviewReason = music2bb.ReviewNone
		outcome.SearchStatus = music2bb.SearchStatusCompleted
		if saveErr := session.recordDecision(outcome, true); saveErr != nil {
			fmt.Fprintf(a.IO.Err, "保存跳过决定失败: %v\n", saveErr)
		}
		return outcome
	}
	return outcome
}

func (a *App) reviewMatches(ctx context.Context, session *conversionSession, outcomes []music2bb.MatchResult, reviewAll bool, observer music2bb.Observer) []music2bb.MatchResult {
	units := buildMatchReviewUnits(outcomes, session.options.matchMode(), music2bb.KeywordProfile(session.options.keywordProfile))
	for _, unit := range units {
		if unit.grouped() {
			if reviewAll {
				a.reviewMatchGroup(ctx, session, outcomes, unit, observer)
			}
			continue
		}
		index := unit.Members[0]
		if reviewAll || outcomes[index].NeedsReview {
			a.reviewOneMatch(ctx, session, outcomes, index, observer)
		}
	}
	return outcomes
}

func (a *App) reviewMatchGroup(ctx context.Context, session *conversionSession, outcomes []music2bb.MatchResult, unit matchReviewUnit, observer music2bb.Observer) {
	first := outcomes[unit.Members[0]]
	for {
		fmt.Fprintf(a.IO.Out, "[合并组] %d 首曲目 → %s - %s (%s)\n", len(unit.Members), first.Video.Title, first.Video.Uploader, first.Video.BVID)
		for memberIndex, index := range unit.Members {
			fmt.Fprintf(a.IO.Out, "  %d. [%d/%d] %s - %s\n", memberIndex+1, index+1, len(outcomes), outcomes[index].Song.Name, outcomes[index].Song.Artist)
		}
		answer, _ := a.ask("Enter 保留整组，或 e 展开逐首调整: ")
		switch strings.ToLower(answer) {
		case "":
			for _, index := range unit.Members {
				outcomes[index].NeedsReview = false
				outcomes[index].ReviewReason = music2bb.ReviewNone
				if saveErr := session.recordDecision(outcomes[index], false); saveErr != nil {
					fmt.Fprintf(a.IO.Err, "保存人工决定失败: %v\n", saveErr)
				}
			}
			return
		case "e":
			for _, index := range unit.Members {
				a.reviewOneMatch(ctx, session, outcomes, index, observer)
			}
			return
		default:
			fmt.Fprintln(a.IO.Err, "无效选择；按 Enter 保留整组，或输入 e 逐首调整")
		}
	}
}

func (a *App) reviewOneMatch(ctx context.Context, session *conversionSession, outcomes []music2bb.MatchResult, index int, observer music2bb.Observer) {
	for {
		fmt.Fprintf(a.IO.Out, "[%d/%d] %s - %s（%s）\n", index+1, len(outcomes), outcomes[index].Song.Name, outcomes[index].Song.Artist, outcomeReviewText(outcomes[index]))
		for candidateIndex, candidate := range outcomes[index].Candidates {
			if candidate.Video != nil {
				fmt.Fprintf(a.IO.Out, "  %d. %s - %s | 总分 %.1f 标题 %.1f 歌手 %.1f\n", candidateIndex+1, candidate.Video.Title, candidate.Video.Uploader, candidate.Score, candidate.TitleScore, candidate.ArtistScore)
			}
		}
		prompt := "输入候选序号、s 手动搜索、x 跳过"
		if outcomes[index].HasSelection {
			prompt += "，或 Enter 保留推荐"
		}
		answer, _ := a.ask(prompt + ": ")
		if selected, err := strconv.Atoi(answer); err == nil && selected > 0 && selected <= len(outcomes[index].Candidates) {
			candidate := outcomes[index].Candidates[selected-1]
			candidate.Song = outcomes[index].Song
			candidate.HasSelection = candidate.Video != nil
			candidate.Matched = candidate.HasSelection
			candidate.ManualOverride = candidate.HasSelection
			candidate.NeedsReview = !candidate.HasSelection
			candidate.ReviewReason = music2bb.ReviewNone
			candidate.Candidates = outcomes[index].Candidates
			outcomes[index] = candidate
			if candidate.HasSelection {
				if saveErr := session.recordDecision(candidate, false); saveErr != nil {
					fmt.Fprintf(a.IO.Err, "保存人工决定失败: %v\n", saveErr)
				}
				break
			}
		}
		switch strings.ToLower(answer) {
		case "":
			if outcomes[index].HasSelection {
				outcomes[index].NeedsReview = false
				outcomes[index].ReviewReason = music2bb.ReviewNone
				if saveErr := session.recordDecision(outcomes[index], false); saveErr != nil {
					fmt.Fprintf(a.IO.Err, "保存人工决定失败: %v\n", saveErr)
				}
				break
			}
		case "s":
			manual := a.manualMatch(ctx, session, outcomes[index].Song, observer)
			if manual.HasSelection {
				manual.NeedsReview = false
				manual.ReviewReason = music2bb.ReviewNone
				outcomes[index] = manual
				break
			}
		case "x":
			outcomes[index].Video = nil
			outcomes[index].HasSelection = false
			outcomes[index].NeedsReview = false
			outcomes[index].ReviewReason = music2bb.ReviewNone
			outcomes[index].SearchStatus = music2bb.SearchStatusCompleted
			if saveErr := session.recordDecision(outcomes[index], true); saveErr != nil {
				fmt.Fprintf(a.IO.Err, "保存跳过决定失败: %v\n", saveErr)
			}
			break
		default:
			fmt.Fprintln(a.IO.Err, "无效选择；每首待审歌曲必须选择或跳过")
			continue
		}
		if !outcomes[index].NeedsReview {
			break
		}
	}
}

func (a *App) printOrderedMatchSummary(outcomes []music2bb.MatchResult, mode music2bb.MatchMode, profile music2bb.KeywordProfile) {
	units := buildMatchReviewUnits(outcomes, mode, profile)
	for unitIndex, unit := range units {
		if unit.grouped() {
			first := outcomes[unit.Members[0]]
			fmt.Fprintf(a.IO.Out, "[组 %d/%d] ✓ %d 首曲目 → %s (%s)\n", unitIndex+1, len(units), len(unit.Members), first.Video.Title, first.Video.BVID)
			for _, index := range unit.Members {
				fmt.Fprintf(a.IO.Out, "  - [%d/%d] %s\n", index+1, len(outcomes), outcomes[index].Song.Name)
			}
			continue
		}
		index := unit.Members[0]
		outcome := outcomes[index]
		switch {
		case outcome.HasSelection && outcome.Video != nil:
			fmt.Fprintf(a.IO.Out, "[%d/%d] ✓ %s → %s\n", index+1, len(outcomes), outcome.Song.Name, outcome.Video.Title)
		case outcome.NeedsReview:
			fmt.Fprintf(a.IO.Out, "[%d/%d] ! %s（%s）\n", index+1, len(outcomes), outcome.Song.Name, outcomeReviewText(outcome))
		default:
			fmt.Fprintf(a.IO.Out, "[%d/%d] - %s（已跳过）\n", index+1, len(outcomes), outcome.Song.Name)
		}
	}
}

func (o convertOptions) matchMode() music2bb.MatchMode {
	if o.classical {
		return music2bb.MatchModeClassical
	}
	return music2bb.MatchModeStandard
}

func hasRequiredReviews(outcomes []music2bb.MatchResult) bool {
	for _, outcome := range outcomes {
		if outcome.NeedsReview {
			return true
		}
	}
	return false
}

var errFavoriteSelectionCancelled = errors.New("collection selection cancelled")

func (a *App) selectCollection(ctx context.Context, session *conversionSession, selector string) (music2bb.TargetCollection, error) {
	for {
		collections, err := session.collections(ctx)
		if err != nil {
			if !a.IO.Interactive {
				return music2bb.TargetCollection{}, err
			}
			fmt.Fprintf(a.IO.Err, "获取收藏夹失败: %v\n", err)
			answer, askErr := a.ask("重试获取收藏夹? [Y/n] ")
			if askErr != nil || strings.EqualFold(answer, "n") {
				return music2bb.TargetCollection{}, err
			}
			continue
		}
		if selector != "" {
			for _, collection := range collections {
				if collection.ID == selector {
					return collection, nil
				}
			}
			matches := make([]music2bb.TargetCollection, 0, 1)
			for _, collection := range collections {
				if collection.Title == selector {
					matches = append(matches, collection)
				}
			}
			if len(matches) == 1 {
				return matches[0], nil
			}
			if len(matches) > 1 {
				return music2bb.TargetCollection{}, &music2bb.Error{Category: music2bb.ErrorInvalidInput, Operation: "select collection", Message: "多个集合使用该名称；请改用集合 ID"}
			}
			if !a.IO.Interactive {
				return music2bb.TargetCollection{}, &music2bb.Error{Category: music2bb.ErrorInvalidInput, Operation: "select collection", Message: "未找到指定集合"}
			}
			fmt.Fprintf(a.IO.Err, "未找到收藏夹「%s」，请重新选择\n", selector)
			selector = ""
		}
		if !a.IO.Interactive {
			return music2bb.TargetCollection{}, &music2bb.Error{Category: music2bb.ErrorInvalidInput, Operation: "select collection", Message: "非交互模式需要 --collection（Bilibili 也可使用 --favorite）"}
		}
		sort.Slice(collections, func(i, j int) bool { return collections[i].ID < collections[j].ID })
		fmt.Fprintln(a.IO.Out, "0. 新建收藏夹")
		for index, collection := range collections {
			fmt.Fprintf(a.IO.Out, "%d. %s (%d)\n", index+1, collection.Title, collection.ItemCount)
		}
		choice, askErr := a.ask("选择收藏夹序号（q 取消）: ")
		if askErr != nil || strings.EqualFold(choice, "q") {
			return music2bb.TargetCollection{}, errFavoriteSelectionCancelled
		}
		selected, parseErr := strconv.Atoi(choice)
		if parseErr != nil || selected < 0 || selected > len(collections) {
			fmt.Fprintln(a.IO.Err, "无效收藏夹序号，请重新选择")
			continue
		}
		if selected == 0 {
			collection, created, createErr := a.createCollectionInline(ctx, session)
			if createErr != nil {
				fmt.Fprintf(a.IO.Err, "创建收藏夹失败: %v\n", createErr)
				continue
			}
			if created {
				return collection, nil
			}
			continue
		}
		return collections[selected-1], nil
	}
}

func (a *App) createCollectionInline(ctx context.Context, session *conversionSession) (music2bb.TargetCollection, bool, error) {
	title, err := a.ask("收藏夹名称（留空返回）: ")
	if err != nil || title == "" {
		return music2bb.TargetCollection{}, false, nil
	}
	intro, err := a.ask("简介（可留空）: ")
	if err != nil {
		return music2bb.TargetCollection{}, false, err
	}
	publicAnswer, err := a.ask("设为公开可见? [y/N] ")
	if err != nil {
		return music2bb.TargetCollection{}, false, err
	}
	privacy := music2bb.CollectionPrivacyPrivate
	if strings.EqualFold(publicAnswer, "y") {
		privacy = music2bb.CollectionPrivacyPublic
	}
	collection, err := session.createCollection(ctx, music2bb.CreateCollectionRequest{
		Title: strings.TrimSpace(title), Intro: intro, Private: privacy == music2bb.CollectionPrivacyPrivate, Privacy: privacy,
	})
	if err != nil {
		return music2bb.TargetCollection{}, false, err
	}
	fmt.Fprintf(a.IO.Out, "已创建收藏夹「%s」\n", collection.Title)
	return collection, true, nil
}
