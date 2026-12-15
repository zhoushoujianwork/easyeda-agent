# EdaDesk 桌面版：下载、登录与反馈

[EdaDesk](https://eda.daboluo.cc/) 是基于 easyeda-agent 的 AI 电路设计工作台：在一个窗口中管理工程、与 AI 对话，
查看原理图、PCB 和三维结果。EdaDesk 为独立的专有软件；easyeda-agent 继续按 [MIT 许可](../LICENSE) 开源。

| 使用方式 | 适合谁 | 从哪里开始 |
|---|---|---|
| **EdaDesk Desktop** | 希望直接使用桌面工作台，内置工具自动安装与更新 | [官网下载](https://eda.daboluo.cc/#desktop) · [GitHub 发行仓库](https://github.com/zhoushoujianwork/edadesk-release) |
| **easyeda-agent CLI / Skill / MCP** | 已使用 Codex、Claude Code 等 AI 客户端，或需要脚本与工具集成 | [快速开始](quick-start.md) · [MCP 接入](../mcp/README.md) |

## 下载、注册与开始使用

1. 从 [官网](https://eda.daboluo.cc/#desktop) 下载 **macOS Apple Silicon** 或 **Windows x64** 安装包。
   国内用户优先使用官网下载，也可从 [GitHub Releases](https://github.com/zhoushoujianwork/edadesk-release/releases/latest)
   获取安装包与 SHA256 校验文件；当前版本与安装要求以官网和发行说明为准。
2. 在应用中选择「登录 EdaDesk」，进入官网托管的浏览器登录/注册页，按页面提示完成登录。
   核对桌面与浏览器中的确认码并明确授权后，返回桌面继续。也可先访问 [官网登录入口](https://eda.daboluo.cc/login?next=/my)。
   账号不会按邮箱自动合并；已有账号请先用原方式登录，再到个人中心绑定其他登录方式。
3. 在 [个人中心](https://eda.daboluo.cc/my) 查看账号、可用额度和实际用量。官方模型服务按实际用量扣费，
   也可使用已安装并登录的本机智能体（Codex、Claude Code）或自带模型；试用、额度和计价以官网当前规则为准。

## 反馈

**[edadesk-release](https://github.com/zhoushoujianwork/edadesk-release)** 是公开的安装包发布与问题反馈仓库，不包含 EdaDesk 源码。

- 安装和使用问题、功能建议：[发行仓库 Issues](https://github.com/zhoushoujianwork/edadesk-release/issues/new/choose)，或应用内 Feedback。
- CLI / Skill / MCP / 连接器问题：[easyeda-agent Issues](https://github.com/zhoushoujianwork/easyeda-agent/issues)。
- 账号、充值和账单问题：[官网反馈](https://eda.daboluo.cc/feedback.html) 或应用内 Feedback；公开 Issue 请勿附上密钥、登录凭据或私人工程。
