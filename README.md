# music2bb

将在线歌单转换为 Bilibili 收藏夹或 YouTube 播放列表的 Go 项目，命令行程序名为 `music2bb`。它会自动识别歌单来源、解析歌曲，并在所选输出平台搜索、评分和审核视频，再把确认结果写入目标集合。

本仓库最初 fork 自 [`gguage/music-to-bb`](https://github.com/gguage/music-to-bb)，此后以 `music2bb` 名称独立延续开发。

> [!IMPORTANT]
> music2bb 是独立开发的非官方开源项目，与 Apple、Apple Music、酷狗音乐、
> Bilibili（哔哩哔哩）、Google、YouTube 或其他被引用的第三方无隶属关系，也未获得其认可或背书。
> 本项目仅用于个人互操作及迁移用户自行选择的歌单，不是内容获取工具。程序不
> 下载、上传、托管或解密任何音视频媒体内容；“转换”仅处理歌单和视频元数据及
> 标识符，并将用户选定的已有视频标识符加入其 Bilibili 收藏夹或 YouTube 播放列表。完整声明见
> [`DISCLAIMER.md`](DISCLAIMER.md)。

## 功能

- 自动识别歌单来源，优先使用已注册的来源优化；HTTP 解析失败或不完整时自动通知并切换到受控 Chromium
- 保留酷狗直连 API、页面 JSON、分页、签名和歌曲清理优化
- 解析用户提供的 Apple Music 公开分享歌单页面及其中的公开元数据，无需 Apple 账号登录
- 匿名优先的 Bilibili 搜索、隔离的设备 Cookie/账号 Cookie、WBI 签名和按需扫码登录
- 使用用户自有 Google Cloud 项目的 YouTube 搜索、桌面 OAuth 登录及 private/public/unlisted 播放列表写入
- 标题、歌手、个人偏好、热度和 UP 主五项权重综合评分
- 默认 2 个 worker、2 requests/s、每曲 4 次远程请求预算，保持输入与结果顺序
- 七天搜索缓存、歌单 checkpoint、跨歌单人工决定和幂等收藏夹写入恢复
- 终端中自动启动覆盖登录、解析、匹配、审核、收藏夹、确认、写入和回执的全屏工作区
- 平衡式分阶段匹配、可解释审核原因、完全手动匹配和候选覆盖
- 可取消操作、稳定退出码、结构化部分失败结果
- 模块根包 `music2bb` 提供无终端依赖、可注入、适合未来 Go GUI 的公共 API

## 安装

macOS 或 Linux 使用一行命令安装：

```bash
curl -fsSL https://github.com/bagags/music2bb-go/releases/latest/download/install.sh | sh
```

Windows PowerShell 使用：

```powershell
irm https://github.com/bagags/music2bb-go/releases/latest/download/install.ps1 | iex
```

安装器自动识别 amd64/arm64，下载对应的 GitHub Release，校验随附的 SHA-256 后再安装。macOS/Linux 默认安装到 `~/.local/bin`，并在需要时把该目录加入当前 shell 的启动配置；Windows 默认安装到 `%LOCALAPPDATA%\Programs\music2bb` 并更新用户级 `PATH`。两者均不需要管理员权限。shell 安装后若提示 PATH 已更新，请重新打开终端，之后可在任何目录直接运行 `music2bb`。

也可以从 [GitHub Releases](https://github.com/bagags/music2bb-go/releases) 手动下载与平台对应的压缩包，并使用随附的 `.sha256` 或 `checksums.txt` 校验。压缩包包含不内置浏览器的单文件程序、GPLv3 许可证、非官方与无隶属关系声明、第三方软件声明、完整 Chromium credits、精确来源记录和对应源码信息。直接安装当前源码则使用：

```bash
go install github.com/bagags/music2bb-go/cmd/music2bb@latest
```

本地构建：

```bash
git clone https://github.com/bagags/music2bb-go.git music2bb
cd music2bb
go build -trimpath -o music2bb ./cmd/music2bb
```

支持的发布目标：macOS ARM64/AMD64、Windows ARM64/AMD64、Linux ARM64/AMD64。所有目标都使用 `CGO_ENABLED=0` 构建，编译和打包时不会下载或嵌入 Chromium。

## 原生桌面 GUI

项目现已包含位于 `gui` 的跨平台原生桌面 GUI。它基于 Gio 构建，不启动 Web 服务，也不依赖浏览器界面；歌单导入、Bilibili 匹配与审核、二维码登录、收藏夹写入、浏览器配置和状态管理均可在桌面程序中完成。当前 GUI 明确只支持 Bilibili 输出；YouTube 输出可通过 CLI 和根 Go API 使用。

```powershell
cd gui
go run -ldflags="-H windowsgui" .
```

在 macOS 或 Linux 上运行：

```bash
cd gui
go run .
```

Windows 构建可执行文件：

```powershell
cd gui
go build -trimpath -ldflags="-s -w -H windowsgui" -o dist/music2bb-desktop.exe .
```

如需使用已安装的 Chrome 或 Chromium，而非程序管理的浏览器，可在启动时指定其路径：

```powershell
.\music2bb-desktop.exe --browser-executable "C:\Program Files\Google\Chrome\Application\chrome.exe"
```

## 使用

```text
music2bb convert <playlist-url> [options]
music2bb login
music2bb logout
music2bb favorites list
music2bb favorites create <name> [--intro TEXT] [--public]
music2bb login|logout --target youtube
music2bb collections list --target bilibili|youtube
music2bb collections create <name> --target bilibili|youtube [--privacy private|public|unlisted]
music2bb browser install|status|clear
music2bb cache status
music2bb cache clear --search|--checkpoints|--decisions|--anonymous-identity|--all
music2bb update check
music2bb update
music2bb version
music2bb license
```

检查和安装最新稳定版：

```bash
music2bb update check
music2bb update
```

自更新会重新读取 GitHub Releases、选择当前平台归档并验证 SHA-256。macOS/Linux 以同目录临时文件原子替换当前程序；Windows 下载完成后由临时 PowerShell 进程在当前 `music2bb` 进程退出后完成替换。用户级默认安装可直接自更新；如果手动把程序放进只读或管理员目录，需要先移到用户可写目录。

为兼容旧版 Python 命令，可以省略 `convert`，直接把 HTTP(S) 歌单链接作为第一个参数：

```bash
music2bb 'https://example.com/playlist'
```

首次登录：

```bash
music2bb login
```

YouTube 需要用户自有的 API key 和 Desktop OAuth client；完整的 Google Cloud 配置、配额和状态说明见 [`docs/youtube.md`](docs/youtube.md)。基本流程：

```bash
export MUSIC2BB_YOUTUBE_API_KEY='...'
export MUSIC2BB_YOUTUBE_OAUTH_CLIENT_FILE="$HOME/path/to/client_secret.json"
music2bb login --target youtube
music2bb collections create Music --target youtube --privacy private
music2bb convert '<playlist-url>' --target youtube --collection Music --yes
```

退出登录并清除本地保存的 Bilibili Cookie：

```bash
music2bb logout
```

该命令只清除本机的登录状态，不会远程撤销 Bilibili 会话。

自动转换到指定收藏夹（以下使用酷狗优化来源作为示例）：

```bash
music2bb convert 'https://m.kugou.com/share/zlist.html?specialid=3339907' \
  --favorite Music --yes
```

保留五个候选并逐首审核：

```bash
music2bb convert '<playlist-url>' --top-k 5 --manual-review
```

当标准输入和标准输出都是终端且 `TERM` 不是 `dumb` 时，`convert` 默认进入全屏工作区。左侧始终按歌单顺序显示所有歌曲及文本状态，右侧显示来源元数据、审核原因、候选分数组成、UP 主、时长、BVID 和链接。小于 `80×20` 时改为单窗格，Tab 在前往下一首待审歌曲时同时切换窗格；小于 `40×12` 时保留退出与调整尺寸处理并显示尺寸提示。

审核快捷键：`←/→` 或 `h/l` 切换歌曲，`↑/↓` 或 `k/j` 切换候选，Enter 接受，Tab 前往下一首待审歌曲，`s` 手动搜索，`x` 跳过，`u` 清除选择，`c` 在所有待审歌曲已选择或跳过后继续，`?` 显示完整帮助，`q` 或 Ctrl-C 取消。新建目标收藏夹时 Ctrl-P 切换可见性；YouTube 支持私密、公开和不公开列出。写入期间取消会停止剩余操作并在退出全屏后保留一份包含已成功、失败和跳过数量的回执。

常用选项：

| 选项 | 默认值 | 说明 |
|---|---:|---|
| `--search-pages` | `3` | 每个自适应查询最多搜索页数 |
| `--top-k` | `5` | 为审核保留的有序候选数，不增加请求次数 |
| `--workers` | `2` | 并发匹配数量 |
| `--search-identity` | `auto` | `auto` 匿名优先，或强制 `anonymous`/`session` |
| `--search-budget` | `4` | 每首歌每次运行最多远程搜索请求数 |
| `--target` | `bilibili` | 输出平台：`bilibili` 或 `youtube` |
| `--classical` | `false` | 使用古典作品导向的匹配 mode；默认是 standard mode |
| `--profile` | `default` | 选择 `profiles/<name>.toml` 关键词偏好文件，不含 `.toml` 后缀 |
| `--favorite` | — | 收藏夹 ID 或完整名称 |
| `--collection` | — | 目标集合 ID 或完整名称；YouTube 必须使用此选项 |
| `--yes` | `false` | 跳过最终写入确认 |
| `--browser` | `auto` | `auto`、`never` 或 `always` |
| `--browser-executable` | 自动发现 | 指定 Chromium 或 Google Chrome 可执行文件；优先于环境变量和自动发现 |
| `--manual-review` | `false` | 审核自动匹配候选 |
| `--manual` | `false` | 完全手动选择 |
| `--no-tui` | `false` | 强制使用无 ANSI、按歌单顺序输出的引导式文本界面 |
| `--no-qr-login` | `false` | 禁止自动发起扫码登录 |
| `--fresh` | `false` | 忽略 checkpoint 和人工决定，仍可使用搜索缓存 |
| `--refresh-search` | `false` | 替换搜索缓存并重置匿名设备状态，不清除账号 Cookie |
| `--config-dir` | 系统目录 | 指定便携配置目录 |
| `--verbose`, `-v` | `false` | 输出详细进度 |

管道、CI、屏幕阅读器环境、`TERM=dumb` 或显式 `--no-tui` 会使用相同转换控制器下的文本界面。非交互式写入需要同时指定目标集合（Bilibili 可用 `--favorite`，通用形式为 `--collection`）和 `--yes`；如果仍有无法自动解决的歌曲，则必须改在交互终端中逐首选择或跳过。
新建 Bilibili 收藏夹默认仅自己可见；如需公开收藏夹，请在 `favorites create` 命令中指定 `--public`。

默认搜索先使用独立的匿名设备状态。匿名 Jar 可以接受 Bilibili 下发的 `buvid` 等设备 Cookie，但永远不会从账号 Jar 复制 `SESSDATA`、`bili_jct` 或其他登录状态。这里的“匿名”表示账号状态隔离，不表示网络匿名：IP、设备 Cookie 和平台设备指纹仍可能影响搜索结果或触发 Bilibili 风控。程序不会自动轮换匿名指纹，也不会用轮换或冷却机制规避平台风控。

明确风控时，`auto` 模式只显示一次身份切换汇总并使用已存登录态或扫码继续未完成歌曲；普通超时、网络失败和空结果不会触发登录。登录态再次风控后仍可离线选择或跳过已经取得的候选，但本次运行禁止创建或写入收藏夹。只有所有歌曲都已选择或显式跳过且没有风控 halt 时，写入阶段才会开放。`--verbose` 会额外显示缓存命中、匿名/登录远程请求、完成歌曲、预算消耗和停止原因。

## 持久状态与缓存管理

Bilibili 搜索页面缓存在系统缓存目录的 `search/v1/`；YouTube 丰富化页面缓存在 `search/v2/youtube/`。正常结果有效七天，空结果有效一小时，错误不缓存。新的目标隔离 checkpoint 位于配置目录的 `conversions/v2/<target>/`，跨歌单人工选择/跳过位于 `decisions/v2/<target>/` 且七天后硬过期，并继续读取 v1 隐式 Bilibili 状态。匿名设备状态单独保存在 `cookies/bilibili-anonymous.json`，Bilibili 账号 Cookie 只保存在 `cookies/bilibili.json`；YouTube OAuth token 位于 `credentials/youtube-oauth.json`。

每个成功搜索页、完成歌曲、人工决定和收藏夹逐项回执都会原子保存。恢复时按稳定来源歌曲 ID 对齐，因此歌单重排、增删不会使已有进度错位；同一 checkpoint 对同一目标收藏夹已成功写入的 BVID 不会重复提交。checkpoint 还记录 mode、profile 规范名和原始 TOML 的 SHA-256；任一项变化都会废弃旧自动匹配结果，但保留人工决定和收藏夹写入回执。没有指纹的旧 checkpoint 首次读取时也按不匹配处理。普通搜索缓存损坏时会隔离重建，checkpoint 或人工决定损坏则保留原文件并报错。

```bash
music2bb cache status
music2bb cache clear --search
music2bb cache clear --checkpoints --decisions
music2bb cache clear --anonymous-identity
music2bb cache clear --all
```

`cache status` 和 `cache clear --search` 覆盖公共 `search/` 根目录，因此会同时统计或清除 Bilibili v1 与 YouTube v2 搜索缓存。`cache clear` 只处理显式选择的附加状态；即使使用 `--all` 也不会清除或迁移账号 Cookie。`--refresh-search` 等价于为本次搜索绕过并替换搜索缓存，同时显式重置匿名设备状态；`--fresh` 只忽略转换 checkpoint 和历史人工决定，两者可以组合。

## 匹配配置与审核原因

匹配 mode 决定查询顺序、古典目录解析、权重和自动选择阈值；关键词 profile 只决定个人过滤与偏好规则，两者相互独立。每个候选按标题、歌手、偏好、热度和 UP 主五个分量计算总分。`standard` 是默认 mode，权重依次为 40、25、20、10、5；它先执行包含歌手和已知别名的查询，标题匹配通过且歌手分为 100 时可以提前选择，否则继续聚合纯标题回退。最终选择要求标题分至少为 70、总分至少为 35，且比第二名领先至少 5 分。

`classical` mode 使用 55、10、20、10、5，更强调作品标题并允许不同演奏者或录音。曲名与候选标题包含同一个完整古典作品目录编号（例如 `BWV 1007`、`Hob. XVI:52`），且候选没有明确指向另一个乐章时，标题分提升为 100；编号不同不会扣减原有相似度。明确冲突的单乐章候选仍会保留供人工选择，但标题分被限制在自动选择门槛以下。它始终执行并聚合纯标题回退，不因歌手证据提前结束；最终标题分下限仍为 70，总分下限提高为 45。一般候选仍须领先第二名 5 分，但最终搜索阶段的标题 100 分候选会直接按总分选择最高项。标题不足 100 的相近录音仍以 `ambiguous` 进入审核。可通过 `--classical` 为一次转换启用，不做自动识别或持久化默认。内置目录符号表的来源、版本和解析规则见 [`docs/classical-catalogues.md`](docs/classical-catalogues.md)。

关键词 profile 位于配置目录的 `profiles/`。首次运行只会原子生成 `default.toml`；自定义 profile 由用户手工创建或通过 CLI 导入，并通过 `--profile <name>` 选择，profile 之间不继承。完整 schema、过滤优先级、正则规则和评分公式见 [`docs/keyword-profiles.md`](docs/keyword-profiles.md)。

可通过 CLI 查看、导入和导出完整 TOML profile：

```bash
music2bb profiles list
music2bb profiles import ./classical.toml
music2bb profiles import ./shared.toml --name classical --force
music2bb profiles export classical
music2bb profiles export classical --output ./classical.toml --force
```

`profiles list` 显示规范名称、有效性、默认标记和完整路径，因此不需要先猜测配置目录。导入会在写入前严格校验 TOML 语法、完整 schema、版本、权重和正则表达式；文件名默认作为 profile 名称，也可用 `--name` 覆盖。导入和导出默认拒绝覆盖已有文件，只有显式 `--force` 才会替换。未指定 `--output` 时，导出文件写入系统下载目录：Windows 为 `%USERPROFILE%\Downloads`、macOS 为 `~/Downloads`、Linux 优先使用 XDG 下载目录并回退到 `~/Downloads`。三个命令都接受 `--config-dir`。

在 classical CLI 审核前，同一目录编号但自动结果发生分裂的乐章会先进行作品级对齐；已经一致的作品保持原选择。程序从各乐章保留的候选中寻找至少被两个乐章独立搜到的完整作品视频，优先选择覆盖更多乐章、时长更接近源乐章总时长且平均分更高的候选，再把它应用到该作品的自动结果；人工选择不会被覆盖。随后，至少两首曲目若选择了同一 BVID，且每首标题分均为 100、总分均达到 45，会合并为一个视频组。默认全屏界面可进入组内单独改选；文本界面使用 `--manual-review` 时可一次确认整组或展开逐首调整。匹配汇总同时显示曲目数和唯一视频数，收藏夹写入仍按 BVID 去重。

所有未自动解决的歌曲都必须选择或跳过。公共 `MatchResult.ReviewReason` 会给出 `no_candidates`、`search_failed`、`weak_title`、`artist_unverified` 或 `ambiguous`，全屏和文本界面都会显示对应说明。搜索预算耗尽记录在独立的 `SearchStatus` 中，不会覆盖更具体的审核原因。`--manual` 禁止自动选择；`--manual-review` 保留推荐并要求显式确认，其中合格的 classical 视频组只需确认一次。

## 歌单解析与 Chromium 回退

程序根据原始 HTTP(S) URL 自动识别歌单来源，不需要也不提供 `--provider`。已识别来源会先运行已注册的优化；酷狗优化保留直连 API、页面数据和既有解析顺序，Apple Music 优化读取用户提供的公开分享歌单或专辑页面中的公开元数据，按页面顺序解析曲名、艺人、专辑、时长和声明总数，无需 Apple 账号登录。对于包含多个分组的 Apple Music 专辑，所有属于该专辑的曲目分区会按页面顺序合并；古典曲目还会把结构化作品名与乐章名组合，保留供 `classical` 匹配使用的目录编号。未知来源或没有歌单提取优化的来源，在策略允许时直接使用通用 Chromium 提取。只有来源优化失败、结果为空或少于页面声明总数时才触发浏览器回退；合并时来源优化结果优先，并保留可用的部分歌单。

| `--browser` | 处理方式 |
|---|---|
| `never` | 只运行来源优化；未知或无对应优化的来源返回提取错误，不启动或安装 Chromium |
| `auto` | 先运行来源优化；结果为空或不完整时准备并启动已注入、系统或托管 Chromium，同时输出切换通知 |
| `always` | 预先确保已注入、系统或托管 Chromium 可用，仍先运行来源优化，并仅在结果为空或不完整时启动浏览器 |

浏览器选择顺序在所有平台一致：`BrowserOptions.ExecutablePath`/`--browser-executable`、`MUSIC2BB_BROWSER_EXECUTABLE`、PATH 与常规安装目录中的 Chromium 或 Google Chrome、已经校验的托管副本，最后才是固定归档的下载、校验和安装。不会选择 Edge。显式路径无效时立即失败；自动发现不到系统浏览器时才进入托管路径。系统浏览器会显示为 `source=system`、可用但未经项目校验，并使 `browser install` 成为无下载的成功操作。托管浏览器显示为 `source=managed`，只有归档和可执行文件校验通过才可用。`browser clear` 只删除托管缓存。

HTTP 解析失败或结果不完整且没有系统浏览器时，CLI 会通知用户并自动下载、校验、安装固定归档后重试，不弹出确认；显式执行 `browser install` 时仍会在交互终端确认可能发生的下载。`--browser never` 始终禁止浏览器回退。

```bash
music2bb browser status
music2bb browser install
music2bb browser clear
```

浏览器版本、源码提交、快照修订、对象 generation、发布时间、归档大小、来源和各平台 SHA-256 固定在程序内，也记录在 [`CHROMIUM_PROVENANCE.md`](CHROMIUM_PROVENANCE.md) 中。macOS、Windows 和 Linux AMD64 的五个托管归档直接使用 generation-pinned 官方 Chromium snapshots；Linux ARM64 使用相同 Linux 源码提交的项目构建归档。浏览器 pin 与 music2bb 版本独立，多个 CLI 版本可复用同一套经审计归档。只有 SHA-256 校验通过后才会解压；运行时只接受已记录并重新校验过的托管可执行文件。

## 配置与迁移

默认配置目录：

- macOS：`~/Library/Application Support/music2bb`
- Windows：`%AppData%\music2bb`
- Linux：`$XDG_CONFIG_HOME/music2bb`，未设置时为 `~/.config/music2bb`

首次托管浏览器回退后，解压文件位于系统缓存目录，不在配置目录或发布包中。Linux 使用 `$XDG_CACHE_HOME/music2bb/browser`，未设置时通常为 `~/.cache/music2bb/browser`。托管下载约 170–345 MB，解压后需要更多空间。

关键词配置目录：

| 文件 | 作用 |
|---|---|
| `profiles/default.toml` | 首次运行自动生成的默认完整 profile |
| `profiles/<name>.toml` | 用户手工创建或通过 `profiles import` 导入的独立自定义 profile |

旧 `b.txt`、`w.txt` 和 `w-up.txt` 已完全失效：程序不会读取、迁移或删除它们。旧 `.cookies/bilibili.json` 仍可在首次迁移时原子复制到新 Cookie 目录；不会修改或删除旧文件。Cookie 文件使用仅所有者可读写权限。

新增状态使用附加式版本化 schema，不覆盖或迁移现有账号 Cookie：Bilibili 搜索页位于缓存目录的 `search/v1/`，YouTube 搜索页位于 `search/v2/youtube/`，目标隔离的转换 checkpoint 和人工决定分别位于配置目录的 `conversions/v2/<target>/` 与 `decisions/v2/<target>/`，匿名设备 Cookie 单独位于 `cookies/bilibili-anonymous.json`。损坏的搜索缓存会隔离后重建；损坏的 checkpoint 或人工决定会报错并保留原文件。

## Go 后端

CLI 只通过公共包调用后端：

```go
import music2bb "github.com/bagags/music2bb-go"

engine, err := music2bb.New(music2bb.Config{})
if err != nil {
    return err
}
defer engine.Close()

songs, err := engine.ParsePlaylist(ctx, playlistURL, observer)

custom := music2bb.MatchWeights{Title: 6, Artist: 2, Preference: 2, Popularity: 1}
matches, err := engine.Match(ctx, songs, music2bb.MatchOptions{
    Mode: music2bb.MatchModeClassical,
    Profile: "my-preferences",
    Weights: &custom, // 相对值会被复制并按正数总和归一化
}, observer)
```

模块根包 `music2bb` 暴露上下文感知的登录、解析、匹配、搜索、收藏夹和浏览器操作，以及序列化观察者、类型化错误、审核原因、搜索身份/状态、可注入 `SearchCache` 和测试依赖注入。`StandardMatchWeights`、`ClassicalMatchWeights` 返回内置 mode 预设；`ResolveKeywordProfile` 返回规范名称和原始 TOML 的 SHA-256；`SearchCandidatesWithOptions` 让手动搜索沿用同一 mode/profile。`EventSong.Outcome` 包含完整匹配状态，`EventVideo.WriteReceipt` 可用于逐项持久化收藏夹写入。自定义权重接受任意非负有限相对值，但至少一项必须为正；无效 mode、profile 或权重会在远端请求前返回 `ErrorInvalidInput`。非公开站点协议保留在 `internal` 包中。项目的包职责和依赖方向见 [`docs/architecture.md`](docs/architecture.md)。

## 测试

默认验证：

```bash
go test ./...
go test -race ./...
go vet ./...
```

只读线上 canary：

```bash
MUSIC2BB_TEST_KUGOU_URL='<playlist-url>' \
MUSIC2BB_TEST_APPLE_MUSIC_URL='<apple-music-playlist-or-album-url>' \
MUSIC2BB_TEST_BVID='BV1xx411c7mD' \
MUSIC2BB_TEST_SEARCH_QUERY='贝多芬 第五交响曲' \
MUSIC2BB_TEST_COOKIE_FILE='/path/to/bilibili.json' \
go test -count=1 -tags=live ./internal/kugou ./internal/applemusic ./internal/bilibili
```

可选匿名真实搜索 canary 会先在账号 Jar 中放入哨兵登录 Cookie，再验证所有真实匿名搜索请求都不携带这些 Cookie：

```bash
MUSIC2BB_RUN_ANON_SEARCH_CANARY=1 \
MUSIC2BB_TEST_SEARCH_QUERY='贝多芬 第五交响曲' \
go test -count=1 -tags=live ./internal/bilibili \
  -run TestLiveAnonymousSearchExcludesAccountCookies -v
```

使用已下载的固定 Chromium 归档运行安装、启动和动态页面提取：

```bash
MUSIC2BB_TEST_BROWSER_ARCHIVE='/path/to/chromium.zip' \
go test -count=1 -tags=browser_install ./internal/browser \
  -run TestPinnedArchiveInstallLaunchAndExtraction -v
```

认证 canary 会创建临时私有收藏夹、添加并验证一个视频，然后移除资源并删除收藏夹。它会产生短暂的远端写入，因此需要双重显式启用：

```bash
MUSIC2BB_RUN_AUTH_CANARY=1 \
MUSIC2BB_TEST_COOKIE_FILE='/path/to/bilibili.json' \
MUSIC2BB_TEST_BVID='BV1xx411c7mD' \
go test -count=1 -tags=authenticated ./internal/bilibili \
  -run TestAuthenticatedFavoriteLifecycleCanary -v
```

CI 运行单元、fixture、race、vet、标签编译、安装脚本语法检查、六个平台的无浏览器交叉构建，并在各原生 runner 上安装、启动和受控提取所有已发布的托管浏览器；清单中明确标记为尚未发布的平台会生成 notice 并跳过浏览器冒烟测试。Linux runner 只在这个访问本地受控页面的隔离测试中使用 `--no-sandbox`，正常程序启动仍保留 Chromium 沙箱。Linux ARM64 的独立手动工作流固定源码、`depot_tools`、GN 参数和归档配方，在 `ubuntu-24.04-arm` 冒烟测试后发布独立浏览器 release、校验和、构建元数据和 artifact attestation。稳定版 `vMAJOR.MINOR.PATCH` 标签会自动发布 macOS、Windows、Linux 的 amd64/arm64 六个归档、各自 SHA-256、合并校验表和两个安装入口；发布包不含 Chromium 二进制或归档。

## 许可证

Copyright (C) 2026 bagags and music2bb contributors.

This project contains code derived from earlier work by gguage and
continues development independently under the GPL-3.0-only license.

music2bb is free software: you can redistribute it and/or modify it under the
terms of the GNU General Public License as published by the Free Software
Foundation, version 3 of the License. This project is licensed under
`GPL-3.0-only`; see [`LICENSE.md`](LICENSE.md) for the complete terms.

music2bb is distributed in the hope that it will be useful, but WITHOUT ANY
WARRANTY; without even the implied warranty of MERCHANTABILITY or FITNESS FOR
A PARTICULAR PURPOSE. See the GNU General Public License for more details.

You should have received a copy of the GNU General Public License along with
music2bb. If not, see <https://www.gnu.org/licenses/>.

发布包所含依赖项及运行时 Chromium 的版权与许可证声明见 [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md)。
项目的非官方身份、无隶属关系、音视频媒体处理边界、商标归属和用户责任声明见 [`DISCLAIMER.md`](DISCLAIMER.md)。
运行 `music2bb license` 可在终端查看项目版权、无担保声明、许可证和源码地址。
