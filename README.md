# Codex NAS 控制台 1.1.1

**1.1.1 网关兼容性修复**：修复经统一网关、非默认端口或多层反代访问时，点击安装、创建目录、启动或停止会话被误拒绝的问题。升级后关闭原控制台窗口，从飞牛桌面重新打开；无需卸载应用。

面向飞牛 fnOS（国内版、x86_64）的第三方原生应用，不依赖 Docker、Node.js 或独立服务端口。

## 安装和使用

1. 在支持统一网关的 fnOS 设备上，由管理员在「应用中心 → 手动安装」选择 `codex-nas.fpk`。本地测试包由 fnpack `--nosign` 构建；设备若强制签名，需用飞牛签发的开发者证书重新打包，不要关闭设备安全策略。
2. 从飞牛桌面打开「Codex NAS 控制台」，在概览页点击「安装官方 Codex」。NAS 需能经 HTTPS 访问 `registry.npmjs.org`，下载约 156 MiB；建议预留至少 1 GB 数据盘空间。
3. 点击「设备登录」。根据终端中的提示，在另一个浏览器标签页手动打开 OpenAI 的官方设备授权地址，完成授权后返回。若 Codex 提示设备码登录未启用，请先在 ChatGPT 安全设置启用；组织策略可能禁止此方式。
4. 在「目录」中创建或选择工作区，再到「概览」或「终端」点「启动」。断开浏览器不会结束会话；可在终端页点「重连」，也可在概览中停止或重启。

## 1.1.0 界面

- **概览**：进程资源、部署版本、OpenAI 账号、登录列表。CPU 以一个逻辑核心为 100%，内存为 CLI 主进程的常驻集；进程未启动或数据不可用时显示 `—`。登录配置只检查当前管理员的本地凭据文件是否存在，不代表在线认证有效。登录列表只展示当前管理员。
- **设置**：浅色、深色、跟随系统，中英文切换、终端字号、光标和默认工作目录。偏好保存在当前浏览器。
- **目录 / 插件**：选择应用私有工作区；通过 `codex plugin list --json` 只读查看已安装插件，可筛选和搜索。
- **终端 / 日志**：支持终端重连、快捷指令、手动粘贴确认、双页触屏辅助按键和事件日志导出。切换控制台页面时保留终端。单会话一次仅允许一个设备连接。

## 架构与差异

界面参考 [shuangji66/dsh](https://github.com/shuangji66/dsh/tree/3feb30e7e076e226e2f3815bc8ca58bdd8be46f2/frontend/src) 的布局、配色和导航，适配 Codex CLI；复用了部分 SVG 图标和终端配色，修改说明见 [dsh-NOTICE.txt](app/licenses/dsh-NOTICE.txt)。不包含 dsh 后端或 DeepSeek 服务。

```
fnOS 桌面 → /app/codex-nas → app.sock → Go 控制台
                                     ├─ 本地 Vue 3 静态资源
                                     ├─ 管理和运行状态 JSON API
                                     ├─ 固定官方 npm 归档的下载 / 校验 / 安装
                                     └─ WebSocket → PTY → Codex CLI
```

- Codex 运行时与 FPK 分离：固定 `0.180.0` Linux x64 musl 官方 npm 归档，校验 SHA-512、大小和 `codex --version` 后安装；只取 CLI、配套二进制、搜索和沙箱附件，不运行 npm 安装脚本，不安装语音资源。
- 仅接受飞牛管理员身份，厂商网关是身份信任边界；Unix socket 权限 `0660`，不应额外开放给不受信任的本机用户。写接口与终端需使用同源页面从受保护状态接口取得的短期校验码（绑定网关 UID、页面来源及服务进程），不再依赖原始 Host 或自定义请求头。WebSocket 首帧通过校验后才接管终端。反代应由受信任的飞牛网关注入身份，保留查询参数、请求体、Content-Type、Origin 和 WebSocket 升级；不要为控制台开启跨域读取或缓存 API 响应。
- 遇到 `[FN-PAGE]` 请关闭旧窗口，从飞牛桌面重新打开；`[FN-SITE]` 请检查是否跨站或反代改写了浏览器来源；`[FN-JSON]` 请检查反代是否保留 JSON 请求类型。排查时只需提供错误代码和访问方式，不要分享完整状态响应、凭据或终端历史。
- 每个管理员有自己的应用目录和 Codex 登录数据；这是应用内分区，不是 OS 级多租户隔离，所有 CLI 仍以同一个非 root 应用账号运行。只面向可信管理员。默认 `workspace-write` + `on-request`，不是 NAS 文件系统安全边界；若设备禁用所需的 Linux 沙箱能力，请不要绕过沙箱限制。
- 包不申请 NAS 共享目录授权；此版使用应用私有工作区。无通用 Web shell、插件市场、多版本切换、授权目录选择器或 dsh Web 反代。日志是内存中的应用操作事件；终端输出不会写入控制台日志。飞牛卸载或清理应用数据前，应先自行备份需要保留的工作区。
- 运行时、工作区与登录凭据在 `${TRIM_PKGVAR}/console-data/`，CLI 使用自己的文件凭据存储，不继承 `TRIM_API_TOKEN`。不要分享 `home/.codex`、终端输出或设备验证码。场景受 NAS 联网、应用用户 ACL、Codex 账户策略和内核能力影响。

## GitHub 自动同步 FPK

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

`prepare.py` 从 `registry.npmjs.org` 和 `codeload.github.com` 下载固定版本的 Vue、xterm.js、Fit 插件及 Go 依赖，校验归档摘要后写入项目，同时生成图标、补齐目录并恢复 `cmd/` 脚本执行权限。准备完成后测试与构建不需要再次下载这些依赖。可选：测试前设置并导出 `TEST_CODEX_ARCHIVE=/绝对路径/codex-0.180.0-linux-x64.tgz`，额外验证官方 CLI 归档。

`sh build.sh --nosign` 生成的 `codex-nas.fpk` **仅限本地调试，不得发布或分发**。需要分发时，请先用 `fnpack cert import` 导入飞牛签发的开发者证书，再运行 `sh build.sh` 构建签名包。请勿将证书或私钥提交到仓库。

构建脚本可用 `GO` 和 `FNPACK` 指定工具路径。Codex 为 OpenAI 软件；本项目与 OpenAI 或飞牛官方无隶属关系。开源许可见 `LICENSE`、`app/licenses/` 及 `app/ui/console/vendor/`。
