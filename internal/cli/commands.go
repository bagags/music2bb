package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"time"

	music2bb "github.com/bagags/music2bb-go"
)

func (a *App) runLogin(ctx context.Context, args []string) int {
	set := newFlagSet("login", a.IO.Err)
	allowQR := true
	noQR := false
	var configDir string
	target := music2bb.TargetBilibili
	set.Var((*targetPlatformValue)(&target), "target", "目标平台")
	set.BoolVar(&allowQR, "qr-login", true, "允许扫码登录")
	set.BoolVar(&noQR, "no-qr-login", false, "禁止扫码登录")
	set.StringVar(&configDir, "config-dir", "", "配置目录")
	if err := set.Parse(interspersed(args, map[string]bool{"--config-dir": true, "--target": true})); err != nil {
		if err == flag.ErrHelp {
			return ExitSuccess
		}
		return ExitInvalidInput
	}
	if set.NArg() != 0 {
		return ExitInvalidInput
	}
	if noQR {
		allowQR = false
	}
	if target != music2bb.TargetBilibili && target != music2bb.TargetYouTube {
		fmt.Fprintf(a.IO.Err, "未知目标平台: %s\n", target)
		return ExitInvalidInput
	}
	var accountName string
	var err error
	if target == music2bb.TargetBilibili {
		var account music2bb.Account
		account, err = a.Backend.LoginWithOptions(ctx, music2bb.LoginOptions{UseStoredCookies: true, AllowQR: allowQR, Timeout: 3 * time.Minute}, a.observer(false))
		accountName = account.Name
	} else if provider, ok := a.Backend.(interface {
		Target(music2bb.TargetPlatform) (*music2bb.Target, error)
	}); ok {
		var handle *music2bb.Target
		if handle, err = provider.Target(target); err == nil {
			var account music2bb.TargetAccount
			account, err = handle.LoginWithTargetOptions(ctx, music2bb.TargetLoginOptions{UseStoredCredentials: true, Interactive: allowQR, Timeout: 3 * time.Minute}, a.observer(false))
			accountName = account.Name
		}
	} else {
		err = &music2bb.Error{Category: music2bb.ErrorUnsupported, Operation: "login", Platform: target, Message: "backend does not expose target APIs"}
	}
	if err != nil {
		fmt.Fprintf(a.IO.Err, "登录失败: %v\n", err)
		return exitFor(err)
	}
	fmt.Fprintf(a.IO.Out, "登录成功: %s\n", accountName)
	return ExitSuccess
}

func (a *App) runLogout(ctx context.Context, args []string) int {
	set := newFlagSet("logout", a.IO.Err)
	var configDir string
	target := music2bb.TargetBilibili
	set.Var((*targetPlatformValue)(&target), "target", "目标平台")
	set.StringVar(&configDir, "config-dir", "", "配置目录")
	if err := set.Parse(interspersed(args, map[string]bool{"--config-dir": true, "--target": true})); err != nil {
		if err == flag.ErrHelp {
			return ExitSuccess
		}
		return ExitInvalidInput
	}
	if set.NArg() != 0 {
		fmt.Fprintln(a.IO.Err, "用法: music2bb logout")
		return ExitInvalidInput
	}
	if target != music2bb.TargetBilibili && target != music2bb.TargetYouTube {
		fmt.Fprintf(a.IO.Err, "未知目标平台: %s\n", target)
		return ExitInvalidInput
	}
	var err error
	if target == music2bb.TargetBilibili {
		err = a.Backend.Logout(ctx)
	} else if provider, ok := a.Backend.(interface {
		Target(music2bb.TargetPlatform) (*music2bb.Target, error)
	}); ok {
		var handle *music2bb.Target
		if handle, err = provider.Target(target); err == nil {
			err = handle.Logout(ctx)
		}
	} else {
		err = &music2bb.Error{Category: music2bb.ErrorUnsupported, Operation: "logout", Platform: target, Message: "backend does not expose target APIs"}
	}
	if err != nil {
		fmt.Fprintf(a.IO.Err, "退出登录失败: %v\n", err)
		return exitFor(err)
	}
	if target == music2bb.TargetYouTube {
		fmt.Fprintln(a.IO.Out, "已退出登录（本地 OAuth 凭据已清除；Google 授权未撤销）")
	} else {
		fmt.Fprintln(a.IO.Out, "已退出登录（本地 Cookie 已清除）")
	}
	return ExitSuccess
}

func (a *App) runFavorites(ctx context.Context, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(a.IO.Err, "用法: music2bb favorites list|create")
		return ExitInvalidInput
	}
	if _, err := a.Backend.LoginWithOptions(ctx, music2bb.LoginOptions{UseStoredCookies: true, AllowQR: a.IO.Interactive}, a.observer(false)); err != nil {
		fmt.Fprintf(a.IO.Err, "登录失败: %v\n", err)
		return exitFor(err)
	}
	switch args[0] {
	case "list":
		set := newFlagSet("favorites list", a.IO.Err)
		var configDir string
		set.StringVar(&configDir, "config-dir", "", "配置目录")
		if err := set.Parse(interspersed(args[1:], map[string]bool{"--config-dir": true})); err != nil {
			if err == flag.ErrHelp {
				return ExitSuccess
			}
			return ExitInvalidInput
		}
		favorites, err := a.Backend.ListFavorites(ctx)
		if err != nil {
			fmt.Fprintf(a.IO.Err, "获取收藏夹失败: %v\n", err)
			return exitFor(err)
		}
		for _, favorite := range favorites {
			fmt.Fprintf(a.IO.Out, "%d\t%s\t%d\n", favorite.ID, favorite.Title, favorite.MediaCount)
		}
		return ExitSuccess
	case "create":
		set := newFlagSet("favorites create", a.IO.Err)
		var intro, configDir string
		var public bool
		set.StringVar(&intro, "intro", "", "收藏夹简介")
		set.BoolVar(&public, "public", false, "设为公开可见")
		set.StringVar(&configDir, "config-dir", "", "配置目录")
		values := map[string]bool{"--intro": true, "--config-dir": true}
		if err := set.Parse(interspersed(args[1:], values)); err != nil {
			if err == flag.ErrHelp {
				return ExitSuccess
			}
			return ExitInvalidInput
		}
		if set.NArg() != 1 || strings.TrimSpace(set.Arg(0)) == "" {
			fmt.Fprintln(a.IO.Err, "用法: music2bb favorites create <name> [--intro TEXT] [--public]")
			return ExitInvalidInput
		}
		favorite, err := a.Backend.CreateFavorite(ctx, music2bb.CreateFavoriteRequest{Title: strings.TrimSpace(set.Arg(0)), Intro: intro, Private: !public})
		if err != nil {
			fmt.Fprintf(a.IO.Err, "创建收藏夹失败: %v\n", err)
			return exitFor(err)
		}
		fmt.Fprintf(a.IO.Out, "%d\t%s\n", favorite.ID, favorite.Title)
		return ExitSuccess
	default:
		fmt.Fprintf(a.IO.Err, "未知 favorites 子命令: %s\n", args[0])
		return ExitInvalidInput
	}
}

func (a *App) runCollections(ctx context.Context, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(a.IO.Err, "用法: music2bb collections list|create [--target bilibili]")
		return ExitInvalidInput
	}
	set := newFlagSet("collections "+args[0], a.IO.Err)
	target := music2bb.TargetBilibili
	var intro, configDir, privacyValue string
	var public bool
	set.Var((*targetPlatformValue)(&target), "target", "目标平台")
	set.StringVar(&configDir, "config-dir", "", "配置目录")
	if args[0] == "create" {
		set.StringVar(&intro, "intro", "", "集合简介")
		set.BoolVar(&public, "public", false, "设为公开可见")
		set.StringVar(&privacyValue, "privacy", "", "private|public|unlisted")
	}
	values := map[string]bool{"--target": true, "--config-dir": true, "--intro": true, "--privacy": true}
	if err := set.Parse(interspersed(args[1:], values)); err != nil {
		if err == flag.ErrHelp {
			return ExitSuccess
		}
		return ExitInvalidInput
	}
	if target != music2bb.TargetBilibili && target != music2bb.TargetYouTube {
		fmt.Fprintf(a.IO.Err, "未知目标平台: %s\n", target)
		return ExitInvalidInput
	}
	privacy := music2bb.CollectionPrivacy(privacyValue)
	if args[0] == "create" {
		if privacy == "" {
			privacy = music2bb.CollectionPrivacyPrivate
			if public {
				privacy = music2bb.CollectionPrivacyPublic
			}
		}
		if privacy != music2bb.CollectionPrivacyPrivate && privacy != music2bb.CollectionPrivacyPublic && privacy != music2bb.CollectionPrivacyUnlisted {
			fmt.Fprintln(a.IO.Err, "--privacy 必须是 private、public 或 unlisted")
			return ExitInvalidInput
		}
		if public && privacy != music2bb.CollectionPrivacyPublic {
			fmt.Fprintln(a.IO.Err, "--public 与非 public 的 --privacy 冲突")
			return ExitInvalidInput
		}
	}
	provider, hasTargets := a.Backend.(interface {
		Target(music2bb.TargetPlatform) (*music2bb.Target, error)
	})
	var handle *music2bb.Target
	var err error
	if hasTargets {
		handle, err = provider.Target(target)
	}
	if err != nil {
		fmt.Fprintf(a.IO.Err, "目标不可用: %v\n", err)
		return exitFor(err)
	}
	if target == music2bb.TargetBilibili && handle == nil {
		_, err = a.Backend.LoginWithOptions(ctx, music2bb.LoginOptions{UseStoredCookies: true, AllowQR: a.IO.Interactive}, a.observer(false))
	} else if handle != nil {
		_, err = handle.LoginWithTargetOptions(ctx, music2bb.TargetLoginOptions{UseStoredCredentials: true, Interactive: a.IO.Interactive}, a.observer(false))
	} else {
		err = &music2bb.Error{Category: music2bb.ErrorUnsupported, Operation: "collections", Platform: target, Message: "backend does not expose target APIs"}
	}
	if err != nil {
		fmt.Fprintf(a.IO.Err, "登录失败: %v\n", err)
		return exitFor(err)
	}
	switch args[0] {
	case "list":
		if set.NArg() != 0 {
			return ExitInvalidInput
		}
		if handle != nil {
			collections, err := handle.ListCollections(ctx)
			if err != nil {
				fmt.Fprintf(a.IO.Err, "获取集合失败: %v\n", err)
				return exitFor(err)
			}
			for _, collection := range collections {
				fmt.Fprintf(a.IO.Out, "%s\t%s\t%d\n", collection.ID, collection.Title, collection.ItemCount)
			}
			return ExitSuccess
		}
		favorites, err := a.Backend.ListFavorites(ctx)
		if err != nil {
			fmt.Fprintf(a.IO.Err, "获取集合失败: %v\n", err)
			return exitFor(err)
		}
		for _, favorite := range favorites {
			fmt.Fprintf(a.IO.Out, "%d\t%s\t%d\n", favorite.ID, favorite.Title, favorite.MediaCount)
		}
		return ExitSuccess
	case "create":
		if set.NArg() != 1 || strings.TrimSpace(set.Arg(0)) == "" {
			fmt.Fprintln(a.IO.Err, "用法: music2bb collections create <name> [--target bilibili] [--intro TEXT] [--public]")
			return ExitInvalidInput
		}
		if handle != nil {
			collection, err := handle.CreateCollection(ctx, music2bb.CreateCollectionRequest{Title: strings.TrimSpace(set.Arg(0)), Intro: intro, Private: privacy == music2bb.CollectionPrivacyPrivate, Privacy: privacy})
			if err != nil {
				fmt.Fprintf(a.IO.Err, "创建集合失败: %v\n", err)
				return exitFor(err)
			}
			fmt.Fprintf(a.IO.Out, "%s\t%s\n", collection.ID, collection.Title)
			return ExitSuccess
		}
		favorite, err := a.Backend.CreateFavorite(ctx, music2bb.CreateFavoriteRequest{Title: strings.TrimSpace(set.Arg(0)), Intro: intro, Private: !public})
		if err != nil {
			fmt.Fprintf(a.IO.Err, "创建集合失败: %v\n", err)
			return exitFor(err)
		}
		fmt.Fprintf(a.IO.Out, "%d\t%s\n", favorite.ID, favorite.Title)
		return ExitSuccess
	default:
		fmt.Fprintf(a.IO.Err, "未知 collections 子命令: %s\n", args[0])
		return ExitInvalidInput
	}
}

func (a *App) runBrowser(ctx context.Context, args []string) int {
	filtered := make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		if (args[index] == "--config-dir" || args[index] == "--browser-executable") && index+1 < len(args) {
			index++
			continue
		}
		if strings.HasPrefix(args[index], "--config-dir=") || strings.HasPrefix(args[index], "--browser-executable=") {
			continue
		}
		filtered = append(filtered, args[index])
	}
	if len(filtered) != 1 || a.Browser == nil {
		fmt.Fprintln(a.IO.Err, "用法: music2bb browser install|status|clear")
		return ExitInvalidInput
	}
	switch filtered[0] {
	case "status":
		status, err := a.Browser.Status(ctx)
		if err != nil {
			fmt.Fprintf(a.IO.Err, "浏览器状态读取失败: %v\n", err)
			return ExitInternal
		}
		if !status.Installed {
			fmt.Fprintf(a.IO.Out, "not installed\t%s\n", browserProvenance(status))
			return ExitSuccess
		}
		fmt.Fprintf(a.IO.Out, "installed\tsource=%s\t%s\tverified=%t\tpath=%s\n", status.Source, browserProvenance(status), status.Verified, status.ExecutablePath)
		return ExitSuccess
	case "install":
		allow := true // The explicit install command is non-interactive approval.
		status, _ := a.Browser.Status(ctx)
		if status.Source == music2bb.BrowserSourceSystem && status.Installed {
			status, err := a.Browser.Install(ctx, false)
			if err != nil {
				fmt.Fprintf(a.IO.Err, "浏览器检查失败: %v\n", err)
				return ExitExtraction
			}
			fmt.Fprintf(a.IO.Out, "installed\tsource=%s\t%s\tverified=%t\tpath=%s\n", status.Source, browserProvenance(status), status.Verified, status.ExecutablePath)
			return ExitSuccess
		}
		size := browserDownloadSize(status)
		fmt.Fprintf(a.IO.Out, "Chromium 下载%s，完成后会校验 SHA-256。\n", size)
		if a.IO.Interactive {
			prompt := fmt.Sprintf("将下载经过校验的 Chromium（%s），继续? [y/N] ", size)
			answer, _ := a.ask(prompt)
			allow = strings.EqualFold(answer, "y")
		}
		if !allow {
			fmt.Fprintln(a.IO.Err, "浏览器安装需要交互式确认")
			return ExitInvalidInput
		}
		status, err := a.Browser.Install(ctx, true)
		if err != nil {
			fmt.Fprintf(a.IO.Err, "浏览器安装失败: %v\n", err)
			return ExitExtraction
		}
		fmt.Fprintf(a.IO.Out, "installed\tsource=%s\t%s\tverified=%t\tpath=%s\n", status.Source, browserProvenance(status), status.Verified, status.ExecutablePath)
		return ExitSuccess
	case "clear":
		if err := a.Browser.Clear(ctx); err != nil {
			fmt.Fprintf(a.IO.Err, "清理浏览器失败: %v\n", err)
			return ExitInternal
		}
		fmt.Fprintln(a.IO.Out, "cleared")
		return ExitSuccess
	default:
		return ExitInvalidInput
	}
}

func browserProvenance(status music2bb.BrowserStatus) string {
	version := status.Version
	if version == "" {
		version = "unknown"
	}
	commit := status.ChromiumCommit
	if commit == "" {
		commit = "unknown"
	}
	return fmt.Sprintf("version=%s\trevision=%d\tcommit=%s", version, status.Revision, commit)
}

func browserDownloadSize(status music2bb.BrowserStatus) string {
	if status.ApproxBytes <= 0 {
		return "约 170–345 MB"
	}
	megabytes := (status.ApproxBytes + 999_999) / 1_000_000
	return fmt.Sprintf("约 %d MB", megabytes)
}
