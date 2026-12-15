<div align="center">
  <h1>Codex 降智测试（CLIProxyAPI 插件）</h1>
  <p>基于现有请求观察 Codex 响应头，按需用糖果题复测。</p>
</div>

## 被动检测

本分支基于 [Candy Eval v0.4.8](https://github.com/haowang02/cpa-plugin-codex-candy-eval) 开发。打开 **Codex 降智测试 → 糖果题 → 被动检测**，打开「启用被动检测」即可开始。**总开关默认关闭，自动发现模型默认开启。**

- **自动发现**。只要 Codex 的一次成功生成同时返回 Enabled 为 true 和非空的 Faster-Model，插件就会自动勾选该请求的上游模型并标记「自动发现」。不会把 Faster-Model 的值当作新模型。没有流量的模型需要等待首次有效请求。
- **手动选择**。两种模式都可以勾选模型或输入上游模型 ID。取消勾选后会记住排除项，再次勾选即可恢复。关闭「自动发现模型」后仅监测手动勾选项（含预选项），保留发现记录。重新打开后自动纳入尚未排除的已发现模型。
- **判断范围**。按 CPA 用量事件中的 `Model` 精确匹配，手动输入时请勿使用客户端别名或推理强度后缀。预选 `gpt-6.2-astra`、`gpt-6.2-sol`、`gpt-6.3-astra` 已有历史基线。其他模型全局发现，每个凭证需先有一次完整响应头记录才会提示后续缺失。

设置会立即保存到插件端，所有管理端共用。关闭总开关后停止发现和监测，历史摘要保留。清空记录保留设置和发现列表，新模型需要重新积累正常样本。

插件通过 CPA 的 `usage.handle` 观察新请求，无需开启请求日志、读取 CPAMP 数据库或部署定时巡检。关闭时直接忽略回调。被动检测不额外请求模型，不自动调整凭证。展开面板可查看最近一次有效观测和同模型最近的糖果题结果。异常排在前面，时间按请求开始时间显示。并发请求中，30 分钟内迟到的完整响应会修正连续缺失次数，保留更新的异常。

| 观测 | 显示 |
| --- | --- |
| 成功生成，同时缺少 `X-Codex-Safety-Buffering-Enabled` 和 `X-Codex-Safety-Buffering-Faster-Model`，仍有 Codex 套餐、主额度使用率或 Turn State 响应头 | 首次缺失，提示疑似降智 |
| 同一凭证、同一模型连续缺失，相邻有效请求间隔不超过 30 分钟 | 连续缺失次数 |
| 缺失请求前后 30 分钟内还出现 `server_is_overloaded` 的 502 | 附加过载标记，502 本身不触发预警 |
| Enabled 为 true 且 Faster-Model 非空 | 响应头完整或已恢复，保留上次缺失时间 |

无可用响应头、字段不全、值为空或 Enabled 为 false 时跳过，保留上次有效观测。请结合时间判断，长时间无请求不会自动恢复。代理过滤响应头也可能触发提示，无法据此确定实际模型或答题质量。

点击 **复测一次** 会消耗额度，用该行凭证、模型和工具栏的推理强度运行一道糖果题，沿用原有失败重试规则。主动测试产生的 CPA 用量事件也会参与观察。答题结果单独展示，历史答案可能早于本次异常。

管理接口 `GET /v0/management/plugins/cpa-codex-candy-eval/state` 返回 `passive_settings`。通过 `PUT /v0/management/plugins/cpa-codex-candy-eval/passive/settings` 提交完整设置，例如 `{"enabled":true,"auto_discover":true,"models":["gpt-6.3-astra"],"excluded":["gpt-6-luna"]}`。手动列表 `models` 和排除列表 `excluded` 各最多 200 项。服务器维护的 `discovered` 只读，最多 200 项。自动模式允许手动列表为空。兼容旧版请求，提交时省略 `auto_discover` 代表纯手动模式。

状态接口的 `credentials[].passive` 按模型提供最近有效请求时间 `checked_at`、连续缺失次数 `missing`、上次缺失时间 `last_missing`、最近过载时间 `overload` 和本次缺失的过载标记 `overloaded`。无观测的字段可省略。被动检测只在原状态文件中保存摘要，不保存原始响应头、请求内容或密钥。初次观测、告警等级变化与恢复时保存，连续同状态的时间及计数随快照更新，重启后可能略有滞后。

## 安装被动检测版

已在 Linux amd64 的 CPA v8.1.23 验证插件加载。需使用能向插件传递 `UsageRecord.ResponseHeaders` 的 CPA 版本。上游商店和原安装脚本提供原版。如需此分支，请在 Linux amd64 上使用 Go 1.24+ 和 C 编译器构建。

```sh
mkdir -p dist
CGO_ENABLED=1 go build -trimpath -tags cshared -buildmode=c-shared \
  -o dist/cpa-codex-candy-eval-v0.4.9-passive.4.so ./cmd/cpa-codex-candy-eval
```

本分支沿用原插件 ID 和历史记录。备份旧库及状态文件，将旧库移出扫描目录，把新库放入 CPA 工作目录的 `plugins/linux/amd64/`。若已有商店版本锁定，请同步更新 `store.version` 和 `store.release-tag` 为 `0.4.9-passive.4` 和 `v0.4.9-passive.4`。启用插件并重启 CPA，确认插件列表中显示新版本且已注册、已启用。

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    cpa-codex-candy-eval:
      enabled: true
```

## 使用

在「凭证」标题右侧选择类型，默认「认证文件 · codex」，也可选择「全部凭证」。点击凭证旁的按钮单独测试，或勾选多个凭证批量测试。未勾选时，批量操作针对当前类型下的全部可用凭证。

### 糖果题

选择模型、推理强度和每凭证次数，点击「测试」。推理强度选择 `none` 时由 CPA 决定。

正确答案为 **21**。展开凭证可查看历次回答，正确率按当前选择的模型和推理强度统计。

### 指纹检测

选择模型，点击凭证旁的「测试」，或勾选凭证批量测试。插件从参考库的 36 道数字挑战中随机抽取 3 道，与参考库中的模型比对，显示最接近的模型、家族及归因概率。测试 gpt-6.1-sol 时命中 gpt-6-astra/6.1-sol，测试 deepseek-flash 时命中 deepseek-v4.1-flash-1017，均视为一致。展开凭证可查看历史记录和详情。

### 画鹈鹕

选择模型、推理强度和版本，点击「测试」。

- **原版**：模型写出一个用 SVG 绘制鹈鹕骑自行车动画的 HTML 页面。
- **多合一版**：模型画一张 SVG 图片，鹈鹕骑车在孙悟空驾驶的飞机机翼上，翅膀托着秦始皇骑的北极熊，并喊出糖果题的答案。

列表和历史记录显示缩略画面，点击即可放大查看，动画在放大后播放。

### SIWC 检测

在 CPA 的「OAuth 登录」中绑定 SIWC，开启凭证的「使用 SIWC」，选择模型后点击「检测」。未绑定的 Codex 凭证会提示先绑定。

`use_siwc` 关闭时无法检测，开启后也会用于该凭证的非 Codex 客户端请求。检测结果区分 SIWC 可用、订阅共享受限、认证异常和额度限制，可作为账号风控的参考。

### 记录与额度

- 测试会消耗凭证额度。糖果题、指纹检测和画鹈鹕每次请求都以新会话的完整 Codex CLI 上下文发出，输入约 1.4 万 Token；SIWC 检测仅发送简短请求。
- 每个凭证的每种测试都保留最近 20 次记录，刷新或重启后仍可查看。
- 标签栏右侧的垃圾桶会清空全部测试记录和被动检测结果。凭证列表右上角的垃圾桶只清空当前主动测试的记录。
- 单次请求有时间限制：SIWC 检测 1 分钟，指纹检测 3 分钟，糖果题和画鹈鹕 10 分钟。超时的请求会被中断。
- SIWC 检测仅请求一次；其他测试遇到请求失败或无效回答时最多尝试 3 次。凭证冷却、额度用尽及糖果题答错不重试。耗时和 Token 包含所有重试；CPA 自身的重试由其配置决定。

### 定时巡检

巡检脚本定时用糖果题测试账号，默认跳过 Free 订阅。每个账号先测一次，状态变化须经两次复测确认；降智账号恢复前的复测等待 240 秒。开启自动调整后，脚本改变 priority，并通过 ntfy 或 Bark 通知恢复或降智。部署方法见 [定时糖果巡检](docs/inspection.md)。

也可以补全下面的提示词，发给 Codex、Claude Code 等 AI 助手，让它帮你部署：

```text
请按照 https://raw.githubusercontent.com/haowang02/cpa-plugin-codex-candy-eval/main/docs/inspection.md 中的教程，在这台机器上部署 Codex 降智测试插件的定时巡检。

我的配置（没写的项保持脚本默认值）：
- CPA 地址：
- CPA 管理密钥：
- 巡检频率：（例如每 30 分钟）
- 糖果测试模型和推理强度：（例如 gpt-6.1-sol、low）
- 巡检范围：（例如所有 codex- 开头的认证文件）
- 是否自动调整 priority：（是或否，可指定降智和正常账号的 priority）
- 通知方式：（ntfy 的服务器地址、主题和账号密码，Bark 的推送地址，或不通知）

部署后先手动运行一次，确认巡检能正常完成，再配置 crontab，最后告诉我日志的位置。缺少必要信息时先问我。
```

## 致谢

- [codex-candy-eval](https://github.com/haowang02/codex-candy-eval)
- [Dubias](https://github.com/Ikaleio/dubias) — 指纹检测使用的数字指纹归因算法与参考库（MIT）
- [LINUX DO](https://linux.do/) - 新的理想型社区
