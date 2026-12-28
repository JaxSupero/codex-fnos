# Codex NAS 控制台 1.0.0

面向飞牛 fnOS（国内版、x86_64）的第三方原生应用，不依赖 Docker、Node.js 或独立服务端口。

## 安装和使用

1. 在支持统一网关的 fnOS 设备上，由管理员在「应用中心 → 手动安装」选择 `codex-nas.fpk`。本地测试包由 fnpack `--nosign` 构建；设备若强制签名，需用飞牛签发的开发者证书重新打包，不要关闭设备安全策略。
2. 从飞牛桌面打开「Codex NAS 控制台」，在概览页点击「安装官方 Codex」。NAS 需能经 HTTPS 访问 `registry.npmjs.org`，下载约 156 MiB；建议预留至少 1 GB 数据盘空间。
3. 点击「设备登录」。根据终端中的提示，在另一个浏览器标签页手动打开 OpenAI 的官方设备授权地址，完成授权后返回。若 Codex 提示设备码登录未启用，请先在 ChatGPT 安全设置启用；组织策略可能禁止此方式。
4. 在「工作区」创建或选择目录，再点击「开始 Codex」。浏览器断开不会结束会话；可重新连接，或点击「停止会话」。

## 架构与差异

参考 [shuangji66/dsh](https://github.com/shuangji66/dsh)（`780496fccb061a1e89627273ce4fd6903a53ac83`）的架构，不含 dsh 源码或服务：

```
fnOS 桌面 → /app/codex-nas → app.sock → Go 控制台
                                     ├─ 本地 Vue 3 静态资源
                                     ├─ 管理和运行状态 JSON API
                                     ├─ 固定官方 npm 归档的下载 / 校验 / 安装
                                     └─ WebSocket → PTY → Codex CLI
```

- Codex 运行时与 FPK 分离：固定 `0.180.0` Linux x64 musl 官方 npm 归档，校验 SHA-512、大小和 `codex --version` 后安装；只取 CLI、配套二进制、搜索和沙箱附件，不运行 npm 安装脚本，不安装语音资源。
- 仅接受飞牛管理员身份，厂商网关是身份信任边界；Unix socket 权限 `0660`，不应额外开放给不受信任的本机用户。写接口与 WebSocket 要求同源。若另加外部反代，请保留外部主机名及协议，并由可信网关覆盖身份和转发头。
- 每个管理员有自己的应用目录和 Codex 登录数据；这是应用内分区，不是 OS 级多租户隔离，所有 CLI 仍以同一个非 root 应用账号运行。只面向可信管理员。默认 `workspace-write` + `on-request`，不是 NAS 文件系统安全边界；若设备禁用所需的 Linux 沙箱能力，请不要绕过沙箱限制。
- 包不申请 NAS 共享目录授权；此版使用应用私有工作区。无通用 Web shell、插件市场、多版本切换、授权目录选择器或 dsh Web 反代。日志是内存中的应用操作事件；终端输出不会写入控制台日志。飞牛卸载或清理应用数据前，应先自行备份需要保留的工作区。
- 运行时、工作区与登录凭据在 `${TRIM_PKGVAR}/console-data/`，CLI 使用自己的文件凭据存储，不继承 `TRIM_API_TOKEN`。不要分享 `home/.codex`、终端输出或设备验证码。场景受 NAS 联网、应用用户 ACL、Codex 账户策略和内核能力影响。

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
