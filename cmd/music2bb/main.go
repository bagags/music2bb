package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	music2bb "github.com/bagags/music2bb-go"
	"github.com/bagags/music2bb-go/internal/cli"
	"github.com/bagags/music2bb-go/internal/selfupdate"
	"golang.org/x/term"
)

var (
	version = "dev"
	commit  = "unknown"
	date    = "unknown"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	oauthClientJSON, err := readYouTubeOAuthClient(os.Getenv("MUSIC2BB_YOUTUBE_OAUTH_CLIENT_FILE"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "初始化失败: %v\n", err)
		return cli.ExitInvalidInput
	}
	engine, err := music2bb.New(music2bb.Config{
		ConfigDir: cli.ExtractConfigDir(args),
		Browser:   music2bb.BrowserOptions{ExecutablePath: cli.ExtractBrowserExecutable(args)},
		YouTube:   music2bb.YouTubeConfig{APIKey: os.Getenv("MUSIC2BB_YOUTUBE_API_KEY"), OAuthClientJSON: oauthClientJSON},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "初始化失败: %v\n", err)
		if music2bb.CategoryOf(err) == music2bb.ErrorInvalidInput {
			return cli.ExitInvalidInput
		}
		return cli.ExitInternal
	}
	defer engine.Close()
	configDir, cacheDir := engine.PersistentStatePaths()
	profiles, err := newCLIProfileStore(configDir, cacheDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "初始化 profile 管理失败: %v\n", err)
		return cli.ExitInternal
	}

	application := &cli.App{
		Backend:  engine,
		Browser:  engine.Browser(),
		Updater:  selfupdate.New(version),
		Profiles: profiles,
		IO: cli.IO{
			In:          os.Stdin,
			Out:         os.Stdout,
			Err:         os.Stderr,
			Interactive: term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())),
		},
		Version: versionString(),
	}
	return application.Run(ctx, args)
}

func readYouTubeOAuthClient(path string) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	payload, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 MUSIC2BB_YOUTUBE_OAUTH_CLIENT_FILE: %w", err)
	}
	return payload, nil
}

func versionString() string {
	if version == "dev" {
		return "music2bb dev"
	}
	return fmt.Sprintf("music2bb %s (commit %s, built %s)", version, commit, date)
}
