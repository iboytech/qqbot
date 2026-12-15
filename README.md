# qqbot-go

超轻量级 **QQ 开放平台官方机器人 → OneBot v11 HTTP 网关**（Go 单二进制，零外部依赖，运行内存 ~5–9 MiB）。

适用于**监控告警、CI/CD 通知、定时任务、运维自动化、业务审批卡片及各类 OneBot v11 生态客户端**（如哪吒监控、青龙面板、Grafana/Alertmanager、自定义脚本等）。只调用腾讯官方 HTTP 推送接口，**不占用 WebSocket / Webhook 事件连接**，可与现有聊天机器人（Hermes、OpenClaw、AstrBot 等）共用同一个 `AppID` 零冲突运行。

## 核心特性
- **极低占用**：静态 Go 二进制 + Alpine 镜像，空闲 ~3–5 MiB 内存、0% CPU，支持 `linux/amd64` 与 `linux/arm64`
- **官方通道永不掉线**：直连腾讯官方 `api.sgroup.qq.com` API，自动缓存并刷新 `access_token`，内置失败重试
- **OneBot v11 HTTP 兼容**：支持 `/send_private_msg`、`/send_group_msg`、`/send_msg`、`/delete_msg`、`/get_status`、`/get_login_info`、`/get_version_info`、`/get_friend_list`、`/get_group_list`、`/can_send_image`、`/can_send_record`
- **图文与 CQ 码**：支持 OneBot 数组图文段及 `[CQ:image,file=https://...|base64://...]`
- **QQ 官方富媒体与卡片扩展**：原生 Markdown（`/send_markdown`）、交互审批按钮卡片（`/send_approval`）、图片/文件/视频/语音富媒体上传推送（`/send_image`、`/send_media`）

## 快速部署
1. 复制 `docker-compose.example.yml` 为 `docker-compose.yml`，填入你的 `QQ_APP_ID`、`QQ_APP_SECRET`、`ONEBOT_ACCESS_TOKEN` 及 `USER_MAP_JSON`（`QQ号 -> openid` 映射）。
2. 启动服务：
   ```bash
   docker compose up -d
   ```

## 常用接口示例
所有业务接口均需通过 `?access_token=...` 或 `Authorization: Bearer ...` 鉴权（`/health` 免鉴权）：

```bash
# 1. OneBot v11 纯文本私聊（兼容各类 OneBot 客户端与脚本）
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

# 4. 发送原生 Markdown / 审批按钮卡片
curl -X POST "http://127.0.0.1:15708/send_approval?access_token=YOUR_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"user_id": 123456789, "title": "审批通知", "content": "- 事项：变更发布确认", "approval_id": "1001"}'
```
