# Codex NAS 控制台 1.3.0

[各版本更新日志](CHANGELOG.md) · 升级前请先结束正在运行的任务。手动覆盖升级，无需卸载；完成后关闭旧窗口，从飞牛桌面重新打开。

## 1.3.0 工作区和模型服务

- **私有目录**：进入「目录」，点击工作区的「删除 → 移入回收站」。文件仍保留、继续占用磁盘，名称会被保留。可从「目录 → 回收站 → 恢复」原样移回，不会覆盖同名项目。`default` 不可删除；终端或网页正在使用的目录要先结束任务。回收站不提供永久清空。
- **外部 NAS 目录**：「移除书签」只移除控制台保存的路径，不移动文件，也不撤销飞牛授权。重新添加原路径后可恢复使用。工作区移出列表后，旧网页历史仍可查看。
- **第三方模型**：进入「设置 → 模型服务 → 添加第三方模型」，填名称、API 根地址（例如 `https://api.example.com/v1`）、完整模型 ID 及 API Key，推理强度不确定时保留默认。点击「保存并启用」，再进入「对话 → 新对话」或启动终端。不需要给第三方模型做 OpenAI 设备登录。每位管理员最多保存 12 个配置；模型服务直接保存在 NAS，页面的「保存偏好」只控制当前浏览器。
- **接口要求**：Codex CLI 0.180.0 需要流式 OpenAI Responses API（SSE），不能直接使用仅提供 Chat Completions 的服务。不要把 `/responses`、密钥或查询参数拼进根地址。保存只检查格式，不会主动发送计费请求。远程服务须使用 HTTPS；HTTP 仅允许回环 IP 或免密的私有内网 IP。`127.0.0.1` 指 NAS 本机。请通过 HTTPS 访问控制台并只配置可信服务，问题和相关文件内容会发往所选服务。
- **切换**：先停止该管理员的终端，并等网页回复结束。在模型服务列表点击「启用」，可切回 Codex 默认配置。网页历史绑定原服务和模型，切换配置后不会把旧对话发送给新服务；可切回原配置续聊。编辑根地址或模型 ID 会创建新的会话环境，原记录仅可查看。需保留两边续聊能力时，请另建配置。
- **凭据与历史**：API Key 在 NAS 以 AES-256-GCM 加密保存，不回显，不写入浏览器本地存储或命令行参数。修改地址须重填密钥；不改地址时，留空保留原密钥。勾选免密会清除已存密钥。密钥文件和加密配置均在应用私有数据目录，完整备份包含两者，请妥善保护。密钥在运行时提供给 Codex 进程，不能防御已取得同一系统账号权限的程序。每个第三方配置有独立的 Codex HOME，与默认账号分开；删除配置不清理旧对话和 CLI 数据。

面向飞牛 fnOS（国内版、x86_64）的第三方原生应用，不依赖 Docker、Node.js 或独立服务端口。

## 安装和使用

1. 在支持统一网关的 fnOS 设备上，由管理员在「应用中心 → 手动安装」选择 `codex-nas.fpk`。本地测试包由 fnpack `--nosign` 构建；设备若强制签名，需用飞牛签发的开发者证书重新打包，不要关闭设备安全策略。
2. 从飞牛桌面打开「Codex NAS 控制台」，在概览页点击「安装官方 Codex」。NAS 需能经 HTTPS 访问 `registry.npmjs.org`，下载约 156 MiB；建议预留至少 1 GB 数据盘空间。
3. 使用第三方服务时，按上文添加并启用配置。使用默认 OpenAI 服务时，点击「设备登录」。根据终端中的提示，在另一个浏览器标签页手动打开 OpenAI 的官方设备授权地址，完成授权后返回。若 Codex 提示设备码登录未启用，请先在 ChatGPT 安全设置启用；组织策略可能禁止此方式。
4. 在「目录 → 选择并授权」选取项目；也可以将已授权目录的实际路径（如 `/vol1/1000/projects/demo`）填入输入框，再点「添加并选择」。目录必须已经存在。已有私有工作区不需要重新授权。
5. 在目录卡片点「开始新对话」，或直接打开「对话」选择工作区，输入问题并发送。电脑上 Enter 发送、Shift+Enter 换行，触屏用发送按钮。网页与终端共用当前管理员的 Codex 登录配置，但不镜像彼此的对话。终端仍可在概览单独启动和重连。

## 界面与操作

- **对话**：网页按需调用官方 `codex app-server --stdio`，支持逐步显示回复、中止、历史和续聊。切换页面不停止已发送的任务。对话绑定原工作目录，换目录需新建对话。默认 `read-only`；仅在勾选「本轮允许修改文件」并确认后对该轮请求 `workspace-write`，下轮自动恢复只读。需要沙箱外授权的操作默认拒绝，需手动审批的任务请另用终端。停止不会回滚已完成的改动。
- **历史与数据**：每个管理员可存 64 条网页对话，同时最多 1 条正在回复。单次消息最多 32 KiB，每轮最多 20 分钟、回复最多 256 KiB。消息和工作区记录保存于 NAS 应用数据目录，模型处理时会向所配置的服务发送问题与相关项目上下文。移除网页历史不影响项目文件或 CLI 自身的会话副本。

- **概览**：进程资源、部署版本、OpenAI 账号、登录列表。CPU 以一个逻辑核心为 100%，内存为 CLI 主进程的常驻集；进程未启动或数据不可用时显示 `—`。登录配置只检查当前管理员的本地凭据文件是否存在，不代表在线认证有效。登录列表只展示当前管理员。
- **设置**：浅色、深色、跟随系统，中英文切换、终端字号、光标和默认工作目录。偏好保存在当前浏览器。
- **目录 / 插件**：选择私有工作区或已授权的 NAS 项目路径。文件 API 要求 fnOS 1.2.0401+，移动端授权需飞牛 App 1.34.0+。独立标签页没有桌面桥接时，先从飞牛桌面或应用设置授权，再回到「目录」刷新后选用。通过 `codex plugin list --json` 只读查看已安装插件，可筛选和搜索。
- **终端 / 日志**：支持终端重连、快捷指令、手动粘贴确认、双页触屏辅助按键和事件日志导出。切换控制台页面时保留终端。单会话一次仅允许一个设备连接。

## 架构与差异

界面参考 [shuangji66/dsh](https://github.com/shuangji66/dsh/tree/3feb30e7e076e226e2f3815bc8ca58bdd8be46f2/frontend/src) 的布局、配色和导航，适配 Codex CLI；复用了部分 SVG 图标和终端配色，修改说明见 [dsh-NOTICE.txt](app/licenses/dsh-NOTICE.txt)。不包含 dsh 后端或 DeepSeek 服务。

```
fnOS 桌面 → /app/codex-nas → app.sock → Go 控制台
                                     ├─ 本地 Vue 3 静态资源
                                     ├─ 管理和运行状态 JSON API
                                     ├─ 固定官方 npm 归档的下载 / 校验 / 安装
                                     ├─ 网页对话 → stdio / JSON-RPC → Codex app-server
                                     ├─ 目录选择 → 飞牛 SDK / 授权及 ACL 接口
                                     └─ WebSocket → PTY → Codex CLI
```

- Codex 运行时与 FPK 分离：固定 `0.180.0` Linux x64 musl 官方 npm 归档，校验 SHA-512、大小和 `codex --version` 后安装；只取 CLI、配套二进制、搜索和沙箱附件，不运行 npm 安装脚本，不安装语音资源。
- 仅接受飞牛管理员身份，厂商网关是身份信任边界；Unix socket 权限 `0660`，不应额外开放给不受信任的本机用户。写接口与终端需使用同源页面从受保护状态接口取得的短期校验码（绑定网关 UID、页面来源及服务进程），不再依赖原始 Host 或自定义请求头。WebSocket 首帧通过校验后才接管终端。反代应由受信任的飞牛网关注入身份，保留查询参数、请求体、Content-Type、Origin 和 WebSocket 升级；不要为控制台开启跨域读取或缓存 API 响应。
- 遇到 `[FN-PAGE]` 请关闭旧窗口，从飞牛桌面重新打开；`[FN-SITE]` 请检查是否跨站或反代改写了浏览器来源；`[FN-JSON]` 请检查反代是否保留 JSON 请求类型。排查时只需提供错误代码和访问方式，不要分享完整状态响应、凭据或终端历史。
- 每个管理员有自己的应用目录和 Codex 登录数据；这是应用内分区，不是 OS 级多租户隔离，所有 CLI 仍以同一个非 root 应用账号运行。只面向可信管理员。交互终端使用 `workspace-write` + `on-request`，网页使用前述逐轮规则。工作区是起始目录，不是文件系统隔离边界；请勿授权整个用户目录或敏感资料，设备不支持 Linux 沙箱时不要绕过限制。
- 应用声明 `trim.file.userAccess`、`trim.file.sharedAccess` 和 `trim.file.userAcl`。保存路径不等于授权；添加路径、每轮网页对话、每次启动终端均按当前管理员重新查询授权、ACL 和应用用户权限。支持中文、空格和已授权目录下的子目录，仅接受 `/vol数字/…` 的真实项目目录，不接受软链接、整个卷或应用私有系统目录。终端和网页写模式需要读写权限，网页只读模式需要可读。授权变更前请先停止正在运行的任务。「移除」只移除路径记录，不会删除文件或撤销系统授权。
- 没有通用 Web Shell、插件市场、多版本切换或 dsh Web 反代。日志为内存操作事件；消息正文和终端输出不写入控制台事件日志。清理应用数据前请备份需要保留的工作区。
- 运行时、工作区与登录凭据在 `${TRIM_PKGVAR}/console-data/`，CLI 使用自己的文件凭据存储，不继承 `TRIM_API_TOKEN`。不要分享 `home/.codex`、终端输出或设备验证码。场景受 NAS 联网、应用用户 ACL、Codex 账户策略和内核能力影响。

## GitHub 自动同步 FPK

调试草稿按 FPK 内的 `manifest.version` 自动写入 [CHANGELOG.md](CHANGELOG.md) 中对应版本的中文更新日志。发布新版本前，请新增唯一、非空的 `## x.y.z` 章节；缺失或重复时脚本会在创建草稿前停止。可执行 `python3 -I -B tools/test_sync_fpk.py` 离线检查日志生成和回填逻辑。单独修改日志不会触发打包。

`main` 分支上影响应用或打包的文件发生变更时，[Sync fnOS FPK](https://github.com/JaxSupero/codex-fnos/actions/workflows/sync-fpk.yml) 会测试并生成 x86_64 调试包。也可以在该页面选 `main` → **Run workflow**。仅修改 README 不会触发打包。

- 用有写权限的账号打开 [Releases](https://github.com/JaxSupero/codex-fnos/releases)，查找对应版本和运行编号的 **Draft**。每次构建单独保留，不覆盖历史包。未签名包只用于本地调试，不要将草稿公开。
- 下载 `.fpk` 与 `SHA256SUMS.txt`，在同一目录运行 `sha256sum -c SHA256SUMS.txt`。工作流只有在 GitHub 返回的两份附件大小和 SHA-256 都匹配时才报告成功。
- 这是 GitHub 根据提交独立生成的安装包，不监听个人电脑的文件夹。本地重新打包的时间戳可能不同，应使用同一份草稿里的校验文件。正式签名发布仍使用独立的 [Signed fnOS release](https://github.com/JaxSupero/codex-fnos/actions/workflows/signed-release.yml) 流程。

## 构建与测试

在 Linux x86_64 上准备 Git、Python 3.9+（仅标准库）、Go 1.23+ 和 [fnpack 1.3.3](https://static2.fnnas.com/fnpack/fnpack-1.3.3-linux-amd64)，将工具放入 `PATH`。首次克隆后，**先运行 `python3 prepare.py`**，再测试或打包。

```sh
git clone https://github.com/JaxSupero/codex-fnos.git
cd codex-fnos
python3 prepare.py
(cd backend && CGO_ENABLED=0 go test -trimpath -mod=vendor -v)
sh build.sh --nosign
```

`prepare.py` 从 `registry.npmjs.org` 和 `codeload.github.com` 下载固定版本的 Vue、xterm.js、Fit 插件、飞牛官方 `@trimjs/web-app` 和 Go 依赖，校验归档摘要后写入项目，同时生成图标、补齐目录并恢复 `cmd/` 脚本执行权限。准备完成后测试与构建不需要再次下载这些依赖。可选：测试前设置并导出 `TEST_CODEX_ARCHIVE=/绝对路径/codex-0.180.0-linux-x64.tgz`，额外验证官方 CLI 归档。

`sh build.sh --nosign` 生成的 `codex-nas.fpk` **仅限本地调试，不得发布或分发**。需要分发时，请先用 `fnpack cert import` 导入飞牛签发的开发者证书，再运行 `sh build.sh` 构建签名包。请勿将证书或私钥提交到仓库。

构建脚本可用 `GO` 和 `FNPACK` 指定工具路径。Codex 为 OpenAI 软件；本项目与 OpenAI 或飞牛官方无隶属关系。开源许可见 `LICENSE`、`app/licenses/` 及 `app/ui/console/vendor/`。
