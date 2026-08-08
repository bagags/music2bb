package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// ProfileRecord is the CLI-facing description of one stored profile.
type ProfileRecord struct {
	Name            string
	Path            string
	Default         bool
	Valid           bool
	ValidationError string
}

// ProfileStore owns validated profile filesystem operations for the CLI.
type ProfileStore interface {
	List() ([]ProfileRecord, error)
	Import(sourcePath, name string, force bool) (ProfileRecord, error)
	Export(name, destination string, force bool) (ProfileRecord, error)
}

// ProfileStoreError preserves whether a profile operation failure came from
// user input when crossing the CLI/backend boundary.
type ProfileStoreError struct {
	InvalidInput bool
	Err          error
}

func (e *ProfileStoreError) Error() string { return e.Err.Error() }
func (e *ProfileStoreError) Unwrap() error { return e.Err }

func (a *App) runProfiles(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(a.IO.Err, "用法: music2bb profiles list|import|export")
		return ExitInvalidInput
	}
	if a.Profiles == nil {
		fmt.Fprintln(a.IO.Err, "profile 管理失败: 后端不支持 profile 文件操作")
		return ExitInternal
	}
	switch args[0] {
	case "list":
		return a.runProfilesList(args[1:])
	case "import":
		return a.runProfilesImport(args[1:])
	case "export":
		return a.runProfilesExport(args[1:])
	default:
		fmt.Fprintf(a.IO.Err, "未知 profiles 子命令: %s\n", args[0])
		return ExitInvalidInput
	}
}

func (a *App) runProfilesList(args []string) int {
	set := newFlagSet("profiles list", a.IO.Err)
	var configDir string
	set.StringVar(&configDir, "config-dir", "", "配置目录")
	if err := set.Parse(interspersed(args, map[string]bool{"--config-dir": true})); err != nil {
		if err == flag.ErrHelp {
			return ExitSuccess
		}
		return ExitInvalidInput
	}
	if set.NArg() != 0 {
		fmt.Fprintln(a.IO.Err, "用法: music2bb profiles list [--config-dir DIR]")
		return ExitInvalidInput
	}
	profiles, err := a.Profiles.List()
	if err != nil {
		fmt.Fprintf(a.IO.Err, "profile 列表读取失败: %v\n", err)
		return ExitInternal
	}
	fmt.Fprintln(a.IO.Out, "NAME\tSTATUS\tDEFAULT\tPATH")
	for _, profile := range profiles {
		status := "valid"
		if !profile.Valid {
			status = "invalid: " + strings.Join(strings.Fields(profile.ValidationError), " ")
		}
		defaultMarker := "no"
		if profile.Default {
			defaultMarker = "yes"
		}
		fmt.Fprintf(a.IO.Out, "%s\t%s\t%s\t%s\n",
			profileListField(profile.Name), profileListField(status), defaultMarker, profileListField(profile.Path))
	}
	return ExitSuccess
}

func profileListField(value string) string {
	replacer := strings.NewReplacer("\t", " ", "\r", " ", "\n", " ")
	return replacer.Replace(value)
}

func (a *App) runProfilesImport(args []string) int {
	set := newFlagSet("profiles import", a.IO.Err)
	var name, configDir string
	var force bool
	set.StringVar(&name, "name", "", "导入后的 profile 名称（不含 .toml）")
	set.BoolVar(&force, "force", false, "替换同名 profile")
	set.StringVar(&configDir, "config-dir", "", "配置目录")
	values := map[string]bool{"--name": true, "--config-dir": true}
	if err := set.Parse(interspersed(args, values)); err != nil {
		if err == flag.ErrHelp {
			return ExitSuccess
		}
		return ExitInvalidInput
	}
	if set.NArg() != 1 {
		fmt.Fprintln(a.IO.Err, "用法: music2bb profiles import FILE [--name NAME] [--force] [--config-dir DIR]")
		return ExitInvalidInput
	}
	profile, err := a.Profiles.Import(set.Arg(0), name, force)
	if err != nil {
		fmt.Fprintf(a.IO.Err, "profile 导入失败: %v\n", err)
		return profileOperationExit(err)
	}
	fmt.Fprintf(a.IO.Out, "imported\t%s\t%s\n", profile.Name, profile.Path)
	return ExitSuccess
}

func (a *App) runProfilesExport(args []string) int {
	set := newFlagSet("profiles export", a.IO.Err)
	var output, configDir string
	var force bool
	set.StringVar(&output, "output", "", "导出文件路径")
	set.StringVar(&output, "o", "", "导出文件路径")
	set.BoolVar(&force, "force", false, "替换已有导出文件")
	set.StringVar(&configDir, "config-dir", "", "配置目录")
	values := map[string]bool{"--output": true, "-o": true, "--config-dir": true}
	if err := set.Parse(interspersed(args, values)); err != nil {
		if err == flag.ErrHelp {
			return ExitSuccess
		}
		return ExitInvalidInput
	}
	if set.NArg() != 1 {
		fmt.Fprintln(a.IO.Err, "用法: music2bb profiles export NAME [--output FILE] [--force] [--config-dir DIR]")
		return ExitInvalidInput
	}
	if output == "" {
		downloads, err := a.downloadsDir()
		if err != nil {
			fmt.Fprintf(a.IO.Err, "下载目录读取失败: %v\n", err)
			return ExitInternal
		}
		output = filepath.Join(downloads, set.Arg(0)+".toml")
	}
	profile, err := a.Profiles.Export(set.Arg(0), output, force)
	if err != nil {
		fmt.Fprintf(a.IO.Err, "profile 导出失败: %v\n", err)
		return profileOperationExit(err)
	}
	fmt.Fprintf(a.IO.Out, "exported\t%s\t%s\n", profile.Name, profile.Path)
	return ExitSuccess
}

func profileOperationExit(err error) int {
	var storeError *ProfileStoreError
	if errors.As(err, &storeError) && storeError.InvalidInput {
		return ExitInvalidInput
	}
	return ExitInternal
}

func defaultDownloadsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return resolveDownloadsDir(runtime.GOOS, home, os.Getenv, os.ReadFile), nil
}

func resolveDownloadsDir(goos, home string, getenv func(string) string, readFile func(string) ([]byte, error)) string {
	fallback := filepath.Join(home, "Downloads")
	if goos != "linux" {
		return fallback
	}
	if path, ok := expandXDGUserDir(getenv("XDG_DOWNLOAD_DIR"), home); ok {
		return path
	}
	configHome := strings.TrimSpace(getenv("XDG_CONFIG_HOME"))
	if configHome == "" || !filepath.IsAbs(configHome) {
		configHome = filepath.Join(home, ".config")
	}
	payload, err := readFile(filepath.Join(configHome, "user-dirs.dirs"))
	if err != nil {
		return fallback
	}
	for _, line := range strings.Split(string(payload), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "XDG_DOWNLOAD_DIR=") {
			if path, ok := expandXDGUserDir(strings.TrimPrefix(line, "XDG_DOWNLOAD_DIR="), home); ok {
				return path
			}
			break
		}
	}
	return fallback
}

func expandXDGUserDir(raw, home string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if strings.HasPrefix(raw, `"`) && strings.HasSuffix(raw, `"`) {
		unquoted, err := strconv.Unquote(raw)
		if err != nil {
			return "", false
		}
		raw = unquoted
	}
	switch {
	case raw == "$HOME" || raw == "${HOME}":
		raw = home
	case strings.HasPrefix(raw, "$HOME/"):
		raw = filepath.Join(home, strings.TrimPrefix(raw, "$HOME/"))
	case strings.HasPrefix(raw, "${HOME}/"):
		raw = filepath.Join(home, strings.TrimPrefix(raw, "${HOME}/"))
	}
	if !filepath.IsAbs(raw) || strings.Contains(raw, "$") {
		return "", false
	}
	return filepath.Clean(raw), true
}
