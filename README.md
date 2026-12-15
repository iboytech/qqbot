# qqbot-go

超轻量级 **QQ 开放平台官方机器人 → OneBot v11 HTTP 网关**（Go 单二进制，零外部依赖，运行内存 ~5 MiB）。

适用于**监控告警、CI/CD 通知、定时任务、运维自动化、业务审批卡片及各类 OneBot v11 生态客户端**（如哪吒监控、青龙面板、Grafana / Alertmanager、自定义脚本等）。只调用腾讯官方 HTTP 推送接口，**不占用 WebSocket / Webhook 事件连接**，可与现有聊天机器人（Hermes、OpenClaw、AstrBot 等）共用同一个 `AppID` 零冲突运行。

## 核心特性

| 特性 | 说明 |
| :--- | :--- |
| **极低占用** | 静态 Go 二进制 + Alpine 镜像，运行仅占 **~3–5 MiB 内存、0% CPU**，提供 `linux/amd64` / `linux/arm64` 双架构镜像 |
| **永不掉线** | 直连腾讯官方 `api.sgroup.qq.com` API，自动缓存并刷新 `access_token`，内置 3 次失败重试 |
| **零连接冲突** | 纯 HTTP 单向推送架构，不抢占 WebSocket / Webhook，可与对话机器人共用同一 `AppID` |
| **OneBot v11 兼容** | 开箱兼容私聊、群聊、撤回、图文数组及 `[CQ:image,file=...]`，现有 OneBot 通知工具零改动接入 |
| **富媒体与卡片扩展** | 原生支持 QQ Markdown 卡片、交互审批按钮卡片、图片 / 文件 / 视频 / 语音上传推送 |

## 支持接口一览

所有业务接口均通过 `?access_token=...` 或请求头 `Authorization: Bearer ...` 鉴权（`/health` 免鉴权）：

| 分类 | 接口路径 | 说明 |
| :--- | :--- | :--- |
| **OneBot v11 消息** | `POST/GET /send_private_msg` | 私聊推送（纯文本、OneBot 图文数组、`[CQ:image,...]`、Markdown） |
| | `POST/GET /send_group_msg` | 群聊推送（需在 `GROUP_MAP_JSON` 配置群映射） |
| | `POST/GET /send_msg` | 通用发送（按 `message_type` / `group_id` 自动路由） |
| | `POST/GET /delete_msg` | 撤回机器人发出的消息（传 `message_id`） |
| **OneBot v11 元数据** | `GET /get_status` / `/get_login_info` | 在线状态与机器人信息 |
| | `GET /get_version_info` | 返回 OneBot `v11` 版本信息 |
| | `GET /get_friend_list` / `/get_group_list` | 返回已登记的映射列表 |
| | `GET /can_send_image` / `/can_send_record` | 媒体发送能力探测 |
| **QQ 官方扩展** | `POST /send_image` / `/send_media` | 发送图片（`file_type=1`）、视频（`2`）、语音（`3`）、文件（`4`），支持公网 URL 或 Base64 |
| | `POST /send_markdown` | 发送原生 Markdown（可选带自定义 `keyboard` 按钮） |
| | `POST /send_approval` | 发送审批卡片（传 `title` / `content` / `approval_id`，自动生成「同意 / 拒绝」按钮） |
| **健康检查** | `GET /health` | 容器存活探测（免鉴权） |

## 环境变量说明

| 变量名 | 必填 | 说明 |
| :--- | :---: | :--- |
| `QQ_APP_ID` | 是 | QQ 开放平台机器人 `AppID` |
| `QQ_APP_SECRET` | 是 | QQ 开放平台机器人 `ClientSecret` |
| `ONEBOT_ACCESS_TOKEN` | 建议 | 接口调用鉴权密钥（留空则不校验） |
| `DEFAULT_OPENID` | 否 | 未传 `user_id` 或未命中映射时的默认接收 `user_openid` |
| `USER_MAP_JSON` | 否 | 私聊映射表，如 `{"123456789":"<user_openid>"}` |
| `GROUP_MAP_JSON` | 否 | 群聊映射表，如 `{"987654321":"<group_openid>"}` |
| `PORT` | 否 | 监听端口，默认 `5707` |

## 快速部署

1. 复制 `docker-compose.example.yml` 为 `docker-compose.yml` 并填入上述环境变量。
2. 启动服务：
   ```bash
   docker compose up -d
   ```

## 调用示例

```bash
# 1. OneBot v11 纯文本私聊
curl -X POST "http://127.0.0.1:15708/send_private_msg?access_token=YOUR_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"user_id": 123456789, "message": "服务通知测试"}'

# 2. 发送图片（URL 或 Base64）
curl -X POST "http://127.0.0.1:15708/send_image?access_token=YOUR_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"user_id": 123456789, "url": "https://example.com/a.png", "content": "说明文字"}'

# 3. 发送文件（file_type=4，需已认证个人/企业开发者）
curl -X POST "http://127.0.0.1:15708/send_media?access_token=YOUR_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"user_id": 123456789, "file_type": 4, "file_data": "<base64>"}'

# 4. 发送审批按钮卡片
curl -X POST "http://127.0.0.1:15708/send_approval?access_token=YOUR_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"user_id": 123456789, "title": "审批通知", "content": "- 事项：变更发布确认", "approval_id": "1001"}'
```
