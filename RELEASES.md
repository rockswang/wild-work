# wild-work 发布说明（RELEASES）

本文件汇总各版本发布说明，按版本**从旧到新**排列（v2.0.1 → 最新）。
发布新版本时，将新版本说明 **append 到本文件末尾**（保持从旧到新，日志自然增长）。

---

# wild-work v2.0.1

- Fix https://github.com/rockswang/wild-work/issues/9：TraeWork 模型列表过滤  第三方代理模型
- Web UI 顶部交互优化：点击文本框复制值，末尾新增 ✎ 修改图标

---

# wild-work v2.1.0

## 新增 WorkBuddy 国际版渠道

- 新增 **WorkBuddy 国际版**（`www.workbuddy.ai`）渠道，与国内版完全独立，可同时使用
- **免费使用 `deepseek-v4.1-flash`**（限时两周），另有 `hy3`、`hy4-preview` 等免费模型
- 无需科学上网即可体验 **GPT 系列模型**，含 **GPT-6**（`gpt-6-astra`）等
- **自动领日活奖励**：定时自动对话保活并领取每日活跃奖励，无需手动签到

## 优化模型列表和费率显示

- 模型列表与费率为同一份数据，逐行对应，一目了然
- 免费模型清晰高亮，上游未提供定价的模型明确标注
- 悬停模型名可查看上下文窗口等详情

---

> 提示：`deepseek-v4.1-flash` 为官方限时免费活动，到期后可能恢复计费。

---

# wild-work v2.2.0 — 稳健性大版

> 吸收上游 [Sliverkiss/workbuddy2api](https://github.com/Sliverkiss/workbuddy2api) 近期 100+ 提交中的关键修复，
> 聚焦「Codex / Claude Code 能跑通」「错误分类不误伤好号」「Token 竞态与连接半死不传染」三类问题。

## 新增功能

### Claude Code / Codex 请求体指纹脱敏 (`internal/sanitize/`)
- 出站前自动清除 Claude Code（`You are Claude Code...`、`x-anthropic-billing-header`、`Main branch (...)`、`github.com/anthropics/issues`、`11128` 裸码）与 Codex CLI（`Codex CLI, a terminal-based coding assistant.`）的模板指纹
- 覆盖 `messages[].content`（string / 多模态 array 的 `text` part）、`reasoning_content`、`tool_calls[].function.arguments` 三处
- 预检不命中时零分配原样通过，不影响正常请求；默认开启，未来可通过配置关闭（escape hatch）

### 模型多模态能力透传 (`/v1/models`)
- 上游目录的 `supportsImages`/`supportsReasoning`/`supportsToolCall` → `provider.ModelInfo` 能力字段 → `/v1/models` 输出 `architecture.input_modalities`（OpenRouter / llama.cpp 通行形状，`["text"]` 或 `["text","image"]`）
- WorkBuddy 国内版/国际版：解析上游目录接口的 `supportsImages` × `disabledMultimodal` 联合判定
- Qoder：`IsVL` → `SupportsImages`、`IsReasoning` → `SupportsReasoning`
- TraeWork：上游模型列表不返回能力字段，回退不声明
- 静态兜底表/extraModels：无上游数据，不声明任何能力；**原则是不自造数据、不入为纠正上游与实际不符的声明**
- Web UI 费率表：模型 ID 后增加 👁🧠🔧 能力图标 + tooltip；措辞用「上游未声明」而非「不支持」

### 错误分类精细化
- 新增 5 个 `ErrKind`：`ErrContentBlocked`（内容拦截，不罚号）、`ErrPromptTooLong`（上下文超限，请求级错误不轮转）、`ErrWafBlock`（WAF 403，账号软冷却）、`ErrAccountFault`（11140/14017，冷却轮换）、`ErrModelBlocked`（11102，后续可做模型级负缓存）
- 三渠道 `Classify` 全部修复：**429 判定移到 hardRule 之前**（限流 body 带 "quota exceeded" 不再误判余额耗尽 12h）
- 新增非 429 状态码软限流词表（`rate limit` / `too many requests` / `usage limit` / `请求过于频繁`）
- 账号级故障词表（`request illegal` / `trial not activated`）

### 出站协议头补齐
- `X-CodeBuddy-Request: 1` —— 官方客户端风控闸门头，所有 API 请求生效
- `Accept-Language` —— CN → `zh-CN`，global → `en-US`
- `X-Machine-ID` / `X-Session-ID` —— 按 `sha256("wb2a:"+purpose+":"+uid)` 稳定派生，跨重启固定
- `X-Auth-Refresh-Source: plugin` —— 对齐官方客户端 refresh 标识

### 请求体改写增强
- `max_completion_tokens → max_tokens` 翻译 —— 新客户端（o-series / DeepSeek Harness）只发别名时不再被上游忽略而输出截断
- `stream_options: {include_usage: true}` 缺省注入 —— 保障上游末帧返回 `usage`，客户端用量统计不再缺失

## Bug 修复

### Token 并发读写竞态
- `auth.Auth` 新增 `AccessTokenValue()` / `RefreshTokenValue()` 锁内快照
- 三渠道出站请求头全部改为锁快照读取，消除与 keepalive 刷新写回的 `-race` 数据竞争

### `Aggregate` SSE 聚合修复（5 项）
- 空 content 帧不再置 latch（阻止后续 message 帧合并）
- message 回退分支补 gotAnyContent 守卫（避免正文重复拼接）
- `tool_calls` 缺 index 时按「id 优先 / lastIdx 兜底 / 跳号分配」分派（不再一律归 0 导致数据污染）
- EOF / `length` 截断时丢弃残缺 `tool_calls.arguments`（不把非法 JSON 交给客户端）
- `usage.total_tokens` 缺时用 `prompt+completion` 合成补齐

### `Stream` 空流检测
- 上游返回 200 但 0 有效帧时不再合成空 content 假成功，改为报 `upstream_parse` 错误

### Transport 连接层加固
- **真禁 h2**：`TLSNextProto: make(map...)`（`ForceAttemptHTTP2=false` 实测无效）
- Dial 超时 10s + keepalive 15s + TLS 握手超时 10s + ResponseHeaderTimeout 60s
- IdleConnTimeout 从 90s 收到 30s
- WorkBuddy 国内版与国际版统一使用同一加固 Transport

### TraeWork 流式/聚合 model 回填
- `Aggregate` / `Stream` 拆分出 `WithModel` 变体，上游 SOLO 事件不带的模型名由调用方回填（对齐 R14）
- qoder 多模态能力也一并跟上（`IsVL → SupportsImages`、`IsReasoning → SupportsReasoning`）

### `truncate` 防 panic 守卫
- 补 `n<=0` 守卫（负数不再 panic）

## 交互体验

### Web UI
- 费率表加 👁🧠🔧 能力图标（图像输入 / 思考模式 / 工具调用）
- API 配置弹窗增加 API-Key 可见性切换按钮
- 新增 FAQ 常见问题说明
- 帮助面板新增微信群二维码

## 文档更新
- AGENTS.md：补 v2.2.0 渊源 + Classify 新不变量 + sanitize 逃生门
- DEVELOPMENT.md：补 `internal/sanitize/` 包说明 + Transport/Classify 新不变量
- README.md：功能描述补脱敏/错误分类/协议头仿真 + 版本号更新
- 新增完整 FAQ

---

**全量校验**：`go build ./... && go vet ./... && go test ./...` 全绿。

**构建**：`GOOS=windows CGO_ENABLED=0 go build -ldflags "-H windowsgui" -o dist/wild-work.exe ./cmd/wild-work`

**该版本无配置格式变更**：config.json 与 state-*.json 兼容 v2.0.x / v2.1.x。
---

# wild-work v2.2.1 — 积分显示修正：可用/不可用拆分 + 有效期 + 明细翻页 + 401 自愈

> 本版聚焦「积分到底有多少能用」这一件事，修正 TraeWork 可用余额虚高与面板数字误导，
> 解决「本地 token 看似有效但上游已拒绝」导致的积分恒 0，
> 并补齐面板的映射编辑与浮窗翻页体验。

## 修复

### API 配置对话框「映射表-编辑」无效 + 保存链路损坏（重要）

**现象**：点「编辑」无任何反应；就算改了映射/渠道/密钥，点保存也永远失败。

**根因**（三层叠加）：

1. `btnCompatMap` 从未绑定 onclick；
2. `serveLocked` 先 `net.Listen` 新地址再关闭旧 listener——同端口保存时撞自身
   （`Only one usage of each socket address`）→ `listen` 恒 400，
   **映射/渠道/密钥修改从未真正保存成功过**；
3. 映射编辑用的是 `prompt()`，语法错误只能弹窗循环。

**修复**：

- 同地址直接复用现有 listener；切地址先关闭旧服务再绑定（`App.listenAddr` 跟踪）；
- 对话框内嵌映射编辑器，就地校验（缺 `=`、目标非 `channel/model`、未知渠道、重复键），
  错误红字显示在编辑器下方，不再弹窗循环；
- **缺省建议按钮**：按已接入渠道给出可点选的映射起点（如
  `Claude Code → workbuddy: claude-* = workbuddy/glm-5.2`），
  一键插入并去重；未绑定渠道不显示建议，避免误导；
- **compat 热更新**：原实现路由表只在启动时加载一次，运行中改映射要重启才生效
  （这正是「有的机器没配映射也能用」的原因——config.json 启动时已带映射）。
  现面板保存后经 `gateway.SetCompat` 立即生效；
- 客户端请求路由到无账号渠道时，错误信息区分「未绑定账号」与「全部冷却/禁用」，
  引导用户去面板添加账号或换已接入渠道。

**映射写法**（已验证 CC/Codex 可正常使用）：

```
claude-* = workbuddy/glm-5.2          # CC 主模型
claude-sonnet-* = workbuddy/kimi-k2.7 # 更长前缀优先，盖过 claude-*
codex-* = traework/DeepSeek-V4-Pro    # Codex
gpt-5* = traework/glm-5.2            # gpt-5 / gpt-5.1 / gpt-5-codex 均命中
```

注意：未命中映射的裸名走 `default_channel` + 原始模型名（如 `workbuddy/gpt-4.1`），
上游多半无此模型会报错，需自行补映射。

### 本地 token 看似有效、上游已拒绝 → 永久卡在 401（重要）

**现象**：账号积分恒为 0，hover 不弹明细（接口 400）。

**根因**：刷新时上游会**作废旧 access token**（refresh token 同时轮换）。若新 token 未落盘，
或同一账号在另一实例/客户端上被刷新过，本地文件里就是**已被作废、但 `expiresAt` 仍在未来**的 token：

```
本地 expiresAt = 未来某时（看起来还有很多天）
NeedsRefresh(10min) → false  ← 永远不会去刷新
上游实际返回     → 401      ← 但 token 早已被作废
```

于是 `NeedsRefresh` 永远为假、永不重试，积分/明细永久为空。

**修复**：不再只信任本地过期时间，对 401 本身做一次「refresh + 重试」，成功后写回磁盘。
覆盖五条路径：积分自动刷新、单账号刷新（`RefreshCredits`）、批量刷新（`RefreshAll`）、
明细查询（`ResourceDetail`）、费率拉取（`RefreshPricing`，
原先连 refresh 结果都没落盘，已一并补上）。

**验证**（把 `accessToken` 改坏、保留有效 `refreshToken` 后启动）：

```
session dead, refreshing platform=traework uid=1096660468371514
traework refresh success uid=1096660468371514 refresh_rotated=true expires_at=1790917166
→ 积分 2710/不可用 2600，明细 29 条正常，新 token 已写回磁盘
```

### TraeWork 可消耗余额虚高（重要）

早期实现用 `group_type != 1` 判定可消耗额度，把 `available_endpoint=1`
（官方客户端专用池）的「用户福利」「签到奖励」也计入了可消耗余额。

**实测证据**（2026-09-18，三账号各做一次 `glm-5.2` 对话后对比用量）：

```
账号 3066985700146732（对话前 → 对话后）
  gt=1 ep=0 每日签到   used 420.7852 → 422.1424  (+1.3568)  ← 本工具只扣这里
  gt=1 ep=1 每日签到   used   0.0000 →   0.0000  (不动)
  gt=4 ep=1 用户福利   used   0.0000 →   0.0000  (不动)
```

判据已修正为 **`available_endpoint == 0`**。影响：

- `pool.Pick()` 不再按虚高余额选号（原先可能选中一个实际可用余额已耗尽的账号）
- 签到后解冻判定（`ReenableIfCredits`）同样只看可用池，不再被专用池额度误放行

### 总分与分项「对不上」的澄清

不是计算错误。分项合计与 `usage_summary` 严格自洽：

| 账号 | Σlimit | total_amount | Σused | consumed_amount |
|------|--------|--------------|-------|-----------------|
| 1096660468371514 | 5350 | 5350 | 40.4864 | 40.49 |
| 1342951362670730 | 9750 | 9750 | 3675.0232 | 3675.02 |
| 3066985700146732 | 9150 | 9150 | 2920.7852 | 2920.79 |

`used` 的小数尾差来自上游 `consumed_amount` 只保留两位小数。真正的坑是
**`total_amount` 是含 ep=1 专用池的总量**，把它当可用余额就会得出「账号有 9150 积分」的错觉
（该账号实际可用仅 1828）。现已把两者分开显示。

### 到期时间

各渠道字段不同，统一解析为 `YYYY-MM-DD` 并按 UTC+8 墙钟处理：

| 渠道 | 字段 | 说明 |
|------|------|------|
| WorkBuddy / 国际版 | `CycleEndTime` | **上游从不下发 `PackageEndTime`**（旧判据恒 miss） |
| TraeWork | `expire_time` | Unix 秒 |
| Qoder | 无 | 不显示有效期列 |

上游未下发时该列整体隐藏，不会出现一列空白或用零值冒充「永不过期」。

## 改进

### 面板：积分数字拆成「可用 / 不可用」

- 账号卡片：`1828可用积分/4400不可用`（不可用额度降级为次要色），主界面直接可见，无需 hover
- 明细 tooltip 底部：`可用 1828　不可用 4400`，与卡片口径一致
- 明细表中不可用额度整行淡显 + 「不可用」角标

### 面板：明细分页与有效期列

- 每页 8 条，翻页器在浮窗**顶部居中**（`‹ 1 / 4 ›`），标题/条数分列两端；
  鼠标从卡片到达按钮路径最短，不跨出浮窗边界
- 浮窗宽度固定 380px，翻页时不再变形/宽度跳动；单元格超长省略号
- 翻页只重绘不重新请求（响应已缓存）
- 新增「有效期」列（仅当上游确实下发到期时间时出现）
- 明细缓存随 `loadState()` 失效，避免刷新后 tooltip 仍显示旧余额
- 限额为 0 的包（如 TraeWork 的免费 0 限额包）不再出现在明细里

### 积分自动刷新覆盖全部渠道

原来自动刷新只覆盖 WorkBuddy 国际版，其余渠道积分只随签到更新——
签到间隔过长或查询失败时，面板数字长期不更新。现四渠道统一纳入循环：

- 启动立即首刷一次，之后每 30 分钟；
- qoder / workbuddyai 无签到活动，不自动刷就会一直显示旧值或 0；
- traework / workbuddy(CN) 签到间隔过长，统一纳入才能及时自愈 401。

### 旧版 state 兼容：无需删除 data 目录

v2.2.0 的 `state-*.json` 无 `unusable` 字段，直接换二进制会让卡片只显示
「xxx可用积分」而无不可用拆分（旧数字残留）。现已：

- state 文件增加 `version` 字段（v2 = 可用/不可用拆分口径）；旧格式读入后标记余额口径不可信；
- 卡片对这类账号显示「待刷新」（带说明），不把旧值当真值；
- 配合全渠道首刷，启动几秒内自动变为真实拆分数字。

**升级时保留 `data/` 目录即可**，无需删除或手工迁移。

## 内部改动

- `provider.ResourceItem` 增加 `ExpireAt` / `Usable`；新增 `provider.Summarize()` 统一汇总小计
- `pool.Status` / `AccountView` 增加 `UnusableCredits` / `CreditsStale`，随 `state-*.json` 持久化
- `pool.ReenableIfCredits(uid, remain, unusable)` 签名变更；`SetCredits` 并入 `SetCreditDetail`
- 积分刷新路径改走 `UserResourceDetail` 单次请求，同时拿到可用余额与小计（原先只调 `UserResource`）
- 三渠道 `UserResourceDetail` 增加 `Usable: true`（国内版/国际版/Qoder 无端点分区）
- gateway 增加 `SetCompat`（路由表热更新，带 RWMutex）与 `App.SetCompatSyncer` 注入点
- CI：tag 发版的 release note 改用仓库内 `RELEASE-<tag>.md`（缺失时回退自动生成）

## 升级说明

- **保留 `data/` 目录直接替换二进制即可**：旧 `state-*.json` 缺 `unusable` 字段时,
  面板会先显示「待刷新」，启动后自动刷新即变为真实拆分数字，无需手工迁移或删除目录；
- 若某账号的 refresh token 本身已失效（日志出现 `refresh token is invalid`），
  该账号需重新登录——这是唯一无法自愈的情况。

---

# wild-work v2.2.2 — 会话自愈安全网 + 国际版登录适配 + macOS .app 打包

> 本版重点解决两类问题：**坏会话把整条对话搞死**（客户端工具执行失败后，
> 每条消息都被上游 400 拒绝）与 **region=global 实例的登录/费率接口适配**。
> 另外带来 macOS 可双击的 .app 打包形态。

## 新增

### 会话自愈：孤儿 tool_call / tool 结果对称裁剪（重要）

**现象**：客户端（Codex / Claude Code 等）工具执行失败时，会把 `tool_calls`
持久化进历史却写不回对应结果。此后这条会话的**每一条**新消息都会被上游以
HTTP 400（`11148 tool_call_sequence_broken`）拒绝——对话报废，只能新建会话。

**修复**：请求送出前做双侧对称安全网处理：

- `repackToolResultBlocks`：把插在 tool 结果中间的非 tool 消息（如 Codex 的
  `image_resize_notice`）挪到结果块之后，修复「被判定断裂」的假阳性；
- `cleanupOrphanToolCalls`：按 id 双侧对称裁剪——无法配对的 `tool_calls` 与
  无法配对的 tool 结果一并剔除。旧的「整批齐才保留」策略会造出
  「无 tool_calls 的 assistant + 孤儿 tool」半截配对，照样 400，已弃用；
- 带 13 个回归用例（含真实会话卡死形态）。

**已知限制**：此安全网目前挂在 workbuddy(CN) 渠道的预处理管线；
workbuddyai / traework 渠道有各自的预处理入口，尚未接入，后续评估下沉共用层。

### normalizeRoles 兼容 role 变体

`developer` 角色归一为 `system` 的判定从精确匹配放宽为忽略大小写/首尾空白
（`"Developer"`、`" developer "` 等变体不再漏网，漏网会命中上游 role
白名单校验 400）。

### 面板登录支持国际版 WorkBuddy 账号（yanghuan，PR #20）

`region=global` 的实例此前点「+ WorkBuddy」仍打开国内版登录页，保存的账号
domain 为 CN，不会被国际版实例加载。现登录流程按 `region` 配置选择端点：

- 新增 `login.Endpoints` / `EndpointsForRegion`，CN 与 global 各自的
  API 基址与 Origin/Referer；
- `Start` / `Poll` / `ResolveAuthURL` 透传端点；
- 国际版 token 响应缺 `domain` 字段时按区域兜底，避免账号被误判为 CN。

### 国际版模型/费率接口路径适配（yanghuan，PR #20）

国际版网关下 `GET /console/enterprises/personal/models` 返回 500，正确路径为
`/v2/enterprises/personal/models`（实测 200，含 credits 定价）。现按账号
region 自动选择路径，CN 保持原路径不变；同时修正 `FetchModels`（动态模型
列表）与 `FetchModelPricing`（费率）两条链路。

### macOS：可双击的 .app 打包（geekxi，PR #25）

- 新增 `build/macos/build-app.sh`：把 `dist/wild-work-darwin-<arch>` 打包成
  `WildWork.app` 并生成 `.dmg`，图标由仓库内 `build/appicon.png` 派生，
  全程 ad-hoc 签名；
- 修复菜单栏（托盘）无图标问题；
- `.app` 形态下数据目录自动改用 `~/Library/Application Support/WildWork`
  （bundle 内容对普通用户只读）；`WILDWORK_HOME` 显式指定时优先。

## 内部改动

- 出站请求体脱敏（剥离上游内容审核黑名单指纹）与 SSE 出站逐帧规范化实现
  从上游参考项目 ref/workbuddy2api 整体拉齐（PR #23 / #24），
  本仓库与参考实现保持同口径，便于后续同步上游修复；
- `max_completion_tokens → max_tokens` 翻译规则注释拉齐（行为不变：
  显式 `max_tokens` 优先、非正数值不翻译、翻译后删别名）；
- 请求 payload 预处理管线顺序：stream 强制 → tokens 别名翻译 →
  stream_options 补全 → tool_choice 归一 → roles 归一 →
  tool 配对安全网 → 出站脱敏 → Marshal。

## 升级说明

- 直接替换二进制即可，`data/` 目录无需任何处理（v2.2.1 的 state 格式向后兼容）；
- macOS 用户可改用 `.app` 形态：首次启动数据目录为
  `~/Library/Application Support/WildWork`，如需沿用旧目录，
  设置环境变量 `WILDWORK_HOME` 指向原目录后启动。

---

# wild-work v2.3.1 — 千问办公渠道 + 临期积分优先路由

> 本版两大主题：**新增千问办公（qwenwork）渠道**（第五个渠道），以及
> **积分展示与选号算法改版**——临期积分醒目提示、路由优先消耗快过期的额度。

## 新增

### 千问办公（qwenwork）渠道

接入阿里千问办公（chat.qwen.ai）作为第五个渠道：

- 面板点「＋ 千问办公」登录：浏览器已登录则自动完成，否则扫码一次；
- 完整上游能力：对话（流式/聚合）、动态模型列表、模型费率、余额明细、token 按需刷新；
- 每日积分由服务端被动发放，无签到/保活动作（定时保活会与官方 App 互踩 token，已刻意关闭）；
- 青蓝色渠道主题；兼容层映射建议 `gpt-* = qwenwork/flash`、`claude-* = qwenwork/pro`。

### 界面：积分三段式展示

账号卡片积分改为「可用积分 2128 **(临期253)** (不可用2200)」：

- 可用积分黑色大字；临期红色小一号（24h 内到期，提示尽快消耗）；不可用灰色小一号；
- 临期/不可用仅在数值 > 0 时显示，不渲染无意义的 0。

### 路由：临期积分优先消耗

多账号选号从「剩余可用积分最高」升级为两级排序：
**先按临期额度（优先烧掉快过期的积分），同组内再按总可用余额**。

- 临期只统计可消耗额度，不会虚高选号；临期烧完自动回退总余额排序；
- 渠道不下发到期时间（如 Qoder）时临期恒为 0，自动退化为原有排序，
  五渠道共用同一算法，无需各自适配；
- 50 次粘性路由行为不变。

## 修复

- **Web UI 缓存**：静态资源改 `Cache-Control: no-cache`。此前浏览器可长期缓存
  旧版界面，替换二进制后面板不更新（需 Ctrl+F5）。**本版升级后普通刷新（F5）一次，
  之后版本升级界面自动跟随**；
- TraeWork 登录失败时回调页展示具体原因（此前失败也显示「登录已完成」）；
- `/api/state` 透传临期字段（内部中间层遗漏导致后端已统计但界面不显示）；
- **请求体超 8MiB 误报 invalid_model**（[#30](https://github.com/rockswang/wild-work/issues/30)）：
  长对话上下文累积超 8MiB 后，请求体被静默截断、JSON 解析失败被吞，
  误报成「模型名缺前缀」误导排查。现超限明确回 **413 request_too_large**，
  非法 JSON 回 400 invalid_request；`/v1/responses` 与 `/v1/messages` 同步修复。

## 升级说明

- 直接替换二进制即可；`data/state-*.json` 自动升级（新增临期字段），
  启动后自动刷新积分即显示临期拆分，无需手动处理；
- 使用千问办公渠道：面板登录即可，无需改配置。

---

# wild-work v2.4.1 — Qoder 体系重构：新增 QoderCN / QoderCOM 双渠道，旧 Qoder 界面下线

> 本版围绕 Qoder 渠道体系做了一次彻底重整：**新增 QoderCN（国内）与 QoderCOM（国际）两个独立渠道**，
> 并把上一代 Qoder（QoderWork，`qoder/*`）从界面上线撤下（代码保留、路由仍可用，平滑过渡）。
> 另外包含用量归属请求头注入、对话活跃上报、渠道更名等一批改进。
> 同时支持每日自动签到（**每日 +100 Credits**，实测已到账）。

## 新增

### QoderCN 渠道（`qodercn/*`）

基于 qoder2api（CN 分支）的抓包参数全新实现的独立渠道，与旧 Qoder 渠道并存：

- **OAuth 设备流登录**（PKCE+S256，client_id `e883ade2-...`），面板点「＋ QoderCN」弹出浏览器授权，回调自动绑号；
- **每日签到领 100 Credits**：campaigns 活动主路径（`act-YYYYMMDD-xxx` 动态匹配）+ daily-check-in 兜底双路径；
  幂等语义（409/CLAIMED/已领/无活动均视为成功），401 自动刷新重试；实测领取成功到账；
- **动态模型表**（含 `context_config` 上下文窗口解析、`is_vl`/`is_reasoning` 能力位），
  上次成功结果作进程内缓存，无静态兜底（模型名映射走本项目统一的兼容层机制）；
- 实测 `12345×54321` 算术题各模型推理全对（glm-5.3 思考 582 tokens）——思考链路工作正常；
- 紫色渠道主题；多轮对话、流式/聚合、余额分桶（套餐 + 赠送额度）全链路验证通过。

### QoderCOM 渠道（`qodercom/*`，国际版）

Qoder 国际版（`qoder.com` / `openapi.qoder.sh`），凭据与 CN 区完全隔离（已实测双向 401）：

- 复用 QoderCN 的协议实现（COSY 签名/QoderEncoding/嵌套 SSE 同源），**三域名分离**：
  业务 `openapi.qoder.sh`、推理 `api1.qoder.sh`、模型表 `api2.qoder.sh`；
- 签到仅 campaigns 活动路径（国际版无 legacy daily-check-in 系统，实测 404）；
- 橙金色渠道主题；GitHub SSO 账号实测：多轮对话、模型列表、签到幂等、余额分桶（300 套餐 + 100 赠送）全部通过。

### 请求头注入（WorkBuddyAI）

- 用量归属头：`X-Agent-Purpose: conversation`、`X-IDE-Name/Type: WorkBuddy`（对齐官方 IDE 形态）；
- 会话头族：`X-Conversation-Request-ID` / `X-Conversation-Message-ID` / `X-Request-ID` / `X-Root-Request-ID`（每请求生成）。

### 对话活跃上报（WorkBuddyAI）

新增 `ReportChatActivity`：一条 `chat_request_send` 事件（`/v2/report`）即可点亮
growth 连登与领养前置任务，无需真实对话，风控口径每号每天 1 次。

## 变更

### 渠道界面重整

- 「＋ WorkBuddy」→「＋ **WorkBuddyCN**」；「＋ WorkBuddy 国际版」→「＋ **WorkBuddyAI**」（显示名同步）；
- **旧 Qoder（`qoder/*`）从界面撤下**：删除添加入口，不再出现在渠道引导/兼容层预设中；
  代码与路由保留，存量账号照常显示与使用，可平滑迁移到 QoderCN；
- 添加按钮布局固化为：行1 `WorkBuddyCN | QoderCN | TraeWork`，行2 `WorkBuddyAI | QoderCOM | 千问办公`；
- QoderCN 紫色（`#6d28d9`）、QoderCOM 橙金（`#b45309`）主题贯穿徽标/按钮/费率表。

### Qoder 系签到定时

QoderCN / QoderCOM 自动签到固定每日 **10:15**（上游活动 10:00 UTC+8 刷新后的安全时点），
不再跟随全局签到时间配置。

## 修复

- QoderCN 登录后昵称不回填：设备流响应不含 nickname，改为登录后从 `/api/v1/userinfo`
  拉取显示名并写回凭据文件（修复首次绑定后面板显示 UID 的问题）；
- auth 凭据 glob 边界：`qoder*.json` 会吞掉 `qodercn-`/`qodercom-` 前缀文件，
  旧渠道加载器已显式排除，避免账号双计。

## 升级说明

- 旧 `qoder/*` 模型映射仍可用（后端保留），建议尽快切换到 `qodercn/*`；
- QoderCN/QoderCOM 凭据文件分别为 `auths/qodercn-<uid>.json`、`auths/qodercom-<uid>.json`，
  与旧渠道互不兼容（上游凭据区隔离，CN 的 dt- 在国际端点返回 401）；
- 若从 v2.3.x 升级：配置文件无破坏性变更，直接替换二进制即可。

---

# wild-work v2.5.2 — TraeCode 渠道 + 用量统计面板 + Qoder 上下文档位

> 本版包含 **两个社区贡献渠道能力**（TraeCode 渠道、Qoder 上下文档位透传，已按 GitHub 正式流程合并 PR，
> 感谢 @bibibiu-84 与 @youki258）、**用量与积分流水统计面板**、**OpenCodeZen 匿名免费渠道**、
> **单渠道上游代理**，以及 TraeWork 积分可用性判据的实测修正。
> 自 v2.4.1 以来累计 75 个文件变更，属于一个大版本的功能聚合，版本号直接从 2.4.x 跳到 2.5.2。

## 新增

### TraeCode 渠道（`traecode/*`，社区贡献 PR #33）

Trae **代码版**：与 TraeWork 是**同一上游的两个 function**（`solo_agent` vs `solo_work_lite`），
账号体系完全相同——**无需重新登录**，共用 TraeWork 的账号池：

- 与 TraeWork 共享账号与签到/保活调度，仅对话 function 与定价分组口径不同；
- 模型集与 TraeWork 不同：独有 `Doubao-Seed-Code`、`deepseek-v4.1-flash`、`glm-5.3-flash`、
  `kimi-k2.8-preview`、`qwen3.8-flash` 等新版代码模型；
- 定价按主 function 去重（同一模型在 `solo_agent` 与 `_remote` 分组下倍率可能不同，
  实测豆包 Seed-2.1-Pro：`solo_agent=0.08 / _remote=0.8`，对话按主 function 计费）；
- 蓝色渠道主题；映射预设提供「Codex → traecode」。

### 用量与积分流水统计（面板新增「用量与流水」区块）

- **双口径独立统计**：token 流水（渠道×模型）与积分流水（账号的入项/消耗/过期）各记各账，
  不做积分↔token 折算
- 面板提供 4 张汇总卡（Token 总量/请求数/积分消耗/积分入项）+ 时间范围切换（今日/7日）
  + Token 用量折线图（echarts，CDN 加载，离线时表格不受影响）+ 模型用量榜 + 账号积分小计
  + 最近 50 条积分流水（绿=入项 / 橙=消耗 / 红=过期作废）
- 积分过期从「猜」变成「对账」：基于上游余额条目快照差分（TraeWork 用 entitlement_id 精确对账）
- 数据落盘 `data/ledger/*.jsonl`（按月分段），统计仅在打开面板时读取聚合，
  常驻内存近乎为零；流水不含任何 token 凭证
- 注意：统计自本版本上线后开始记录，历史数据无法追溯；首日数据中的「存量额度」是
  各账号现有余额的基线入账

### OpenCodeZen 匿名免费通道（`oczen/*`）

新增第 7 个渠道 **OpenCodeZen（`oczen/*`）**：直接使用 OpenCode Zen 的**匿名免费通道**，
**无需注册、无需登录、无需添加账号**，启动即可用：

- 内置官方匿名凭证（`Bearer public`），开箱即用；也支持在设置中填入私有 API Key
- 自动从上游同步**免费模型清单**（只暴露免费模型 + `big-pickle`），上游增删免费模型时自动跟随
- 面板「账号管理」固定显示一项 **`[OpenCodeZen] 匿名`**，积分区域显示 **不适用**：
  不可添加、不可删除、不可停用、不支持签到与刷新积分
- 支持全部三种接口：Chat Completions、Responses、Anthropic Messages，流式/非流式均可
- 「模型列表和费率」面板中该渠道模型一律标为 **免费（✦ Free）**

常用免费模型（以 `/v1/models` 实际返回为准）：`oczen/big-pickle`、`oczen/mimo-v2.6-flash-free`、
`oczen/mimo-v2.5-free`、`oczen/nemotron-3.5-lightning-free`、`oczen/ling-3.0-flash-fin-free`。

> **说明与限制**：
> - **地域限制**：部分免费模型（如 `muse-spark-*-contributor-free`）对国内直连返回 403
>   `RegionError`。这类模型仍会出现在列表里，自备代理即可使用。
> - **稳定性**：该通道属于上游的非公开承诺接口，上游随时可能调整校验规则或增删免费模型；
>   如遇到大量 403 错误，请关注后续版本更新。

#### Jev 结构化决策端点（`POST /v1/systemone`）

OpenCode Zen 上还有一个免费的结构化决策模型 **Jev（`jev-1.13-free`）**，它不是聊天模型——
不能调 `/v1/chat/completions`（会 500），只能通过专用端点 `/v1/systemone` 调用。
本版网关已新增该端点的透明代理，用法：

```bash
curl -X POST "http://127.0.0.1:7863/v1/systemone" \
  -H "Authorization: Bearer WildWorkAPI" \
  -H "Content-Type: application/json" \
  -d '{"state":"...","questions":{"name":{"type":"noul|choice|score","criteria":...}}}'
```

- 网关负责鉴权 + body 解析 + model 注入 + 伪装头，客户端只需传 `state` + `questions`（含 `criteria`）
- 三种问题类型：**noul**（是/否概率 0~1）、**choice**（多选一 + 概率分布）、**score**（0~N-1 等级分）
- 实测 0.5~1.3s 完成一次决策，`cost:"0"` 免费
- 网关校验 `state`/`questions` 必填，缺则回 400；无 API Key 回 401
- 详见 README §5 Jev 结构化决策端点

### 单渠道上游代理

`config.json` 新增 `proxies` 段，**按渠道单独配置代理**（未配置 = 直连）：

```json
{ "proxies": { "workbuddyai": "http://127.0.0.1:7890", "oczen": "socks5://127.0.0.1:1080" } }
```

面板「设置」弹层可视化编辑；支持 http/https/socks5，热更新即时生效（无需重启）。
适合「仅国际版渠道需要代理、国内渠道直连」的混合场景。

### Qoder 系上下文档位透传（社区贡献 PR #34，修复 issue #27 / #32）

- 模型表解析补齐 `context_config`：默认档（`is_default`）与全部档位表（升序），
  三渠道（qoder/qodercn/qodercom）模型列表现展示真实上下文窗口；
- 请求侧支持客户端 `context_length` / `context_window` 提示透传（Chat / Responses / Anthropic
  三接口均支持），经官方同款校验后注入 `parameters.context_length` + `model_config.max_input_tokens`；
- 非法/缺省档位回落「最大档宁高勿低」口径，与官方客户端广告口径一致；
- `model_config.format` / `source` 透传上游真值——**修复思考过程不暴露**（issue #32：
  旧实现完全不下发 `model_config.source`，思考总开关失效）。

## 变更

- **临期阈值可配**：`config.json` → `schedule.expiring_threshold_hours`（默认 24，下限 24），
  面板设置弹层支持 1/2/3 天切换；`scheduler` 与积分刷新同源取值；
- **面板设置弹层重构**：签到时间/开机自启/监听地址/API-Key/代理/临期阈值统一收进一个设置弹层，
  帮助弹层增加风险声明区；
- TraeCode 渠道挂到费率表（`traecode` 蓝色主题）；
- **费率面板秒开**：入口不再在请求时触发上游网络拉取模型列表，改用后台缓存的最近一次结果
  （每 30 分钟自动刷新），面板打开即时渲染；
- **流水分段保留期收窄**：`data/ledger/*.jsonl` 由「保留 6 个月、单文件整月」改为
  「保留 1 个月、单文件裁剪 7 天」，启动时自动清理故磁盘占用更小；
  用量范围同步收敛为「今日 / 7日」（移除 30 日视图）。

## 修复

- **TraeWork 积分可用性判据修正（重要）**：上游自 2026-09-23 起不再下发 `available_endpoint=1`
  （专用池标记），导致 200 档每日签到积分被误计入可用余额、且被计入临期。经三账号实测
  （该批条目 used 恒为 0），改用 `product_id==209` 判定专用池——**面板显示的可用/不可用/临期
  三段与官网总账重新对上**；`available_endpoint` 判据保留为历史兜底；
- **TraeWork 账号在面板重复显示修复（issue #36）**：TraeCode 与 TraeWork 共用同一账号池，
  但聚合 `/api/state` 时被两个渠道各计一次，导致面板每个账号显示两张卡片。现按
  「别名渠道」去重，列表只显示一次；且账号级操作（刷新积分/明细/删除/停用）统一归到
  TraeWork 主渠道，避免误用 solo_agent 上游；
- 旧版 state 文件（v2.2.0 及之前无 unusable、v2 无 expiring）读入后显示「待刷新」，
  自动刷新首刷后自愈，无需删除 data 目录；
- OpenCodeZen 费率表去除冗余的「免费（匿名通道）」硬编码文案（`✦ Free` 徽章已足够表达）。

## 升级说明

- **从 v2.4.x 升级**：配置无破坏性变更，直接替换二进制即可；TraeWork 无需重新登录
  （TraeCode 与 TraeWork 共账号，升级后自动出现在渠道里）；
- **从 v2.3.x 及更早升级**：首次启动后 TraeWork 积分会显示「待刷新」，等待一轮自动刷新即可；
- 用量统计从本版本上线后开始记录，历史数据无法追溯；
- `data/state-*.json` 向后兼容（只增不减字段），旧文件自动迁移。

---

# wild-work v2.5.3 — 管理面板鉴权 + Qoder 双区签到重试 + 千问办公修复

> 本版以**安全加固**与**签到可靠性**为主：新增**管理面板密码鉴权**（监听非环回地址时强制启用），
> 修正 Qoder 双区（CN/COM）签到可能**整整漏领一天**的调度缺陷，并修复千问办公渠道
> 因上游升级导致的**对话恒 503**、以及一个会导致**账号被反复刷新直至作废**的 token 过期时间计算错误。

## 新增

### 管理面板密码鉴权（安全加固，重要）

面板此前完全无鉴权——只要把监听地址设为 `0.0.0.0`，**局域网内任何设备都能无凭据打开面板、
查看账号、甚至退出程序**。本版新增 `config.json` 的 `admin_password`：

- **为空 = 面板不鉴权**（默认，向前兼容）；此时**只允许监听环回地址**；
- **监听非环回地址（`0.0.0.0` / 网卡 IP）时强制要求设置密码**：未设置则**拒绝启动**并给出提示，
  面板里把监听地址改成 `0.0.0.0` 也会被拒绝（启动层 + 配置保存层双重把关）；
- 登录后下发 **HttpOnly cookie**（7 天有效期，使用中自动续期；SameSite=Lax 防跨站请求），
  服务端**只存 token 的 SHA-256**，重启即失效；**改密码后所有已登录会话立即失效**；
- 登录失败 **5 次锁定该来源 IP 5 分钟**；
- 前端不读取 cookie（HttpOnly），登录态靠 `/api/auth/state` 回传的口令指纹判断；
- **OpenAI/兼容接口的 `api_key` 完全不受影响**——面板密码是给「人」登录的，`api_key` 是给
  AI 客户端用的，两套凭据相互独立；
- 面板设置弹层新增「管理密码」输入框与「退出登录」「清除密码」按钮；低于 8 位会在启动时告警（不阻断）。
- **警示与必填标记跟随选择实时联动**：选 `127.0.0.1`（本机）时不显示警告条与必填星号；
  切到 `0.0.0.0` 或自定义地址时立即出现（黄色警告条 + 「管理密码」label 后的红色 `*`）。

支持 `WILDWORK_ADMIN_PASSWORD` 环境变量配置。

## 变更

### Qoder 双区签到改为「窗口内重试」，避免漏领一整天

上游签到活动**每日 10:00（UTC+8）开放，但活动可能在整点之后才创建**。旧实现每天只触发一次，
一旦那一刻活动还没上线，就会**整整漏领一天**（上游 qoder2api 亦为此专门修复）。

- QoderCN / QoderCOM 改为 **10:00–12:00 窗口内每分钟重试**，直到真正拿到 `claimed` / `already_claimed`；
- 完成状态按「**日期 + 时段**」而非仅日期标记——本工具支持一天多时段签到（如 09:00 / 21:00），
  只按日期标记会让早间成功吞掉晚间时段；
- 签到结果改为**结构化上报**（`provider.CheckinReporter`）：新增 `claimed` / `already_claimed` /
  `no_campaign` / `no_token` / `error` 五种状态。此前用 error 文本判断，**无法区分「活动还没上线」
  与「真出错」**，两者都需要重试；
- 「无可用活动」不再当作成功——这正是漏领的根因；
- 非 session dead 的失败（网络抖动、上游 5xx）在窗口内同样重试；session dead 仍走
  「刷新 token 后重试」的自愈路径；
- 面板「下次签到」时间与实际触发时机同源（含窗口重试分钟），不再显示成 10:01 这种误导值。

## 修复

### 千问办公对话恒返回 503 `Model catalog unavailable`（上游 1.0.4 变更）

上游千问办公 1.0.4 起改为**从请求体 `business` 段解析模型目录**，缺失即拒绝对话——
但**只在推理路径生效**（模型列表、余额、费率都正常），且**HTTP 状态码仍是 200**，
错误藏在 SSE envelope 的 `statusCodeValue=503` 里，因此表现为「对话永远失败但一切看起来正常」。

- 请求体补 `business: {product:"qoder_work", type:"agent", version:"1", feature_switches:{}}`；
- **仅补 `Cosy-Business-*` 静态头不能替代**该字段；
- 上游同时引入了走 WASM 的 `Encode=1` 组包（需额外运行时依赖）。本项目做了**四组对照隔离实验**：
  body 缺 `business` 时，「现有透传 body」与「上游原生重构造 body」**都 503**；补上 `business` 后
  **都 200**——即 **503 只由该字段引起**，原生 body 结构、`Encode=1` 组包、机器指纹均非必要条件。
  故本项目**只补一个字段即可**，无需引入 WASM 运行时依赖。

### 千问办公 token 过期时间单位算错，导致账号被反复刷新直至作废（重要）

上游刷新接口返回的 `expires_in` 单位是**秒**，旧实现按**毫秒**处理——把 7 天压成 604.8 秒：

- 后果链：落盘 `expiresAt` 比真实寿命少约 7 天 → `NeedsRefresh` 几乎恒为真 →
  **每次请求都去刷新 token** → 与千问办公官方 App 高频互踩（refresh token 是轮换的）→
  最终 refresh token 被上游作废、**账号被禁用，只能重新登录**；
- 证据链：上游 `expires_in=604800` 按秒算 = access token JWT 的 `iat→exp`（整 7 天，精确吻合）；
  按毫秒算 = 文件里的错误值（精确吻合）。横向对比同一 `auths/` 目录：workbuddy / trae /
  workbuddyai 的文件 `expiresAt` 与各自 JWT 逐秒一致，**只有 qwenwork 偏离 6.99 天**；
- 修复：refresh 按秒解释，优先取绝对字段 `expires_at`；并在加载凭据时用 access token 的
  **JWT `exp`（上游签名，权威）原地校正历史脏值**（仅内存、只增不减、非 JWT 不动）——
  **存量账号因此自动恢复，无需重新登录**。

> 同族的 `qoder` / `qodercn` / `qodercom` 也带着类似的单位标注，但它们的 token 是 `dt-`/`drt-`
> 不透明串，**没有 JWT 可交叉验证**，在拿到证据前**不做改动**。

### OpenCodeZen 匿名渠道不再因单次错误冷却（导致整条渠道下线）

OpenCodeZen 是**匿名免费渠道**，整池只有**一个虚拟账号且不可重登**。此前的错误处理把它
当作普通多账号渠道：任何账号级惩罚实际上都等于**整条渠道下线**——因为无号可轮换，
惩罚后请求会在挑号阶段直接返回 `503 no_healthy_account`，连「稍后重试」都做不到。

实测确认两条错误路径会惩罚唯一账号：

- **429（限流）→ 冷却**：旧设计认为「429 短冷却是唯一需要的背压」，但实际效果是
  **第 2 个请求被挡成 503**，而不是把上游 429 透传给客户端，反而丧失了按 `Retry-After` 退避的能力；
- **传输层错误 → 累计 `errCount`**：默认累计 3 次即冷却——网络抖动几下就足以让整条渠道下线。

修复：新增 `server.Runtime.SingleAccount`（**渠道结构属性，不硬编码渠道名**），
对该类渠道**任何错误一律原文透传**：不冷却、不累计错误、不禁用；
启动时额外调用 `Pool.ClearPenalty` **自愈旧版本遗留的冷却**（否则升级后渠道仍然下线）。

> 修正后「单账号就不可惩罚」成为一条统一约束，未来若再接入同类匿名/单账号渠道，
> 只需设标志，不必再动 handler。

## 验证

- 千问办公：`dist/auths` 本地凭据实测 `pro` / `flash` / `qwen3.8-max-preview` 三档，
  流式与非流式（经真实 daemon 的 `/v1/chat/completions`）**全部 200** 正常作答；
- 面板鉴权：环回无密码可直连、`0.0.0.0` 无密码拒绝启动、`0.0.0.0` + 密码时未登录 401 /
  错误密码拒绝 / 正确密码下发 cookie 后可访问、连续错误 5 次触发 IP 锁定；
- 设置弹层联动：Playwright 实测 `127.0.0.1` / `0.0.0.0` / 自定义 `localhost` /
  自定义 `192.168.1.100` 四种选择下的警告条与必填星号显隐均符合预期；
- `go build` / `go vet` / `go test`（全部 18 个包）通过；新增回归测试覆盖
  `expires_in` 秒语义、JWT 校正、签到窗口重试与完成状态、面板会话与限流；
- OpenCodeZen：遍历 400/401/402/403/404/409/429/5xx 断言唯一账号均不被冷却/计数/禁用
  且上游原文被透传；429 后第二个请求仍真正到达上游（旧实现会被挡成 503）。
  回归测试已验证：暂时关闭修复后 3 个用例失败，恢复后全部通过。

## 升级说明

- **配置无破坏性变更**，直接替换二进制即可；`admin_password` 缺省为空 = 面板不鉴权（保持旧行为）；
- **若你此前监听 `0.0.0.0`**：升级后需先在 `config.json` 补上 `admin_password`（或把监听改回
  `127.0.0.1`），否则程序会拒绝启动并给出明确提示；
- 千问办公账号无需重新登录（历史 `expiresAt` 会在加载时自动校正）；
- OpenCodeZen 无需任何操作（旧版遗留的冷却会在启动时自动清除）；
- `data/state-*.json` 向后兼容（只增不减字段）。

---

# wild-work v2.5.4

> 发布主题：**新增第 9 个渠道「智谱清言（glm）」** + 管理面板费率页多标签改版 + 一批由社区贡献与日志实证驱动的修复。
> 本版共 14 个提交、56 个文件（+9841/−1459）；含 1 个新渠道、3 个社区 PR、6 个 issue 修复。

---

## ✨ 新渠道：智谱清言（`glm/*`）

对接智谱清言（chatglm.cn）**网页版私有接口**（非 open.bigmodel.cn 开放平台），按「额度」计费而非 token。

- **4 个实测可用智能体**：ChatGLM / AI搜索 / 清言PPT / 视频助手；三个 chatglm 变体（普通/推理/沉思）共用底层模型 `moe_53f`，模型名带上游代号后缀（如 `glm/chatglm:moe_53f`），旧名保留为别名不断供
- **登录**：面板一键拉起**独立 profile** 的 Edge/Chrome（CDP 自动捕获 Cookie，零第三方依赖、零 WebView2），多账号逐个添加互不干扰；自动路径失败时自动降级「手工粘贴 `chatglm_refresh_token`」兜底
- **每日积分**：`daily_login_score` 已接入保活流程（该接口网页端打开页面时自己就会调，幂等安全）；「签到」的实质是保活对话，自动化边界 = 保活对话 + 积分读取，不碰任何写操作（伙伴/群聊任务明确不做）
- **跨平台**：Windows/macOS/Linux 均可（只需系统装有 Edge 或 Chrome）；
  贡献者 ttales430 已将协议逆向成果独立开源为 [glm2api](https://github.com/ttales430/glm2api)

**已知边界**（登录弹窗内有同等提示，请知悉后再启用）：

- ⚠️ 新账号添加后积分为 0 是正常的：需在**智谱清言手机 App** 登录一次才发放额度（+3000，随后 +500）——上游行为，对照实验证实，Web 端无激活接口
- 不支持 tool_calls（上游协议无此机制）、不支持图片输入（图像消息被剥离）、服务端对话不复用（上下文由本工具逐轮重放）
- 体验渠道定位：对话与搜索可用，依赖函数调用/多模态的客户端（如 Codex）请勿路由到此渠道

**接入过程中发现并上升为通用决议的两个 bug**：

- **R34 调度器漏启动**：新增渠道时漏写 `go xxxSch.Run(sctx)` 会导致该渠道自动签到/保活从不运行——不报错、不崩溃、手工触发仍可用，极难发现。新增静态扫描回归测试钉死此形态
- **R35 流式超时掐断长流**：`http.Client.Timeout` 覆盖整个响应体读取，长回答会在超时点被掐断且无终止帧（实测触发 5 次）。glm 采用独立 `StreamHTTP`（不设 Timeout，照 traework 模式）

## 🖥️ 界面改版

### 费率面板：单页长表 → 渠道多标签

9 个渠道的模型费率原本挤在一张长表里（几百行，翻找困难）。改为**每个渠道一个标签页**：

- 标签上带模型数量角标，点击即切，不重建 DOM（滚动位置不跳）
- 非当前渠道的面板直接隐藏，刷新费率后保持当前选中标签
- 各渠道表格列结构不变（双列模型/倍率、能力图标、上下文窗口标注）

### 智谱清言按钮归位 + 登录风险告知

- 渠道添加按钮改为两行布局，glm 与其余渠道对齐
- 「＋ 智谱清言」弹窗内置琥珀色风险告知块（已知边界如上），确认后才发起登录

## 🔧 修复

### 积分流水：同 key 重复资源重复记账（#38）

WorkBuddy 伪键「套餐名|到期日」可对应多条独立套餐，逐条差分会重复记 spend、快照只留末条导致下次继续错。修复：差分前按 key 聚合求和，每 key 每次刷新最多一条事件；升级首启一次性把旧错误流水归档为 `old-credit-*.jsonl`（不进查询口径、随保留窗口自清）并重建 baseline。

### WorkBuddyAI：9 个模型倍率从 unknown 变为真实值（#39）

并入上游 `/v3/config` 目录（实测国际版可用）：deepseek-v4.1-flash x0.00（免费）、gpt-6-astra x6.67、kimi-k2.8-preview x0.77、**deepseek-v4.1-flash-sg x0.03**（新增模型）、**glm-5.3-flash x0.06**（新增模型，官方客户端同价）等；同 id 冲突以 v3 为准（hy4-preview 修正为 x0.29）。上游 v2/v3 均未下发费率的模型继续显示 unknown——不编数据。

### 费率面板：模型列表不再整组消失（#40）

QoderCN/QoderCOM（按设计无静态兜底表）在缓存过期后整组从费率面板消失。三层修复：

- 过期缓存沿用展示（陈旧比空好），模型缓存获得后台定时填充源（随费率 30min 周期刷新）
- **冷启动 401 自愈**：模型拉取路径此前的 token 刷新缺失，账号 token 临期时静默失败并进 5 分钟负缓存，费率与模型两条路径行为不一致。现与费率路径同款——拉取前 refresh + 落盘，失败显式记日志
- **登录误杀缓存**：任何渠道登录新账号时会清空全部渠道的模型缓存，但随后的刷新只拉费率不拉模型 → 其它无静态兜底渠道从面板消失直到下个 30min 周期（生产实测消失 28 分钟）。现失效后立即同步重建

### TraeWork：专属积分已升级为通用积分，撤回「不可用」标注（#44）

2026-09-23 引入的 `product_id==209` 判据被本仓日志实锤证伪：99 次对话期间可扣池余额纹丝不动（恒 3086），而「不可用」小计 2200→1846（−354，恰为对话消耗量）——**扣费实际发生在被判为「不可用」的池上**。撤回后：面板不再误标，账号池路由恢复使用这批真实可扣积分（每账号约 +2000）。

### qoder 系：偶发 101 Signature invalid（PR #45）

签名串与 `cosy-date` 头各自取一次时间，长会话（数 MB 上下文）下跨秒概率随 body 增大而升高 → 上游 101。四处独立副本同改：`AuthHeader` 返回签名所用时间戳，`ApplyHeaders` 复用它，全链路只剩一次取时；回归测试以注入时钟锁死契约。

### TraeWork/TraeCode：模型目录被 1MB 上限截断（#41，PR #43）

`solo_agent` 的目录响应 1.28MB 被 `1<<20` 截断 → JSON 解析失败 → 静默回退静态表（面板只有 16 个模型）。上限提至 8MB 并改为**超限显式报错**（不再把「自己截断」伪装成「上游坏 JSON」）；实测 `/v1/models` 从 16 恢复到 49。

### 请求体上限 8MiB → 32MiB（#30 用户反馈）

原 8MiB 上限对纯文本绰绰有余，但多模态大图以 base64 内嵌请求体时体积膨胀约 1.37 倍，
十余 MB 的截图即触发 413。提至 32MiB；超限仍**明确回 413 说真话**
（v2.3.1 修复的「静默截断误报 invalid_model」行为不变），错误文案同步带上 MiB 数字。

## 🚄 性能

### 管理面板打开卡 3~10 秒（#47，PR #49）

echarts 的旧 CDN 源响应 `no-store`，**每次打开面板都重下 751KB**。换用 registry.npmmirror.com（同一份文件，sha256 一致）后：首次加载资源 ~100ms，二次打开 **0ms（缓存命中）**。

## 📦 升级说明

- 直接替换 `wild-work.exe`，配置/账号/流水**零迁移**；积分流水旧错误条目首启自动归档，无需手工处理
- 智谱清言：面板「＋ 智谱清言」→ 阅读风险告知 → 在弹出的独立浏览器窗口登录 → 自动完成；若自动路径不可用，界面会给出手工粘贴指引；**添加后记得手机 App 登录一次激活额度**
- 升级后建议在面板点一次「刷新积分」：TraeWork 账号的「不可用」积分将并入可用余额

## 🙏 致谢

本版包含 4 个社区贡献（均已合入 master 并保留作者署名）：

| 贡献者 | 内容 |
|--------|------|
| [@xxhhlk](https://github.com/xxhhlk) | #43 模型目录上限修复、#45 签名时间戳同源 |
| [@ttales430](https://github.com/ttales430) | #46 智谱清言渠道（含协议开源 [glm2api](https://github.com/ttales430/glm2api)） |
| [@jianzhangg](https://github.com/jianzhangg) | #49 echarts CDN 换源 |

以及 issue 报告者：[@HappyCode-HC](https://github.com/HappyCode-HC)（#38/#39/#40/#44）、
[@ciot-plus](https://github.com/ciot-plus)（#41）、[@jianzhangg](https://github.com/jianzhangg)（#47；#42 已定位待议，未随本版修复）。

## 📋 全部变更

```
c9b1313 fix(app): afterAccountAdded 失效模型缓存后立即重建
0bf1f4c feat(server): 请求体上限 8MiB → 32MiB
7dac299 fix(models): fetchRuntimeModels 补 401 自愈 + 失败显式日志
d77c874 fix(ui): 费率多标签——清理遗留的孤儿 table 开标签
8bef42c fix(ui): 费率标签切换——非 active 面板也渲染到 DOM
9128c4e ui(panel): 费率表收束为渠道多标签面板，tab 切换不重建 DOM
2367086 ui(panel): 智谱清言按钮归位两行布局 + 登录弹层增加体验渠道风险告知
b384648 fix(workbuddyai): 并入 /v3/config 目录，补齐 extraModels 的真实倍率 (issue #39)
ea7b8ae perf(panel): echarts CDN 换用 registry.npmmirror.com (issue #47)   [PR #49]
b2daf6e fix(panel): 费率面板模型列表不再因缓存过期整组消失 (issue #40)
080ee99 fix(traework): 200 档签到（pid=209）已升级为通用积分 (issue #44)
65ea72d feat(glm): 新增智谱清言渠道                                        [PR #46]
1fbc3f7 fix(cosy): 签名时间戳与 cosy-date 头同源                           [PR #45]
e58cc78 fix(traework): 模型目录读取上限 1MB → 8MB (issue #41)              [PR #43]
b719ff4 fix(ledger): 同 key 重复资源先聚合再差分 + 归档旧错误流水 (issue #38)
```

---

# wild-work v2.5.5

> 发布主题：**社区 3 个 PR 入库 + 一次性修复流式截断伪装成功（issue #42）、TraeWork 登录首因掩盖（issue #50）、WorkBuddyAI 模型级限流拖垮整账号（issue #53）**。
> 本版共：3 个已合 PR（来自 xxhhlk）+ 4 项变更（截断修复 / 登录修复 / 模型级限流 / 流式超时推广），上次 tag v2.5.4 之后累积 6 个提交。

---

## 🔧 已入库的社区 PR（来自 xxhhlk）

| PR | 内容 |
| --- | --- |
| #51 | **qoder 系带 tool_calls 的 assistant 消息 content 为 null 致上游整请求拒答**：在服务器层 `rewriteModel` 规范工具轮空 content；实测矩阵 + 回归测试锁定。放对位置（它覆盖不了 PrepareBody 的渠道，且兼容响应层复用内层） |
| #54 | **去掉告别弹窗上的 `MB_DEFAULT_DESKTOP_ONLY`**：弹窗回到屏幕中央、不再半屏出界，且避免锁屏/RDP/UAC 下 MessageBox 永不返回 |
| #55 | **Win 托盘菜单图标用 PNG+ICO 容器 + 退出前摘除图标**：修掉上游自研 PNG 编码器坏（长度恒 0/CRC 错）导致的图标空白，退出不再留幽灵图标 |

## 🐛 本版新增修复

### issue #42 — 流式截断被伪装成「正常收尾」（[DONE]）

**现象**：Zed 等严格客户端偶发报 *tool input was not fully received*，原样重试往往就成功；参数越长/并行 tool_call 越多越容易触发；直连复现排除网络跳。

**实证**：qwenwork / qodercn / qodercom / qoder 四份 `sse.go` 的 `sawDone` 是**死变量**（声明后从不赋值）。于是：
- 上游连接中断 / 读超时被掐断，或断在半个帧上（末行无换行），出口照样补 `data: [DONE]`；
- 客户端看到「以 `[DONE]` 完美收尾」的流，只是 tool_call `arguments` 少了后半截 → 只能报「输入没收全」，而网关日志**没有任何错误**，极难排查。

**修法**：
1. `parseNestedSSE` 增加 `truncated` 出参（读错误 / 半帧 → true），`streamAsOpenAI` 里截断时改发一帧 OpenAI 规范 `error`（`code: upstream_truncated`）且**不发** [DONE]。
2. 通用流式路径（WorkBuddy/WorkBuddyAI/oczen 共用 `upstream/sse.go`）同样改造。
3. 刻意保留：上游「正常 EOF 但漏发 [DONE]」（帧完整、末行有换行）仍兜底补 [DONE]，避免误伤本就补 DONE 的渠道。
4. **流式超时推广到全渠道**（对齐 R35）：之前只有 glm / traework 有独立 `StreamHTTP`（无 `Client.Timeout`），其余 7 个渠道（qwenwork/qodercn/qodercom/qoder/workbuddy/workbuddyai/oczen）的 `ChatStream` 全用带 Timeout 的 HTTP ⇒ 长流式会在超时点被掐断。现全部补上 `StreamHTTP`，并同步修正 main.go **两处** `applyProxies`（启动 + 面板热更新）都传入 `{HTTP, BillingHTTP?, StreamHTTP}`，避免流式漏掉代理。

**回归测试**：`internal/{qwenwork,qodercn,qodercom,qoder}/stream_truncation_test.go` + `internal/upstream.TestStreamTruncationNotDisguisedAsDone`，覆盖四种输入（传输层错误 / 半帧 / 正常 [DONE] / EOF 漏发）。

### issue #50 — TraeWork 登录恒报 400/10101（首因被换 origin 掩盖）

**现象**：浏览器授权完成，但后台用 AuthCode 换 token 恒失败，每 ~2s 刷一条 `400 {"Code":"10101","Message":"无效参数：{__Message.field}."}`（占位符原样返回），直到超时/取消，账号始终加不进去。

**实证根因**：
1. `ExchangeAuthCode` 对 **4xx 也 `continue` 换 origin** 重试，把首选 `api.trae.cn` 的真实错误（403/20401 设备数上限）覆盖成回退 origin `api.trae.com.cn` 的 `400/10101` 后再打印 ⇒ 表象彻底指向「参数写错了」；
2. authCode 一次性，4xx 属终态，旧版却每 2s 重试一次刷屏；
3. **设备号每次登录随机重新生成**：`login_trae.Start` 每次 `randHex(32)`，每点一次「+ TraeWork」都相当于新设备，逼近「同一账号最多 10 台设备」上限。

**修法**：
1. **4xx 立即终态**：`ExchangeAuthCode` 对 4xx（除 429/408）返回携带**首个** origin 真实响应的 `*AuthCodeRejectedError`（含 origin/status/body），不再换 origin 掩盖首因；429/408/5xx/传输层错误仍视为暂时性继续重试。
2. **单表识别 20401**：`IsDeviceLimitReached` 命中 `403 + 20401 / device limit` → 可行动提示「去其它设备登出释放名额（同一账号最多 10 台）」。
3. **终态固化 + 轮询短路**：`login_trae.Poll` 把终态错误写入 `login-state.json` 的 `Err` 并清空 AuthCode，后续轮询直接短路，不再每 2s 重消耗同一次性 authCode 刷屏。
4. **设备号持久化**：复用并落盘 `device-id.json`（`login-state.json` 同目录、独立文件、不复用一次性 state），官方客户端本就持久化设备号。

**暂未做**：版本常量对齐 0.1.69（issue 自标「未证实是成因」，行为侧有风险，无证据不动）。

### issue #53 — WorkBuddyAI 模型级 429 拖垮整账号（最小修复）

**现象**：A 的 `deepseek-v4.1-flash` 撞上游每日上限后，A 上还能用的 `gpt-5.6-luna` 也跟着不能用。

**根因**：上游按**模型**限流（6004 / body 含 *switch to the other models*），但 `Classify` 把它归进账号级 `ErrSoftRate` → 冷却整个账号，其它模型一起被拖进 60s 软冷却并被粘性路由跳过。

**修法（最小、低风险，不做大架构改动）**：`workbuddyai.Classify` 对含该标记的 429 判为 `ErrPassthrough`（请求级透传、不冷却账号），透传原文让客户端按 Retry-After 自退避或换模型——与 R16 单账号渠道同哲学。
**明确不做**：pool 升级到 model 维度、`stickyKey` 改为 `(kind,model)`、state v4——那是动 pool/state/handler 三核心、约 370 行的大改造（issue 作者已主动提出可拆两个小 PR，需单独评估立项）。

---

## ⚠️ 已知边界

- `MB_DEFAULT_DESKTOP_ONLY` 的移除：双屏定位本机无法实测（项目单显示器环境）；如需固定主显示器，正确做法是给 `MessageBoxW` 传 owner HWND（超出本版范围）。
- TraeWork 20401 的**确切成因**仍是 issue 里未证实项（同一账号装官方客户端能登录成功）——本版修复了「首因透出」与「设备号持久化」两个确定性正确点，真实错误码能否解现场需在修复后版本复现确认。
- 模型级限流判据（`switch to the other models`）**仅对 WorkBuddyAI**生效；其它渠道的 429 语义仍是账号级。

## 📎 升级提示

- 本版无需迁移 state（不动 `state-*.json` 格式）。
- 流式超时推广后，长回答不再因 `Client.Timeout` 被从中间掐断；若你的 `config.json` 里 `upstream.timeout_seconds` 调得很小，流式场景不再受限于它（非流式一问一答仍受保护）。
---

# wild-work v2.6.0 — 三个新渠道（MonkeyCode / 商汤小浣熊 / 讯飞 Loomy）+ 用量积分四处修复

> 发布主题：**社区贡献的三个新渠道一次性入库**（MonkeyCode、商汤小浣熊、讯飞 Loomy），渠道数升至**十二**；
> 同时修复**四个用量/积分统计问题**（月初看不到当月数据、签到收入不入账、Trae 系 token 流水恒空、流水排序错乱）。
> 上次 tag v2.5.5 之后累积 16 个提交。

---

## 🆕 新增渠道（社区贡献，来自 xxhhlk）

### MonkeyCode（`monkeycode/*`）— PR #65

平台托管的模型聚合服务（后端接 11 家提供商），一个渠道覆盖一批模型。

- **按模型声明的 `type` 分流**：Anthropic 形状走 `{base}/messages`，Responses 形状走 `{base}/responses`，两路都是「每轮带完整上下文」的无状态 SSE（无 VM、无任务会话、无会话 id 复用）。
- **导入型凭据**：面板「＋ MonkeyCode」读取本机官方客户端（ohmyagent）的 `settings.json`，一个账号 = `oma_` api_key + `omas_` signing_secret，另有控制台会话 Cookie（拿不到不影响对话）。
- 上游无 `GET /models`（返回 405）→ **模型表为静态清单**（25 个模型，basic/pro/ultra 三档）；无额度/刷新接口 → 额度恒 0、`RefreshToken` 为空实现。
- 未知模型本地 400（不请求上游，不罚号）。

### 商汤小浣熊（`raccoon/*`）— PR #64

- **两条添加路径**：① 面板主按钮走**浏览器授权登录**（登录期间临时把 `office-raccoon://` 协议回调指向本工具以接住授权码，结束立即恢复注册表；启动时另有残留自愈）；② 弹窗次按钮「从客户端导入」读本机 `.box-agent/config/auth.json`。两条路拿到同一账号，落盘形态一致。
- 凭据 `access_token` ≈2h + `refresh_token` ≈30d，保活每 4 小时一次以减少「请求先 401 再刷新」的往返；无签到端点；上游默认档即最深思考，故不接档位面。

### 讯飞 Loomy（`loomy/*`）— PR #63

- **导入型**：面板「＋ Loomy」读本机 `C:\Users\Public\Loomy\<hash>\userData\auth-session.json`（枚举 hash 子目录，跨账户跨版本都能命中）。
- **上游无 refresh 端点**，session ≈14 天，到期需重新登录并再次导入；故 `RefreshToken` 留空、定时任务全关（保活会被按「无 refresh token」跳过，但每天仍空跑一次并记失败）。
- **鉴权失败是 HTTP 200 + 业务码 `100002`**（不是 401）——业务码判定必须排在状态码判定之前，否则失败会被当成成功。

### 三条 PR 带来的共享增量

| 文件 | 增量 |
| --- | --- |
| `internal/provider/provider.go` | `ErrBadParams` / `ErrImageInvalid` 错误类（请求级，不罚号不轮转）；`ResourceItem.InfoOnly`（只展示、不计入小计） |
| `internal/provider/stream.go` | 空闲看门狗 `IdleReader` + 截断补帧（无总超时 client 的空闲兜底） |
| `internal/provider/codemarker.go` | `CodeMarker`：业务码判定收在一处 |
| `internal/auth/auth.go` | `Auth` 增 `SigningSecret` / `ConsoleCookie` / `BaizhiCookie` 字段；`LoadMonkeyCodeDir` / `LoadRaccoonDir` / `LoadLoomyDir` |
| `internal/app/app.go` | `POST /api/account/import_local`（导入型渠道统一入口） |

> 生产验证：三渠道均在**真实账号 + 真实上游**上跑过端到端（隔离实例，凭据用后即删）；合计 71 个测试函数，全部对假上游、不依赖网络。

---

## 🐛 本版修复

### 1. 面板「近 7 天」每月 1~6 号看不到当月数据（issue #59）— PR #58 / #66

**现象**：月初打开面板，Token 折线图停在月底，当月模型全部消失；积分 7 天视图全空。用户实测同一份数据少了约 2/3（194M → 549M token）。

**根因（两处叠加）**：

1. **月份枚举跳月**：`Query` 从 `from` 起按 **+15 天** 步进枚举月份分段。7 天窗口跨月的常态下（`from` 落在上月 25 号之后），步进一步就越过当月 ⇒ 当月分段整月不被扫描。每月 1~6 号必现，跨年同理。
2. **`entries` 未排序**：分段枚举用 `map`，`range` 顺序随机；跨月时会把当月条目排到上月之前，前端按「升序数组 + 倒序分页」渲染时表现为**最新记录排到后面几页**。

**修法**：① 改为按「`from` 所在月 → `now` 所在月」**逐月步进**；② `Query` 返回前显式 `sort.SliceStable` 按时间升序。

**回归测试**：`TestQueryCrossMonthSegments` / `TestQueryMonthEnum`（含跨年）/ `TestQueryEntriesTimeSorted`。

> 附带说明：仓库里 `TestQueryAggregation` / `TestDiffCreditsDuplicateKeys` 两个测试**一直只在月初变红**（往当月文件写数据、被测代码只读上月），正是这个 bug 的探针。修复后稳定通过。

### 2. 签到/周期发放的收入从不进账本（账本只降不升）— PR #61

**现象**：9 月账本 26 个账号整月 earn **只有 baseline 一条**——每日签到（+100/天）与月周期发放全部漏记，面板收入恒为 0。

**根因**：`DiffCredits` 对「快照中不存在的新 key」直接 `continue`，把上游每次发放都静默吞掉。

**修法**：非首次出现的新 key 且 `remain>0` 时记一条 earn；首次账号仍只记一条「存量额度」baseline，同 key 重复条目先聚合求和再差分（issue #38）的口径不变。

**实测**：修复后 26 账号每日签到 26/26 全入账（10-03 +2600、10-04 +2600），逐条累计与上游 remain 分毫不差。

### 3. Trae 系（traework/traecode）token 流水全丢 — PR #58

**现象**：模型在用、客户端自己显示的 token 数正常，但**面板 token 恒 0**（`src=none`）。

**根因**：SOLO 协议事件序 `output → token_usage → done`。`done` 分支旧序**先 `writeChunk` 再取 `pendingUsage`**——而 `writeChunk` 会把 `pendingUsage` 附加进末 chunk 后置 `nil`，于是 `usage = pendingUsage` 永远拿到 nil。客户端不受影响（usage 已随末 chunk 透传），只有网关自己记账的 `Stream()` 返回值恒空——这正是它难被发现的原因。

**修法**：`done` 分支先 `usage = pendingUsage` 再 `writeChunk`（两行换序）。

### 4. Trae 流内业务错误伪装成正常收尾 + 账号不冷却 — PR #61

**现象**：上游 SOLO 在流中途回 `event:error`（3004 限流 / 1005 权益不足）时，客户端看到「正常结束、内容莫名其妙」，拿着半截回答继续跑；账号不冷却，重试必然再撞同一号。

**根因**：错误分支写成 `delta.content` + `finish_reason:stop` + **补 `[DONE]`**，且函数返回 `nil`；更糟的是 `NoteSuccess`/`stickySuccess` 在读流**之前**已执行，粘性路由把请求钉死在中招账号上。

**修法三件套**：

1. `solosse` 错误分支改发 OpenAI 规范 error 帧（限流标记 `upstream_rate_limited`）、**不补 `[DONE]`**、把错误返回调用方；
2. 新增 `provider.StreamErrorClassifier`，handler 按 kind 冷却账号（软 60s / 硬 12h / 禁用），server 层不 import 具体渠道包；
3. 粘性路由见 `status.Cooling` 自动让位，无需显式 `stickyClear`。

**兼容层必须识别 error 帧**：`gateway.parseChatSSELine` 此前只认带 `choices` 的分片，error 帧被静默丢弃，致 `/v1/messages` 发 `end_turn`+`message_stop`、`/v1/responses` 发 `response.completed`+`[DONE]`，把失败伪装成成功（该缺口对内层所有渠道通用）。**协议合规**：Anthropic `error.type` 是 9 元判别联合，限流映射 `rate_limit_error`；Responses 用 `response.failed`，私有码只放自由 `code` 字段。

**生产实测**：09:13 真实 3004 触发完整链路——粘在 A 号 → 撞 3004 → `stream error cooled kind=soft_rate cooldown=1m0s` → **1 秒后**换到 B 号 → B 也撞 → 冷却 → C……当日 11 次冷却全部正确触发换号，60s 后自动恢复。

### 5. 四个「无定时任务」渠道不再每天空跑 — PR #56

**现象**：账号卡片每天固定出现一次红色「签到失败」标签（消息「qoder 暂无签到活动」/「no refresh token」）；千问办公更严重——注释写着「定时保活会与 App 互踩」，但每天 22:00 的保活批次照常跑。

**根因**：`scheduler.New` 用 `len(...) == 0` 判默认值，把 `nil`（未配置 → 落默认）与 `[]int{}`（本渠道没有这类任务）混为一谈，调用方「显式不要」的意图被兜底成默认时间。

**修法**：两处判据改 `== nil`；qoder / workbuddyai / qwenwork / oczen 四处调用点改传显式空切片；`Run()` 补「两个列表都为空时阻塞等 ctx/配置变更」（否则 `nextFireMinutes` 返回零值会变成每天 1440 次空转）。

---

## 🎨 面板

- 账号卡片新增**冷却状态**显示（「冷却至 MM-DD HH:MM」琥珀标签 + hover 原因）——此前后端早已透出 `cooling/until/reason` 但前端从未渲染，表现为「积分明明很多却报 503/限流」而卡片毫无提示。
- 新增**渠道积分汇总条**（每渠道可用/临期/合计，与账号卡片同源）。
- 积分流水与模型榜的渠道列改为彩色徽标；积分折线图系列名带渠道前缀（跨渠道同名昵称可区分）。

---

## ⚠️ 已知边界

- 三个新渠道均为**单作者验证**，无第三方用户验证；亦**不覆盖多账号并发**下的路由与冷却。MonkeyCode 的 `pro/*` / `ultra/*` 整档未复测（账号无权限，实测 403）。
- 依赖上游返回结构的字段（模型目录、费率、档位表）上游一改就得跟着调；MonkeyCode 的模型表是**静态清单**（上游 `GET /models` 返回 405）。
- 小浣熊的浏览器授权登录需临时改写 HKCU 的 `office-raccoon` 协议注册（登录结束即恢复，启动有自愈）；非 Windows 平台该路径为桩实现，只能用「从客户端导入」。
- TraeWork 3004 的限流维度**按账号级处置，但证据不足**：观察仅 1 例且来自 checkin 路径，只足以排除 IP/全局级。因软冷却仅 60s，判据不成立时最坏影响是闲置一分钟，故维持现处置。
- 本版不动 `state-*.json` 格式，无需迁移。

## 📎 升级提示

- 新增三渠道后面板渠道按钮为**两行五列**：
  行1 = WorkBuddyCN / QoderCN / TraeWork / MonkeyCode / Loomy；
  行2 = WorkBuddyAI / QoderCOM / 千问办公 / 小浣熊 / 智谱清言。
  导入型渠道点按钮即为「导入」动作（读本机已登录客户端凭据，不需要浏览器登录）。
- 若你的 `auths/` 下已有同名前缀文件不受影响；新增渠道各自使用独立 `state-*.json`。
- 账本修复生效后，**新产生**的签到收入会正常入账；早先漏记的历史收入不会追溯补录（上游已不提供可回算的快照）。

---

## 致谢

本版三个新渠道及多数量化修复来自社区贡献：

- **xxhhlk** — MonkeyCode / 商汤小浣熊 / 讯飞 Loomy 三个渠道（#65 / #64 / #63）、月初数据丢失的月份枚举修复（#58 的问题一）、`entries` 排序修复（#66）、scheduler nil-vs-empty 修复（#56）
- **jianzhangg** — 月份枚举与 Trae 系 token 流水修复（#58）
- **ttales430** — 签到收入入账与 Trae 流内错误处理修复（#61）

相关协议逆向成果已由作者开源独立维护：[`xxhhlk/raccoon2api`](https://github.com/xxhhlk/raccoon2api)、[`xxhhlk/loomy2api`](https://github.com/xxhhlk/loomy2api)、[`codkeep/MonkeyCodeReverseEngineer`](https://github.com/codkeep/MonkeyCodeReverseEngineer)。

---

# wild-work v2.6.1 — 运行统计面板（第三 tab）+ 面板两处易用性改进 + 托盘像素图标

> 发布主题：**面板新增「运行统计」tab**（今日收入/花费、平台概览、粘性接棒、临期预警、
> 模型消耗、请求日志、异常账号、运行日志，30s 自动刷新），渠道标签显示余额、
> 汇总条可点击筛选；托盘菜单图标改为像素画。
> 上次 tag v2.6.0 之后累积 11 个提交（含 5 个社区 PR）。

---

## 🆕 运行统计面板（社区贡献，来自 [@ezjbc](https://github.com/ezjbc)）— PR #71 / #72 / #73

面板第三个 tab，8 个区块，全部数据**进程内直调**（无 HTTP 自环、无额外进程/端口）：

| 区块 | 内容 |
| --- | --- |
| 今日情况 | 签到收入 / 今日花费 / 账号数 / 里程碑提示 |
| 平台概览 | 各渠道账号数、余额、今日进出、7 日内到期、token 消耗 |
| 使用中接棒 | 粘性路由当前钉住的账号与已连续成功请求数 |
| 最近临期 | 到期日升序 + 按今日消耗速度外推的预计作废量（风险号标红） |
| 模型消耗 | 按模型的 token / 积分 / 请求数 / TTFB / 吞吐均值 |
| 请求日志 | 最近请求行（模型 / 流式标记 / 状态码 / TTFB / 耗时 / 吞吐） |
| 异常账号 | 停用 / 冷却 / 错误累计，带摘要徽章 |
| 运行日志 | 尾 200 行，15s 刷新 |

- **口径独立**：`internal/stats`（内存 + `data/stats.json` 按日归档）与既有 `internal/ledger`
  （磁盘 JSONL 双流水）**并列存在、互不写入、不追求数字对齐**——「用量与流水」tab 仍是
  ledger 口径，两者各自标注。消耗走**余额下降差值**、收入走**日志签到事件**
  （「登录即自动签到」场景差值恒 0 漏记，故不能用差值）、逐请求 token 走 usage 帧精确值。
- **持久化**：`data/stats.json` 原子写（tmp+rename），跨重启保留按日历史；「今日」计数跨天自动清零。
- **前端健壮性**：30s 常驻轮询；拉取失败时标题显示红色「拉取失败 · 数据停止于 HH:MM:SS」角标而非静默空白。
- 新增端点 `GET /api/stats`、`GET /api/stats/logs?limit=15`（自动过既有 cookie 会话守卫）。

合计 49 个新单测（差值记账 / 事件解析 / 视图 / 持久化 / 端点守卫 / 喂入器）。

## 🎨 面板改进（社区贡献，来自 @ezjbc）

- **积分汇总条可点击筛选**（PR #68）：点某个渠道的汇总 chip → 账号区只显示该渠道卡片，再点取消；
  有筛选时出现「全部」重置 chip。账号多了以后不用再一张张翻。
- **费率面板渠道标签显示余额**（PR #69）：切到某渠道即可看到「余额 N 分」，不用切回账号页自己加；
  **模型名可点击复制**完整 `渠道/模型`，配客户端时直接粘。

## 🖥️ 托盘菜单图标改为像素画

三个菜单项图标由「纯色小方块 + 白边」改为 16×16 手绘像素画，色彩语义不变：

- 🔵 **打开主界面** — 外链图形（方框 + 右上斜箭头）
- ⚪ **查看日志** — 文档图形（白纸 + 折角 + 三条文本线）
- 🔴 **退出** — 电源符号（圆弧 + 顶部竖线）

仍符合「纯 Go 生成、无外部图标文件」的既定约束：不引入 emoji（Win32 菜单走 GDI 渲染，
不支持 COLR 彩色字体，文字里的 emoji 只能画成黑色单色轮廓，还可能出「豆腐块」），
也不为渲染彩色 emoji 引入 DirectWrite 级依赖。16×16 条目经 `LR_DEFAULTSIZE` 16→32 放大、
`DrawIconEx` 32→16 缩小，整数倍最近邻映射，像素画无损复原；透明背景经 32bpp DIB 保留 alpha，
菜单上不会出现黑底。测试逐像素锁死图形语义（去掉图形即失败）。

---

## 📄 文档

- `AGENTS.md` 新增 **R43**：正式确立「`internal/stats` 与 `internal/ledger` 两套统计口径并列，
  零共享状态、不互校、数字天然不同是设计而非缺陷」，并固化「统计输入必须进程内直调、
  禁止 HTTP 自环」与 `StartStatsFeeders` 接线要求（漏接线即静默无数据）。
- 面板/API 文档补「运行统计」tab 与两个新端点；README 补运行统计面板说明与
  **三渠道 Windows 平台限制**（MonkeyCode / 小浣熊 / Loomy 的官方客户端只有 Windows 版，
  小浣熊浏览器授权还依赖 HKCU 协议注册）。

---

## 🐛 修复

- **运行统计测试硬编码日期**：`TestLogWriterObserveEvents` 的日志行写死 `2026/10/06`，
  而引擎只把「今日」事件计入收入 ⇒ 合并次日即必红。改为动态取当日。

---

## ⚠️ 已知边界

- **本版不动 `state-*.json` 格式，无需迁移**；`data/stats.json` 为新增文件，可随时删除
  （删了只是丢掉按日历史，不影响功能）。
- 运行统计与「用量与流水」的数字**本就不同**（前者差值含积分包到期作废，后者已拆
  spend/expire），这是设计而非 bug，不做对齐。
- 运行统计的收入走日志事件口径，依赖 `data/app.log` 的签到日志行格式；上游/本仓改日志
  格式会导致该口径静默归零（引擎内置「松形状探针 vs 严格正则」比对以暴露该情况）。
- 待处理 issue（本版未含）：#67 WorkBuddy 每日签到包被条目差分抵消致当日收入显示 0（ledger 口径）、
  #70/#60 TraeWork 设备号策略（`device-id.json` 全局共享 vs 设备数上限，两者需合并设计）。

---

# wild-work v2.6.2 — 多账号轮换语义修订 + 模型级限流冷却 + TraeWork 设备号/模型目录修复 + 签到收入记账修复

> 发布主题：**账号级错误同请求自动换号**（客户端不再看到本可避免的 429/401）、
> **429 按模型冷却**（同号其它模型不再陪葬）、**长流式卡死看门狗**，
> 以及 **TraeWork 设备号策略修订**（修复 #60/#70）与 **签到收入被差分抵消**（修复 #67）。
> 上次 tag v2.6.1 之后累积 10 个提交（含 7 个社区 PR，全部来自 [@ezjbc](https://github.com/ezjbc)）。

---

## 🔁 账号级错误同请求换号重试（社区贡献 — PR #82，R29 语义修订）

此前账号出错时是「记惩罚 → 本次请求原样失败 → 下次请求才换号」：客户端（agent/CLI）立即重试
又被粘性路由钉回同一池，本可避免的失败原样甩给用户（2026-09-23 生产事故：13 个健康号在场
却返回 429）。本版改为：

- **账号级错误**（限流/欠费/登录态失效/404/5xx/账号故障）在惩罚该账号后**同请求内自动换下一个
  候选重试**，最多轮换 3 次（`MaxRotate`）；坏号照旧被冷却/禁用，后续请求不会再选中它；
- **内容类错误**（内容拦截/上下文超限/请求级拒绝）**仍透传不换号**——换号必然复现，不浪费好号配额；
- **候选全部耗尽时透传最后一个上游原始响应**（保留 6004 重置时间等细节），不再包装成 503；
- 单账号渠道（OpenCodeZen）完全豁免，行为不变；
- **6004 精确冷却**：从限流响应体解析「将在 <ts> 重置」（UTC+8），冷却到真实重置点而非固定 60s，
  消除「过期后被反复选中反复 429」（解析失败回退默认值，24h 上限防异常时间戳把号冻死）。

## 🧊 429 模型级冷却——同号其它模型不再陪葬（社区贡献 — PR #80）

上游 429/6004 的实际限流维度是**模型**（响应体明示「可切换其他模型继续使用」），但旧冷却是账号级：
A 号的 glm 撞每日上限后，A 号还能用的 deepseek/kimi 一起被拖死。本版：

- 429 只冷却「该账号 × 该模型」，同号其它模型继续参与选号；粘性路由对该模型自动让位；
- **短时间内第二个模型也撞墙 → 自动升级整号冷却**（防上游实际按账号计时，逐模型撞墙浪费时间）；
- 冷却状态随 `state-*.json` 持久化（重启不丢，6004 重置窗口可达数小时）；
- 全部账号健康但目标模型在所有账号上都冷却时，503 文案**明确给出最早解冻时刻**
  （「到点自动恢复，无需重新登录，也可先切换其他模型」），不再误导用户去重登；
- `/api/state` 新增 `model_cooling` 字段，面板/调用方可观测。

## 🐕 流中空闲监控——长流式卡死自动断流（社区贡献 — PR #79）

流式请求此前无总超时（防长回答被掐断，R35），但「TCP 连上了、上游却不吐字」的卡死流没有任何
看门狗：客户端无限转圈、日志无线索、连接与 goroutine 永不释放。本版给 9 个流式渠道
（workbuddy/workbuddyai/traework/traecode/qoder/qodercn/qodercom/qwenwork/oczen/glm）
统一挂上空闲监控：**字节间隔超 300s 即主动断流**，客户端拿到明确错误而非无限挂起；
正常流每次收到字节即续命，完全不受影响。各渠道 `IdleTimeout` 字段可调，`<=0` 禁用。

## 🧭 TraeWork 模型目录双池合并（社区贡献 — PR #81）

修复「`/v1/models` 里列得出、一调用就 `4001 param is invalid`」：上游 chat 接口按 `function`
选模型池，而目录接口会一并下发多个池的模型。本版改为双池各拉一遍合并去重，并登记每个模型的
实际归属池，调用时按归属自动覆盖 `function`——**列表里的每个模型都能调通**；另一池拉取失败
只降级不整报错。

## 🔧 TraeWork 设备号策略修订（修复 #60 / #70）

v2.6.0 起设备号以 `device-id.json` 在**本机级**复用，实测带来两个问题：

- **#70**：一机多号共享同一设备号 → 共享的账号撞上游风控 `4017`（15 账号对照：共享组 3 个
  全中、一机一号的 12 个零风控）；
- **#60**：同一编造设备号被多账号先后绑定后，新账号授权恒 `20401 Device limit reached`
  （报错字面「设备数上限」极具误导性，实际与真实设备数无关）。

本版把设备号作用域改为**登录会话**：每次「+ TraeWork」生成新设备号，登录成功后随
`auths/trae-<uid>.json` 落盘成为**该账号的稳定注册设备**（签到/对话头从 auth 文件读，
不受影响）；登录成功后自动删除遗留的 `device-id.json`，**老用户升级即自愈，无需手工处理**。

> 权衡披露：同一账号重新登录会消耗一个设备名额（同账号上限 10 台），但消耗速度远低于旧随机版
> （旧版每点一次登录消耗一个）。

## 💰 签到收入记账修复（修复 #67）

WorkBuddy 每日签到包落在「明日到期」的资源 key 上且提前一天以 0 余额建档——「发放即消耗」场景
下条目差分 `delta=0`，签到发放被当成「条目没变」，**面板「今日收入」恒为 0**（签到日志明明
全部 ok=true）。两层修复：

- **权威入账**：签到回执自带本次发放额（`credit` 字段），直接入账 earn，不再依赖差分时序；
- **差分兜底**：快照增加已用量字段，「发放即消耗」（余额持平、已用量上涨）按「发放额 = 已用增量」
  补记 earn；已用量恒 0 的渠道零影响。

---

## 🛠 其它修复（社区贡献 — PR #76 / #77 / #78）

- **#78（traework 错误分类顺序）**：429/401 的响应体也会携带业务码 1005（硬余额），
  旧判定顺序把限流误判成硬余额触发 12h 硬冷却、把登录失效误判后绕过自愈重登。
  现状态码优先，与 qodercn/qodercom/qwenwork 对齐。
- **#77（traework 定价目录 8MB）**：定价目录读取上限 1MB→8MB（对齐模型目录），超限显式报错
  而非截成半截后报误导性语法错误。
- **#76（webui 减噪）**：移除「用量与流水」tab 标题的「已记录 N 天」角标，窄窗口不再折行。

---

## 📄 文档

- **R29 修订**：多账号轮换语义从「错误下次生效」改为「错误惩罚照旧 + 账号级错误同请求换号」，
  固化 Rotatable 错误族划分与候选耗尽透传规则；
- **R37 二次修订**：设备号作用域 = 登录会话（非本机、非官方客户端值），
  记录 #60/#70 证据链与「不读官方客户端真实设备号」的理由；
- **R17 补丁**：签到发放权威入账（`CheckinGranter` 可选接口模式）与差分 `used` 补丁双层防线。

---

## ⬆️ 升级说明

- **无需迁移**：`state-*.json` 只增字段（模型级冷却旧文件零值安全）；
  ledger 快照新增字段为可选（旧快照无此字段按 0 处理）。
- **TraeWork 用户**：升级后直接使用即可；此前因 20401/4017 加不进或被风控的账号，
  重新「+ TraeWork」登录一次即可恢复（新会话设备号）。
- 遗留的 `data/device-id.json` 将在下一次 TraeWork 登录成功后自动删除，也可手工删除（无凭据价值）。

---

### UI 打磨（PR #121，R66 延续）

- **上下文/输出支持 k、M 单位**：配置可写 `"1M"`、`"64k"`、`128k` 或纯数字，面板表格按 `1M`/`64k` 展示。
- **补齐「工具」能力**：模型可声明 `supports_tools`（缺省 = 支持），`/v1/models` 如实下发。
- **紧凑单行布局**：模型表格固定列宽对齐、➕ 图标按钮、任一输入框回车即可添加。
- **合并期修复三条**：① 字符串形态模型（`["m"]`，最常用简写）的 `SupportsTools` 原会落成 `false`，
  `/v1/models` 静默不带 `supports_tools`；② 显式 `"supports_tools": false` 因 `bool`+`omitempty` 落盘即丢
  （读回变 true）；③ 单位串写错（如 `"1OO"`）原先静默落 0，现改为报错指出渠道与字段。

## 🐛 修复清单（对照 issue）

| Issue | 问题 | 状态 |
|---|---|---|
| #60 | TraeWork 加新账号恒 20401 | ✅ 本版修复（设备号会话级） |
| #67 | 面板今日签到收入恒 0 | ✅ 本版修复（权威入账 + 差分补丁） |
| #70 | 共享设备号致 4017 风控 | ✅ 本版修复（同 #60） |

---


---

# wild-work v2.6.3 — 小浣熊跨平台导入与会话自愈 + 模型查找面板 + 费率/明细易用性

> 发布主题：**小浣熊跨平台可用**（移除导入 Windows 门禁 + 客户端会话自愈 + **登录改用网页版**）、
> **模型查找面板**（全渠道按关键字定位）、**积分明细/费率表易用性**，
> 以及订阅的仓库全量测试转绿（CDP 挂死断言、ledger 日期炸弹）。上次 tag v2.6.2 之后累积 9 个提交
> （含 4 个 GitHub 合并 PR #86/#88/#89/#90 与 1 个 cherry-pick PR #85，来自
> [@bertchiangchiang](https://github.com/bertchiangchiang) 与 [@wu546526](https://github.com/wu546526)）。

---

## 🌐 小浣熊登录改用「网页版」（本次补发内容）

此前小浣熊的「浏览器授权登录」依赖改写 Windows 注册表（HKCU 的 `office-raccoon://` 协议回调），
**仅 Windows 可用**，且要求本机装有官方客户端。本次补发改用**网页版流程**：

- 点击「＋ 小浣熊」→「登录」后，拉起一个**独立 profile 的 Edge/Chrome**（不影响你日常浏览器），
  打开小浣熊网页版登录页；你在其中正常登录（扫码 / 手机号 / 微信均可）后，
  本工具经 CDP 自动捕获凭据并保存账号——**跨平台**（Windows / macOS / Linux 通用），
  不再依赖注册表，也不要求本机装客户端。
- 判据是凭据 JWT 里的 `owner_type == users`：小浣熊对**未登录访客也会下发 Cookie**，
  若以「Cookie 出现」为准会抓到一个不可用的访客凭据（此坑与智谱清言同源）。
- ⚠️ **登录态互踢**：上游刷新时会轮换 `refresh_token`。若同一账号的凭据被本工具与
  浏览器 / 官方客户端**共用**，两边会争抢同一个 `refresh_token`，可能出现其中一侧被挤下线。
  要两边同时用，请用「网页版登录」在独立浏览器窗口里**单独登录一次**（本流程新建独立会话），
  而不是从浏览器复制凭据粘进来。弹窗内已就此给出提示。
- 「从客户端导入」路径**保留不变**（不想新开浏览器时的替代方案）。
- 顺带修正刷新端点：实测 `/api/electron/auth/v1/refresh` 已 404，改为**先试**
  `/api/web/auth/v1/refresh`、404 才回落旧前缀；`access_token` 实测寿命约 1 小时（原注释写 2h）。

---

## 🦝 小浣熊跨平台导入 + 客户端会话自愈（修复 #75 / 社区贡献 PR #85）

### macOS / Linux 导入放开（修复 #75）

此前「从本机客户端导入」有一个**整体 Windows 门禁**（`runtime.GOOS != "windows"` 一票否决），
但小浣熊官方其实有 macOS / Linux / 银河麒麟客户端，且其凭据路径探测（`~/.box-agent/config/auth.json`、
`BOX_AGENT_CONFIG_DIR` 覆盖）本身**跨平台**。本版：

- 移除 `import_local.go` 的整体 Windows 门禁，改由各渠道路径候选自行探测、找不到时返回明确报错；
- Raccoon 用 `os.UserHomeDir()` 天然跨平台；Loomy/MonkeyCode 以标准环境变量候选为主、尽力而为；
- 小浣熊的**登录**路径亦已跨平台（见上节「登录改用网页版」），不再有仅 Windows 的功能。

### 客户端会话自愈（社区贡献 PR #85）

小浣熊上游对 refresh_token 做轮换，而客户端与 wild-work **共用同一会话**——客户端任一次续期都会
轮换 refresh_token，令本工具落盘的旧值立刻失效（refresh 401、失败累积触发账号自动停用）。本版：

- refresh 为空、或 refresh 被拒（401/403）时，从本机客户端会话文件 `~/.box-agent/config/auth.json`
  **实时取最新活凭证**自愈，不再需要重新导入；
- **uid 匹配才采纳**（客户端登着谁的号就只救谁，绝不把 A 账号令牌写进 B 账号）；
- 客户端 token 已过期（客户端登出残留）时不采纳，避免把必然失败的请求延迟到下一次 401。

## 🔍 模型查找面板（前端）

费率表标题行新增放大镜按钮，弹出查找对话框：从最近一次 `/api/fees` 结果**展平全渠道模型**，
按关键字（模型名 / 渠道 / 完整 ID）即时过滤，结果点击 / 回车**复制完整模型 ID**（客户端该填的名字）。
固定高度 + 上限 12 条 + 底部提示命中/未显示数，避免对话框随结果跳变。

## 🎨 积分明细 & 费率表易用性（社区贡献 PR #89 / #90）

- **#90 积分明细浮窗**：三处修复——① 异步返回无竞态守卫导致的「幽灵浮窗」显示错账号；② 切主 tab
  后浮窗残留其它页签；③ 临期额度与后端 `ExpiringWithin` 同口径标红（整行淡红 + 到期日红字 + 临期红章），
  并按「临期 → 可用 → 已用完/不可用垫底 + 到期日升序」排序。
- **#89 费率表模型单元格双行**：上行短名 + 上下文/能力/促销标记，下行**完整模型 ID**（裸名自动拼
  渠道前缀）一键复制，规避长 ID 与标记挤一行、易误点。

## 🧰 全量测试修复（社区贡献 PR #86 / #88）

- **#86**：CDP「挂死」断言窗口 12s → 20s（对齐 `writeTimeout=15s`），修掉一个必然失败的测试。
- **#88**：ledger 测试「日期炸弹」修复——签到用例硬编码日期已过期、跨月窗口用例每月固定红一个月；
  改为长期有效日期 + `今天−6天` 窗口起点，master `go test ./internal/ledger/` 转绿。

---

## 🛠 其它修复

- **#75 门禁移除**（见上行）；提交 `dc603db`。

---

## 📄 文档

- **RELEASE 说明整合**：14 个分版本 `RELEASE-vX.Y.Z.md` 并入统一 **`RELEASES.md`**（按版本从旧到新，
  未来发版 append 到末尾），删除旧分版本文件；AGENTS.md 发版流程同步为引用 RELEASES.md。
- **README**：删除过时的 FAQ（TraeWork「不可用」、DeepSeek V4 Flash 响应慢），新增
  「小浣熊在 macOS / Linux 上能用吗」跨平台说明；本次补发同步更新登录方式与互踢提示
  （MonkeyCode / Loomy 平台情况不变）。

---

## ⬆️ 升级说明

- **无需迁移**：无状态文件格式变更，凭据文件格式不变（新旧凭据通用）。
- **小浣熊用户**：升级后 macOS / Linux 可正常「从客户端导入」；已在用的账号若因客户端续期被停用，
  后端会在 refresh 时自动从客户端会话自愈，无需手工处理。
  已添加的账号无需重登；新添加账号默认走**网页版登录**（不再需要本机装客户端）。

---

## 🐛 修复清单（对照 issue）

| Issue/PR | 问题 | 状态 |
|---|---|---|
| #75 | 小浣熊 macOS/Linux 无法从客户端导入 | ✅ 本版修复（移除 Windows 导入门禁） |
| #85 | 客户端续期轮换致 refresh 失效、账号被停用 | ✅ 本版修复（客户端会话自愈） |
| #90 | 积分明细 tooltip 竞态/残留 & 临期不醒目 | ✅ 本版修复（社区 PR） |
| #88 | ledger 测试每月固定红 | ✅ 本版修复（社区 PR） |
| #86 | CDP 挂死断言必然失败 | ✅ 本版修复（社区 PR） |
| — | 小浣熊登录仅 Windows 可用、需装客户端、与客户端抢注册表 | ✅ 本版修复（登录改用网页版 CDP 捕获，跨平台） |
---

# wild-work v2.7.0 — Cline 免费模型渠道 + 模型思考档位透传 + 缓存利用率 + 面板易用性

> 发布主题：**新增 Cline 渠道**（官方 `sk_` API Key 免费池，issue #62）、**模型思考档位透传**
> （上游声明才展示，issue #96）、**Token 用量缓存利用率列**（区分「命中 0%」与「未知」）、
> 以及**积分明细同源回写快照**、**空壳 assistant 消息修复**等一批修复与易用性改进，
> 并完成**手机竖屏响应式 UI**。
> 上次 tag v2.6.3 之后累积 19 个提交 + 3 个合并 PR（#92/#93/#94，来自
> [@bertchiangchiang](https://github.com/bertchiangchiang) 与 [@xxhhlk](https://github.com/xxhhlk)）。

---

## 🆕 新渠道：Cline 免费池（`cline/*`，修复 #62）

新增 **Cline 渠道**：粘贴官方 **API Key** 即用，无需在本机安装 Cline 客户端、零登录编排。

- **凭据**：官方文档化的 `sk_` API Key（`app.cline.bot` → 注册账号 → `Account / API Keys` →
  `Create API Key`）。Key 不过期、不轮换、不与浏览器/客户端互踢。一个 Cline 账号一把 Key。
- **额度按账号计**：官方字段 `…UsageCostUSDPerUser`，同账号多把 Key 共享一份额度。面板会自动识别
  同账号多把 Key 并告警。上游确无余额/额度端点（12 个候选实测全 404），故积分位显示「不适用」，
  实际花费来自逐请求 `usage.cost`（入 ledger）。
- **只调度免费模型**：绑死上游 `recommended-models` 的 `free[]` 数组原样透传（ID 保留 `cline-free/*`
  别名不改写），本地不设任何静态表/假设。本地校验集 = 暴露集，冷启动放行。
- **模型实测能力表**：上游 `free[]` 不返回上下文/能力字段，本渠道维护 `measuredCaps` 实测表——
  上下文按实测向上取一档（mimo/muse/step-5 报 1M、solar 报 512K），图像能力实测标注，tool_calls 实测通过。
- **关键实现约束**：出站必带非空 `X-CLIENT-TYPE` 头（缺失 ⇒ 全部免费模型 403 且不报错）；
  发往上游的 body 强制 `stream:true`（否则非流式请求 502 并冷却整条渠道）；地区限制模型归
  `ErrPassthrough` 不罚号；429 分两类处置（OpenRouter 共享出口上限不软化账号、账号级才冷却换号）；
  `max_tokens` 缺省不传、<64 抬到 64、>200000 压到 200000。
- 面板 Cline 添加弹层展示实测的免费模型上下文/能力表，并订正开卡路径话术（入口是
  `Account / API Keys` 而非 Settings）。

## 🧠 模型思考档位透传（issue #96）

**只透传上游声明，绝不编造**：上游模型目录里声明了可调档位才展示，未声明时整个 reasoning 对象不出现。

- `provider.ModelInfo` 新增 `ReasoningEfforts` / `DefaultReasoningEffort` / `CanDisableThinking`；
  `/v1/models` 新加 `supports_reasoning` + `reasoning{supported_efforts,default_effort,can_disable_thinking}`，
  `/api/fees` 新加 `reasoning_efforts` / `default_reasoning_effort`。
- 接线渠道：WorkBuddyCN、WorkBuddyAI（国际版）、Loomy（上游 `reasoning_efforts` 权威）。
  deepseek 系只有老式 `effort` 默认档时回退取它；mergeV3 非空者优先。
- **清洗**：`provider.CleanEfforts` 去空白/去重/丢空串，全部无效归 nil（上游实测下发过
  `"max","max",""` 这种脏列表）。
- 面板费率表模型 ID 后的 `[low·high·max]` 紫色小字标 + 模型搜索框同款，tooltip 标注默认档；
  客户端传 `reasoning_effort` 即可调档。
- qoder 系 / qwenwork / glm / raccoon / oczen / cline / monkeycode 上游无档位声明，不参与。

## 🗂 积分明细同源回写 pool 快照（R45，PR #94）

面板「同屏两个数字对不上」——账号卡片/汇总条的积分与 hover 明细弹层的数字时不时的差一点。
根因是**时差**：pool 快照只被「刷新事件」更新，明细是 hover 时的实时值，两者必然相差区间内消耗量。

- `creditSnapshot` 取数成功即 `SetCreditDetail` + ledger 差分（`creditTotals` 与 `ResourceDetail` 共用，
  删掉三处各自回写）；`/api/account/resource_detail` 新增 `expiring_remain`。
- 前端 `showCreditDetail` 用响应回写卡片与汇总条，签到/刷新成功后清 `detailCache`。

## 🧹 空壳 assistant 消息补 content（R48，PR #95）

CodeBuddy 在「思考中途被打断」时会存下 `{"role":"assistant","reasoning":…}` 的空壳消息；
留在历史里会让 traecode/SOLO 对**每一发**请求都回流内 `event:error` `4001 the param is invalid`
（重启客户端也不恢复，只能新建会话）。本版：`normalizeToolTurnContent` 对 `assistant`/`tool` 一律补
`content:""`（不再以 tool_calls 为前提），reasoning 字段保留不误删。

## 📱 手机竖屏响应式 UI

- 移动端竖屏响应式布局：账号卡片、费率表、渠道按钮等组件在窄屏下自动重排，不再溢出；
  触控目标仅在粗指针设备放大（桌面鼠标不吃这套）。
- 顶栏 `1fr` 下界解除（`minmax(0,1fr)`）、账号卡片允许收缩、费率表窄屏隐藏第 3/4 列、
  运行统计宽表给横向滚动容器。
- 积分明细浮窗改为**点击式**（X / Esc / 点外关闭），手机不再依赖 hover。
- 渠道按钮 6 列两行 + 紧凑档字号（Cline 移到第一行末位、保留列配对）；修复顶栏 650–750px 溢出带。

## 🛡 其它合并（PR #92 / #93 / #94）

- **#92 stream passthrough single account**：单账号渠道流透传（stream passthrough）。
- **#93 import macos**：macOS 客户端导入路径补全。
- **#94 credit detail snapshot sync**：见上行「积分明细同源回写快照」。

---

## ✨ 新功能：「缓存利用率」列（原 v2.6.4 草稿内容）

「用量与流水 → Token 用量」的模型表新增**缓存**列，并在汇总卡区新增**缓存利用率**卡片；
「运行统计 → 模型消耗」表同步新增该列。数值口径为

```
缓存利用率 = 缓存命中 token ÷ 「上报了缓存字段」的请求的 prompt token   （加总口径）
```

**为什么是加总而不是逐请求平均**：逐请求平均会让「一个 100k prompt 命中 95%」与
「十个 100 token 全部未命中」等权，与用户真正关心的「省了多少 token」不符。

**哪些渠道有数**（2026-10-12 逐渠道实测，24 份真实上游快照）：

| 状态 | 渠道 | 上游字段 |
|---|---|---|
| ✅ 有数 | WorkBuddyCN / WorkBuddyAI | `prompt_cache_hit_tokens`（实测命中 1218/1283 ≈ 94.9%） |
| ✅ 有数 | TraeWork / TraeCode | `cache_read_input_tokens` |
| ✅ 有数 | QoderCN / QoderCOM / 千问办公 / Cline / OpenCodeZen | `prompt_tokens_details.cached_tokens` |
| ✅ 有数 | MonkeyCode | `input_tokens_details.cached_tokens`（本版修复：此前转换时被丢弃） |
| ➖ 显示「—」 | 小浣熊 / 智谱清言 / Loomy | 上游不下发该维度 |

## 🎯 不支持的渠道如何降级（本版的设计重点）

**核心原则：把「命中率为零」与「不知道」严格区分开**——两者混同会误导用户去优化一个
上游根本不回报的指标。实现上有两层：

1. **取数层**（`internal/server/cacheusage.go`）把「字段存在但为 0」与「字段不存在」
   判成两种结果。特别地，小浣熊下发的是**空对象** `prompt_tokens_details:{}`，
   即「没这个维度」而非「命中 0」——若只判「有 details 对象就算上报」，面板会给它
   恒显 0%。
2. **展示层**（`app.js` 的 `cacheCell`）三态渲染：有上报样本 → 百分比（允许 0.00%，
   那是真未命中）；无上报样本或字段整体缺失（老流水）→ **「—」**，且不带任何百分比。

**统计本身完全降级**：未上报的请求**整条不进缓存列的分母**，不影响它原有的 token
统计与流水。故新列对任何渠道都不会「显示错数」，最坏情况只是「—」。

## 🔧 顺带修复

- **MonkeyCode 缓存字段被丢弃**：本渠道是唯一「重建 usage」的渠道（只拼
  prompt/completion/total），上游给的 `input_tokens_details.cached_tokens` 在网关内部
  就没了。现已显式搬运并回填为 OpenAI 形状的 `prompt_tokens_details.cached_tokens`。
- **Cline 非流式请求会冷却整条渠道**：本渠道把客户端 body 原样转发，客户端发
  `stream:false` 时上游回非流式 JSON，而 handler 对上游响应一律按 SSE 解析 ⇒ 502
  `upstream_parse` ⇒ 被当作账号连续错误冷却整条渠道约 60 秒。现已强制上游
  `stream:true`（非流式客户端由本地 Aggregate 聚合，与 OpenCodeZen/MonkeyCode 同款）。

## 🛠 开发期上游取证工具（devdump）

新增 `internal/devdump`：把各渠道出站对话请求的**上游原始响应**落盘，供离线分析
上游到底回了哪些 usage 字段。**两层开关确保发布版零开销**：整包被构建标签切成两半
（无 `-tags devdump` 时退化为常量桩），且需同时设置环境变量 `WILDWORK_DUMP_DIR`
才真正落盘。检验方式：发布版二进制里 `WILDWORK_DUMP_DIR` / `dumpTransport` 字符串计数为 0。

```bash
export WILDWORK_DUMP_DIR="$PWD/temp/dump"
go build -tags devdump -o dist/wild-work-devdump.exe ./cmd/wild-work
./dist/wild-work-devdump.exe --no-tray
bash scripts/probe-dump.sh run && bash scripts/probe-dump.sh summarize
```

快照含 access token 等敏感头，仅限本机分析。

## ⬆️ 升级说明

- **无需迁移**：流水新增的 `cr`/`cr_cov` 字段均为 omitempty，未上报时不写出——
  与旧版本产出的行**逐字节相同**，旧流水读出来即「未上报」，面板显示「—」。
- **历史数据**：缓存列只统计升级后的新请求（老流水没有缓存字段，无数据可算）。

---

## 🐛 修复清单（对照 issue）

| Issue/PR | 问题 | 状态 |
|---|---|---|
| #62 | 希望把 Cline 合入项目（新增渠道） | ✅ 本版新增（Cline 免费 API Key 池） |
| #96 | 模型列表希望显示模型支持的思考等级 | ✅ 本版新增（思考档位透传） |
| #94 | 明细与刷新路径不同源、面板同屏两个数字对不上 | ✅ 本版修复（积分明细回写快照） |
| #95 | 空壳 assistant 消息致 traecode/SOLO 4001 | ✅ 本版修复（补 content:""） |
| #92 | 单账号渠道流透传 | ✅ 本版合并（PR #92） |
| #93 | macOS 客户端导入路径 | ✅ 本版合并（PR #93） |
| — | Token 用量表缺缓存利用率维度、MonkeyCode 缓存字段被丢弃 | ✅ 本版修复（缓存列 + devdump 取证） |
| — | Cline 非流式请求 502 冷却整条渠道 / 漏 X-CLIENT-TYPE / 地区限制误罚号 | ✅ 本版修复（forceStream + 头强制 + 分类豁免） |

# wild-work v2.7.1 — 思考链死循环检测（防癫拦截）+ trae 系 usage 缓存修复 + 面板改进

> 发布主题：**思考链死循环（发癫）检测**——deepseek v4.1 flash 等模型偶发思维链复读/空转，
> 单块思考几十万字符、烧光额度。本版在抽象层**实时逐帧检测**推理增量，命中即中断 SSE、
> 向客户端返回错误，由下游 AI 客户端（Claude Code / Codex 等）自行重试恢复。
> 同时合入四个社区 PR：**OpenRouter 系思考字段归一化**（修 Cline 免费池思考被静默丢弃，
> 兼修同渠道防癫守卫失效）、**面板四项易用性改进**（费率独立 tab / 用量平均速度列 /
> 区间记忆 / 五卡同行）、**费率完整 ID 双层路径修复**（修 Cline 免费档复制出的 ID 不可用）、
> 以及 **TDZ 回归修复**（修 PR #101 引入的面板空白），分别来自
> [@jianzhangg](https://github.com/jianzhangg) 与 [@bertchiangchiang](https://github.com/bertchiangchiang)
> （含 PR #105 统计重启缓存丢失修复）。
>
> 本版另有**两项自行修复**：**trae 系 usage 缓存字段归一化**（issue #104，
> 修下游命中率恒 0%、费用高估约 50 倍）与**防癫检测误伤修复**（agent 在思维链里
> 正常写代码被误杀）。
>
> ⚠️ 本版为**同版本重发**（v2.7.1），已知旧包不含后续修复。

---

## 🔧 已入库的社区 PR（来自 [@jianzhangg](https://github.com/jianzhangg) 与 [@bertchiangchiang](https://github.com/bertchiangchiang)）

| PR | 内容 |
| --- | --- |
| #100 | **OpenRouter 系思考字段归一化**：Cline 免费池（`cline/*`，上游 Cline→OpenRouter→Meta）实测思考增量的字段名是 `delta.reasoning` / `delta.reasoning_details`，**不是**本仓库历史唯一形态 `delta.reasoning_content`。旧白名单只认后者 ⇒ 思考文本被**静默丢弃**（客户端看不到思考、`usage.reasoning_tokens` 却非零），且**同渠道防癫守卫永远喂不进**（判据只读 `reasoning_content`）——同一根因的两面。新增 `upstream.reasoningDeltaOf` 归一化到 `reasoning_content` 单字段（优先级 `reasoning_content` > `reasoning` > `reasoning_details`，`encrypted` 密文不取），接线流式逐帧 + 非流式聚合两路；`loopguard.ReasoningDeltaOf` 同步兼容三字段 |
| #101 | **面板四项易用性改进**：① 模型列表和费率升为**第四个主 tab**（原独立区块移入）；② Token 用量表新增**平均速度**列（tok/s · TTFB，取自运行统计引擎同源数据）；③ 用量区间（今日/7日）**localStorage 记忆**，刷新不再重置；④ 用量汇总五卡片**同一行**显示 |
| #102 | **费率完整模型 ID 一律补渠道前缀**：上游 ID 自带命名空间（如 Cline 免费档的 `cline-free/*`）时，旧逻辑把「ID 含 `/`」误当「已带渠道前缀」，复制出来的是 `cline-free/mimo-v2.6-flash`——服务端按第一个 `/` 拆渠道 ⇒ `provider "cline-free" is not configured`。改为**一律补前缀**（仅当已以渠道前缀开头时原样保留，防重复），与 `/v1/models` 口径对齐，得到可用双层路径 `cline/cline-free/*` |
| #103 | **修 PR #101 引入的 TDZ 回归**：`usageDays` 用 `let` 声明在 `init()` 之后，而 `bindUsage()` 在 init 顶部引用它 ⇒ 暂时性死区抛 `ReferenceError`、整个 init 中断、账号/费率面板**全空白**。修法：变量声明块移到 `init()` 之前（IIFE 立即执行改普通赋值 + try/catch）；顺带把「今日/7日」高亮收敛到单一入口 `syncUsageRangeActive()`，消除初始化/点击/异步返回三处 toggle 竞态 |

---

## 🧠 思考链死循环检测（防癫拦截）

新增 `internal/loopguard` 模块，算法移植自 [dsh-attention-health](https://github.com/donghangxunlang-cmd/dsh-attention-health)
的 `lib/guard.js`（只取死循环检测，忽略健康评估/工作交接/会话日志）。

- **四条判据**（阈值采用 DSH 在 79+ 真实会话上标定的值，宁可漏报不误杀）：
  - 同行连续重复 ≥8 次（行长 ≥12 字符）；
  - 短行高频交替：最近 60 个 ≤11 字符短行里同一短行 ≥30 次；
  - 滑动窗口空转：最近 40 行不同行占比 ≤25%；
  - 行内周期复读：周期 2–40 字符，重复 ≥16 次且累计 ≥160 字。
- **防误杀护栏**：周期单元须含字母/汉字（纯符号分隔线、纯数字命令参数不算）、
  十六进制字节周期豁免、代码围栏内豁免。
- **全渠道覆盖**：WorkBuddy CN/AI、TraeWork/TraeCode（deepseek-v4.1-flash 所在）、
  Qoder 系、千问办公、MonkeyCode、小浣熊、Loomy、OpenCodeZen、Cline。
- **命中行为**：下发一帧 OpenAI 规范错误（`code=upstream_reasoning_loop`）、不补 `[DONE]`、
  错误透传给客户端；**不罚账号**（死循环是模型级问题，换号必然复现，冷却只会误伤整条渠道）。
- **零误伤兼容**：只在 `reasoning_content` 非空时喂入，无思维链的模型/配置不经过守卫。
- **配置开关**（默认开启）：`config.features.loop_guard` + 面板「设置 → 思考链防癫」开关
  （热切换无需重启）+ 环境变量 `WILDWORK_LOOP_GUARD=0` 可关闭。

> 注：本版未做实盘触发验证（死循环难以稳定复现），先行发版交由社区实测反馈，
> 阈值/判据后续按反馈校准。

---

## 🐛 修复清单（对照 issue）

| Issue/PR | 问题 | 状态 |
|---|---|---|
| — | 模型思维链死循环烧光额度，无拦截手段 | ✅ 本版新增（思考链防癫检测） |
| PR #100 | Cline 免费池（OpenRouter 系）思考文本被静默丢弃，防癫守卫在该渠道完全失效 | ✅ 本版修复（思考字段归一化） |
| PR #101 | 费率区块埋没在页面底部 / 用量表无速度列 / 区间刷新重置 / 五卡片换行 | ✅ 本版改进（独立 tab + 速度列 + 区间记忆 + 五卡同行） |
| PR #102 | Cline 免费档复制出的完整模型 ID 缺渠道前缀，请求报 `provider "cline-free" is not configured` | ✅ 本版修复（完整 ID 一律补前缀） |
| PR #103 | PR #101 引入 TDZ 致 init 中断，账号/费率面板全空白 | ✅ 本版修复（声明前移 + 高亮单一入口） |
| PR #105 | 每次重启后运行统计「模型消耗」缓存列大面积回退成「—」 | ✅ 本版修复（缓存三项随 stats.json 持久化） |
| — | PR #102 只修了费率表、漏了**模型查找面板**（同一 `raw.includes("/")` 误判，从搜索框复制的 cline ID 仍不可用） | ✅ 本版一并修复（两处口径统一 + 静态回归） |
| #104 | trae 系（`traework/*`、`traecode/*`）usage 未归一化：缓存命中信息丢失，下游命中率恒 0%、费用高估约 50 倍 | ✅ 本版修复（内层补齐 OpenAI 形状 + 三接口取数收敛为唯一真源） |
| — | 防癫检测误伤：agent 在思维链里正常写代码（60 行里 30+ 行 `}`）被 short-line-repeat 掐断 | ✅ 本版修复（围栏豁免扩展 + 结构行豁免） |

---

## 🔄 trae 系 usage 缓存字段归一化（issue #104）

**现象**：经网关使用 `traework/*`、`traecode/*` 时，下游客户端**拿不到任何缓存命中信息**——
命中率恒 0%、所有 prompt token 按「未缓存输入」计价（按常见价表 input 0.165 vs cacheRead 0.0033 计，**费用高估约 50 倍**），而 `workbuddy/*` 一切正常。

**根因**：trae 上游的 token_usage 用 **Anthropic 命名**（`cache_read_input_tokens` /
`cache_creation_input_tokens`），内层原样透传；下游按 OpenAI 规范解析
（实测读法 `prompt_tokens_details?.cached_tokens ?? prompt_cache_hit_tokens ?? 0`）两条都命中不了。

**修复**：在**内层补齐 OpenAI 形状**（而非让下游兼容 Anthropic——后者要改所有客户端）：

- 新增 `provider.NormalizeUsageShape`：补 `prompt_tokens_details.cached_tokens` /
  `cache_write_tokens`，**保留原始字段**（不破坏已有依赖）、**只在缺失时写入**、
  **认「字段存在」而非「值 > 0」**（0 是「明确未命中」的有效值）。
- 接线 traework 的**流式**（在 token_usage 捕获点，覆盖回调/返回值/异常收尾三条路径）
  与**非流式**两个出口。
- **取数收敛为唯一真源** `provider.ExtractUsageCache`：此前 `/v1/responses`、`/v1/messages`、
  面板**各写一套优先级且已开始漂移**（转换器先读在 workbuddy 系恒 0 的噪声字段，
  且用 `> 0` 判定会把「明确未命中」丢成「未提供」）。
- **`/v1/messages`（Claude Code 路径）语义换算**：Anthropic 的 `input_tokens` 是
  「未命中且未写入」的部分，客户端自行相加还原总输入；而内层 `prompt_tokens` 已是总输入。
  故 `input_tokens = prompt_tokens − cached − write`——不下发缓存字段（费用高估）与
  下发了却不减（客户端求和近两倍）都是错的。三段相加恒等于原 `prompt_tokens`。

---

## 🛡 防癫检测误伤修复（R50 修订）

**现场**：agent 在思维链里正常生成 Go 代码，60 行里 30+ 行是 `}`，被短行高频判据
误判为「空转」而掐断流。根因是 DSH 原实现为**思维链散文**标定，未预见「思维链里写代码」。

**修复（两层）**：

- **围栏豁免从 ④ 扩展到 ②③**：原实现只豁免行内判据，围栏内代码的 `}` 短行照样进
  短行/唯一率窗口被误杀；现围栏内的行不进 ②③ 窗口（① 同行连续保持不豁免——
  连续 8 行相同长行即使围栏内也几乎必是发癫）。
- **结构行豁免**：兜住无围栏裸代码（DeepSeek 系思维链常不挂围栏、fence 状态机管不到）——
  trim 后无字母/数字的行（`}` `{` `});`）与无空白/标点的连续词行（`break`/`return`）
  不进 ②③ 窗口；发癫短句必含标点或空白（「做。」、`ok then.`）不受影响。

已知残留风险：`else {` 这类带结构符号的关键字组合仍计窗（密度低，遇实锤再收）。

---

## 🙏 致谢

本版含 4 个社区 PR（均已合入 master 并保留作者署名）：

| 贡献者 | 内容 |
|--------|------|
| [@jianzhangg](https://github.com/jianzhangg) | #100 OpenRouter 系思考字段归一化、#101 面板四项易用性改进、#103 TDZ 回归修复、#105 统计缓存持久化修复 |
| [@bertchiangchiang](https://github.com/bertchiangchiang) | #102 费率完整模型 ID 补渠道前缀（修 Cline 免费档路径） |

以及算法来源：[dsh-attention-health](https://github.com/donghangxunlang-cmd/dsh-attention-health)
（思考链死循环检测 `lib/guard.js`）。

---

# wild-work v2.7.2 — 模型降级链 + 备用上游通道 + Cline 模型 ID 简化 + oczen 403 修复与地域改道

> 发布主题：**模型降级链**（主模型被上游按模型限流全池冷却时，按用户配置的有序备胎链自动顶上）、
> **代理配置重构为「全局备用上游通道」**（默认不参与任何请求，仅渠道命中地区拒绝时同请求改道重发）、
> **Cline 模型 ID 直通上游命名空间**（`cline/cline-free/x` → `cline-free/x`）、
> 以及 **oczen 免费档 403 修复**（issue #111）与**其地域受限模型的自动改道**、**workbuddyai 6004 / 402 权益不足纳入降级触发**、
> **traework/traecode 模型元数据补齐 + Kimi 系 tool schema `$ref` 消毒**、
> **流截断原因可辨识**（区分空闲看门狗与上游断连）。
>
> 上次 tag v2.7.1 之后累积 32 个提交 + 8 个合并 PR（#106–#110、#112–#114，
> 来自 [@bertchiangchiang](https://github.com/bertchiangchiang) 与 [@LFDCC](https://github.com/LFDCC)）。
> 本版为**累积发布**：v2.7.1 之后的所有变更都在这里。

---

## 🔗 模型降级链（R54，PR #106 + #112）

主模型被上游按模型限流、全池冷却时，此前只能 fail-fast 503 打断 agent 任务。本版支持预配有序备胎链。

- **配置**：`config.model_fallback[]`，每条 `{from, to[]}`（`from` 全局唯一、不自环、`channel/model` 全路径）。
  设置弹层可视化编辑（备胎以 chip 展示，可逐个删、回车追加、整条删除），保存即热生效
  （`POST /api/config/model_fallback`），无需重启。
- **触发判据**：**仅**「主模型在该渠道全部账号上处于模型级限流冷却」时查链
  （`runtimeCapacity` 一次 `Pool.List()` 同时得出 hasHealthy 与 modelAvail，口径与
  `no_healthy_account` 的「模型全冷」分支一致）。**未配置规则时零探测** —— 正常路由零开销。
- **不粘滞**：每个请求都按原模型重新判定，上游解冻即自动切回（粘性是账号级 R29，降级是模型级且用户显式配置）。
- **agent 可感知**（双保险）：① 响应头 `X-Model-Fallback: 请求模型 -> 备胎`；② chat 面响应体
  `model` 字段写实际备胎全路径。兼容层（`/v1/responses`、`/v1/messages`）**统一转写**该头——
  这两个端点响应体由网关重建且 `model` 回填请求名，不转写就等于对 Codex/Claude Code 静默换模型。
- **运行统计**新增「降级记录」区块：降级/恢复事件流（内存环形 200 条、重启清零），空态常显。
- **记账口径**：token 流水仍按客户端请求名（面向「这一发花多少」）；实际执行模型由日志行 +
  面板「降级记录」承担。
- **修复（PR #112）**：`server.Config.ModelFallbacks` 此前**从未被赋值**，降级链唯一生效通道是
  面板保存的热更新 ⇒ **进程重启后已配置的降级链静默失效**，直到用户重新保存一次。已补启动装配。

## 🔀 402 权益不足纳入降级触发（R60，PR #113）

- **流内嵌 402 无法分类**：qwenwork 等渠道的 402 以 HTTP 200 + 流内 envelope 返回，
  剥壳后以裸 `fmt.Errorf` 抛出 ⇒ handler 的 `errors.As` 全部错过。改为抛 `*sseError`
  并实现 `provider.StreamErrorClassifier`（错误文案保持不变）。
- **单号渠道 402 只透传不冷却**：账号本身健康，死的只是「账号×该模型」组合 ⇒ 不冷却则
  每次请求继续撞 402、降级链永不触发。现改为**模型级冷却**（`CooldownModel`）：账号不动、
  同号其他模型照常可用，下一次请求挑号即「模型全冷」自动走降级链。
- 三处接线：预流式单账号分支、流内单号分支（去掉 `&& !SingleAccount` 限定）、`Aggregate` 出口。

## 🌍 代理配置重构：全局备用上游通道（R57）

旧「每渠道单独配代理」有三处实证缺陷：面板 12 行输入但热更新只覆盖 9 行（`monkeycode`/`raccoon`/`loomy`
改代理不生效、需重启）、`trCodeUp`（TraeCode）**两张表都没进** ⇒ 该渠道代理从未生效；
每次保存都新建 Transport（杀光 idle 连接）；对用户是 12 个概念，实际只需要一个。

- **新语义**：`config.backup_proxy` **单一地址**（http/https/socks5）= **备用链路**，由
  `internal/backuplink` 原子持有。**不影响本工具的任何常规请求**（所有渠道一律直连）；
  仅由渠道自行判定后按需取用（克隆该渠道自己的 Transport、只改出口 ⇒ 除 IP 外与出厂行为同构）。
- **当前唯一取用方 Cline**：直连命中地区拒绝（403/451 + 保守文案表）⇒ **同一次请求内**重放同一 body。
  未配置 / 重放失败 ⇒ **透传直连那份原始错误**（不拿第二次尝试的错误掩盖首因）；重放拿到不同答复则以它为准。
- **学习**：命中一次后 6 小时内该模型直接走备用（免每发白撞一发 403）；改/清代理地址即作废。
- **清理**：删 `config.proxies`、`applyProxies`/`SetTransportProxy`/`proxySyncer`、`POST /api/config/proxies`、
  面板 12 行输入。旧 `proxies` 段在 normalize 一次性迁移（优先 cline 的值，其余渠道地址丢弃并日志点名）。
- 新端点 `POST /api/config/proxy`（同时承载 OpenCodeZen key）。
- **已知限制**：登录编排（`login_*`）、CDP、面板内凭证测试仍不吃备用通道（保持「只服务上游通信」的边界）。

## 🧩 Cline 模型 ID 直通上游命名空间（R59）

Cline 上游免费池的 ID 自带命名空间（`cline-free/*`），此前对外 ID 是双层路径 `cline/cline-free/*`。
本版**直通上游**：`/v1/models` 与面板复制出的都是 `cline-free/step-5-preview` 这类形态。

- **旧写法保留路由兼容**：`cline/cline-free/*` 仍可用（老配置的 `model_map`、降级链规则、
  老客户端都是那种写法），两条路径经同一解析器（`provider.PublicModelID` / `SplitModelID`）。
- **六处接线同源**：`/v1/models`、`runtimeForModel`（也是降级链的解析器）、网关 `Router.Resolve`
  （含 `default_channel` 兜底拼接）、`app.buildFeesChannels` 新增 `id` 字段、`stats.channelOfModel`、
  handler 统计归行（新旧写法必须落同一行）。
- **顺带修既有 bug**：`stats.channelKind` 白名单漏 `cline` ⇒ 该渠道 token 从不进平台统计表。

## 🔐 oczen 免费档 403 修复（issue #111）

**现象**：OpenCodeZen 全部对话恒 403 `FreeTierError`（"free tier can only be used from within OpenCode"），
填不填 key 都一样。

- **根因**：免费档不仅校验会话头**外形** `ses_<12位小写hex><14位Base62>`，还会把 12 位 hex
  时间戳段**解码**成官方客户端 `Identifier.descending()` 的值——`~(unix_ms<<12|counter)` 取低 48 位，
  故末三位是 `0xFFF-counter`；实测只接受 **counter 1–63**（末三位 `0xFC0–0xFFF`），
  超出即判非官方客户端 403。旧实现的时间戳段是 `sha256` 摘要前 6 字节（随机 hex），
  落进被拒窗口 ⇒ **恒 403**。
- **修法**：官方 descending 编码的 ID 原样保留，其余（摘要段 / 升序 ID）**确定性重编码**——
  哈希前 6 字节按 descending 布局渲染、counter 取 1。确定性保证同一会话仍稳定映射同一 session
  （prompt cache / key 亲和不断）。
- 附新增 `-tags live` 实盘测试（`internal/oczen/live_test.go`）。

## 🔁 oczen 地域受限模型自动改走备用通道（R62）

**现象**：2.7.2 修复 oczen 免费档后，部分免费模型（`muse-spark-*-contributor-free` 实测）直连仍回
403 `RegionError`（"This model is not available in your country"）。

- **改道**：与 Cline 同款机制——直连命中地区限制时，在**同一次请求内**经「备用上游通道」换出口重放一次；
  未配置备用代理则原样透传 403（不改成 503，不罚账号）。
- **公共编排**：这条规则语义细（首因不被第二次尝试掩盖 / 备用自身不可用则本轮回落直连 /
  只有拿到可用答复才记学习结果 / 学习结果随代理配置变更作废），故抽到
  `internal/backuplink/route.go` 的 `Replay` + `Routes`，**Cline 与 oczen 共用一份实现**
  （分头实现必然改一处漏一处，这是 R52 的教训）。渠道只提供「怎么发一发」与「什么算地区限制」。
- **oczen 判据宁窄勿宽**（命中会多发一发经第三方出口的请求）：仅 403/451 +
  `RegionError`/region 文案才算；`FreeTierError`、429、5xx 一律不重放。
- **不涉及账号**：备用通道只换出口 IP，`SingleAccount` 豁免语义不变（不变量 22），
  改道发生在渠道内部，成功时上层完全看不到 403。
- **如实披露的限制**：`muse-spark-*-contributor-free` 经该出口被上游判 400
  `ModelProtocolUnsupported`（同一出口下 mimo / big-pickle / nemotron 均 200）。
  本工具的职责是「换出口、把上游的权威答复原样交出」，**某模型在某个出口下能否用由上游决定**，
  本工具不承诺。

---

## 🧠 workbuddyai 6004 归入软限流管线（PR #114）

- 国际版 6004（`usage exceeds frequency limit ... switch to the other models`）此前归 `ErrPassthrough`
  （纯透传）。该设计诞生时只有账号级冷却这一种手段，但 #82 的**模型级冷却**与 #106 的**降级链**
  就位后，纯透传反而成了死角：**什么都不冷却 ⇒「模型全冷」判据永不成立 ⇒ 降级链永不触发**，
  客户端只能对着重置时间干等。
- 现改判 `ErrSoftRate`：handler 走 `CooldownModel`，**只冷却「账号×该模型」到响应体重置点**，
  同号其他模型不受牵连；模型全冷时降级链自动顶替，重置后自动切回。本次请求仍原文透传。
- 同时补 `softRateResetTs` 识别国际版英文形态「will reset at `<ts>` UTC+8,」——
  冷却精确到真实重置点，而非回退固定 60s。

## 🗂 traework / traecode 模型元数据 + tool schema 消毒（R55/R56，PR #108/#109）

- **模型元数据补齐**（R55）：此前只解析 `config_name` + `display_name` ⇒ 两渠道 118 个模型
  在 `/v1/models` 上**全无** `context_length` / `max_output_tokens`、图片能力恒 false。
  现解析上游 `context_window_tokens.{dev,max}`、`display_config.multimodal`、
  `model_detail_list[].max_tokens`（上下文取 max 档、缺省回 dev；0 不填）。
  **容错承接**：容量字段用 `json.RawMessage`，上游形状突变（对象→标量）时只丢该字段，
  不让整张目录解析失败（否则本渠道池整体拉不到）。
- **tool schema `$ref` 全量内联消毒**（R56）：Kimi/Moonshot 系对 `tools.function.parameters`
  里任何保留的 `$ref` 都报 400 `code=4027 detected infinite recursion`（官方客户端不发 `$ref`，
  经 MCP 接入的代理客户端会发）。改为**全量内联**：所有本地 `$ref` 就地替换为目标消毒副本，
  成环处截断为空 schema；支持 `parameters` 预序列化字符串形态。
  **零改动原则**：无 `$ref` 的请求一个字节不动（回写 Marshal 结果会重排键序、改写数字字面量，
  污染上游 prompt 缓存前缀）。

## 🩺 流截断原因可辨识（R58）

**现场**：`Qwen3.8-Flash (QoderCOM)` 输出一部分后客户端报 `upstream stream truncated`。

- **诊断缺口**：qoder/qodercn/qodercom/qwenwork 四个渠道把「截断」布尔当唯一信息，
  收尾写**固定串**并丢弃原始错误 ⇒ 三种完全不同的故障（空闲看门狗掐的 / 上游主动断连 /
  读到半个帧）在日志与客户端**完全同形**。
- **判据不可达**：`internal/idle` 看门狗唯一的动作是 cancel 请求 context，在途 Read 返回
  `context canceled`（真实链路实测），而 `IsIdleTimeout` 只认 `ErrIdleTimeout` ⇒
  看门狗掐断在语义上根本认不出来。
- **修法**：`provider.IsIdleTimeout` 扩展识别看门狗族；新增 `TruncationCause/TruncationError/
  TruncationCode/TruncationFrame/WriteTruncationFrame` 一族——错误文本保留原因、空闲超时统一
  归一成 `upstream stream idle timeout`（不直写 `context canceled`，否则日志检索漏一半）、
  出口帧 `code` 分流为 **`upstream_timeout`** / `upstream_truncated`。
- **日志补强**：`stream relay end` 补 `model` / `elapsed` / `ttfb` ——
  **耗时 ≈ 空闲阈值且 TTFB 远小于它 ⇒ 看门狗掐的；耗时远小于阈值 ⇒ 上游自己断的**。
- **清理空头支票注释**：`config.Upstream` 只有 `timeout_seconds`、`main.go` 零处给 `IdleTimeout`
  赋值 ⇒ cline/loomy/raccoon/monkeycode 注释里承诺的 `stream_idle_seconds` 配置项**从未存在**，
  阈值恒为硬编码。已改成如实说明（不新增用户概念）。
- **已知限制**：`elapsed` 含上游首字节等待时间；qoder 三渠道 Transport 未设 `ResponseHeaderTimeout`，
  「排队」若发生在响应头之前则该阶段无上限，判据需结合 TTFB 一起看。空闲阈值仍不可配。

## 🐛 修复清单

| Issue/PR | 问题 | 状态 |
|---|---|---|
| — | 主模型被上游按模型限流全池冷却时只能 fail-fast 503，无自动顶替 | ✅ 本版新增（模型降级链） |
| PR #112 | 进程重启后降级链静默失效（配置从未在启动时载入） | ✅ 本版修复（启动装配补 `ModelFallbacks`） |
| PR #113 | 402 权益不足不进任何冷却/降级触发（流内 402 无法分类 + 单号渠道只透传） | ✅ 本版修复（分类化 + 模型级冷却） |
| PR #114 | workbuddyai 6004 纯透传 ⇒「模型全冷」判据永不成立 ⇒ 降级链永不触发 | ✅ 本版修复（改判软限流 + 英文重置点解析） |
| #111 | OpenCodeZen 全部对话恒 403 `FreeTierError`（会话头时间戳段非官方 descending 编码） | ✅ 本版修复（确定性重编码） |
| — | 旧「每渠道代理」热更新覆盖不全（3 渠道改代理不生效、TraeCode 从未生效） | ✅ 本版重构（全局备用上游通道） |
| — | Cline 对外模型 ID 是双层路径 `cline/cline-free/*`，反直觉 | ✅ 本版改为直通上游 ID（旧写法兼容） |
| — | Cline 的 token 从不进运行统计平台表（`channelKind` 白名单漏 cline） | ✅ 本版修复 |
| PR #108 | traework/traecode 118 个模型无上下文/输出上限、图片能力恒 false | ✅ 本版修复（解析上游元数据 + RawMessage 容错） |
| PR #109 | Kimi/Moonshot 系 tool schema 含 `$ref` 即 400 `4027 infinite recursion` | ✅ 本版修复（`$ref` 全量内联消毒） |
| — | 流被截断时三种原因在日志与客户端完全同形，无法定位 | ✅ 本版修复（原因自证 + 出口错误码分流 + 日志补 elapsed/ttfb） |
| PR #107 | qoder 系「max_output 推导」与 monkeycode 容量来源两处注释失实 | ✅ 本版修正 |

## 🙏 致谢

本版含 8 个社区 PR（均已合入 master 并保留作者署名）：

| 贡献者 | 内容 |
|--------|------|
| [@bertchiangchiang](https://github.com/bertchiangchiang) | #106 模型降级链、#107 模型元数据注释修正、#108 traework 元数据解析、#109 Kimi 系 `$ref` 消毒、#112 降级链启动载入、#113 402 纳入降级触发、#114 workbuddyai 6004 软限流 |
| [@LFDCC](https://github.com/LFDCC) | #110 OpenCodeZen 免费档会话头 descending 编码（修 issue #111 的 403） |

---

# wild-work v2.7.3 — 自定义渠道接入 + 小浣熊签到 + 思考强度注入

> 发布主题：**自定义 OpenAI 兼容渠道**（在面板直接接入任意第三方 OpenAI 兼容 API，
> 用 `渠道标识/模型名` 统一访问并纳入用量流水与运行统计）、**小浣熊 setting_info 签到**
> （触发每日积分的惰性落账，不用再手动开网页）、**思考强度档位注入**（客户端未传
> `reasoning_effort` 时按面板配置的「模型 → 档位」映射注入，与 R49 互补），
> 以及 **面板「测试」按钮与真实对话同源**（直连被地区拒时同样自动改走备用通道，并如实回传实际出口）。
>
> 本次为 v2.7.2 之后的小版本，含 **4 个社区 PR**（#118 [@ezjbc](https://github.com/ezjbc)；
> #119/#120/#121 [@jianzhangg](https://github.com/jianzhangg)）。三个新渠道/能力 PR 的
> 合并期共修 **9 条缺陷**（含一处会打死进程的并发 map 读写、一处设置弹层打不开的悬空 DOM 引用），
> 详见下文各自章节。

---

## 🎚 思考强度档位注入（R63，PR #118）

客户端**没传** `reasoning_effort` 时，可按面板配置的模型档位自动补上；客户端**显式传了**的
（任意值，含 `null`）一律不覆盖。这是 R49「透出上游声明的档位」的互补能力：前者解决
「告诉客户端有哪些档位」，本条解决「客户端没指定时用哪个」。

- **配置**：`config.reasoning_efforts`（键 = `channel/model` 全路径，或 `*` 全局默认）。
  设置弹层新增「思考强度」区：全局默认行 + 模型档位映射列表（可增删）+ 档位输入框
  （建议 `none/low/medium/high/max`，也可自由输入）。保存走
  `POST /api/config/reasoning_efforts`，**保存即热生效**（无需重启）。
- **注入三态（哑管道）**：
  1. 请求体顶层**已有** `reasoning_effort` 键 → 一律不碰；
  2. 未带且**精确命中**模型 ID → 注入配置档位；
  3. 精确未命中 → 回退 `*` 全局默认；两者皆无 → 不注入（由上游用模型默认档）。
- **零配置零开销**：未配置映射时，注入路径首行即短路 —— 不发日志、不改 body。
- **失败不中断**：注入失败（body 非 JSON 对象等）仅记日志，原 body 照发，绝不因此让请求失败。
- **如实披露**：`none` 档在 WorkBuddy 上游疑似回落默认档（哑管道照实注入、不做纠正）；
  **TraeWork 渠道协议无 reasoning 注入点，对该渠道配置的档位注入无害但无效**（面板提示已写明）。

## 🔌 面板「测试」按钮与真实对话同源（R64，issue #117）

用户反馈：配了备用代理，面板 OC Zen「测试」仍 403，代理日志零访问记录，上游看到的仍是真实地区。

根因不是备用通道失效，而是**测试路径从未经过改道编排**——`TestKey` 原先直接走 `c.HTTP`
直连，配了代理也不会改道；看到 403 时用户无从判断「代理没生效」还是「上游本来就不给这个出口用」。

- **测试改走同一条编排**：`oczen.TestKey` 现与 `ChatStream` 共用 `backuplink.Replay`
  （含地区限制学习路由），直连被地区拒时同请求内自动改走备用通道。
- **如实回传实际出口**：`via_backup` 字段告诉面板答复来自「直连」还是「备用通道」，
  面板提示相应展示；403 且走直连时给出可行动提示。
- **日志不再误导**：单账号分支的错误日志补上上游原文 `body=`，文案改为说明**为何**不冷却
  （无号可轮换），不再对与账号无关的 403（如免费档形态校验）断言「所以这不是账号问题」。

## 📝 文档与决议整合

- AGENTS.md 新增 **R63（思考强度注入）**、**R64（探针与真实请求同源）**，并补全
  **R46（Cline 只认官方 `sk_` Key，不接受 WorkOS refreshToken 号池）** 的裁定说明。

## 🐻 小浣熊签到（R65，PR #119）

小浣熊**没有**独立的签到/领取端点，但每日 300 积分是**惰性**落账的：名义记账在当天 00:00，
实际要等账号当天第一次访问**工作台业务接口**才入账（网页端文案「当天登录后有效期延长至 7 天」）。

- **实质动作** = 调一次 `office/v3/setting_info`（网页端打开工作台首页时本来就会调的接口，
  故 ≈ 替用户打开一次网页，不是跨端伪装）。实测接口矩阵：对话/只读余额/`auth/v1` 均**不触发**。
- **结果判据**用 `point_grant_popups`（本次发放的直接回执）而非余额差分——同期可能有对话扣费抵消。
  幂等已实测：重复调用不再发放，故非空 popups ⇔ 本次刚触发新发放。
- **接线补齐**：`rcSch` 从「空签到时间」改为全局签到时间 + 补 `SetCheckinObserver`/`SetRefreshObserver`
  （此前**从未设置**，不设则面板与运行统计都读不到结果，属 R34 家族的静默失效）；
  手动签到按钮开放（`noExplicitCheckin` 移除 raccoon）、登录与导入两条路径都补首次签到。

## 🔌 自定义 OpenAI 兼容渠道（R66，PR #120）

可在面板直接接入任意第三方 OpenAI 兼容 API（官方 StepFun、本地 CLIProxy、DeepSeek 等），
用 `渠道标识/模型名` 统一访问，并纳入用量流水与运行统计（含 TTFB、请求日志）。

- **配置**：`config.custom_channels[]`（`name`/`base_url`/`api_key`/`models`/`enabled`），
  设置弹层可视化增删改 + 连通性测试，保存即热生效（无需重启）。
- **模型面不做假设**：用户配什么 `/v1/models` 就返回什么，**不向上游拉取、不推测**；
  上下文/思考档位/多模态能力均由用户填写并如实透出。
- 单账号 + `NoCooldownOnServerError`（R16/R24 哲学）；流式与非流式分流（R35）。

**合并期修复的五条缺陷**（均有代码证据，非推断）：

1. **`a.runtimes` 并发读写会在保存时打死进程**——本 PR 引入该表的**首个 post-init 写**，
   而 9 处读点（含 30s 后台统计喂入与 `/api/state`）全程不加锁 ⇒ 与保存重叠即
   `fatal error: concurrent map read and map write`（不可 recover）。已加 `runtimesMu` +
   快照读，回归测试反向验证（去掉锁 5/5 崩溃）。
2. **compat syncer 捕获启动快照会丢新渠道**——「先加自定义渠道、之后单独改模型映射并保存」
   会把路由白名单重置回启动态，`/v1/responses` 与 `/v1/messages` 报 unknown channel。
   已抽出可变共享态 `channelList`，两条 syncer 共读。
3. **自定义渠道名可与内建同名**——会导致 server/app 两层指向不同 Runtime（面板操作打到自定义池、
   对话走内建渠道）。已加 `provider.BuiltinKinds()` 校验，直接拒绝。
4. **「费率表展示自定义渠道」原为假承诺**——费率表只遍历静态渠道表，自定义渠道永不出现。
   已改为把未登记的渠道追加到末尾。
5. **`/api/state` 明文回传上游 `api_key`**——已改为脱敏回显（保留 `…` 供识别「未改动」），
   面板未改动时提交脱敏值 = 不修改（后端按渠道名找回真实密钥，避免把密钥覆盖成废值）。

## 🐛 修复清单

| Issue/PR | 问题 | 状态 |
|---|---|---|
| PR #118 | 客户端未传 `reasoning_effort` 时无法按面板配置注入档位 | ✅ 本版新增（思考强度注入） |
| PR #119 | 小浣熊每日积分要手动开网页才到账 | ✅ 本版新增（setting_info 签到，R65） |
| PR #120 | 无法接入第三方 OpenAI 兼容渠道 | ✅ 本版新增（自定义渠道，R66，合并期修 5 处缺陷） |
| PR #121 | #120 的 UI 打磨未进 master | ✅ 本版新增（k/M 单位、工具能力、紧凑布局；合并期修 3 处缺陷） |
| — | 合并 #120 后设置弹层打不开（悬空引用已废弃节点） | ✅ 本版修复（+ 通用悬空 DOM 引用静态检查） |
| #117 | 配了备用代理，面板「测试」仍 403 且无从判断代理是否生效 | ✅ 本版修复（测试同源 + 出口回传 + 日志澄清） |
| — | 单账号渠道错误日志写死「不罚账号」，掩盖真实原因 | ✅ 本版修复（补上游原文 + 说明为何不冷却） |
| #98 | TraeWork 授权回调停在 `127.0.0.1:18080`，回面板无响应 | ⏸ 暂缓（登录编排层，另作评估） |

## 🙏 致谢

| 贡献者 | 内容 |
|--------|------|
| [@ezjbc](https://github.com/ezjbc) | #118 思考强度档位注入（含面板可视化编辑与热更新） |
| [@jianzhangg](https://github.com/jianzhangg) | #119 小浣熊 setting_info 签到、#120 自定义 OpenAI 兼容渠道、#121 自定义渠道 UI 打磨 |

---

# wild-work v2.8.0 — 新增华为云果办 OfficeAce 渠道 + WorkBuddyAI 渠道校验修复 + 小浣熊迁站适配 + 跨渠道降级 + 面板易用性

> 发布主题：**新增第十四条渠道（华为云果办 OfficeAce）+ 上游改版/风控适配 + 四处「静默失效」修复**。
> 新增 **OfficeAce（`officeace/*`，华为云 AgentArts 模型网关）**——支持本机客户端导入与自助
> OAuth 登录两条添加路径、积分/签到、临时凭据自动续期；**修国际版 workbuddyai 全模型
> `400 code=11-128` 不可用**（上游新增渠道校验，点名缺 `X-Conversation-ID`）；小浣熊登录
> 跟进上游迁站（入口与凭据 cookie 名都变了，旧实现已完全失效）；启动时监听失败不再静默留在后台
> 当僵尸实例；模型降级链在「整渠道全灭」时也能跨渠道顶上；另修一处会让
> **管理面板登录层不可见**的 HTML 结构缺陷；设置面板补上模型查找入口、模型查找结果不再截断、
> 思考强度行的模型 ID 不再被截断。
>
> 本次为 v2.7.3 之后的功能版本（跳过未发布的 v2.7.4 编号，把该轮修复一并归入），含
> **8 个社区 PR**（#124/#126 [@xxhhlk](https://github.com/xxhhlk)；#127/#130/#131/#132 [@ezjbc](https://github.com/ezjbc)；
> #122 [@zkj123](https://github.com/zkj123)；#128 [@fmdxx1991](https://github.com/fmdxx1991)；
> #135 [@jianzhangg](https://github.com/jianzhangg)）
> 与 3 个 issue（#125 [@sept13-yu](https://github.com/sept13-yu)；#117 [@fmdxx1991](https://github.com/fmdxx1991)；
> #133 [@danshui93](https://github.com/danshui93)）。
> **合并期额外修出 7 条跨切面缺陷**（小浣熊 JWT uid 提取漏改两处、降级文案与死代码、
> oczen 匿名车道与伪装头、OfficeAce 的 error 帧误报/非流式吞错/Extra map 竞态/导入丢 refresh_token），详见下文。
>
> **⚠️ 本版于当日重发**：初版 v2.8.0 发布后 1 小时，国际版上游开始按账号灰度拦截
> **缺 `X-Conversation-ID` 的对话请求**（`400 code=11-128`），workbuddyai 全模型不可用；
> 修复（PR #135）合并后本 tag 重指向新提交并重新构建全部产物。已下载初版的用户请重新下载。

---

## 🎉 新渠道：华为云果办 OfficeAce（`officeace/*`，PR #122，[@zkj123](https://github.com/zkj123)）

把**华为云果办**（AgentArts 模型网关，本身 OpenAI 兼容）聚合进本工具，可多账号池化调度、
统一记流水与运行统计。协议参考开源项目 [Q-shuang-dot/officeace2api](https://github.com/Q-shuang-dot/officeace2api)（MIT）。

- **对话**：`officeace/<model>` 路由；流式/非流式（恒以 `stream:true` 打上游，非流式本地聚合）；
  推理模型自适应补足 `max_tokens` 预算（思维链吃光预算会让正文为空），`glm-5.3` 系自动剥离
  其不认的 `thinking` 参数、且**保留 `stream_options.include_usage`**（否则该模型 token 流水恒 0）。
- **账号来源（两路）**：① 面板「从客户端导入」读本机已登录的 OfficeAce 桌面端文件
  （`models.json` + 加密档案，后者经 DPAPI/AES-256-GCM 解密取临时 AK/SK，仅 Windows）；
  ② 面板「浏览器登录」走自助 OAuth（华为云授权码 + PKCE + DPoP，跨平台，无需桌面端）。
- **积分/签到**：控制面 V4/V11 华为签名查询套餐与奖励积分；每日签到走 `bonus/claim`。
- **续期**：`refresh_token` 一次性轮换（单账号单飞 + 死名单防重放），落盘持久化。
- **模型列表**：`/v1/models` 以华为网关动态目录为准；拉取失败回退内置静态表。
- **能力字段口径（R49）**：上游目录只返回模型 id、无任何能力声明，故 `SupportsTools` /
  `SupportsReasoning` 一律**不编造**（保持未知）；思考档位面同样不编造。
- **已知限制（如实披露）**：合并时**无真实华为账号端到端实盘验证**——首次真实登录/续期/签到
  如遇上游字段与预期不符，需按实际响应微调；DPAPI 解密仅 Windows 生效，其它平台若不走自助登录
  则积分/签到降级（对话不受影响，网关 Basic 凭据不过期）。

## 🛡 WorkBuddyAI 对话补会话头族，修上游渠道校验（R71，PR #135，issue #133）

2026-10-16 上午起，**国际版 workbuddyai 全模型**恒返回
`400 code=11-128 "conversation id missing"`，响应体里明写「这次调用没通过渠道校验，
可能不是官方客户端发出的」；**国内版 workbuddy 同时刻完全正常**。上游按账号灰度推进
（生产池实测约 22% 账号先中招），故表现为「同一时刻有人能用、有人全挂」。

- **根因**：上游国际版新增渠道校验，校验对象是**请求头里的会话头族**（实测只在 body 里
  加 `conversationId` **无效**）。本仓 `chatHeaders` 此前已带
  `X-Conversation-Request-ID` / `-Message-ID` / `X-Request-ID` / `X-Root-Request-ID` 四件，
  **唯独缺 `X-Conversation-ID`** —— 恰是上游点名的那个字段。
- **修法**：补 `X-Conversation-ID`（随机 UUIDv4、带连字符，每次请求现生成），
  既有四件头保持原貌不动。**不改 body**（实测无效），**不碰国内版**（上游无此校验）。
- **证据**：三个独立项目交叉验证 —— ardeyouxipianyi/workbuddy2api-hub#380（对官方客户端
  5.8.4 静态解包 + mitmproxy 抓包约 350 条核验会话头族形态）、CangShui/workbuddy-gateway#20
  的 A/B 实验（同凭据同 body 直连，缺会话头族恒 400、带齐恒 200）、ithtelab/workbuddy-manager#193
  （生产池补头后逐号全绿）。
- **本仓独立复现与验证**：三账号直连上游做消元矩阵 —— 被封账号「无头 / 只补
  `X-Conversation-ID` / 只带原四件头」三种形态**全部 400**，**五件齐全才 200**；
  未封账号任何形态均 200。端到端跑 master 与修复版两份二进制：master 对 `deepseek-v4.1-flash`
  / `glm-5.3` 恒 400，修复版对 `deepseek-v4.1-flash` / `glm-5.3` / `kimi-k3` 均正常出流。
- **顺带实证的两条**（PR 描述未覆盖，已记入 R71）：① 上游校验的是**头族齐全**而非单点，
  只补 `X-Conversation-ID` 仍被拒；② `X-Conversation-ID` 的**取值形态不被校验** ——
  UUIDv4、32 位 hex、甚至裸串 `xyz` 都通过，重复使用同一 id 也稳定 200，故「每请求现生成」
  与「稳定派生」在功能上等价。
- **已知限制**：上游为抽样/灰度校验，补头后短期不再出现不等于绝对修好（可能还有其他校验维度）；
  若后续仍偶发 11-128，需抓失败样本重新定位。

## 🦝 小浣熊登录跟进上游迁站（R67，PR #124）

上游把小浣熊登录从 `office.xiaohuanxiong.com` 迁到 `xiaohuanxiong.com`，改用独立 `/login`
页，并**改了凭据 cookie 名**。旧实现两处失效，表现为**面板弹出的登录窗口登录成功后一直跳回
登录页，接口随后报 429**，5 分钟超时后连访客凭据都读不到。

- **入口修正**：旧入口 `…/home?loginModal=true` 在新版前端会陷入
  `/work/home?loginModal=true ↔ /login?redirect_url=…loginModal=true` 的**重定向死循环**
  （cookie 永远写不进来）。改为直接开 `/login?product_code=work&redirect_url=…%2Fwork%2Fhome`，
  **不带 `loginModal`**。
- **凭据 cookie 改名**：登录态凭据从 `raccoon_refresh_token` 变为 `xhx_token`（新版标准 OIDC JWT，
  ≈30 天）。旧名在**访客态仍会下发**且能成功调 refresh —— 监听旧名会一打开就抓到访客凭据、
  落盘成假账号（R28 那个坑，现在必现）。
- **判据放宽**：新版 JWT 无 `owner_type`，原判据会恒判访客 ⇒ 永不捕获。改为
  「`xhx_token` 出现即登录，仅上游**显式**声明 `visitors` 才拒绝」。

## 🚪 启动时监听失败必须终止进程（R68，PR #126）

第二次双击启动没有任何「端口已被占用」提示：托盘图标照常出现、面板也能打开——打开的是
**第一个实例**，用户以为多开成功。根因不在 socket 层，而在启动时只把 `listen` 失败写进日志
就继续往下跑：11 个调度器与托盘全部照常启动，第二个进程在后台**重复签到**，并与第一个实例
**共享同一数据目录**，刷新出的 token 互相覆盖。

- 改用启动层已有的 `fatal()`（写日志 + 系统提示框 + `os.Exit(1)`），与「配置加载失败」
  「对外暴露但缺管理密码」两条 `fatal` 同一口径；位置在托盘创建与调度器启动之前，
  不会留下幽灵托盘图标。
- `--autostart` 同样适用：自启时端口被占也必须让用户知道，静默退出只是把「静默假活」
  换成「静默真死」，问题一样不可见。

## 🔀 整渠道全灭时跨渠道模型降级（R54 扩展，PR #127）

R54 的降级链在生产里**只救了一半**：主模型所在渠道被 pool 的「多模型接连限流升级整号冷却」
打成整渠道全灭后，请求直接 503——链上的跨渠道备胎（raccoon/loomy/workbuddy）**从未被尝试**。

- 删掉 `pickModelFallback` 里「本渠道无健康账号就提前返回」的分支：「模型全冷」与
  「整渠道全灭」两种形态**共用同一条降级链**；链路里落在同渠道的备胎会被
  `modelHasCapacity` 自然跳过，故必然落到真正可用的跨渠道备胎上。
- **不改**：`X-Model-Fallback` 头 / `body.model` 回填 / 恢复探针语义 / 未配置规则时零探测。
  「无备胎可用」时仍回到原 `no_healthy_account` 503 路径。
- 面板文案同步覆盖两种触发形态（不再只说「模型全冷」）。

## 🖥 管理面板登录层不可见（issue #125）

开启 `admin_password` 后，管理面板能打开壳子，却**看不到登录弹层**、点按钮无反应。
根因是 `index.html` 里「思考强度」区块**少了一个闭合 `</div>`**，导致 `settingsOverlay`
提前吞掉其后的 5 个弹层（含 `adminLoginOverlay`）——DOM 上登录层虽已去掉 `hidden` 且
`display:flex`，但父级 `settingsOverlay.hidden` 为 `display:none`，子树布局恒 0×0。

- 补回缺失的 `</div>`，并新增 3 条静态断言防回退（`<div>` 开闭配平 / `settingsOverlay`
  有匹配闭合 / `adminLoginOverlay` 位于 `settingsOverlay` 之外）。

## 🎛 面板易用性打磨（PR #130 / #131 / #132，[@ezjbc](https://github.com/ezjbc)）

三处纯前端改进，都不改接口与既有 DOM 结构，且各补了静态断言防回退：

- **设置面板补上模型查找入口（#131）**：「模型降级链」与「思考强度」两块都要填
  `channel/model` 完整 ID，此前只能关掉设置弹层、跳回首页查、再手工抄回来。现两处标题右侧各加
  「🔍 查询模型」按钮，复用首页同一个查找弹层。**审查跟进修出真实缺陷**：按钮同时带 `.icon-btn`
  （`width:30px` 纯图标尺寸），只覆盖 `height` 不覆盖 `width` 会让 68px 标签挣出 30px 边框盒、
  压到相邻内容；已补 `width:auto` 并加断言（原先只校验选择器存在，对本缺陷会假绿）。
- **模型查找结果不再截断（#130）**：原 `MODEL_SEARCH_MAX = 12` 让结果只渲染前 12 条，
  渠道多或前缀相似时想找的模型看不到。现结果全量渲染，超出对话框高度的部分由 `.ms-list`
  纵向滚动（对话框尺寸不变）；`min-height:0` 是让 flex 子项可滚动的前提，已在注释标明。
- **思考强度行模型 ID 不再被截断（#132）**：`renderEffList` 的 ID 列用了 `.lbl.wide`（定宽
  `90px`），同时给定宽与 `max-width` 时取较小值 ⇒ 内联 `max-width:260px` 从未生效。改为
  `width:auto;max-width:340px`，短 ID 自适应、长 ID 在 340px 处省略。

## 🔓 OpenCodeZen 匿名车道与伪装头跟进上游闸门（R69，issue #117）

issue #117 二次反馈「升级了还是恒 403」，并附**逐项消元矩阵**称上游 2026-10-14 起有三道形状闸门。
经核实，其引用的参考实现注释**确实存在且当前有效**（opencode2api 明确记载该三处变更），
故按参考实现对齐：

- **匿名车道改走 `/inference/v1`**（新增 `AnonymousBase`，`base()` 按凭证分流：匿名 → `/inference`，
  自备 `sk-…` key → `/zen`）。上游把 **keyless 推理**从 `/zen` 迁到了独立入口，两条车道基址已分离。
- **不再发 `x-opencode-request`**：该关联头一旦出现即判非官方客户端 ⇒ 403。
- **`x-opencode-project` 改裸 40 位小写 hex**：`prj_` 前缀的规范 id 会被拒（值本身不校验，只校验形状），
  由 session 经 sha256 派生 ⇒ 同一会话稳定映射同一 project（保住 prompt cache 亲和）。
- 顺带补发参考实现要求、本仓此前**缺失**的 `x-opencode-session-id`（与 `x-opencode-session` 同值）。

**如实披露（不是「已复现」）**：本仓在 CN 直连与 JP 代理出口下，出厂形状与逐项变体共 **56 次**
匿名调用**全部 200**（含 `zen/v1` + `prj_` + `x-opencode-request`），同时**负对照有效**
（去掉 `bash`/`read` 桩工具 ⇒ 403），证明探针确能观测闸门。故判断为**上游按出口/后端金丝雀下发**，
而非闸门不存在。换到 `/inference` 在两种情形下都不会更差（两基址的 `GET /models` 完全相同、均 200），
故跟随参考实现；**若仍有 403，请附日志里的上游原文 body。**

## 🔧 合并期修出的跨切面缺陷

1. **小浣熊 JWT uid 提取漏改两处（R67 补正）**：上游迁站后 JWT 换成标准 OIDC，
  **无 `name` claim**（账号标识在 `sub`）。PR #124 只给「登录落盘」与 `web.go` 补了 `sub` 回落，
  而 `internal/raccoon/clientsession.go`（**客户端会话自愈**）与 `internal/app/import_local.go`
  （**从客户端导入**）仍只读 `name` ⇒ 两路恒空：前者报「uid 不匹配」使自愈**永久失效**
  （不变式 19），后者把账号落成 `raccoon-default.json`。现收敛为**唯一取数点 `raccoon.JWTUID`**
  （旧版取 `name`、非空才认，否则回落 `sub`），四处共用并删掉已死代码的 `jwtClaim`。
2. **降级链的 `runtimeCapacity` 死代码与过期文案**：PR #127 删掉提前返回后，`runtimeCapacity`
  的 `hasHealthy` 返回值已无人使用，折叠为单一 `modelHasCapacity`；面板/统计里写死「主模型全冷」
  的文案同步改为覆盖「整渠道全灭」。
3. **OfficeAce 流内 error 帧误报（合并期实证）**：`errorSniffer` 原用
  `strings.Contains(line, "error")` 判据——正常回答正文里只要出现 `error` 字样（模型写代码/
  解释报错）就被当成错误帧 ⇒ 产出 `StreamError` ⇒ `statusOfPayload` 默认 502 ⇒ 归 `ErrServer`
  （Rotatable）⇒ handler 累计 `errCount` 后**冷却健康账号**。修为「必须能解析成 JSON 且顶层存在
  `error` 键」。
4. **OfficeAce 非流式路径吞掉内嵌错误**：`Aggregate` 原不做 error 嗅探，上游 200 + 流内 error 帧
  被 `upstream.Aggregate` 当成「成功空回答」吞掉（实测 `err=nil`）——客户端看到空内容、账号不冷却
  （与 R60 修 qwenwork 的正是同一形态，本渠道漏了非流式出口）。现与 `Stream` 同款嗅探。
5. **OfficeAce `Extra` map 并发读写致命错误**：`a.Extra` 是 map，`refreshToken` 的 `addDead`
  无锁就地写、`accountFromAuth` 无锁读 ⇒ Go `fatal error: concurrent map read and map write`
  （**不可 recover，直接打死进程**，实测复现）。修为 `accountFromAuth` 持 `RLock`、`addDead` 持 `Lock`。
6. **OfficeAce「从客户端导入」丢 refresh_token**：`Account.Export()` 原缺 `RefreshToken` 字段，
  而导入路径用它落盘 ⇒ 导入的账号只有 ~2h 临时凭据，之后积分/签到**永久无法续期**
  （对话走不过期的网关凭据，故极隐蔽）。现补字段并在导入处落盘 + 对无 refresh_token 的账号给出提示。
7. **OfficeAce 能力字段不编造（R49）**：`fetchModels`/`StaticModels` 原一律置
  `SupportsTools/SupportsReasoning = true`（上游目录只回 id，无任何声明）⇒ 属编造。现保持零值（未知）。
  另：401/403 从 `ErrSessionDead`（会 `pool.Disable` 永久禁用）改归 `ErrAccountFault`（软冷却可自愈），
  `reloadAccounts` 补上 OfficeAce 分支（否则 OAuth/导入落盘后账号要等重启才进池，R34/R41 家族）。

## 📝 文档与决议整合

- AGENTS.md：新增 **R67（小浣熊迁站）**、**R68（监听失败终止）**、**R69（oczen 车道与伪装头）**，
  R54 触发判据同步扩展，R44 注明「入口与 cookie 名已更新，见 R67」；OpenCodeZen 渠道说明改为四道闸门；
  决议索引更新为 R1–R69。
- **PR #128 的 oczen 核心未采纳（本仓实现更优）**：PR #128 与本仓已落地的 R69 同向，但其核心相对本仓
  是退化版——① 把 `DefaultBase` 一刀切改成 `/inference/v1`，**丢掉键控车道**（本仓 `base()` 按凭证
  分流：匿名 → `AnonymousBase`(/inference)，自备 `sk-…` key → `DefaultBase`(/zen)，与参考实现
  `Upstream.Zen` / `Upstream.Anonymous` 双字段一致）；② **漏发 `x-opencode-session-id`**（参考实现要求
  两个 session 头同值）。故 oczen 三文件与 AGENTS.md 保留本仓版本，仅采纳其文档/夹具/重复行等净残差：
  `DEVELOPMENT.md`（端点按车道分流 + 闸门清单补 `-session-id`）、`README.md`（systemone 示例端点）、
  `internal/provider/provider.go` 注释、`internal/devdump/devdump_on_test.go` 夹具、
  `internal/oczen/live_test.go` 注释、`cmd/wild-work/web/app.js`（删 `openSettings` 里重复两遍的
  `editCustomChannels`/`renderCustomChList`）。
- 回归：`internal/login_raccoon`、`internal/raccoon`（`TestJWTUID` / 新版 OIDC 自愈）、
  `internal/app`（uid 单点来源静态锁）、`internal/server`（降级链 13 例）、
  `internal/oczen`（车道分流 / 伪装头形状 / project 派生 + 实盘 live）、
  `cmd/wild-work/listen_fail_test.go`、`scripts/ui-static-check.mjs`。

## 🙏 致谢

| 贡献者 | 内容 |
|--------|------|
| [@zkj123](https://github.com/zkj123) | #122 新增华为云果办 OfficeAce 渠道（对话/积分/签到/OAuth 登录/DPAPI） |
| [@xxhhlk](https://github.com/xxhhlk) | #124 小浣熊登录跟进上游迁站、#126 监听失败终止进程 |
| [@ezjbc](https://github.com/ezjbc) | #127 整渠道全灭时跨渠道模型降级（R54 触发判据扩展）；#130/#131/#132 面板查找与模型 ID 显示打磨 |
| [@sept13-yu](https://github.com/sept13-yu) | issue #125 管理面板登录层不可见（定位到缺失的 `</div>`） |
| [@fmdxx1991](https://github.com/fmdxx1991) | issue #117 与 #128 OpenCodeZen 恒 403（附逐项消元矩阵，定位到端点与两个伪装头闸门） |
| [@jianzhangg](https://github.com/jianzhangg) | #135 WorkBuddyAI 对话补 `X-Conversation-ID`（修上游渠道校验 11-128，附 5.8.4 抓包口径） |
| [@danshui93](https://github.com/danshui93) | issue #133 国际版全模型 400 `11-128`（首个现场报告 + 指出国内版不受影响） |

---

# wild-work v2.8.1 — 自定义渠道积分噪音修复（无积分概念渠道全面退出积分体系）

> 发布主题：**修「刷新积分」把自定义渠道误计为失败**的提示噪音（R66 收尾）。
> 用户实测症状：面板点「刷新积分」恒报「成功 32 / 失败 4」，但全部真实账号都是绿的——
> 失败的 4 条全是自定义渠道（cliproxy / sgproxy / stepfun / zhipu）的占位账号。

## 🐛 修复内容

自定义 OpenAI 兼容渠道（R66）本就无积分概念：凭据本体是**渠道级 api_key**（对话转发用），
占位账号无 access/refresh token，上游也无任何余额端点（`UserResourceDetail` 恒返回空），
面板积分区已正确显示「不适用」。但积分体系的三条路径漏了对齐：

- **`RefreshAll`（批量刷新积分）**：不跳过自定义渠道，每个渠道必记一条
  `no token` 假失败 → 面板 toast 报「失败 N」纯噪音。对齐 oczen 的处理：
  `rt.Custom` 运行时直接 `continue`，不进统计（回归 `TestRefreshAllSkipsCustomChannels`）。
- **`RefreshCredits`（单账号刷新）**：不拒绝会落入 `creditSnapshot`，把 pool 快照**写成 0**
  （`UserResourceDetail` 恒空），让人误读成「额度已用光」。改为明确报
  「<渠道> 为自定义渠道，无积分概念，不适用」（回归 `TestRefreshCreditsCustomChannelNA`）。
- **`ResourceDetail`（积分明细弹层）**：同样恒返回空 items，前端弹出一张空白明细层。
  改为明确报错（同上回归覆盖）。

## 🎨 前端对齐（`web/app.js`）

- `NO_CREDITS` / `NO_EXPLICIT_CHECKIN` 原为**静态内建名单**，自定义渠道名不在其中：
  自定义账号卡片上有可点的「签到 / 刷新积分」按钮（点了后端必拒或写 0），
  显示名也可点改名（后端必报「无凭证文件」）。改为**动态判定**：
  `isCustomGroup()` 以后端 `/api/state` 下发的 `custom_channels` 为准（保存即热更新，
  勿在前端另维护一份）；`hasNoCredits() = 内建 NA 名单 ∪ 自定义渠道`，与后端
  `creditsNAKind` 同口径。
- 无积分账号拆成两类分别处理：**oczen/cline（固定账号）**维持原样——只留静态指示、
  不可停用/删除/改名；**自定义渠道账号**无积分/无签到，但保留停用/删除/改名入口
  （后端本就支持：删除 = 移除整个渠道配置），仅去掉签到/刷新积分两个无意义按钮。
- 「全部签到」的 skip 计数随之动态化（此前自定义账号既不在 results 里也不在 skip 里，
  toast 合计数对不上）。
- 「刷新积分」toast：失败为 0 时显示「全部成功（N 个）」，避免「成功 N / 失败 0」
  的怪异句式；「不适用」tooltip 文案改为「该渠道无积分概念」（不再是匿名通道特指）。
- `promptLogin` 的登录提示文案改回查内建名单（该处只可能收到内建渠道名）。

## ✅ 验证

- `go build ./... && go vet ./... && go test ./...` 全绿（35 包）；
  新增 3 条回归测试（`internal/app/creditrefresh_test.go`）。
- `scripts/ui-static-check.mjs` 通过；`node --check app.js` 语法通过。
- 本地实测（macOS，带 4 个自定义渠道的真实配置）：`POST /api/account/refresh_all`
  返回 `failed=0`，自定义渠道不再出现在 platforms；单账号刷新与明细均明确报「不适用」；
  `/api/state` 中自定义账号 `credits_na=true` 不变。

---

# wild-work v2.8.2 — 硬冷却截到每日发奖窗口 + 面板时间统一 24 小时制

## ⏱ 402 硬冷却不再跑满 12h：截到「每日发奖窗口 + 缓冲」（R73）

**现象**：千问办公账号 19:07 撞上游 `402 PAYMENT_REQUIRED` 后被锁 12 小时到**次日 07:07**，
面板显示「冷却至 10-18 07:07」，看起来像「19 点被显示成 7 点」。

**根因**：402 本身没错（上游对「余额不足以支付该档模型」的固定返回码，账号还有 11 分
跑不动 1.8x 的 `qwen3.8-max`，但跑得动 0.1x 的 `flash`），错的是**冷却时长取的是固定
`cooldown.hard_credit=12h`**。而千问办公每日 00:00（UTC+8）服务端自动发额度——
账本 22 次「每日奖励」实测全部落在 **00:01~00:20**。于是 00:20 就到账的额度被白锁 7 小时。

**修法**：新增 `cooldown.daily_grant_at`（默认 `"00:00"`）+ `cooldown.daily_grant_buffer`
（默认 `30m`）。硬冷却时长改为 `min(距下一个发奖窗口 + 缓冲, hard_credit)`——**只缩短不延长**：

| 撞 402 时刻 | 旧行为 | 新行为 |
|---|---|---|
| 19:07 | 锁到次日 07:07（12h） | 锁到次日 00:30（5h23m） |
| 00:40（窗口已过） | 12h | 12h（顺延距离 23h50m 超上限，取上限） |

**边界**：未配置 `daily_grant_at` 时行为与旧版**完全一致**；traework（08:37/13:31 发）与
raccoon（08:37/10:28/16:37）发奖时刻不固定，不启用该策略。上游 402 body 不含任何重置时间
（对比 429 会带「将在 X 重置」），故窗口来自配置假设而非上游声明。

## 🕐 面板时间统一 24 小时制

- `/api/state` 账号视图新增 `until_ts`（unix 秒），冷却标签并列显示相对时长：
  「冷却至 10-18 07:07（剩 11 时 35 分）」，30 秒局部刷新。绝对时刻 + 相对时长双保险，
  跨零点不再被误读成 12 小时制。
- 流水时间弃用 `toLocaleString`（随浏览器 locale/ICU 可能渲染成 12 小时制或「上午/下午」
  前缀），改为强制 24h 的 `fmtDateTime24`，全站口径一致（`10-17 19:07`）。

## 验证

- `go build ./... && go test ./...` 全绿；`scripts/ui-static-check.mjs` 通过。
- 新增回归：`internal/config/daily_grant_test.go`（7 例）、
  `internal/server/hard_cooldown_window_test.go`（3 例）。

---

# wild-work v2.9.0 — 六个新渠道（14→20）+ 请求内降级 + 登录态自愈 + 面板安全加固

> 发布主题：**内建渠道从 14 条扩到 20 条**，并把「降级/记账/签到/登录态」四条链路的
> 语义补到自洽。本版包含 51 个提交、12 个社区 PR、2 个新 issue 修复。

## 🆕 六个新内建渠道（14 → 20）

| 渠道 | 前缀 | 凭据形态 | 特点 |
|------|------|---------|------|
| **Kilo** | `kilo/*` | **免密**（无账号、无 Key） | 免费模型池，只反代上游 `isFree=true` 的模型；无签到无积分 |
| **MiniMax Code** | `minimax/*` | OAuth 设备码 + PKCE | Anthropic Messages 形状；凭据非 JWT，过期由 `expires_in` 自算 |
| **LobsterAI**（有道龙虾） | `lobsterai/*` | 本机 127.0.0.1 回调 + state | OpenAI 兼容面；必须持久化 `keyfrom` 四元组（refresh/模型列表的必需载荷） |
| **ZCode**（智谱） | `zcode/*` | 服务端中介设备授权 | Anthropic Messages 形状；`system` 须内嵌官方身份块，否则 405/3012 |
| **Gemini**（Google Code Assist） | `gemini/*` | 本机回调授权 | 自有 `v1internal` 信封 + 逐字身份五头；请求体须**逐层字母序**序列化 |
| **CodeArts**（华为云） | `codearts/*` | PKCE OAuth | 对话走 snap-access（SDK-HMAC-SHA256 签名）；头名是否参与签名须逐字节对齐 |

配套：`kilo` 与 `oczen` 同属「无账号渠道」（R16），不建 auth 加载器、不进 `reloadAccounts`，
虚拟账号由 `main` 装配时注入；六条渠道的 `Sch.Run(sctx)` 均已接线（R34），
devdump 抓包接线表同步补齐（`cmd/wild-work/transport_test.go` 静态锁死）。

> ⚠️ **ZCode 的积分领取依赖阿里云验证码 + headful 浏览器，本版不实现**（渠道包注释已注明）。

## 🔁 降级链：从「整渠道全灭」扩展到「请求内无感切换」

**① 积分耗尽（429 + code 14018）不再误判为软限流**（#150）
上游文案是复数 `Credits exhausted`，而 `hardMarkers` 配的是单数 `credit exhausted`，
429 分支又在 hardMarkers 之前无条件 return ⇒ 误归软限流 → 只冷「账号×模型」60s →
12h 账号级硬冷却从不触发 → **降级链永不触发**，客户端死循环吃 429。
现按 `"code":14018`（精确匹配，防 `140180` 前缀误伤）或 `credits exhausted` 归 `ErrHardCredit`。
`6004` / `14003` / `quota exceeded` 保持软限流不回归。

**② 请求内单次降级重入**（#150）
轮转耗尽且最后错误是 `hard_credit` 时，**在同一请求内**按降级链切备胎重入
（`serveRotation` 抽方法使重入 = 再次调用），客户端全程 200 无感，
响应头 `X-Model-Fallback` 标注实际备胎。重入**封顶一次**（A→B→C 链式规则下不会无限续跳，
有测试独立锁定）；单账号渠道豁免（惩罚豁免不变量）。

**③ 降级记账改归「实际执行模型」**（#148）
原口径按客户端请求名记账，导致「谁在干活」与「面板记的谁」不一致。
现 `statRow.Model` / `stats.AddUsage` / `ledger.Model` 全部归备胎
——谁实际消耗 token/积分就记在谁名下；原请求名→备胎的对照由日志行 +
面板「降级记录」+ `X-Model-Fallback` 头承担。

## 🔐 登录态失效：从「永久禁用」改为「可自愈的标记」

**（issue #134 / PR #139）**
旧版对 401 走 `Disable`，把机器状态混进用户控制项：账号被禁用后面板看不出该做什么，
且**重新登录也救不回来**（`SyncToDir` 只换 `e.a`，禁用/标记不清除）。

- `pool.Status` 新增 `session_dead` / `session_dead_reason`（与用户手动「停用」分离）；
- 账号卡片显示「需重新登录」徽标 + ⟳ 一键重新登录（仅对有登录编排的渠道）；
- 签到失败若为登录态形态，追加可操作指引；
- 401 统一归 `ErrSessionDead`（原 `{"code":9999,"msg":"bad token"}` 被归 `ErrClient`，走错惩罚路径）。

**合并期补的阻断性缺陷**：新增 `sessionDeadAt`（标记建立时间），重登后
**auth 文件 mtime 晚于标记建立时间即自动清除标记** —— 否则用户点 ⟳ 重登成功、
token 也刷了，标记仍在，账号永不被 `Pick()` 选中（点了也没用）。

## ⚡ 请求级错误不再拖垮账号池（#145）

`ErrClient`（请求内容/形态类 4xx，如 workbuddy `11148` 工具调用与结果不配对）原会累计
错误计数。错误跟着请求体走，换号必然同样拒收 ⇒ 一个坏会话的客户端重试风暴能在几分钟内
把全池账号记满冷却（阈值默认 3），面板呈现「渠道自己挂了」假象，还诱发无意义的降级。
现 `ErrClient` 不累计错误计数（仅轮转以兼容「同模型不同账号权益差异」）。

## 🔒 面板安全加固：DNS rebinding 防护

**未启用管理密码时，面板只接受环回 Host**（`internal/app/hostguard.go`）。

威胁：攻击者页面用自己控制的域名（`evil.com`）承载脚本，先正常解析、随后 TTL 压 0 并
重新解析到 `127.0.0.1`；浏览器于是把请求发到本机 wild-work，而 **Host 头仍是 `evil.com`**。
既有的两道防线挡不住：`guardMux` 在无密码时对 `/api/*` 完全放行，而
`http.NewCrossOriginProtection()` 判的是**跨站**，rebinding 从浏览器视角是**同源**。

- **已设密码** ⇒ 密码即保护，不做 Host 限制（局域网/反代访问照常）；
- **未设密码** ⇒ 只认 `localhost` 字面量与环回 IP（`127.0.0.0/8`、`::1`），其余返回 421。
  代价：自定义 hosts 名（如 `wildwork.local`）会被拒——确有该用法时设个管理密码即可。
- 挂在**最外层**（不是只挂 `/api/`）：面板静态页与 `/v1/*` 同样不该被跨站域名访问。

## 🩺 签到链路：从「写后猜文本」改为「先只读探测再按需写」（issue #147）

WorkBuddy 国内版新增 `CheckinReporter` 实现：先只读查 `checkin-activity-status`，
**确认未签才发写请求**。

- 已签到 → `already_claimed`，**零写请求**（旧实现必然打一次 `daily-checkin` 换 400+10001 噪音）；
- 活动未开启 → `no_campaign`（可重试；旧实现靠文本匹配「已签到」兜底，上游改文案就退化成「签到失败」）；
- 探测失败 → **降级**为旧的直接领取路径（上游撤端点也不会让签到失效）；
- 面板收益：`已签到（连续 18 天，本周 6 天）`，不再只有干巴巴的「已签到」。

**顺带修 reporter 路径漏记账**：issue #67 的「回执发放额直接入账」原先只在
`CheckinGranter` 路径生效；改为 `CheckinReporter` 后若不补，就会重现
「签到成功但面板今日收入显示 0」。现两条路径同口径。

**另修**：`checkinOne` 守卫过严导致长会话渠道签到从未被调用；Loomy 登录与每日积分接线
（含 MonkeyCode 签到）；Loomy 识别「HTTP 200 + 业务码」信封。

## 🌐 局域网/远程访问友好化（#142 / #143）

- **「复制链接」在明文 HTTP 下静默失效**：`http://<内网IP>` 是非安全上下文，
  `navigator.clipboard` 被浏览器直接禁用，而 `copyUrl` 只走该 API ⇒ 点复制必失败。
  改走带 `execCommand` 降级的 `copyText`（与顶栏 API-Key 复制同一 helper）。
- **OfficeAce 授权页改在用户当前设备打开**：原设计在**服务端**屏幕打开，局域网用户看不见
  （表现为「点了没反应」）。捕获本就走云端轮询，与授权页在哪台设备打开无关。
- **评审实测修正**：`window.open(..., "noopener")` 的返回值**恒为 `null`**（MDN），
  拿它判「弹窗被拦截」会每次误报 ⇒ 改为「先开、后断链」（拿句柄后手动置 `w.opener = null`）。

## 🧾 记账与统计口径

- **降级请求记账归实际执行模型**（见上，R54 配套）；
- **自定义渠道全面退出积分体系**（R66 收尾）：`RefreshAll` 跳过、单账号刷新/明细明确报
  「不适用」、前端动态判定隐藏无意义按钮——修「刷新积分」恒报「成功 32 / 失败 4」的假失败噪音；
- **Token 与积分分开口径**：ZCode/MonkeyCode 的额度以 **token** 计量，按积分展示会严重误导
  （上亿 token 像巨额积分）。`provider.ResourceItem.Unit` 新增单位标注，`stats.CreditsUnit`
  让 token 渠道**不并入任何积分口径**，面板另设「Token 计数」面板展示真实用量。
- **缓存利用率三态**：字段存在但为 0 ⇒ 显示 0%；字段不存在/空对象 ⇒ 显示「—」，
  绝不把「不知道」显示成 0%（R24 口径的延续）。

## 🎨 面板与交互

- **模型降级链与思考强度配置区升级**（#149）：combobox 模糊搜索下拉、规则卡片、
  备胎 chip 拖拽改序、未保存提示、主力模型互斥；
- **请求体摘要日志开关 `body_log`**（#140）：诊断「上下文为何膨胀」，按会话切片写
  `data/ledger/body-trace-*.jsonl`（单文件超 8MB 滚动，保留 7 天）；**默认关闭**；
- **顶栏 API-Key 脱敏显示**（#140）：中间省略，完整值存 `data-key` 供一键复制（防旁人瞟屏）；
- **自定义渠道保存陷阱**（#141）：填完输入行没点「＋新增渠道」就点保存，会把空列表存进后端
  （toast 显示已保存但渠道实际未创建）⇒ 保存前自动收录未提交的输入行；
- **24 小时制统一**（v2.8.2）：冷却时刻弃用 `toLocaleString`，并列「剩 X 时 X 分」消除跨零点误读；
- **积分明细浮窗 ReferenceError**：`renderCreditDetail` 内部误用形参 `uid`（作用域外），
  浮窗 `display:block` 但 `innerHTML` 是空串 ⇒ 用户看到「点了什么都没发生」；
  同时补空明细/接口报错的**可见提示**（此前静默 return）。

## 🐛 其它修复

- **officeace 网关 base 字段语义**（issue #152）：`model_api_url_base` 被两类端点复用且前缀要求相反
  （模型/对话要 `{host}/v2/...`，额度/签到要 `{host}/v1/subscription`）。上游在不同账号/网关版本下
  可能带也可能不带 `/v2`。现统一存**裸 host**（`bareGateway` 剥 `/v2`），各端点按需拼前缀，
  **旧凭据自动归一、无需重新登录**。
- **macOS 自启动**（#136）：预建 `data/` 日志目录（否则 launchd 打开重定向文件失败），
  模板改为无头 + `KeepAlive` + 日志重定向 + `WorkingDirectory`。
- **traework SOLO 排队拥塞观测**（#138）：`queue_begin` / `request_wait_in_queue` 心跳透传，
  30s 限频日志。
- **oczen 免费模型元数据补齐**（#137）：补 `deepseek-v4-flash-free` / `space-bunny-free`
  与 `SupportsImages` 声明。
- **devdump 落盘改 tee 流式**（#146 / R72）：原 `io.ReadAll` 会把 SSE 攒批，
  表现为「对话正文突然整段出现」；现逐帧转发 + 独立 64 KiB 缓冲延迟写盘。
- **CodeArts 重复登录不再新增条目**：上游无身份字段，改由用户指定「账号标识」区分
  同账号重登与新增第二账号。
- **全局死代码清理**：四口径扫描（`deadcode`）后移除 `internal/upstream/report.go` 等。

## ✅ 验证

- `go build ./... && go vet ./... && go test ./...` 全绿（**47 个有测试的包**）；
- `node scripts/ui-static-check.mjs` 全部通过；`node --check app.js` 语法通过；
- 本版新增回归测试覆盖：六渠道包（`codearts` 1389 行 / `gemini` 873 行 /
  `lobsterai` 1269 行 / `minimax` 1062 行 / `zcode` 950 行 / `kilo` 235 行）、
  14018 降级（7 例）、降级记账（2 例）、登录态自愈、Host 校验（5 例）、
  签到活动探测（5 例）、reporter 入账（2 例）、officeace 网关 URL（3 例）。
- **真实凭据端到端**（issue #147 取证，9 次请求，全部只读或幂等）：
  签到路径返回 `already_claimed` + 进度信息，**零写请求**。

## 🙏 致谢

| 贡献者 | 内容 |
|--------|------|
| [@lzb354411](https://github.com/lzb354411) | #151 新增 Kilo/MiniMax/LobsterAI/ZCode/Gemini/CodeArts 六渠道 + 面板安全加固 |
| [@ezjbc](https://github.com/ezjbc) | #148 降级记账归实际模型；#149 配置区交互升级；#150 积分耗尽降级重入 |
| [@bertchiangchiang](https://github.com/bertchiangchiang) | #139 登录态失效标识（#134）；#140 body_log + Key 脱敏；#141 自定义渠道保存陷阱；#143 局域网友好化；#145 ErrClient 不罚号 |
| [@wu546526](https://github.com/wu546526) | #136 macOS 自启动；#137 oczen 免费模型元数据；#138 traework 排队拥塞观测 |
| [@xxhhlk](https://github.com/xxhhlk) | #146 devdump 落盘改 tee 流式（修「正文突然整段出现」） |
| [@lzmuhioin](https://github.com/lzmuhioin) | issue #142 局域网复制链接失效；PR #143 评审给出 `noopener` 返回值实测 |
| [@yanghuan](https://github.com/yanghuan) | issue #152 officeace 网关 base 前缀（附完整实测矩阵）；issue #153 授权页文案 |
| [@jianzhangg](https://github.com/jianzhangg) | v2.8.2 硬冷却截到每日发奖窗口 + 面板 24h 制 |

# wild-work v2.9.1 — 模型饱和请求内换模型 + 登录态标记补齐 + 异地登录兜底

> 发布主题：把 v2.9.0 之后的**五批社区修复**收口。本版没有新渠道，只修行为；
> 其中「模型饱和换模型」与「签到遮蔽」是两个**长期静默失效**的缺陷。

## 🔁 模型饱和（14003 / 6004）也会请求内换模型（R94，PR #159）

v2.9.0 的请求内降级只认「积分耗尽（14018）」，而**模型饱和**被归成软限流 ——
上游明确按模型限额并建议「switch models」，本工具却只冷「账号×模型」60 秒。
生产实录（2026-10-17 20:46）：第一个请求吃 429，第二个请求降级成功，同分钟后续 8 个全绿
——差的正是这一秒。

- `fallbackWorthy()` 从只认 `ErrHardCredit` 扩到 `ErrHardCredit || ErrSoftRate`；
- 请求内重入**只跨渠道**（`skipSameChannel=true`）：换号都已失败说明这批号对该模型集体不行，
  同渠道兄弟模型走的是**同一批账号**，重打一遍必然二次撞墙，还可能把冷却粒度从
  「模型级」升级成「账号级」（整号对所有模型下线）；入口降级不设此限
  （那里「该模型在本渠道已全冷」是既有事实，配额按模型计）；
- 修掉「A 号 429、B 号成功却记成 429」的统计失真（轮转内换号成功时复位统计行状态码）。

配套新增 **`docs/模型降级链定义.md`**：三维归因（账号/模型/请求）→ 四类处置
（`request` / `account-transparent` / `account-rotate` / `model`）的唯一权威定义，
以及 14 类 `ErrKind` 的全量归属表 + 6 条已知限制。
`internal/server/fallback_dimension_test.go` 遍历 14 类 `ErrKind` 断言处置唯一性
——以后新增错误类型忘了归类，测试直接红（PR 作者自述：这份测试抓出了他自己写错的归属表）。

> 已知限制：traework/qwenwork/qodercn/qodercom 把任意 429 都归软限流，无法在分类层区分
> 「账号级限流」与「模型级饱和」⇒ 账号级 429 也会触发换模型，代价是可能多烧一份备胎额度。
> 这是刻意接受的权衡（比让客户端直接失败更友好）。

## 🩹 签到结果恒显示「成功」，失效账号永不标记（R96，issue #157 / PR #162）

`Pool.RecordCheckin` 里 `if e, ok := p.byUID[uid]; ok` 的 `ok` **遮蔽了同名参数 `ok bool`**，
而「账号必然存在于池中」⇒ 块内 `ok` 恒 true。三层后果：

1. 面板对**已失效账号**恒显示绿色「签到成功」（`last_checkin_ok` 恒真）；
2. 每次签到都**清掉 `session_dead`**，把其它路径刚打上的标记抹掉（徽标一闪即没）；
3. `else if sessionDeadLike(msg)` 成**死代码** ⇒ 失效账号永不标记：无「需重新登录」徽标、
   无重登入口，`Pick()` 也不跳过，401 继续透传给客户端。

既有单测没抓到是因为它只覆盖成功路径、且传的就是 `true`（遮蔽下真假结果一致）。
现改名 `found` 并补真·回归测试（修复前 3 条断言全红）。

### 合并期补的两处

- **失效原因要更新，时间锚不能动**：已标记时旧实现直接 return，让面板 tooltip 永远停在
  **首次**那句话（真实原因会演进：`refresh: xxx` → 上游 `12153:refresh token is invalid`）。
  但**只更新原因、绝不刷新 `sessionDeadAt`** —— 该字段是「重登后自动清除」的时间锚
  （比较 auth 文件 mtime），一旦每次失败都刷成 now，用户重登后任何一条陈旧路径再失败一次
  就把锚顶到文件之后 ⇒ 标记**永不清除**、账号被永久跳过（正是 #134 修掉的死锁）。
- **`TestCLIRootsIncludesWindowsNpxCache` 在非 Windows 上恒红**（issue #160 附带发现）：
  `cliRoots()` 对 `npm-cache` 路径有 `runtime.GOOS == "windows"` 门控，用例应 skip 而非失败。

## 🌐 CodeArts 异地登录兜底（R96，issue #160 / PR #161）

CodeArts 的授权回调由 portal 按 `port` 参数**写死成** `http://127.0.0.1:<port>/oauth/callback`，
host 无法传入 ⇒ 隐含「浏览器必须与网关同机」这一**未写明的强前提**。
从局域网/远程/docker 打开面板时登录**必然失败且静默**：浏览器跳到你自己那台机器的回环地址，
`ERR_CONNECTION_REFUSED`，面板停在「登录中」直到超时。

- 新增**人工回调通道**：把登录后地址栏里那条打不开的 URL 粘回面板即可，
  接受完整 URL / `?code=…` / 裸授权码，**含端口自检**（防止粘上「上一次登录」的地址，
  否则只有 STS 一个语焉不详的 `invalid_grant`）；
- 人工通道与自动回调**共用同一个结论通道**（兑换路径零分叉）：token 仍由网关侧用
  PKCE + DPoP 换取，用户不需要交出任何 token；
- 新增 `POST /api/login/callback`，`/api/login/start` 响应增 `manual_callback` 供前端显隐输入行；
- 顺带修掉 **5m/10m 等待上限不一致**：`pollLogin` 原用通用 5 分钟上限，而该包回调口存活
  10 分钟 ⇒ 用户输验证码稍慢时网关先放弃并关掉回调口，浏览器再跳回就是连接被拒
  （表现与「没修」一模一样）。现导出 `FlowTTL()` 让 CodeArts 分支以它为准。

同机场景（手机自带浏览器 / 本机桌面）行为**完全不变**，仍走原自动回调。

## 📅 Qoder 双区签到：按活动窗口判定 + 资格如实说明（R95，PR #158）

**核心定性（用户实测定性）**：积分领取活动**不是每个账号都有**，是否下发由上游按账号授予资格。
同账号在官方客户端里同样看不到入口 ⇒ **工具侧无解**，必须直说。

- **按活动自身 `startAt`/`endAt` 过滤**：旧实现只读 `claimStatus`，会踩两个坑 ——
  窗口外残留的 `CLAIMED` 被读成「今日已领」⇒ 窗口内不再重试 ⇒ **当天漏领**；
  未开始的 `CLAIMABLE` 被直接 POST ⇒ 把「还没到点」记成假失败。缺字段（0 值）时保持旧行为；
- **结果四档**：`签到成功 +N` / `今日已领过 +N` / `暂未领到（诊断）` / `签到失败`。
  旧 toast 把「上游还没发」甚至「领取失败 http 400」都说成「签到成功」——**换了说法的假成功**。
  失败判据刻意排在「含 +N」判据之前；
- **无资格必须直说**：① 完全没有 ⇒「该账号无积分领取活动资格……同一账号在官方客户端里也看不到
  该入口 ⇒ 不是本工具的问题，重试无意义」；② 有但窗口不合 ⇒「有资格但当前不可领」+ 已结束/未开始计数；
- 诊断文案带「本机时间 MM-DD HH:MM」（固定 UTC+8），便于发现本机与上游时钟偏差导致的窗口误判。

## 🤖 MonkeyCode 签到改为实测的三步无感验证码（PR #158）

原来是「只带 Cookie 直接 POST」，实测被拒（`{"code":10701,"message":"兑换验证码失败"}`）。
现按实测流程走 Cap.js（开源 PoW CAPTCHA）的 SHA-256 工作量证明：
`challenge → 本地求解 → redeem` 换一次性凭证再签到。**无需人工交互**
（`c=50 / d=3` 的期望工作量约 20 万次 SHA-256，本机实测 < 400 ms）。

实现细节：复刻 Cap.js 的 `fnv1a` 数值语义（JS 的 `^=`/`<<` 走 ToInt32、`>>> 0` 才 ToUint32，
整条链等价于 mod 2³²）；**下标从 1 开始**（服务端把 `i = i + 1` 写在回调里，
写成 0 会让整片 salt/target 错位，症状是 redeem 稳定回 `invalid solutions`）——已用黄金向量钉死。

## 🏢 OfficeAce 凭据链收口（PR #158）

- **导入账号无临时凭据**导致积分 401 / 签到 `no_token`：客户端导入只拿得到「不过期的网关 Basic」，
  而积分/签到要用的临时 AK/SK（约 2h）必须靠 `refresh_token` 换；
- **网关 base 归一为裸 host**：模型/对话补 `/v2`、额度保持 `/v1`（issue #152 同族）；
- **`auth.expiresAt` 与凭据自洽**：原现场指纹是 2076 哨兵值，与 `cred_expires`（约 2h）长期矛盾
  ⇒ 通用续期判定对 OfficeAce **永不触发**。现取 `minPositive(refresh_expire, 旧真值)`，
  无 `cred_expires` 时取 1 小时保守到期；
- **「缺 refresh_token」持久徽标 + ⟳ 重新登录接线**：原先只在导入那一刻弹一次提示，
  事后无从复查；且卡片上的 ⟳ 是个**死按钮**（后端未登记 OfficeAce，点了只会报
  `unknown login provider officeace`）。

## ✨ 其他

- **面板**（R93 等，8 个提交）：降级链/思考强度输入框点击下拉菜单缺失 Bug（style.css 注释
  意外闭合破坏 CSS）、设置内点「查询模型」导致设置弹窗消失、长篇说明文字改 `?` 角标、
  设置弹窗表单行对齐与签到时间流式化、自定义模型弹窗统一项目原生风格；
- **折线图**（R80）：0 值画成 `null` 断点（画成 0 会在底部连出贴轴长线），并过滤「区间总量为 0」的系列；
- **目录/费率接口**（R79）：HTTP ≥400 返回类型化 `*provider.Error`，修 401 自愈缺口
  （裸 `fmt.Errorf` 让 `errors.As` 恒 false ⇒ 模型面/费率面的 401 自愈永远不可能生效）；
- **到期时间口径统一**：当天不算过期 + 支持 RFC3339（`ledger`/`provider`）；
- **小浣熊**：流末兜底识别多行业务信封，避免「空流静默成功」；每日积分静态标注当日到期。

## ✅ 验证

- `go build ./... && go vet ./... && go test ./...` 全绿；
- `node scripts/ui-static-check.mjs` **310 项全过**（本版新增 7 条手动回调入口断言）；
- 本版新增回归测试：模型饱和降级 10 例 + 降级维度唯一性 1 例、
  `RecordCheckin` 失效路径 3 例、CodeArts 人工回调 6 例、Qoder 窗口判定、
  OfficeAce 凭据链 4 组、MonkeyCode PoW 黄金向量。

## 🙏 致谢

| 贡献者 | 内容 |
|--------|------|
| [@lzmuhioin](https://github.com/lzmuhioin) | issue #157 + PR #162 签到遮蔽修复（含真机二进制级 A/B）；issue #160 + PR #161 CodeArts 异地登录兜底（含真机端到端登录成功） |
| [@ezjbc](https://github.com/ezjbc) | PR #159 模型饱和请求内换模型 + 降级链四维处置 + 唯一权威定义文档 |
| [@lzb354411](https://github.com/lzb354411) | PR #158 Qoder 双区签到窗口与资格文案 + MonkeyCode 三步签到 + OfficeAce 凭据链 |

# wild-work v2.9.2

本版合并两个外部 PR（#163 / #166），修复一批「渠道明明能用却全坏」的实测故障与 LobsterAI 跨机登录问题。

## 🔧 渠道全坏类故障（PR #163，[@lzb354411](https://github.com/lzb354411)）

- **SSE 帧前缀兼容（fix #164，lobsterai 全部模型 502）**：上游实测发 `data:{...}`（冒号后无空格），
  而解析器只认 `data: `（带空格）⇒ 帧不被识别触发「空流」兜底，正常回答被追加一帧
  `empty upstream stream` 错误，非流式直接 502。现收成唯一入口 `sseDataPayload()`
  （WHATWG SSE 规范：冒号后空格可选），并加结构门禁测试禁止再写窄判据。
- **developer 角色归一（officeace 400 / lobsterai 500）**：两渠道请求体不走
  `upstream.PrepareBody` 且漏复制 role 归一。现导出 `upstream.NormalizeRoles` 统一调用
  （实测同账号同模型唯一变量 role：user→200，developer→500 空体）。
- **上游故障不再惩罚健康账号**：① 5xx 默认不计入账号错误（实测一次上游 500 风暴把
  三个健康账号打成 10 分钟冷却、整渠道 503），保留 `CountServerErrorAsAccountFault`
  显式退出；② `ErrModelBlocked` 只冻该 (账号,模型)，不再冻结整号（兑现定义注释）。
- **officeace 出站节流**：上游限 1 req/s（429 ModelArts.81101），按 `base_url` 共享
  串行化（实测两不同账号同秒各 429 ⇒ 限的是网关维度，不是账号），`ChatThrottleInterval` 可配。
- **登录编排收成单一来源表**：`StartLoginFor`/`CancelLogin`/`pollLogin` 里 6-7 张手工
  渠道表收进 `loginFlows` 一张声明式表（init 自检），顺带修掉三个实锤 Bug：
  小浣熊网页登录整条死（Loomy 的 Start 被串写覆盖）、取消 Loomy 时引导页不关、
  GLM 提示「登录完成」实则什么都没发生（假成功，现由 `needs_poll` 显式下发）。
- **MonkeyCode 诊断增强**：粘性路由补查 `SessionDead`（原先登录态失效的账号仍被粘住，
  每请求白打一次必 401 的探测）；503 文案单列「登录态失效 N 个」（原先被「余额耗尽」误导）。

## 🔐 LobsterAI 跨机登录（PR #166 + issue #165，[@lzmuhioin](https://github.com/lzmuhioin)）

- **人工回调通道**：面板不在网关本机时，浏览器登录后会停在一条打不开的 `127.0.0.1` 地址
  （上游 portal 只认 `http://127.0.0.1:<port>/auth/callback`，改 LAN IP 无效——已实测并回滚）。
  现可把那条 URL 粘回面板，网关解析 code 后走与自动回调完全相同的兑换路径；
  state 不放宽、含端口自检（拦「粘到上一次登录的地址」）。
- **可固定回调端口**：新增 `config.login.lobsterai_callback_port`（默认 0=随机）。固定端口后
  在浏览器所在机器建一条 `ssh -L 127.0.0.1:<port>:127.0.0.1:<port> <网关>` 转发即可全自动回调。
- 登录等待上限对齐 `FlowTTL`（10m，原 5m 会在用户还在登录页时先关掉回调口）；补回调取证日志。

## ✅ 验证

- `go build ./... && go vet ./... && go test ./...` 全绿（47 包）；
- `node scripts/ui-static-check.mjs` 全部通过；
- 本版新增回归测试：SSE 无空格帧 + 单一来源门禁、developer 归一（officeace/lobsterai）、
  5xx 不罚号 / 404 只冻该模型、officeace 节流、登录编排结构锁（AST）、GLM 假成功、
  LobsterAI 人工回调 7 例 + 固定端口 3 例（含 redirect_uri 恒回环护栏）。

## 🙏 致谢

| 贡献者 | 内容 |
|--------|------|
| [@lzb354411](https://github.com/lzb354411) | PR #163 渠道全坏类故障 7 项（SSE 帧前缀 / developer 角色 / 上游故障不罚号 / officeace 节流 / 登录编排收表） |
| [@lzmuhioin](https://github.com/lzmuhioin) | issue #165 + PR #166 LobsterAI 跨机登录兜底（含 portal 源码取证与真机端到端验证） |

---

# wild-work v2.9.3

三组改动：积分流水归因修正 + 统计页可见性重构（R100–R103）+ 「添加账号」全面修复（登录死亡/粘贴兜底/Gemini）。

## 一、积分流水归因修正：整包到期不再被记成「今日消耗」（R101）


修复「积分流水把整包到期记成消耗」的归因错误。

### 🧮 QoderCN/QoderCOM 整包到期被误记成「今日消耗」（R101）

用户实录：面板显示 QoderCN 今日消耗 **99 分**，但当天该渠道只调用了 **1 次**
（480 token，费率 0.1x，核算远不到 99 分）。逐层取证后确认是**归因错误，不是消耗**。

**真实的数字**：某账号一个 100 分赠送包整包到期消失，而包里此前已被花掉 1 分。
同一时刻上游 `total` 2500→2400、`used` 1→0、`remaining` 2499→2400。
其中 **`used` 归零是决定性证据**：真消耗只会让 used 变大。

**根因**：账本差分只比较 `remain`，下降时唯一判据是「到期日是否已过」。
而 QoderCN 的 quota 接口**不提供包级到期时间**（只有账号级 `expiresAt` = 9999 年），
明细接口只认控制台 cookie ⇒ 到期的条目只能落进 spend 分支。

**修法**：用恒等式 `remain = total - used`（即 `Δremain = Δtotal - Δused`）拆项归因，
新增三道门槛，缺一不可：

1. **该条目没有到期日** —— 有到期日的渠道继续走既有判定，本轮对它们零影响；
2. **该渠道被证实会给 total / used 分别赋值** —— 排除 `Total=Remain`、`Used` 恒 0 的
   六个渠道（qwenwork / raccoon / minimax / monkeycode / loomy / glm），
   否则它们的每次真实消耗都会被误记成过期。判定按**渠道**而非单个账号：
   只签到不花钱的账号 `used` 恒为 0，按账号判会漏掉它的整包到期
   （QoderCN 三号里正有一个这样的号）；只要该渠道任一账号花过一次，
   全渠道永久生效；
3. **`total` 确实下降且上次快照留有 total** —— 老快照自动退回旧口径，
   升级首轮不改写历史归因。

**影响面**：只改「下滑事件归到 spend 还是 expire」，金额与汇总口径零变化。
修复后这类到期会出现在面板「今日作废」列（正确的语义位置）。

**已知限制**：若「用掉一部分」与「另一包到期」落在同一个刷新窗内，
两个方向的差值会互相抵消，本次仍整体记为 expire（既有净额口径的固有误差）。

### ✅ 验证

- `go build ./... && go vet ./... && go test ./...` 全绿；
- 新增 `internal/ledger/credit_poolshrink_test.go` 7 例回归（实录数字复刻、真实消耗仍归 spend、
  有到期日渠道两方向、不区分 total/used 渠道、老快照向后兼容、渠道级标记跨账号共享、
  `used` 恒 0 渠道不被污染）；
- 6 处变异验证全部确认变红（去掉判据调用 / 各自去掉三道门槛之一 / 把渠道级判定退回账号级）。

---

---

## 二、统计页可见性：今日作废列（R102）与「不适用」收起（R103）

### 🧾 平台表新增「今日作废」列（R102）

用户反馈：「今日作废在哪看？今日到期怎么全是 —，这个是今日作废吗？」

**两个概念必须分开**：

| 列 | 方向 | 含义 |
|---|---|---|
| 今日作废 | 往回看 | 今天**已经**到期消失的额度（包已从余额移除） |
| 今日到期 | 往前看 | **今晚**余额里还有多少会作废 |

「今日到期全是 —」不是缺数据，恰恰是因为今天该到期的包上午/中午已经作废完了，
前瞻统计自然数不到它们。而真正表示「今天没了多少」的「今日作废」，
在 `38b205a`（R100 补）删掉顶部汇总横条时被一并删掉了，只剩合计行
「今日消耗」的悬浮说明里带一句 —— 等于看不见。

**修法**：平台表在「今日消耗」右侧新增 `st-plat-expd` 列，
逐渠道取 `platforms[].credit_expired`、合计行取顶层 `credit_expired`，
配色用 `--danger`（红）与「今日消耗」的 `--warn`（琥珀）区分 ——
语义相反：一个是真花掉，一个是没花就没了。

**测试侧的一个真问题**：`ui-static-check` 的 `FAKE_STATS` 里
`credit_expired` 与 `expire_today` 都取 100，导致「作废列被误接成到期列」
这个变异**测试全绿**（假绿）。改成 77 后立刻变红。

### ✅ 验证

- `node scripts/ui-static-check.mjs` 全部通过（新增 3 条断言：表头+逐渠道取值 /
  合计行取 `credit_expired` 且不含 77 / 配色 danger）；
- 变异验证 3 处全部确认变红（取错源 `credit_expired→expire_today` / 删表头 / 配色退回 `--warn`）；
- `go build ./... && go vet ./... && go test ./...` 全绿；`node --check` 语法通过。

---

---

## 三、「添加账号」全面修复：登录死亡 / 粘贴兜底五渠道 / Gemini（R104，issue #98 #167 #168）

### 🙈 「不适用」账号默认收起（R103）

无积分概念的渠道（OpenCodeZen / Kilo / Cline / 自定义渠道）在账号页上，
每张卡片永远只有一句「不适用」，汇总条上还各占一枚同样空洞的 chip ——
既不反映余额也不参与合计，却把真正有余额的渠道挤到下面几屏。

**但也不能彻底藏掉**：「有时候又得看一下」——这些卡片是确认
「匿名通道还在跑」「自定义渠道已加载」的诊断入口。

**做法**：

| 位置 | 收起态 | 展开态 |
|---|---|---|
| 积分汇总条 | 不渲染这些渠道的 chip，原位留一枚「不适用 N号 · 展开」开关 | 渠道 chip 全部回来，开关变「收起」并高亮 |
| 账号卡片 | 带 `hidden`（首帧就隐藏，不会先闪一下） | 正常显示，其余卡片自然重排 |

- 开关就放在被隐藏 chip 的**原位**，不额外占工具栏一格，也不用进设置里翻；
- 判据只用后端下发的 `credits_na`，前端不另维护渠道名单（自定义渠道运行期可增删，手写名单必漏）；
- 选择记在 `localStorage`，刷新不弹回默认；
- 收起时若正筛选着某个「不适用」渠道，会自动清筛选 —— 否则网格空白、连「全部」按钮都一起消失；
- 全部卡片都被收起时给出可执行提示，不会留一片空白让人以为账号丢了。

### 🔑 登录全坏修复 + 回环回调渠道统一粘贴兜底（R99 / issue #98 / #167 / #168）

**「添加账号」全面修复**（本轮最重的一组，三个独立问题一并收掉）：

1. **登录发起 2 秒必静默死亡**（issue #168、#167 附带项）：v2.9.2 把 14 个渠道的登录轮询收进
   `loginFlows` 表时，`pollLogin` 只判 `perr == nil` 就调用 `done`，而 pending 态返回 `(nil, true, nil)`
   ——首个轮询 tick 必调 nil 函数 panic，被 recover 吞掉后 `login_busy` 复位，面板假报「登录完成」。
   修复：三态分派补 `case unfinished: continue`（PR #169，外部 PR #171 同根因同修法已主动撤回，
   其生产 A/B 数据佐证了本修复）。**影响所有轮询类渠道**（workbuddy / qodercn / qwenwork / lobsterai /
   zcode / minimax / codearts / gemini / loomy / raccoon …）。
2. **TraeWork 添加账号失败**（issue #98）：回调写死 `127.0.0.1:<随机端口>` + 监听仅 5 分钟寿命，
   从局域网/远程面板登录时回调打在用户自己机器上。修复：登录弹窗新增「粘贴回调地址」兜底
   （PR #170）——浏览器报打不开没关系，地址栏里就是完整回调地址，原样粘回面板即可，
   走与自动回调完全相同的兑换路径。
3. **粘贴兜底统一扩到五渠道**（R104）：凡「回调写死回环地址」的渠道都必须有异地取码入口。
   `manualCallbackKind` 白名单单一来源扩到 **traework / codearts / lobsterai / qwenwork / gemini**
   五渠道（后两者本轮补齐 `SubmitCallbackURL`）。同时记录一条评估教训：曾完整实现过 CDP
   浏览器化捕获后回滚——它只解决「人在网关机前」，对 dashboard 远程 + 网关机无人值守的
   主流部署无解；**跨机方案动手前必须先确认「人在哪台机器前」**。
4. **Gemini 登录报 403 restricted_client**（issue #167 第一堵墙）：授权请求携带的 `cclog` /
   `experimentsandconfigs` 是 Cloud Code 内部 scope，旧 CLI 公开 client 未登记，请求即 403。
   已剔除（端点鉴权只认 access_token，运行时行为不变）。**已知边界**：Google 已按 client_id +
   账号类型停用旧 OAuth client 对个人版 Code Assist 的授权（错误文案 "This client is no longer
   supported..."），这属上游政策变更、代码侧无解；登录错误文案已附可行动引导直说这一事实。
   个人号走 Antigravity 通道的支持在 2.10 线规划（`#167` 取证充分：agy 全链路可通）。

### ✅ 验证

- `node scripts/ui-static-check.mjs` 全部通过（新增场景 1.7 共 13 条断言）；
- 变异验证 4 处全部确认变红：默认值改展开 / 去掉 `data-na` 标记 /
  收起时只重渲染汇总条 / 收起时不清筛选；
- 测试 stub 补上 `classList.toggle`（原先缺失会让整份检查直接崩溃，而非断言失败）。

## 四、统计到期判定修正：按「精确时刻 + 自然日」（R105）

之前「今日到期 / 明日到期 / 7 日内到期」三列把到期时刻**截成日期**再比字符串，
导致上游每日类额度的真实形态（次日 00:00 失效）被算进「明日到期」——
实测 415 分显示「明天到期」，实际只剩 5.7 小时。同时「7 日内」只统计
**每账号最早到期日那一天**，把 workbuddy/traework 每账号 20+ 个每日包全漏掉
（真实敞口 4938 分被低估成 1788 分）。

**新口径**（用户定义）：

| 列 | 判据 |
|---|---|
| 今日到期 | 失效时刻落在**今天**（含次日 00:00:00 —— 零点归前一天） |
| 明日到期 | 落在明天的 |
| 7 日内到期 | 未来 7 个自然日内（今天算第 1 天）的合计 |

- **零点宽限 5 分钟**：上游每日额度的失效时刻实测在 `00:00:00`～`00:00:07`
  之间抖动，宽限 5 分钟把这类包归入「今日」；`00:05` 之后才算是真正的次日包。
- **逐条目累加**：不再按「每账号最早到期日」聚合，同账号多个包分别落桶。
- **最近临期列表**改按**剩余时长**升序，并显示 `5.7 小时后` 这类精确文案
  （此前只显示「今日/明日到期」，看不出同一天里谁先没）。
- **临期阈值**（设置项）同步改为自然日语义：`N 天` = 今天起算的 N 个自然日，
  不再用「now + N×24h」的滚动窗口（那个窗口会随设置时的钟点漂移，
  早上 8 点设的 24h 与晚上 8 点设的覆盖不同日期）。

### 上游时刻保留（7 个渠道）

qwenwork / traework / workbuddy / workbuddyai / lobsterai / officeace / zcode
七个渠道原先都把到期时刻截成 `YYYY-MM-DD`，现在统一保留 **RFC3339 精确时刻**。
ledger 的伪键仍用**日期粒度**（`provider.ExpireDate`），避免升级瞬间每包
产生一对假的 expire+earn 流水。

顺带修掉一个真实偏差：lobsterai 的无时区时间串（`"2026-10-31 12:00:00"`）
原先按 UTC 解析，结果偏 8 小时；现在按 UTC+8 墙钟解析。

loomy 上游没有到期字段，`ExpireAt` 保持**留空**（不伪造），因此不进临期分桶。

### 最近临期：完整标准时间 + 预警口径修正

- **到期时刻显示完整「YYYY-MM-DD HH:MM:SS」**，不再被截断。原先 100px 列宽
  只能显示到 `2026-10-20T00:00`，秒与时区后缀被 ellipsis 吃掉；秒级信息
  恰恰是判断「今晚几点没」的关键。列宽按**实测内容宽**定为 182px（该串在
  11.5px 系统字体下宽 160.4px，加内边距 180.4px），并关掉该列的省略号。
  纯日期粒度（少数渠道）补成「该日 23:59:59」——它的语义是「全天可用」。
- **预计作废**：`forecast < 0`（观测不足、无法外推）按「全部额度作废」处理。
  此前 `forecast >= 0 && forecast < 额度` 才算风险，把「今天完全没消耗、
  马上要作废」这种最该预警的情形排除了。
- **配色改按紧迫度分档**（关键修正）：**今天到期标红、明天到期标黄、更远不上色**。
  `urgency` 复用 `provider.ExpireBucketOf`，与平台表三个到期列、临期阈值同一口径。
  此前拿「会不会作废」（risk = 7 自然日内到期 且 按今日速度花不完）上色，
  导致 7 天内的行整片飘红——实测连 135.7 小时后（5.7 天）到期的也红，
  一片警示等于没有警示。「预计作废」文字仍只跟 risk 走（数据结论），
  颜色只跟紧迫度走（视觉分档），两者解耦。

## 五、小浣熊每日积分到期清零不再被记成「今日消耗」（R107）

用户实录：面板显示小浣熊**今日消耗 580 分**，用户质疑「我感觉我没用这么多」。

### 🔍 取证：580 分一分钱对话都没花

上游 `points/v1/bills` 三账号逐笔流水：

| 账号 | 上游事件 | 金额 | grant_at |
|---|---|---|---|
| RaccoonAddison | 每日积分到期清零 | -200 | 2026-10-13 |
| RaccoonAiden | 每日积分到期清零 | -191 | 2026-10-13 |
| RaccoonLily | 每日积分到期清零 | -189 | 2026-10-13 |
| 合计 | | **-580** | |

而当天 raccoon 渠道的**真实对话请求数为 0**（`usage-*.jsonl` 无任何记录，
最近一次调用是 10-18 21:45）。580 全部是「每日 300 分 × 7 天有效」的
最早一笔（10-13 发放）在 10-19 23:59:59 到期清零 —— 三个账号恰好都没花完。

### 🐛 根因：两条到期判据同时哑火

小浣熊渠道给「每日额度」条目的 `ExpireAt` 是**空的**：

```go
{Name: "每日额度", Total: d.DailyPoints, Remain: d.DailyPoints, Usable: true}
```

1. `ledger.expired()` 靠 `ExpireAt` 判过期 ⇒ 空串恒 false，这条判据哑火；
2. R101 的 `poolShrankExpiry` 第 2 道门槛要求「该渠道会给 total/used 分别赋值」，
   而小浣熊 `Total=Remain`、`Used` 恒 0 ⇒ 门槛不通过，这条判据也哑火。

两条判据都没命中 ⇒ 账本把「余额下降」无条件记成 `spend`。

**同一处缺失的第二个症状**：面板小浣熊的「今日到期 / 明日到期 / 7 日内到期」
三列恒为 `—`，而实际有 2100 分（7×300）全在 7 天内到期，其中 300 分当晚就清零。

### 🔧 修法：按上游 bills 逐笔拆分每日额度

`UserResourceDetail` 在 `points/v1/balance` 之外**补一次 `points/v1/bills`**，
把聚合的「每日额度」拆成逐笔未到期发放，各带自己的 `expire_at`（RFC3339）。

三条不变量缺一不可：

1. **余额口径不变** —— 按到期升序（= 上游先进先出消耗顺序）逐笔扣减，余量挂最后一笔。
   `Remain` 之和恒等于 `daily_points`，否则 pool 快照与面板余额对不上。
   实测依据：三账号 10-13 那笔各花掉 100/109/111，其后的发放笔笔满额。
2. **账本差分键不变** —— 所有拆分条目共用 `Name`（`dailyItemName` 常量锁死）且
   **不设 `Key`**，`ledger.DiffCredits` 的按 key 聚合把它们合回一条 ⇒ 升级**零假流水**；
   同时聚合后的 `Expire` 取到**最早**那笔 ⇒ `expired()` 终于有判据。
3. **降级不阻塞** —— bills 失败只退回旧口径（无到期信息）并打日志，
   绝不让一个展示维度搞挂积分刷新。

**不得**给整池静态补「今天到期」（v2.8.x 的旧做法）：7 笔发放有 7 个不同到期日，
全报今日等于虚高 7 倍，属于编造数据。

### 📊 修复后面板的变化

| 列 | 修复前 | 修复后 |
|---|---|---|
| 今日消耗 | 580（虚高） | 0（真实对话 0 次） |
| 今日作废 | — | 580（到期清零，正确归因） |
| 今日到期 | — | 300（当晚 23:59:59 清零的那笔） |
| 7 日内到期 | — | 2100（7 笔全在窗口内） |

### ✅ 验证（R107）

- `go build ./... && go vet ./...` 通过；`go test ./...` 仅剩 2 个**改动前就存在**的
  `internal/stats` 失败（`TestLoadLegacyStatsJSON` / `TestLoadBOMTolerance`，
  已用 `git stash` 对照确认与本次改动无关）；
- 新增回归 14 例（`internal/raccoon` 10 例 + `internal/ledger` 4 例），
  含**反向护栏** `TestRaccoonNoExpiryIsSpend`：若渠道侧哪天回退成不带 `ExpireAt`，
  它会变红（正向测试自己构造了到期日，抓不到这种回退）；
- 3 处变异（去掉到期填充 / FIFO 改均分 / 给拆分条目加 Key）全部确认变红。

## ✅ 验证

- `go test ./...` 全绿；`node scripts/ui-static-check.mjs` 全部通过；
- 新增 `TestExpireBucketOf`（19 例边界：次日 00:00:00 / 00:00:03 / 00:04:59 /
  00:05:00 / 第 7 天 / 第 8 天）、`TestExpireWithinDays`、
  `TestExpiringWithinDaysSum`、`TestExpireBucketsByInstant`、`TestExpiryRowsHoursLeft`；
- `TestExpiryRiskWhenNoBurn`（闲置号也预警）、`TestExpiryRowsFullInstant`（秒级精度）、
  `TestExpiryUrgency`（今天红/明天黄/5.7 天后不上色，且与 risk 解耦）；
- 变异验证 7 处全部确认变红：零点宽限改 0 / 宽限放大到 24h /
  7 日内并入明日 / 阈值退回时长口径 / 只取首个条目 / 7 日内漏加今日明日 /
  临期列表按日期串排序。
- 本轮追加：`TestExpiryRiskWhenNoBurn`（闲置号也预警 / 有消耗号预警 / 超 7 日不预警）、
  `TestExpiryRowsFullInstant`（秒级精度原样保留）；前端 3 条断言（完整时间 /
  不出现 T / 预计作废不为负），4 处变异全部确认变红（Risk 退回旧判据 /
  去掉 7 日窗口 / 时间退回原样输出 / 预计作废退回减法）。
- 本轮追加：`TestExpiryUrgency`（今天/明天/5.7 天后三档 + 颜色与 risk 解耦）；
  前端 3 条断言（今天红 / 明天黄 / 远期即使 risk=true 也不上色），
  3 处变异全部确认变红（配色退回按 risk / 明天档用红色 / 远期也上色）。

---

## 🎨 glm 渠道：IDE 指纹迁移 + 一来一回对话语义 + Images 生图端点（R106）

### 指纹迁移：WEB → IDE(Electron)

glm（智谱清言）渠道整体迁移到 IDE 客户端指纹——WEB 通道受阿里云 WAF「头组合指纹」
对抗成功率低，IDE 指纹实测 100% 通过且不再需要 refer__991 与退避重试。
**凭据与授权链路完全不变**（CDP 抓取 + 粘贴兜底），变的只是调用侧 HTTP 指纹；
40012 归 `ErrSoftRate`。cookie jar 共享，`X-Device-Id` 取 JWT device_id。

### 对话语义简化为一来一回

- `system` 段落忽略；`assistant` / 多 `user` 段落本地 400
  （`glm_unsupported_conversation`，透传不罚号）；不支持 tool_calls。
- 保活改为 say hello + 对话后立即删会话（bulk_delete）。

### 新增 `POST /v1/images/generations` 与 `/v1/images/edits`

OpenAI Images API 兼容生图端点，**外部 OpenAI 生态工具零改造接入**
（whalechan 适配器实测：设 `OPENAI_BASE_URL` 即走通 character/comic 双技能全链路）：

- `size` 严格映射五档（1024x1024 / 864x1152 / 1152x864 / 720x1280 / 1280x720），
  非法值 400（上游对非法比例静默降级 1:1，本层拦截）；默认 `b64_json`，`url` 可选；
- edits 多参考图：imgutil 单行拼版（referenceN 标注）+ 图床托管；
  单张 http(s) URL 直传；**输出比例跟随输入图**（edits 语义，`aspect_ratio` 无效 [实证]）；
- 三处生态兼容（whalechan 实测补齐）：multipart 文件字段 `image[]` 与 `image` 同收；
  `output_format=png` 走 CDN 参数真转换（否则返回 JPEG 字节）；单图托管前统一转码 JPEG；
- 不做请求内换号轮转（同步长操作轮转代价高，模型级冷却已保证下次自动换号）；
  生图与对话产物均不自动删除。

### 已知限制

- 多图拼版出图效果仅双人设定集定性通过，任意 N 图未全量验证；
- 图床依赖第三方（sang.pub，含隐私提示），配置化逃生门未做；
- edits 输出比例强制跟随输入图，请求 `size` 只对 generations 生效。

---

# wild-work v2.9.3 · 本机增补 — 上游「排队」不再干等 180 秒 + 换号策略按错误语义分层

> 一句话：**上游说「在排队」时，我们不再把这句话当空气**——立刻换号，全号排队才告诉你等多久。

## 🐛 `qodercn/deepseek-flash` 卡死 3 分钟（零 token）

生产实录（2026-10-20）：同一模型连续 4 次请求全部卡死，日志一模一样：

```
elapsed=180.3s  ttfb=483ms  err=upstream stream truncated: unexpected EOF
elapsed=180.7s  ttfb=401ms  err=upstream stream truncated: unexpected EOF
elapsed=180.8s  ttfb=743ms  err=upstream stream truncated: unexpected EOF
```

客户端界面停在「正在等待模型…」，**3 分钟零 token，最后报错**。

### 🔍 根因：上游把「排队」写成一帧业务错误，而它长得像 chunk

抓上游原始响应才看清：**HTTP 200**，首帧不是 delta，而是一段三层套娃：

```json
{"code":403,"message":"{\"code\":\"10605\",\"message\":\"{\\\"isQueued\\\":true,
 \\\"modelKey\\\":\\\"dfmodel\\\",\\\"queueCount\\\":8407,\\\"queueType\\\":\\\"p3\\\",
 \\\"retryAfterSeconds\\\":30,\\\"waitTime\\\":509}\"}"}
```

外层 headers 还带着 `Retry-After: 30`。这帧**没有 `choices`**，旧解析器不认识它 ⇒
当成普通 chunk 原样转发 ⇒ 客户端收到一个空 delta 后干等，直到网关 180 秒后掐断连接。

对照实验：同渠道 `glm-5.3-flash` 0.87 秒正常出字 ⇒ **账号没问题，是模型在排队**。

### 🔧 修法：零字节识别 → 冷却「号×模型」→ 换下一个号

- 解析层在 `onChunk` 之前识别 `10605` / `isQueued`（且无 `choices`）⇒ 上抛
  `*provider.Queued`（带 `queueCount` / `retryAfter` / `waitTime`），**保证一字节都不写**；
- 新增错误类别 `ErrQueued`：账号本身健康，拥塞在**网关的模型维度**，
  换号可能命中不同队列 ⇒ 只冷却「这个号的这个模型」30 秒（取上游 `retryAfter`），
  **不升级整号冷却**；
- 全部账号都在排队时，不再回 503 `no_healthy_account`，而是：

```http
HTTP/1.1 429 Too Many Requests
Retry-After: 30
{"error":{"code":"model_queued","message":"… queue=8407 wait=509s",
          "retry_after_seconds":30,"queue_count":8407,"wait_seconds":509}}
```

一句话：**能换就换，换完还在排队就诚实告诉你「等 30 秒」，而不是让你等 3 分钟再报错。**

## 🔁 换号策略重排：按「换号有没有收益」分层

`MaxRotate`（魔法数字 3）**整体删除**。轮转上限改为**渠道账号数**（每个号试一次，
`tried` 去重），继续还是失败只由错误类别决定：

| 错误 | 处置 | 依据 |
|---|---|---|
| 排队 10605 / 429 / 402 / 401 / 404 / 账号故障 / 其他 4xx | **试满所有号** | 换号有价值 |
| 5xx（如 workbuddyai `11134`） | **不换号，原样透传** | 实测同一波 4 个号全 500，号内客户端已各重试 3 次 ⇒ 一次请求白打 9 次 |
| 传输层超时 / refresh 的本机 DNS 故障 | **不换号，直接 502** | 同渠道所有号打同一个 host（实测 sgproxy `timeout awaiting response headers` 114 次、`lookup …: no such host` 38 次） |

`ErrClient`（其他 4xx）**保留换号**：实测 workbuddyai `11158 model [primary-model] is not
allowed for user type [personal_free_user]` 是账号等级差异，换到 pro 号即放行。

## 🧊 整号冷却升级阈值 2 → 3

`CooldownModel` 原先「同号两个模型冷却就把整号冻住」。排队让「同号多模型冷却」变成
高频事件（`deepseek-v4.1-flash` 与 `flash-sg` 先后 429 就能冻掉整个号）⇒ 阈值提到 **3**，
两个模型排队不再触发整号下线。

## ✅ 回归

- `internal/qodercn/queue_frame_test.go`：排队帧**零字节**写出 + 元数据解析 + 只带外层
  `Retry-After` 的形态 + 非排队错误帧不透传 + 正常 delta 仍透传 + `Classify` 不把普通 403 误判；
- `internal/server/handler_queue_test.go`：首号排队 → 换号成功且只冷「号×模型」约 30s
  （断言不整号冷）；三号全排队 → 429 + `Retry-After` + `model_queued` 且每号只试一次；
  传输层错误 → 只打 1 次就 502；
- `fallback_dimension_test.go`：新增第五维度 `upstream-transparent`，`ErrServer` 移出
  `account-rotate`，`ErrQueued` 登记（`expectedKindCount` 14→15）；
- 升级阈值相关单测同步（`pool_test.go`、`model_fallback_test.go`、`handler_model_cooldown_test.go`）。

> 顺带把散落在注释、文档里的 `MaxRotate` 表述全部改为「轮转上限 = 渠道账号数」，
> `docs/模型降级链定义.md` 的维度表补上第五类处置 `upstream-transparent`。

# wild-work v2.9.3 · 本机增补 — 自定义渠道的「等响应头」不再卡在 90 秒

> 一句话：**大 prompt 慢在上游排队，不是慢在你家网络**——等响应头这一段给足 180s，
> 同时把 `upstream.timeout_seconds` 真正接到自定义渠道上。

## 🐛 压缩上下文必然超时（sgproxy + gpt-6.1-sol）

生产实录（2026-10-20）：自定义渠道 `sgproxy` 上的 `gpt-6.1-sol` 做上下文压缩时恒失败，
日志一模一样，**每次距请求开始精确 90.0~90.6 秒**：

```
upstream transport error platform=sgproxy uid=custom-sgproxy
  err=Post "http://38.135.82.8:8317/v1/chat/completions":
      net/http: timeout awaiting response headers
```

同日 46 次、历史 114 次，全是这一句。

### 🔍 根因：三处硬编码 + 一条从未接上的线

| 位置 | 旧值 | 问题 |
|---|---|---|
| `custom/client.go` `ResponseHeaderTimeout` | **90s 硬编码** | 大 prompt 首字节由上游排队决定 |
| `custom/client.go` `idle.Monitor` | 90s 硬编码 | 这条**本来就该是 90s**（见下） |
| `custom/client.go` `HTTP.Timeout` | 120s 硬编码 | 不读配置 |
| `buildCustomRuntimes` | `custom.New(cc)` | 内建渠道逐个注入 `upstream.timeout_seconds`，**自定义渠道从 R66 起就没接** |

压缩请求等于把整段会话重发一遍。事故时该会话 prompt 已到 **922,572 token**，
本机实测同链路首字节 20~45s（空载小请求也要 8~11s），**90s 在正常波动里就会被越线**。

### 🔧 修法：只放宽「等响应头」这一段

```go
// 响应头上限 = max(180s, upstream.timeout_seconds)，180s 是硬下限
client := custom.NewWithTimeout(cc, cfg.Upstream.TimeoutSeconds)
```

| 阶段 | 值 | 为什么 |
|---|---|---|
| 等响应头 | **180s 起**，跟随 `timeout_seconds` 放宽 | 上游排队/推理启动慢，**等下去有意义** |
| 流中空闲 | **90s 不变** | 拿到响应头后彻底卡死，多等只是让用户多等 |
| 流式总超时 | **仍然不设**（R35） | 长回答不能被整体超时掐断 |
| 非流式总超时 | `upstream.timeout_seconds` | 与内建渠道口径统一 |

## ✅ 回归

- `internal/custom/timeout_test.go`：默认 180s / 注入 120s 仍取 180s / **注入 30s 不得把上限
  压到 30s** / 注入 600s 跟随放宽 / `StreamHTTP.Timeout` 恒 0 / `IdleTimeout` 恒 90s
  不随放宽 / 下限不得低于 90s 的反向护栏 / 慢响应头 300ms 端到端仍成功；
- `cmd/wild-work/custom_channels_test.go`：`TestBuildCustomRuntimesWiresUpstreamTimeout`
  锁死「300s 真的传到 `HTTP.Timeout` 与 `HeaderTimeout`」「传 0 回落默认值」。

> 阈值仍是常量而非配置项（按 R58 的口径不新增用户概念）；要再调就改 `defaultHeaderTimeout`。

> 一句话：**大 prompt 慢在上游排队，不是慢在你家网络**——等响应头这一段给足 180s，
> 同时把 `upstream.timeout_seconds` 真正接到自定义渠道上。

## 🐛 压缩上下文必然超时（sgproxy + gpt-6.1-sol）

生产实录（2026-10-20）：自定义渠道 `sgproxy` 上的 `gpt-6.1-sol` 做上下文压缩时恒失败，
日志一模一样，**每次距请求开始精确 90.0~90.6 秒**：

```
upstream transport error platform=sgproxy uid=custom-sgproxy
  err=Post "http://38.135.82.8:8317/v1/chat/completions":
      net/http: timeout awaiting response headers
```

同日 46 次、历史 114 次，全是这一句。

### 🔍 根因：三处硬编码 + 一条从未接上的线

| 位置 | 旧值 | 问题 |
|---|---|---|
| `custom/client.go` `ResponseHeaderTimeout` | **90s 硬编码** | 大 prompt 首字节由上游排队决定 |
| `custom/client.go` `idle.Monitor` | 90s 硬编码 | 这条**本来就该是 90s**（见下） |
| `custom/client.go` `HTTP.Timeout` | 120s 硬编码 | 不读配置 |
| `buildCustomRuntimes` | `custom.New(cc)` | 内建渠道逐个注入 `upstream.timeout_seconds`，**自定义渠道从 R66 起就没接** |

压缩请求等于把整段会话重发一遍。事故时该会话 prompt 已到 **922,572 token**，
本机实测同链路首字节 20~45s（空载小请求也要 8~11s），**90s 在正常波动里就会被越线**。

### 🔧 修法：只放宽「等响应头」这一段

```go
// 响应头上限 = max(180s, upstream.timeout_seconds)，180s 是硬下限
client := custom.NewWithTimeout(cc, cfg.Upstream.TimeoutSeconds)
```

| 阶段 | 值 | 为什么 |
|---|---|---|
| 等响应头 | **180s 起**，跟随 `timeout_seconds` 放宽 | 上游排队/推理启动慢，**等下去有意义** |
| 流中空闲 | **90s 不变** | 拿到响应头后彻底卡死，多等只是让用户多等 |
| 流式总超时 | **仍然不设**（R35） | 长回答不能被整体超时掐断 |
| 非流式总超时 | `upstream.timeout_seconds` | 与内建渠道口径统一 |

## ✅ 回归

- `internal/custom/timeout_test.go`：默认 180s / 注入 120s 仍取 180s / **注入 30s 不得把上限
  压到 30s** / 注入 600s 跟随放宽 / `StreamHTTP.Timeout` 恒 0 / `IdleTimeout` 恒 90s
  不随放宽 / 下限不得低于 90s 的反向护栏 / 慢响应头 300ms 端到端仍成功；
- `cmd/wild-work/custom_channels_test.go`：`TestBuildCustomRuntimesWiresUpstreamTimeout`
  锁死「300s 真的传到 `HTTP.Timeout` 与 `HeaderTimeout`」「传 0 回落默认值」。

> 阈值仍是常量而非配置项（按 R58 的口径不新增用户概念）；要再调就改 `defaultHeaderTimeout`。

## 🔁 同族补丁：`qoder` / `qodercom` 的 envelope 错误帧（R111）

上面只修了 QoderCN。用户实测指出「**QoderCOM 好像没通过，只有 CN 的**」——确实如此：
`qoder`/`qodercom` 的解析器**完全没有** envelope 错误识别，上游同样 200 开流、塞一帧
没有 `choices` 的业务错误、然后挂住 180 秒。本渠道实测首帧：

```json
data:{"headers":{"Content-Type":["application/json"]},
      "body":"{\"code\":\"112\",\"message\":\"{\\\"pricingUrl\\\":\\\"https://qoder.com/pricing?client=qoder\\\"}\"}",
      "statusCodeValue":403,"statusCode":"FORBIDDEN"}
```

另一形态是 `{"code":"110","message":"Billing daily count exceeded"}`。

### 🧪 这两个码是「账号额度耗尽」，不是排队

用户判断正确（「应该是这个账号的吧」）。三条证据：

| 证据 | 内容 |
|---|---|
| **A/B 单发**（同号同 body，只换模型） | `deepseek-flash` 与 `glm-5.3-flash` **都回 112** ⇒ 不是模型级 |
| `GET /api/v2/quota/usage` | 五个号全部 `isQuotaExceeded: true`、`total=0, remaining=0` |
| 帧内 payload | `112` 带 `pricingUrl`（付费页）；`110` 是「当日计费用量超限」 |

⇒ 归 **`ErrHardCredit`**：整号硬冷却 + 换下一个号。若按普通 4xx 处理（只换号不冷却），
下次请求会又撞同一堵墙。

### 🔧 修法：三渠道各写一份，不共享代码

按 R58「本仓渠道包历来不共享 SSE 实现」，`qoder` / `qodercom` / `qodercn` **各自**
在 `parseNestedSSE` 里加 `envelopeNotice`，在 `onChunk` **之前**判定：

| 帧内容 | 归类 | 处置 |
|---|---|---|
| `10605` / `isQueued` | `ErrQueued` | 只冷「号×模型」30s + 换号 |
| `110` / `112` / `pricingUrl` / `isQuotaExceeded` | `ErrHardCredit` | 整号硬冷却 + 换号 |
| 其余 `statusCodeValue ≥ 400` | 各渠道 `Classify` | 按类别 |

> 码 `110` 的文案 `Billing daily count exceeded` **不含** hardMarkers 的 `quota exceeded`，
> 必须显式列码——这正是它此前落成普通 4xx 的原因。
>
> ⚠️ 三个 `Classify` 里的新增码必须放在 **429 判定之后**，否则破坏「429 优先」不变量
> （`TestClassifyOrder` 会当场变红）。

### 🧩 配套：流首帧的错误也能换号了

`provider.Error` 的字段名就叫 `Kind`，无法再定义 `Kind()` 方法 ⇒ 新增
`provider.Classified` 包装器（带 `Unwrap`），让流式路径能问出错误类别。

handler 新增「**首帧即错误、一字节未写**」的通用换号路径：此前 `ErrHardCredit` 在流首帧
只「罚号 + return」，5 个号全耗尽时客户端拿不到「该充值」这个可行动结论。现在会按类别惩罚
后换下一个号，全号耗尽才透传 402 原文。

**回归**：`internal/qodercom/envelope_notice_test.go`、`internal/qoder/envelope_notice_test.go`
（各 4 类，独立实现独立测）、`internal/qodercn/queue_frame_test.go` 增额度耗尽例、
`internal/server/handler_queue_test.go` 增「首号耗尽 → 换号成功」「全号耗尽 → 试满 + 402」。


## 六、工具结果里的图片改走 vision 通道，不再 stringify 成 base64 文本（R113，issue #174）

Codex 的 `view_image` 把截图以 `input_image` 块放进 `function_call_output`。
旧版 `internal/gateway` 的 `stringifyOutput` 取不到文本块就回退 `json.Marshal`，
整张 PNG 的 base64 变成一条超长**文本**消息——实测 1.6MB base64 ≈ 146 万 token，
把 1M 上下文的 `deepseek-v4.1-flash` 直接打成
`prompt is too long: 1596603 tokens > 1048576 maximum`，会话报废；
同一张图按 vision 只花约 1K token。

- 新增 `toolContentValue`：`input_image` / `image_url` / Anthropic `image{source}`
  一律转成 Chat 的 `image_url` 内容块（`role:"tool"` 的 content 用数组，`detail` 透传）；
  纯文本仍返回 string（零行为变化）；只有图片时补 `[image]` 文本占位。
- `/v1/responses` 与 `/v1/messages` 两条路径统一走它，WorkBuddy 国内版/国际版一并修复。
- 实测（同一张 1996×1248 截图）：旧版 `prompt is too long`，新版
  `input_tokens=1013`，模型准确描述截图内容（CN `workbuddy/deepseek-v4-pro` 亦 1013→3271 正常）。
- 回归：`internal/gateway/tool_image_test.go` 7 例。

## 七、入站请求体上限 32MiB → 128MiB，并在转发前把内联图片降采样（R114，issue #176）

R113 之后图片已按 vision 通道转发，但 **base64 的字节数**还在：Codex 是无状态客户端，
每轮把整段历史原样重放，截图会线性累积。实测一个会话 426 个 item 里，
**12 张 2048px 截图占 33.01MiB**（其余文本仅 0.43MiB），请求体 33.44MiB 撞 32MiB 硬限，
回 `413 Payload Too Large: request body exceeds limit of 33554432 bytes`，会话报废。
注意这个 413 发生在网关**读入站 body** 阶段，与协议转换无关。

- `server.MaxRequestBody` 由常量改为可变（默认 **128MiB**），可用 `config.json` 的
  `server.max_request_body_mb` 调整（钳 8~1024）；超限文案里的 MiB 数由生效上限推导。
- 新增 `internal/gateway/imageslim.go`：转发前把 `data:` 图片降采样到长边 ≤1568，
  不透明图重编码 **JPEG q85**、带 alpha 走 PNG；按 sha256 缓存（历史重放免重复解码）。
  覆盖用户附图、`function_call_output`、Anthropic `image` 三个入口。
- 只动 data URL；http(s) 直链、非 base64 data URL、解码失败、像素超 5000 万、
  体积没变小 —— 一律原样返回。
- 实测同一会话 **33.48MiB → 4.03MiB（8.3x）**，12 张图 33.01→2.86MiB；
  真实上游单发 3 张截图 `200 / input_tokens=655`，逐张描述准确（底部小字仍可读）。
- 回归：`internal/gateway/image_slim_test.go` 6 例。

## 八、出站脱敏补一条 DSH 身份句，绕过上游 11-128 渠道校验（R115）

上游对 `system` 消息做**开头逐字前缀**匹配：只要 system 以
`You are an AI agent powered by DeepSeek Harness` 开头（句号可有可无），即回
`HTTP 400 {"code":11-128,"msg":"Illegal API invocation from an unapproved channel"}`。
DeepSeek Harness 的 system prompt 正是以这句开头，于是经本代理转发的 DSH Agent
请求会稳定撞上 11-128。

- `internal/sanitize`（`PrepareBody` 真实入口）与 `internal/upstream`（内层平行实现）
  两份脱敏表各补一条：特征串 + 最小改写「在 `DeepSeek Harness` 前插入冠词 `the`」。
- 选插冠词的理由：语义扰动最小、改动可见可 review、不依赖不可见字符
  （全角空格会被 NFKC 折叠，抗归一化差）；`built on` 会换实词。
- 同步更新 `internal/upstream/sanitize_test.go` 的逐字节快照护栏
  （`sanitizeFeatures` 7→8 项、`sanitizeStringRewrites` 5→6 对），并新增 3 个回归用例
  （改写生效 / 经 `PrepareBody` 落到 system content / 措辞相近的变体不得被误改）。

---

# wild-work v2.9.4

本版合并三个外部 PR（#175 / #177 / #178），修掉 Codex 长会话「图片打爆上下文」与
「请求体 413」这两条让人彻底干不下去的故障，外加一条绕过上游渠道校验的脱敏补丁。
对应决议 **R113 / R114 / R115**（原 PR 自带编号 R108/R109 与远端已占决议号撞车，合入时顺延）。

## 🖼 工具结果里的图片改走 vision 通道（R113，PR #175，fix #174，[@prince121212](https://github.com/prince121212)）

Codex 的 `view_image` 把截图以 `input_image` 块放进 `function_call_output`。旧版
`internal/gateway` 的 `stringifyOutput` 取不到文本块就回退 `json.Marshal`，
整张 PNG 的 base64 变成一条超长**文本**消息：

- 实测 1.6MB base64（1996×1248 PNG）≈ **146 万 token**，把 1M 上下文的
  `deepseek-v4.1-flash` 打成 `prompt is too long: 1596603 tokens > 1048576 maximum`；
- 同一张图按 vision 只花约 **1K token**（差 1500 倍）；
- 更糟的是 Codex 本地 token 计数**不含** base64（129,934 → 130,648 只涨 714），
  950K 的压缩阈值永远触发不了 ⇒ 每轮原样重放，会话彻底报废，`/compact` 也救不了。

改为 `toolContentValue`：`input_image` / `image_url` / Anthropic `image{source}`
一律转成 Chat 的 `image_url` 内容块（`role:"tool"` 的 content 用数组，`detail` 透传）；
**纯文本仍返回 string**（零行为变化，兼容只认 string 的上游）；只有图片时补 `[image]` 文本占位。
`/v1/responses`、`role:"tool"` message、Anthropic `tool_result` 三处统一走它，
WorkBuddy 国内版/国际版一并修复。

> 实测：旧版 `prompt is too long` → 新版 `input_tokens=1013`，模型准确描述截图内容
> （`workbuddy/deepseek-v4-pro` 亦 1013→3271 正常）。
> **未覆盖**：gemini/codearts/monkeycode/zcode/minimax 等原生渠道各自转换协议，
> 其中 `textBlocksOnly` / `toolResultBlocks` 会把工具结果的图片静默丢弃（不爆炸，但看不到图）。

## 📦 请求体上限 128MiB + 转发前图片降采样（R114，PR #177，fix #176，[@prince121212](https://github.com/prince121212)）

R113 解决了 **token 维**，但 **字节维**还在：Codex 是无状态客户端（不支持
`previous_response_id`），每轮把整段历史原样重放，截图会线性累积。实测一个会话
426 个 item 里 **12 张 2048px 截图占 33.01MiB**（其余文本仅 0.43MiB），
请求体 33.44MiB 撞 32MiB 硬限 `413 Payload Too Large`——这个 413 发生在**读入站 body**
阶段（`ReadBodyLimited`），R113 无论怎么修都挡不住。

两道闸：

1. **上限可配**：`server.MaxRequestBody` 由常量改为变量，默认 **128MiB**；
   `config.json` 新增 `server.max_request_body_mb`（钳 8~1024）；413 文案按**生效上限**
   推导（不再写死 32MiB）；新增 `server.IsBodyTooLarge(err)` 供 gateway 跨包判定
   （原先靠 `strings.Contains(err,"exceeds limit")` 字符串匹配，脆弱）；
   `gateway.maxInnerBody` 由常量改函数（常量会在包初始化时把上限快照死）。
2. **转发前降采样**：新增 `internal/gateway/imageslim.go`，三个图片入口
   （用户附图 / `function_call_output` / Anthropic `image` 块）统一把内联
   `data:image/...;base64` 缩到长边 **≤1568**：不透明图 → **JPEG q85**，
   带 alpha → **PNG**（转 JPEG 会把透明区涂黑）；按 payload sha256 缓存 256 条
   （历史重放时同一张图每轮都会进来，命中即免解码）。

保守边界：只动 `data:` URL，`http(s)` 直链不下载不改写；解码失败 / 重编码后变大 /
体积 ≤512KB 且长边已合规 ⇒ 原样返回；像素 >5000 万放弃（防解压炸弹）。

> 实测：同一 33.48MiB 请求体，旧版逐字 `413 ... 33554432 bytes`，新版
> `400 invalid_model`（假模型名，证明已过读入闸）；60/120MiB 通过、140MiB 回 413
> 且文案变为 `134217728 bytes`；把该会话 426 项整体走 `responsesToChat`
> **33.48MiB → 4.03MiB（8.3x）**，12 张图 33.01→2.86MiB。
> 真实上游单发 3 张原始截图 `200 / input_tokens=655`，回复逐张准确描述画面
> （连底部「WASD移动」小字都读对）。

## 🛡 出站脱敏补一条 DSH 身份句（R115，PR #178，[@wzwjustdoit](https://github.com/wzwjustdoit)）

上游对 `system` 消息做**开头逐字前缀**匹配：只要 system 以
`You are an AI agent powered by DeepSeek Harness` 开头（句号可有可无），即回
`HTTP 400 {"code":11-128,"msg":"Illegal API invocation from an unapproved channel"}`。
DeepSeek Harness 的 system prompt 正是以这句开头，于是经本代理转发的 DSH Agent
请求稳定撞上 11-128。

单发 A/B 实测（同渠道同模型）确认判据是**逐字前缀**而非关键词/语义审核：
该句放 user role → 200；system 放第二句 → 200；前面加一行 → 200；
截成 `powered by DeepSeek Harness.` 或 `powered by DeepSeek.` → 200；
**只有「system 开头 + 完整第一句」→ 400**。

- `internal/sanitize`（`PrepareBody` 真实入口）与 `internal/upstream`（内层平行实现）
  两份脱敏表各补一条：特征串 + 最小改写「在 `DeepSeek Harness` 前插入冠词 `the`」。
- 选插冠词的理由：语义扰动最小、改动可见可 review、不依赖不可见字符
  （全角空格会被 NFKC 折叠，抗归一化差）；`built on` 会换实词。

## ✅ 验证

- `go build ./... && go vet ./... && go test ./...` 全绿；
- 本版新增回归：`internal/gateway/tool_image_test.go` 7 例、
  `internal/gateway/image_slim_test.go` 6 例、
  `internal/upstream/sanitize_test.go` 新增 3 例（改写生效 / 经 `PrepareBody` 落到
  system content / 措辞相近变体不得被误改）并同步逐字节快照护栏
  （`sanitizeFeatures` 7→8 项、`sanitizeStringRewrites` 5→6 对）；
- `internal/server/handler_bodylimit_test.go` 改为基于变量断言（不写死 32MiB）。

## 🙏 致谢

| 贡献者 | 内容 |
|--------|------|
| [@prince121212](https://github.com/prince121212) | PR #175 工具结果图片走 vision（R113）+ PR #177 请求体上限与图片降采样（R114），含真机 A/B 实测 |
| [@wzwjustdoit](https://github.com/wzwjustdoit) | PR #178 DSH 身份句脱敏（R115），含完整直发实测矩阵 |

# wild-work v2.9.5

本版重心是**把自定义渠道做成能用的东西**（拉模型 + 认端点 + 管 key），同时收掉 WorkBuddy
会话指纹、小浣熊长思考首字节、Loomy 短信登录三条「用着用着就废」的故障。
对应决议 **R116 / R117 / R118 / R119 / R120 / R121**（R115 有一条续写）。

## 🔌 自定义渠道：填个地址就能用（R119 + R121）

把本工具当「多 endpoint API Key 管理 + 统一用量统计」用时，自定义渠道有三条硬伤：
能力靠猜、地址靠手抄、key 看不见。

**① 上游 `/models` 尽力解析能力，拿不到就明说（R119）**

- 新增 `internal/custom/probe.go`：`parseModelsPayload` 宽容解析各家形状（OpenAI 官方只回
  `id`；new-api/one-api 风格平铺 `context_window`；OpenRouter 风格把能力塞在
  `supported_parameters` 数组、`architecture.input_modalities`、`top_provider.*`；以及
  `{"result":{"models":[…]}}` 再套一层的网关），别名表按优先级命中第一个非空即用。
- 新增 `internal/custom/caps.go` + `ModelConfig.cap_source`（`api` / `user` / 空=未探测，
  `omitempty` ⇒ 老配置零迁移归 `unknown`）。**`Validate` 会把野值归一为 `unknown`**：脏数据
  不得谎称「上游声明」。
- 勾选导入**不再编造默认值**：旧版 `confirmModelImport` 给每个导入的模型写死
  `1000000 / 64000 / 识图+思考+工具全开`，等于替上游说话（违反 R49 同口径）。现在只写上
  游真给到的字段，一个都没拿到的只留模型名并在列表标「未探测」；已存在的行给「更新能力」
  按钮，把旧版编造的值洗成上游真值。
- 修掉「自定义渠道的上下文列恒不显示」：`provider.ModelInfo` 新增 `ContextFromUser`，
  `has_context = ContextFromAPI || HandMeasured || ContextFromUser`，费率页与模型列表的
  来源措辞按 `cap_source` 三分（上游接口返回 / 本工具实测 / 面板手填）。

**② 接入点规范化 + 端点变体嗅探（R121）**

- 新增 `internal/custom/endpoint.go` 的 `NormalizeBaseURL`，挂在 `ChannelConfig.Validate()`
  上（保存面板配置、以及直接手改 `config.json` 再启动都会被治好）：去掉首尾空白与成对引号、
  缺协议时补（`localhost/127./192.168./10./172.16.` 等内网默认 `http`，其余 `https`）、
  剥掉误粘在尾部的 `/chat/completions`·`/completions`、丢弃 query/fragment/账号密码段与
  结尾斜杠。**只剥这两个已知对话尾巴**——`/step_plan/v1` 这类中间前缀段绝不猜删，猜错就是把
  可用地址弄坏。
- `Discover` 定位真实端点，**全程只发 GET**：POST 到对话端点会产生真实调用与费用，嗅探阶段
  无权花用户的钱。判读分三层——⑴ `{根}/models` 返回带 `id` 的条目 = 确认；⑵ 目录全线拿不到时
   退一步，`{根}/chat/completions` 回**非 404 且不是 HTML 页面** = 认为路由存在（**属推断**，
   结论里必须写明「上游未开放模型目录，模型与能力需手填」）；⑶ 401/403 **不记为存在**：
   网关在路由前就鉴权失败时，401 既可能来自错地址也可能来自对地址，说「已确认」就是把填错的
   key 说成配好了。候选根只有「原样 / 去掉末尾 /v1 / 补上 /v1」三种，封顶 3+3 个请求。
- 渠道编辑器加「🔍 识别端点」按钮与状态行；保存时异步复核一次，确认后的根**回写**（下次不必
  重新发现）；失败时把逐条尝试结果（URL + HTTP 状态）原样列出。
- 面板不再硬要求 `http(s)://` 前缀（漏协议交给后端规范化），但含空白的输入仍当场拒——那是
  误粘整段 curl 的典型形态。

**③ api-key：显示脱敏、点击才取原文（R119 + R121）**

- `maskKey` 改为**前 12 + `****` + 后 4**（rune 计数，中文 key 不切坏字）。留长前缀是因为
  第三方 key 的辨识度全在头部：百度千帆 `bce-v3/ALTAK…`、OpenAI `sk-proj-…` 只留 5 个字符
  根本看不出是哪家；可见总量不超过原文一半，短 key（≤12）整串遮掉。四星固定，不泄漏长度。
- **明文只在点「复制」那一刻单条下发**（`POST /api/config/custom_channel_key`），日志只记
  渠道名。理由：`/api/state` 与 `/api/fees` 是 30s 轮询，把明文塞进批量载荷等于让第三方 key
  长期驻留浏览器内存与网络日志。
- 脱敏串同时充当「面板未改动这把 key」的记号（提交时按渠道名从现网配置找回真值）。改格式的
  代价写进了不变量 2：Go/JS 两侧的判据必须同步认旧形（`…` / `••`）与新形，否则升级瞬间浏览器
  里已渲染的旧脱敏串会被当成真值写进配置，**把可用 key 洗成废值**；前端也不得对后端已脱敏的值
  再切一遍（旧版列表就这么把 `sk-re****1234` 切坏）。
- 费率页每组顶部新增「接入点 / api-key」行，模型 ID 与接入点、key 都能一键复制。

## 🤖 WorkBuddy：会话头族分层 + 身份链对齐官方桌面（R116 / R117）

- **会话头族按官方三层语义分层**（R116）：`X-Conversation-ID`（会话级，掺账号 uid 的 sha256
  派生 UUIDv4 形态）/ `X-Conversation-Request-ID`（轮级，一次 user send 一个）/
  `X-Conversation-Message-ID` + `X-Request-ID`（调用级，每请求新生成）/ `X-Root-Request-ID`。
  旧实现四个头绑成同一个值且每请求现生成 —— 等于把一次多轮对话拆成上千个一次性会话，
  在上游「按 Request-ID 计 send」的口径下直接放大限流命中面。会话/轮锚点取自首末条 user
  消息文本哈希：**工具回调追加的是 assistant/tool 消息，末条 user 不变 ⇒ 一轮多步复用同一
  轮 id**。国内版 `workbuddy` 此前**一个会话头都不发**，本轮补齐。
- `11128 conversation id missing` 从「内容拦截」改为账号级软冷却（灰度期会出现「显示健康、
  每次选中都失败」）；同码另一形态 `Illegal API invocation from an unapproved channel`
  仍归内容拦截（请求级指纹问题，改提示词即可，不罚号）。
- **身份链整体对齐官方桌面**（R117）：UA 从 `CLI/2.63.2 CodeBuddy/2.63.2` 改为
  `WorkBuddy/5.8.3 WorkBuddy/5.8.3 CLI/2.161.0`，`X-IDE-Version` 5.5.4→5.8.3，`X-Product`
  改 `SaaS`，新增 `X-Private-Data: true` 与 `X-Agent-Intent: craft`，**删掉本仓自造的
  `X-Machine-ID` / `X-Session-ID`**（官方 chat 请求不发；少发两个头比伪造两个头更接近官方）。
  取证为纯离线静态解包 `app.asar`，零上游请求。
- 两区（国内 `internal/upstream` / 国际 `internal/workbuddyai`）**各持一份实现、互不 import**，
  遵守 R58「渠道包之间不耦合」。
- 实测：单账号 × 单模型 24 次请求（非流式/流式/并发 6/并发 8/9k 长上下文/tool call）两区
  全 200，0 rotate、0×429、0×11128。

## ⏱ 小浣熊：等响应头上限 60s→180s（R118）

上游是**缓冲式网关**：即使请求带 `stream:true`，也要等深度思考跑到一定阶段才回首字节。
实测 TTFB 三次为 64.9s / 102.9s / 95.0s，而 `newTransport()` 把 `ResponseHeaderTimeout`
写死 60s ⇒ 累计 235 次 `timeout awaiting response headers`，每次精确落在 60.0s；按 R109
传输层错误不换号，客户端只能看到 502。现取 `max(180s, upstream.timeout_seconds)`
（**只放大不压低**），流中空闲看门狗维持 90s 不放宽——拿到响应头后彻底卡死，多等只是让用户
多等。

## 📊 华为云果办：云端按日消耗（积分 / Token）

新增 `internal/officeace/usage.go` 的 `SubscriptionUsageDaily` / `SubscriptionUsageToday`，
按北京自然日聚合上游的积分与 Token 消耗。补齐三处评审遗留：`created_at` 兼容数字形态
（13 位毫秒 / 10 位秒，长度不像时间戳的不猜、0 值不归属）；同一自然日多条**必须合并并按 Day
升序**（差分记账靠相邻两条做差，依赖上游回传顺序不安全）；HTTP ≥400 改为类型化
`*provider.Error`（裸 `fmt.Errorf` 会让 `errors.As` 取不到分类，401 自愈永不生效 —— R79），
401 归 `ErrAccountFault` 不误 Disable 账号。

> 已知限制：这两个接口目前全仓零调用方，面板「今日消耗」仍未接入云端口径（与 R17 双流水
> 口径需产品决策）。

## 🧬 脱敏补一条 DSH Web GUI 品牌短语（R115 续）

`#178` 合并后身份句已脱敏，但 DSH 完整 system prompt 仍稳定 400 `11128`。用真实会话日志
二分定位：触发点在结尾的 `DeepSeek Harness Web GUI` 说明段，两句单独发送均 200、拼接即 400。
两份表（`internal/sanitize` 生产路径 / `internal/upstream` 平行实现）各补一条改写。
新增 `sanitize_parity_test.go`：**同一段指纹分别过生产单道与内部双道，结果必须逐字相同** ——
把「两份表必须同步」从人肉 diff 变成机器守卫，只改一份时当场变红。

## 📱 Loomy 短信登录：一次下发失败不得钉成终态（R120，fix #173）

现场：用户「提交提示先点获取验证码、再点显示失败请重试」。根因是 `sendCode` 把短信下发失败
调 `s.fail()` 置**终态** ⇒ 面板 Poll 拿到终态错误后 `Shutdown()` 关掉 loopback 监听；而页面
`msgid` 从未赋值（只在 JS 变量里，刷新即丢），用户再点则 fetch 连不上 → 统一显示「失败请重试」。
更隐蔽的是 `login` 末尾的守卫把 PhaseFailed 也算「不可再写」⇒ **一次瞬时失败后的真实成功被
静默丢弃**（页面说成功、面板恒报旧错）。

修法：下发失败降级为非终态 `noteSendFail` + `Status.SendErr` 可见；守卫改「只拒绝已取消」；
`msgid` 服务端留一份并经 `/api/loomy/status` 回传 + 提交兜底补齐（只监听 127.0.0.1，断言不回
凭据/手机号明文）；提交前 `isCurrent()` 守卫把拒绝放在上游调用之前；删 `session.fail()`。

## ✅ 验证

- `go build ./... && go vet ./... && go test ./...` 全绿；`node scripts/ui-static-check.mjs`
  全部通过。
- 本版新增回归：`internal/custom/probe_test.go`（11 例，含「caps 的 JSON 字段名必须能直接解进
  `ModelConfig`」）、`internal/custom/endpoint_test.go`（`NormalizeBaseURL` 24 例 + 候选根
  顺序/去重/畸形 URL）、`internal/custom/discover_test.go`（8 例，含「绝不发 POST」「HTML
  兜底页不得当成端点存在」「401 全线必须报错」）、`internal/app/custom_channel_test.go`
  （长前缀脱敏、旧标记识别、`/api/state` 与费率载荷里绝不得出现明文 key、端点定位走真实
  handler）、`internal/custom/custom_test.go`（脏 `cap_source` 归一、简写形态无能力信息、
  `Validate` 挂规范化）、`internal/login_loomy/issue173_test.go`（5 例）、
  `internal/sanitize/sanitize_test.go` + `internal/upstream/sanitize_parity_test.go`、
  `internal/raccoon/timeout_test.go`、两区 `convheaders_test.go` / `identity_headers_test.go` /
  `conversation_headers_test.go`。
- **变异验证累计 20+ 处逐条确认变红**（R119 8 处、R121 9 处、R120 4 处、R105/R112/R113 等）。

## ⚠️ 已知限制

- 能力别名表命中不了的上游（如官方 `/models` 只回 `id`）⇒ 全部标「未探测」，需用户手填 ——
  这正是设计意图：**不猜**。OpenRouter 的 `supported_reasoning_levels` 这类嵌套档位表当前
  取不到（不为此发第二个请求）。
- 「非 404 = 对话端点存在」是**推断**而非证明（405 也可能来自中间件），所以结论必须带 Note。
- 端点嗅探不猜任意前缀（`/api/passthrough/anthropic` 这类只能由用户填对）。
- `X-Conversation-*` 的派生只影响「像不像真人」，不影响通过率（上游对取值形态无校验，R71 实测）；
  客户端若每轮改写首条 user 消息（如自带时间戳前缀）则会话 id 会变化，退回旧形态。
- WorkBuddy 身份版本号是**快照**（本机桌面 5.8.3 / 内嵌 CLI 2.161.0），官方升级后需按
  `Info.plist` + `cli/package.json` 复核。

## 🙏 致谢

| 贡献者 | 内容 |
|--------|------|
| [@jianzhangg](https://github.com/jianzhangg) | R116 会话头族分层 + 国内版补齐、R117 身份链对齐官方桌面、R118 小浣熊等响应头 180s |
| [@A-Beansprout](https://github.com/A-Beansprout) | 华为云果办云端按日消耗查询与端点契约/时区测试（PR #180） |
| [@wzwjustdoit](https://github.com/wzwjustdoit) | R115 续写：DSH Web GUI 品牌短语脱敏（PR #185），含完整 prompt 二分定位 |

# wild-work v2.9.6

本版重心是**把自定义渠道面板改到手**（八项，R122）+ 模型目录对外补齐 OpenRouter 规范字段
（R124）+ 签到时间改就地选择（PR #187）。对应决议 **R122 / R123 / R124**。

> ⚠️ **自动更新没进本版**。PR #188 的更新引擎已单独劈到 **`feat/auto-update`** 分支
> （= master + PR #188，默认 `enabled=false` / `auto_check=false`，已修 Windows 必红的测试）。
> 它有十条已知问题（digest 与产物同源自证、无平台闸门、无回滚窗口、空闲看门狗只有注释等），
> 需要的人自行拉该分支构建；主线暂不含任何自替换二进制的代码。

## 🔌 自定义渠道面板：八项改进（R122）

上一版能拉模型、能认端点，但用起来处处别扭。这版逐条改掉：

**① 渠道标识可以改名了**（以前编辑态是灰的）
标识**就是** `provider.Kind`：状态文件名 `state-custom-<name>.json`、虚拟账号 UID、模型前缀
`name/model`、降级链、思考强度映射全以它为键。所以改名不是改一个字段，而是一次级联：

- 面板**显式提交** `renames:[{new, old}]` —— 只比对新旧两张表无法区分「改名」与
  「删掉一个 + 新增一个」，必须让人说清楚。
- 后端 `SetCustomChannels` 按**新名**查不到脱敏串时必须回退查**旧名**找回真实密钥，
  否则用户改了名、面板把脱敏串当新值提交，真 key 会被空串覆盖并落盘（最致命的一条）。
- 联动改写 `compat.model_map`、`compat.default_channel`、`model_fallback`（`From` 与 `To`
  两侧）、`reasoning_efforts` 的**键**，并把新表推给降级链/思考强度的内存副本。这四类配置
  只校形状、不校渠道是否存在 ⇒ 不联动就是「配置还在、永久静默失效」。
- 旧的 `state-custom-<旧名>.json` 改名留档为 `.old`，**不搬到新名**（旧文件里的 UID 是
  `custom-<旧名>`，搬过去等于塞进一堆对不上号的条目）。
- 改名前会弹确认，如实列出代价。

**② API Key 加了「眼睛」**（R121 只能点复制）
点眼睛 → 向 `POST /api/config/custom_channel_key` **按需取这一条**明文填进输入框，再点收回、
关窗即清。明文只活在「弹窗开着」那段时间：列表、`/api/state`、`/api/fees` 一律只给脱敏串
（这两个接口每 30s 轮询，批量下发明文等于让第三方 key 长期驻留在浏览器里）。新增渠道时密钥
就在你手上，点眼睛就地切换，不发请求。

**③ 识别详情独立成行**
以前「✓ 根 / 模型目录 N 个 / 对话端点存在」和输入框挤在一行，长串会把输入框挤没。现在挪到
下面独立一行。

**④ 导入与手填合并成一个 tab panel**
「＋ 模型」按钮打开同一个弹层：**上游列表** / **手动添加·编辑** 两页签。手填页签不会打上游。
（原来三个弹层互相跳，改一个模型要点四五次。）

**⑤ 「点导入不是每次都能列出模型列表」——这条是真缺陷，已修**
`TestConnection` 旧版把响应体截在 **1 MiB**，OpenRouter 一类目录有 3~4 MiB ⇒ JSON 被拦腰截断 ⇒
报「上游返回的不是合法 JSON」，看起来就像「这个上游列不出模型」。现在上限提到 **8 MiB**
（超限明确报错，不给半截清单），超时 15s→45s（走加速代理时首字节本就有几十秒）。
另外规范化会把结尾的 `/models` 也当 API 尾巴剥掉——有人粘的就是目录地址，
不剥会拼出 `{root}/models/models`，看着像「上游没有 /models」，实际是我们自己拼错。

**⑥ 导入列表改成行内 ＋/− 即时增删**
每个模型行尾一个 ＋（未添加）/ −（已添加），点一下就进/出该渠道的配置；删掉「全选」「全不选」
「导入选中」三个按钮和那步没有意义的中间确认。已添加的行仍可「更新能力」（把上一版被编造出来的
`1M/64k/全能力开` 洗成上游真值）。

**⑦「关闭」现在有保存语义**
以前自定义渠道弹层的「关闭」就是关窗，**没保存的东西静默丢掉**。现在：脏了先保存，保存失败
**不关窗**（错误留在原地），成功后立刻刷新一次模型列表与费率页 ⇒ 新加的 provider 当场出现在
模型列表里，不用重启、不用再点别的按钮。

**⑧ 费率页加「显示全部模型」开关**
自定义渠道的接入点那一行后面多了个 switch，默认关 = 现在行为（只显示已配置的模型）。
打开才**现拉**一次该 provider 的 `/models`，把上游有、本地没配置的模型列在旁边，标「未添加」，
有能力的顺带显示能力。这个开关**只展示、不写盘**，也不是常开（费率页 30s 轮询不能变成每 30s
打一次上游）。想添加请回到渠道面板点 ＋。

## 📋 `/v1/models` 补 OpenRouter 规范字段（PR #189 → R124）

出站模型目录现在按**已声明的能力**输出：

- `supported_parameters`：`SupportsTools` ⇒ `tools`、`tool_choice`；有思考档位 ⇒ `reasoning`、
  `reasoning_effort`；两者皆无 ⇒ 整个字段**缺席**（不是空数组）。
- `reasoning.mandatory` = `!can_disable_thinking`，且**只在上游明确给过这个信息时出现**；
  上游没说的，绝不脑补 `mandatory: true`。
- 与 issue #96 的既有字段（`supported_efforts` / `default_effort` / `can_disable_thinking`）
  并列保留，两类客户端都能读。

**合入时剔掉了 `include_reasoning`**：这个参数本仓全仓零处理点（入站只吃 `reasoning_effort`
和 Responses 的 `reasoning` 对象）。在 `/v1/models` 上宣告一个我们不接的参数，等于让客户端
照着发、然后被静默忽略——与 R49「只透传声明，绝不编造」是同一条红线，所以删掉并加了护栏断言：
`supported_parameters` 里出现 `include_reasoning`/`temperature`/`top_p` 即测试失败。

## 🕐 签到时间改就地时间选择器（PR #187）

设置里点「＋ 时间」以前直接塞当前时刻，等于让你先猜再改。现在弹出就地时间选择器，
可手动选到分钟。

## 🧪 验证

- `go build ./... && go vet ./... && go test ./...` 全绿；`node scripts/ui-static-check.mjs`
  全部通过（本版**改写 17 条**旧断言 + 新增 20 余条 R122/R124 断言，其中两条是**有意反转**：
  「渠道标识编辑态不可改」→「可改且必须提交 renames」、「导入行用 checkbox/label」→
  「不得再有 checkbox，行尾 ＋/− 按钮」）。
- 本版新增回归：`internal/app/custom_rename_test.go`（`TestCustomChannelRenameCascade` 五件事：
  按旧名找回真实密钥、四类引用联动、旧 state 留 `.old`、两个 syncer 都被推、新名可解析而旧名失效；
  `TestCustomChannelRenameInvalidDropped` 三类非法改名必须静默丢弃）、
  `internal/custom/discover_test.go`（4 MiB/4000 条大目录全须解出；粘 `/v1/models` 不得拼出
  `/models/models`）、`internal/custom/endpoint_test.go`（补 6 例 `/models` 尾巴）、
  `internal/server/handler_models_test.go`（`TestModelEntryOpenRouterParameters` 四子例）。
- **变异验证 16 处逐条确认变红**（不按旧名找回密钥 / 引用表方向写反 / 不推 syncer / 不迁移旧
  state / `default_channel` 不联动 / 无效改名不丢弃 / 上限退回 1 MiB / 不剥 `/models` 尾巴 /
  不规范化 BaseURL / 「全部模型」顺手写盘 / 「关闭」丢掉保存语义 / 保存后不刷费率页 / 标识回到
  禁改 / 关窗不清明文 / 前端恢复二次脱敏 / 眼睛按钮没接线）。
- 发版前 `go test -count=1 ./...` 连跑两轮全绿（48 个包），并把上面两个墙钟测试改成事件驱动。
- 单测当场抓出两处我自己写错的东西：`renameCustomRefs` 的映射方向（**新→旧**用于密钥找回，
  引用表里出现的是**旧名**，首版直接用反方向的表 ⇒ 四类配置一条都没联动）、以及上一版
  把「密钥被上游拒绝」写成「端点已确认」。

## ⚠️ 已知限制

- **历史流水仍记旧渠道名**。用量/积分账本里的渠道名是记账当时的名字，改名不会把历史洗成新名
  （那等于伪造账本），面板上会看到改名前后分成两段。
- 改名后**旧前缀模型立即不可用**：`glm-old/xxx` 会直接 `400 unknown channel`，不做别名兼容；
  客户端里硬编码旧前缀的地方需要自己改。
- 「显示全部模型」是**只读展示**，不代勾选、不落盘；探测结果不缓存（每次打开现拉一次）。
- 上游只回 `id` 的 OpenAI 官方形态仍然什么都探测不到，标「未探测」，能力要手填——这是有意的：
  本仓不给上游没说的话签字。
- `stats.RegisterChannelKind` 只增不删，改掉的旧渠道名在运行统计里会残留一个零值条目（不影响路由与账本）。
- `internal/app` 三个**用墙钟做断言**的测试本机偶发假红，本版已改掉其中两个：
  `TestCreditAutoRefreshSurvivesFailure` / `TestCreditAutoRefreshCancels` 改成「先轮询到真的跑过一轮
  再取基线」（`cancel()` 时可能有请求在途，旧写法在在途期间取基线 ⇒ 取消后计数继续涨的假红）；
  自定义渠道测试的 `t.TempDir()` 换成 `appTempDir(t)`（Windows 下 pool 异步落盘与自动清理撞车，
  实测报 `TempDir RemoveAll cleanup: … The directory is not empty`）。
  **`TestSetListenRequiresPassword` 仍会在跨包并行（`go test ./...`）时偶发**（它真去占
  17863/17864 端口，负载高时监听切换来不及落定），单跑与整包跑均稳定绿，非本版引入。

## 🙏 致谢

| 贡献者 | 内容 |
|---|---|
| [@xxhhlk](https://github.com/xxhhlk) | PR #187：签到时间改就地时间选择器 |
| [@zrtzrt](https://github.com/zrtzrt)（代码作者 reno） | PR #189：`/v1/models` 输出 `supported_parameters` 与 `reasoning.mandatory`（R124） |


# wild-work v2.10.0

本版新增 **WPS Comate 内建渠道**（第 22 条，R130）—— 支持**扫码登录**（无桌面 NAS 也能用）、
本机浏览器接管与手工粘贴三条路（R131/R132），并修好「一个坏账号拖垮整条渠道模型面」（R133）；
同时把**模型降级链**从「只能指定真模型」扩展成「可以起别名」（R129），另有粘性路由阈值可配（R127）、
Loomy 短信发码判据修正（R128）、ZCode 出站身份结构修正（R125）与 OpenCodeZen 会话时间戳修正（R126）。

对应决议 **R125 / R126 / R127 / R128 / R129 / R130 / R131 / R132 / R133**。

> ⚠️ **自动更新仍不在本版**。PR #188 的更新引擎留在 `feat/auto-update` 分支，主线不含任何
> 自替换二进制的代码；相关工作会在后续版本的架构重构里一并重做（签名校验、重启器与启动期自愈、
> 预发布过滤、断点续传与空闲看门狗）。

## 🆕 新渠道：WPS Comate（R130）

WPS 网页版的模型代理（`comate.wps.cn`），模型面覆盖 GLM / DeepSeek / MiniMax / MiMo 等。

**接入方式：三条路，同一份凭据纪律（R131/R132）。** 三条路都以「上游 `/models` 校验通过」为
完成判据 —— **Cookie 出现 ≠ 登录完成**：WPS 未登录态也会下发预登录 Cookie，上游会回 401 `not_login`。

1. **扫码登录（默认，NAS/docker 可用）**：点「＋ WPS Comate」面板里直接出二维码，用手机 WPS 扫码
   确认即可。二维码由**服务端**向 `qr.wps.cn` 申请、Cookie 也在服务端换取 —— 全程不需要桌面、
   不需要浏览器。二维码 110 秒自动换新，整体 5 分钟超时。
2. **本机浏览器接管（有桌面的本机部署）**：在 `config.json` 填
   `"login": { "comate_browser_cdp": "http://127.0.0.1:9222" }`，并用 `--remote-debugging-port=9222`
   启动浏览器（Chrome 136+ 默认 profile 拒开调试口，需换 profile）。之后面板会显示该入口：它在你
   **正在用的**浏览器里开一个 WPS 登录页，登录完自动读 `wps_sid`；结束后只断开连接，**不会关掉你的浏览器**。
3. **手工粘贴（兜底）**：展开「手工方式」粘贴。裸值、`wps_sid=...`、整段 Cookie 请求头、DevTools
   表格整行都能直接吃（`comate.NormalizeSID` 自己剥噪声）。

- 凭据**只走 Cookie 头**，不发 `Authorization`（上游对 Bearer 返回 401）；`wps_sid` 无 refresh
  机制，有效期到了重新走一遍上面任一条路（账号卡片上没有 ⟳ 重登按钮）。
- **模型目录由上游 `/models` 动态下发**，本仓不改名、不过滤、不编造：上下文窗口、是否支持图片、
  是否支持思考与档位全部按上游声明填（拿不到就留空，不猜）。
- **上游没有余额查询接口** ⇒ 账号卡片的积分显示「不适用」，消耗改由每次回答的 `usage.credits`
  逐请求累计（平台表「今日消耗」列以 `(精)` 标注）。
- 积分按 WPS 账号计：多份 `wps_sid` 必须来自**多个独立账号**，同账号多份共享一份额度（面板会
  自动识别并提示）。
- 多账号池：一份 `wps_sid` 一个账号，可停用、可删除、可改名（粘错了直接删）。
- 上游偶发用「mock 帧」（`chatcmpl-mock-*` / `"model":"mock"`）顶替真实回答表示该模型暂不可用。
  这类帧必须在**写出任何字节之前**识别出来，归为「模型级不可用」——换号重试，不罚账号。
- **模型目录不再被一个坏账号拖垮（R133）**：以前拉 `/models` 只抽一个账号，抽中未开通/失效的号
  就把整条渠道的模型列表清空并写 5 分钟负缓存（实测加第二个 WPS 账号后 `comate/*` 9 个模型瞬间变 0）。
  现在改为有界换号重试（最多试 3 个），全部失败才认渠道级失败。
- **账号加完立刻可见（R131）**：以前「不适用」账号（无余额端点的渠道）默认收起，你亲手粘凭据加的
  comate / cline / 自定义渠道账号也会被当噪声隐藏，看起来像「没加成功」。现在收起只针对工具自带的
  虚拟账号（oczen / kilo）。

## 🔀 降级链别名：给主力模型起个短名（R129）

模型降级链原来只能填真模型 ID。现在每条规则可以带一个 `name`：

```json
"model_fallback": [
  { "name": "gpt", "from": "workbuddy/deepseek-v4.1-flash", "to": "qodercn/glm-5.3-flash" }
]
```

之后客户端直接请求 `gpt` 就等于请求 `workbuddy/deepseek-v4.1-flash`，降级链照旧生效。

**别名是入口的糖，不是备胎链的一环**（三条硬边界）：

1. 别名只解析「进来的模型名」，**不参与** `from → to` 的备胎顺序，也不会被当作降级目标。
2. 别名**不**在用量榜/费率页独立成行——账本记的是主力模型的真名，否则同一个模型会被拆成两行。
3. 别名不继承、不宣告任何能力：`/v1/models` 里它单独列一条并标 `alias`，能力字段照主力模型给。

解析优先级：**降级链别名 → `model_map` 精确 → 通配 → `default_channel`**。
别名在 Chat / Responses / Anthropic 三个接口都生效，`/v1/messages/count_tokens` 同样认。
名字里不许出现 `/`、空白、逗号等会与模型前缀路由冲突的字符（保存时直接拒）。

## ⚙️ 粘性路由阈值可配（R127）

「连续成功多少次才换号」以前是写死的 50。现在可以在 `config.json` 里调：

```json
"server": { "sticky_max_requests": 50 }
```

- 调小（10~20）⇒ 消耗摊到更多账号上，但会话缓存命中率下降。
- 调大（200+）⇒ 缓存亲和更好，代价是更长时间钉在同一个号上。
- 填 `0` 或负数会记一条 `WARN config: server.sticky_max_requests=… invalid, fallback=50` 并回退默认值，
  **不会改写你的配置文件**。
- 改完需要重启；已经在跑的链路会按旧阈值跑到耗尽。
- 它只决定**什么时候**换号，不决定**换给谁**——选号仍是「最早到期优先」（R112），不受影响。

## 🔧 修正

**Loomy 短信登录：按「响应里有没有 msgid」判成败（R128，PR #194）**
旧实现拿上游信封的 `code` 去比对白名单（只认 `"0"` 和空串），而上游实际下发的是 `"000000"`
（`desc="成功"`）⇒ 真实的「验证码已下发」被判定为失败，用户收到短信却提交不了。现在不再猜
`code` 的取值约定，只看**响应里有没有 `msgid`**（顶层或 `data` 里都认，`msgid`/`msgId`/
`msg_id` 等几种写法都收）。取不到才报错，并打出 `data_keys` / `raw_keys` 便于对照上游变化。
同时 `msgid` 在服务端留一份，刷新页面、换会话都不会丢。

**ZCode：出站 `system` 必须恰好 3 块（R125）**
上游 Start Plan 准入按「三个 system 块」判定，多开第 4 块会被 `405 {"code":3012}` 拒掉。
调用方自带的 system 现在合并进第 3 块末尾（缓存断点仍只打最后一块），并补上 `metadata.user_id`
（`device_id` 与请求头 `X-Device-Mid` 同值）。

**OpenCodeZen：`ses_` 里的时间戳必须落在近 30 天内（R126）**
上游从 2026-10-25 起校验会话 ID 的时间合理性，超窗直接回 `429 FreeUsageLimitError`——和真实配额
耗尽同一个报文，极难排障。旧实现从哈希直派生时间戳，落在 1970 年代，必然被拒。现在哈希只在
「今日往前 30 天」的窗口内挑偏移，锚定 UTC 零点（同种子一天内稳定，保住 prompt cache 亲和）。

**小浣熊测试夹具改为相对今日生成**
`internal/raccoon` 的流水夹具写死了 2026-10-20 抓包的日期，到期时间一过，「在效发放」恒为 0，
整个包变红。现在按 `time.Now()` 相对生成，不再有保质期。

## 📚 文档

- README / AGENTS.md / 配色规范统一渠道口径：`provider.BuiltinKinds()` 共 **22 条内建渠道**，
  其中旧 Qoder 仅保留路由、界面已下线 ⇒ 面板可添加 **21 条**（以前三处分别写 20/21/22）。
- `ui-static-check` 的配色断言改为从 `CH_CLASS` 派生数量，不再写死「21 个」——新增渠道时标签
  不会与实际脱节。
- README 移除交流群小节与二维码图片。
- `config.example.json` 补 `login.comate_browser_cdp`；`docs/接口参考.md` 补 8 个 comate 登录端点；
  README 常见问题新增「WPS Comate 怎么登录？没有桌面的 NAS 能用吗？」三条路径说明。

## 🙏 致谢

| 贡献者 | 内容 |
|---|---|
| [@happyshushushu](https://github.com/happyshushushu) | PR #192：WPS Comate 内建渠道（R130）；PR #195：扫码登录/本机浏览器接管/目录换号重试（R131–R133） |
| [@jswh](https://github.com/jswh) | PR #193：模型降级链别名（R129） |
| [@wzwjustdoit](https://github.com/wzwjustdoit) | PR #191：粘性路由轮换阈值可配（R127） |
| [@ezjbc](https://github.com/ezjbc) | PR #194：Loomy 短信发码按响应证据判成败（R128） |


# wild-work v2.11.0

本版新增 **WPS 灵犀内建渠道**（第 23 条，R141）——与 Comate 共用同一份 `wps_sid` 但走**两段式**对话
（先建 session 再 completions）、智点余额与每日签到都接通；同时把 **Comate** 从「查不到额度」补成
真实额度/倍率/昵称（R135–R139，含扫码 CSRF+PKCE 与免费额度池）、修好**小浣熊 8 个模型的识图能力**
（R140），并把 **DSH 指纹脱敏**从「能过」做到「覆盖所有已知句式」（R134）。

对应决议 **R134 / R135 / R136 / R137 / R138 / R139 / R140 / R141**。

> ⚠️ **自动更新仍不在本版**。PR #188 的更新引擎留在 `feat/auto-update` 分支，主线不含任何
> 自替换二进制的代码；相关工作会在后续版本的架构重构里一并重做（签名校验、重启器与启动期自愈、
> 预发布过滤、断点续传与空闲看门狗）。

## 🆕 新渠道：WPS 灵犀（`lingxi/*`，R141）

WPS 的 AI 办公助手（`lingxi.kdocs.cn`），**第 23 条内建渠道**。凭据与 Comate **共用同一份**
浏览器 Cookie `wps_sid`（Bearer 实测无效），但两者是独立产品线：灵犀的额度叫「智点」。

- **登录**：面板「＋ WPS 灵犀」→ 粘贴整段 Cookie 头即可（`wps_sid=…` 会被自动剥前缀；
  裸值也能直接用），也支持本机浏览器 CDP 自动捕获。**`sid` 被校验通过（拉通 `plans`）才算加号成功**。
  uid 带 `lxsid-` 前缀，与 Comate 账号互不串号。
- **对话协议是两段式**：先 `POST /api/aigc/v3/assistant/sessions` 拿会话，再打
  `…/sessions/<id>/completions`；**每个请求都新建会话**（同会话并发会被上游用 error 帧拒掉），
  completions 还必须带三个专用头 `X-Cc-Version: 1` / `X-Client-Type: lingxi-web` / `X-Cc-Entrance: default`。
- **多轮历史压成单串**：灵犀的 `question` 只有一个字段，故历史被拼成
  `[System: …]` / `User: …` / `Assistant: …` 段落（最后一条 user 之后的消息丢弃），`max_tokens` 不透传。
- **思考档位**：low→`"0"`、medium 与 high→`"1"`（上游只三档，拆分必丢档）、max→`"2"`、off/none→不发。
  **默认档取「中间那档」**（2 档取低档，避免默认就「费智点」）。
- **签到 + 余额**：每日签到 `POST /api/public/v1/tasks/daily_check_in/claim?date=YYYY-MM-DD`（日期在 query）；
  余额 `GET /api/public/v1/credits/balance` → 基础智点 + 各赠送包（带各自到期日，面板按自然日分桶）。
  面板结果如实分「领到 / 已领 / 还没发 / 失败」四档，不一律写「签到成功」。
- **已知限制**：`reasoning` 帧实测未出现（即使 `effort="2"`）；连签天数按「领取前 +1」推算，可能差 1；
  `plans` 的套餐权益不解析；无 `RefreshToken`/无保活，`sid` 失效只能重贴或重扫码。

协议依据：[@KevinFX-code/magpie-wps-lingxi](https://github.com/KevinFX-code/magpie-wps-lingxi)（MIT，只取协议知识）。

## 🛠️ Comate 五项修复（R135–R139）

- **R135 「没有模型的账号」不进路由池**：个人号 `/models` 回 `code:0` + `items:[]`，加进来会让整条
  渠道 100% 撞 mock 帧（账号还显示健康）。现在**加号即拦**（落盘后立刻 `Pool.Disable` 并把原因写进
  面板警告），启动时还会异步巡检存量账号；账号卡片新增「已停用 · 原因」徽标，可手工启用。
- **R136 真实额度与倍率**：R130 判「上游无余额端点」是**端点名猜错** —— 真实端点
  `GET /llmproxy/v1/user/token-usage`（每日 `limit/remain/used`）+ `GET /api/coserve/v1/users/current`
  （昵称/企业名）+ `/models` 的 `consume_ratio`（倍率）。面板不再显示「不适用」，昵称变成「昵称（企业名）」。
  上游 `-1` = 该周期**没有额度**（不是用光），不会显示成 0。
- **R137 扫码能确认却换不出 `wps_sid`**：缺的是 WPS 账号域的 **CSRF 双提交**（`csrf` Cookie + `X-CSRFToken`
  头），旧实现还把上游响应体丢了、把「没走到校验」误读成「上游不肯发」；同批补上 **PKCE（S256）**，
  失败时逐条回传上游原文。另修好「已扫码还会 110 秒换新码」导致面板卡在「已扫码，请确认」。
- **R138 双额度池**：每日额度之外还有**免费额度（试用包）**（`/api/coserve/v1/billing/v3/credits/trial`
  的 `trial_info`，`value/consumed` 是 scale=3 原始值，必须读 `precision`）。每日为 0 时回退免费额度，
  明细里两者并列不顶掉。
- **R139 目录外模型 id 回 400 而不是 404**：404 被归成「账号错误」⇒ 换号 + 记错误 ⇒ 两号各两笔后
  **整条渠道冷却**（真机自伤事故）。这是纯本地判定、上游一次都没碰，改回 400 后「不换号、不罚号、
  直接告诉调用方」。**本版把同一坑在灵犀渠道一并堵上**（R141）。

## 👁️ 小浣熊识图能力按实测校正（R140）

`/v1/models` 曾把 `raccoon-19b265`、`raccoon-405a1c` 标成纯文本，静态兜底表反过来把 `sn-glm-5-3` 标成可识图。
本版用**真实链路 A/B 实测**（240×140 PNG data URI，无图对照先排除「按提示猜答案」）确认 **8 个可识图模型**，
`sn-glm-5-3` 明确回「当前纯文本模型不支持 `image_url`」故移除误标。
`SupportsImages` 改为 **上游 `vision` tag ∪ 实测表**，上游漏标也不会再让客户端隐藏上传入口。

## 🎭 DSH 指纹脱敏补全（R134）

预检表改为**全小写 + 自写零分配折叠匹配**（不用 `strings.ToLower`），并补上此前漏掉的三条句式：

- **DSH 身份句**：用正则容忍 `the` / 空格与连字符 / 大小写差异，命中后**整句替换**成中性的
  「官方 CLI 工具」表述，让品牌串从 `system` 里彻底消失（而不是只改其中一个词）。
- **`@` 引用约定段**：只改后半句（`Relative paths` → `The relative paths`）；前半句单独出现**不是**指纹，
  改了反而制造新指纹。
- **`11-128` 错误码**：改写串用 **U+2011 非断行连字符** —— ASCII 同形会让「改前 == 改后」空转。
- 新增**整包兜底** `sanitize.BodyFallback`（仅命中才重编码，接在两区 `PrepareBody` 的 `sanitize.Messages` **之后**）
  与**拦截诊断**：被内容审核拦下时把 `system` 开头若干字符落 `data/blocked/`（滚动留 3 份）并打 `[diag]`
  日志，配套 `scripts/bisect-blocked.py` 做分层重放二分（默认封顶 24 次请求，守 §0.1 的最小上游请求纪律）。

## 🔧 修正

- 内置渠道配色新增 `--ch-lingxi`，23 个渠道两两不同色（最小 ΔE2000 6.1，灵犀 vs QoderCOM）。
- `dist/wild-work.exe` 已本地重建（CI 只产出带平台后缀的产物）。

## 📚 文档

- `AGENTS.md` / `docs/决议项.md` 新增 R134–R141；渠道清单与口径从 22 条同步到 **23 条内建**（可添加 22 条）。
- `docs/渠道接入备忘.md` 新增灵犀章节（两段式对话、三专用头、SSE 9 帧、签到与余额端点、`lxsid-` uid 前缀）。
- `docs/接口参考.md` 增补 `POST /api/login/lingxi_sid`。
- `README.md` 致谢表新增 `magpie-wps-lingxi`。

## 🙏 致谢

本版包含 4 个社区贡献（均已合入 master 并保留作者署名）：

| 贡献者 | 内容 |
|--------|------|
| [@happyshushushu](https://github.com/happyshushushu) | PR #200：DSH 指纹脱敏补全（R134）；PR #197：小浣熊识图能力实测校正（R140）；PR #199：Comate 额度/空目录账号隔离/扫码 CSRF+PKCE/免费额度池（R135–R139） |
| [@ezjbc](https://github.com/ezjbc) | PR #198：WPS 灵犀内建渠道（R141） |

以及 [@C3H3-AI](https://github.com/C3H3-AI) 的 PR #196（DSH `@` 引用约定段脱敏）——其结论已被
PR #200 的完整重写覆盖（且两者对「前半句该不该改」的判断相反，以真机 A/B 为准），本版不重复合入，
仍致谢其先行定位。


# wild-work v2.11.1

小版本，只有一件事：**面板上的渠道顺序统一成一条规则**（R142）。

## 🔀 渠道展示序统一（R142）

内建渠道按**显示名的 Unicode 码位序**（即 UTF-8 字节序）升序排列，**自定义渠道硬编码钉在最末**
（同组内按渠道标识升序）。账号卡片、积分汇总条、费率 tab、主工具栏渠道按钮——四处现在同一顺序。

排出来的实际顺序：

```
Cline → CodeArts → Gemini → Kilo → LobsterAI → Loomy → MiniMax → MonkeyCode
→ OfficeAce → OpenCodeZen → Qoder → QoderCN → QoderCOM → TraeCode → TraeWork
→ WPS Comate → WPS 灵犀 → WorkBuddyAI → WorkBuddyCN → ZCode
→ 千问办公 → 小浣熊 → 智谱清言 → [自定义渠道…]
```

不用拼音序：拼音表是额外依赖 + 又一份要人工维护的真源，而码位序自带稳定定序，
中文名因码位高天然排在最后（`WPS 灵犀` 也就自然落在 `ZCode` 之前）。
细节三处：`WPS Comate` 在 `WPS 灵犀` 之前（`C` < `灵`）；`WorkBuddyAI` 在 `WorkBuddyCN` 之前（`A` < `C`，
按**显示名**比而非渠道标识）；`TraeCode` 仍无独立按钮（随 TraeWork 绑定），`Kilo`/`OpenCodeZen`
免密无账号、旧 `Qoder` 已下线，三者不占按钮位。

## 🧹 顺带清掉四处重复的顺序表

顺序此前散在四处各自维护：`channelOrder`（16 项手工编号）、`feeChannelOrder`（22 项手工列表）、
`app.js` 的 `CH_SUMMARY_ORDER`（23 项手写数组）、`index.html` 的按钮 DOM 序。每加一个渠道要人工
同步四处，**漏一处没有报错**——轻则汇总条把该渠道按字母序垫到最末，重则费率面板根本不出现该渠道
tab（`buildFeesChannels` 只遍历 `feeChannelOrder`，Cline 接入时踩过）。

现在真源只有一个：`internal/provider` 的 `DisplayNames`（显示名）+ `ChannelDisplayOrder`（按名字
字节序现算）；`app.js` 的 `CH_SUMMARY_ORDER` 改为由 `CH_LABEL` 派生，不再手写。
新增渠道只需补 `CH_LABEL` 一行，顺序自动归位。

## 🛡️ 防漂移护栏

`scripts/ui-static-check.mjs` 新增三条**跨语言**断言（它会直接读 Go 源码）：显示名 Go/JS 逐项一致、
汇总条顺序与 `ChannelDisplayOrder` 逐项同序、`CH_SUMMARY_ORDER` 必须派生不得手写。原「按钮顺序 =
6 列列配对」的硬编码正则已删除，改为「从 `alt <短类名>` 还原渠道 key，断言按显示名字节序 + 自定义垫底」。

回归：`TestDisplayNamesCoverAllBuiltins` / `TestDisplayNameFallback` / `TestChannelDisplayOrderIsByteOrder` /
`TestChannelDisplayOrderSpotChecks` / `TestFeeChannelOrderFollowsDisplayOrder` / `TestSortChannelsByOrderCustomLast`；
`TestFeeChannelOrderCoversAllKinds` 的判据也从手写 14 项改为遍历 `ChannelDisplayOrder`（原先漏补等于该渠道
从未被校验）。四处变异（交换按钮 / 改显示名 / 排序改回按 kind / 回退手写数组）均已确认变红。

## 📚 文档

- `AGENTS.md` / `docs/决议项.md` 新增 R142（渠道展示序的唯一规则与四条已知限制）。
- `README.md` 渠道序说明同步改为字母序 + 自定义垫底。

## 已知限制

- 按钮顺序不再保证「同列上下 = 国内/国际版」配对：`WorkBuddyCN`/`WorkBuddyAI` 现在相邻但不上下，
  窄屏 `auto-fit` 重排后列位置本就随机。
- 排序键是**显示名**而非渠道标识，故改显示名会带着改顺序（这是刻意的：面板上看到的顺序跟着名字走）。
- 旧 `Qoder` 仍是内建渠道、有显示名，落在字母序的「Q」位置，账号卡片只为存量账号保留它。


---

# wild-work v2.11.2

累积版本：合并 8 个外部 PR（含两个 CodeArts 老问题的根因修复）、修好 issue #210 的「无签到渠道被
显示成签到失败」、把粘性路由与速度口径各推进一层。

对应决议 **R143 – R150**。

## 🆕 CodeArts 三处根因修复（R143 / R144 / R145）

三个都是「看起来像随机故障、其实每次都必然」的老问题，均由外部 PR 提交并合并：

- **R143 工具调用能用 / 不能用取决于模型在不在 builtin 目录**：`maas_type` 头被无条件签成
  `benefit`，而它其实只在模型**不在**上游 builtin 目录时才该发。硬编码的 `staticBenefit` 名单把
  「目录里有这个模型」当成了「本账号有通道权益」，于是每个请求都多签一个头，上游回
  `InferHub.4004.200 benefit not found`（HTTP 200 + 流内 error 帧，不是 400）。
  现在按官方客户端（26.10.0 解包 `extension.js` 的 `isCurrentModelBenefitType`）的判据走：
  builtin 命中 ⇒ 恒不发，否则查 `gatewayConfig.models` 取 channel 名。
  顺带：上游声明「本账号用不了」的模型（`81009.404` / `002002009`）会**持久**从 `/v1/models` 摘除
  （落独立文件 `data/models-codearts.json`，重登才清空），并挂到目录拉取与 `/v1/models` 两处出口。

- **R144 `deepseek-v4-(flash|pro)` 的工具调用 100% 失效**：这两个模型返回
  `finish_reason=stop` + 纯文本 `content`，里面是 `<|DSML|tool_calls>` 语法，**没有 `tool_calls` 字段**。
  全仓库此前只有「注入」的一半（剥 tools、把 schema 写进 system 提示），**零解析函数**。
  关键实测：跳过注入、只给标准 `tools`，模型照样输出 DSML 文本（reasoning 里明写「使用 DSML 语法」）
  ⇒ 这是模型的固有输出行为，解析器是唯一出路。新增流式跨帧两态状态机 + 聚合双路径，统一转成
  标准 `tool_calls`。**实机发现的真 bug**：21 个工具时上游开标签是 `<|DSML|tool_calls|`（末尾 `|`
  而非 `>`），正则必须容忍两种终止符，否则整块原样透传、工具调用照样失效。

- **R145 每次重启后前 2~3 次对话 200、之后连续 400**：`TM.00001041 并发会话数已达上限(3个)`。
  上游按 `user-session-id` 计坑位，而**对话流结束不会自动释放**，唯一释放手段是官方
  `ChatSessionHeartbeat`。两个缺口叠加：`sessionIDs.headers()` 从不发 `user-session-id`
  （被「官方空值头一律不发」的裁定误伤），且全包零心跳调用。现在 chat 与心跳都带该头（必须
  **签名后追加**，进 canonical 会 `401 APIG.0301`），并在响应读完（EOF）**或提前 Close** 时发一次
  idle 心跳归还坑位 —— 挂 Close 是关键：handler 收到 `[DONE]` 就 Close、永远走不到 EOF。

## 🔀 粘性路由让位于「今天到期」的账号（R146）

现象很反直觉：某账号状态完全健康、积分 3500（含 100 分当天 09:50 到期），当天却只承载 3 次请求，
另一个号承载 31 次。根因是粘性路由打满 50 次才换号，低流量下这 50 次横跨约 9 小时，
**「最早到期优先」只在选新号时生效，粘性记录一在就被架空**。

现在命中粘性后会追加一道让位判定：池内最优账号「今天到期」而粘性账号「今天不到期」⇒ 清粘性、
改钉最优账号（后续继续粘在它上面，直到阈值或不健康）。两个都今天到期时**不让位**——否则请求会在
两者间来回互抢。

## 📊 面板「速度」改为最近 60 秒滑动窗口（R147）

旧口径 `Σ completion_token ÷ Σ 生成耗时`（生成耗时 = 总耗时 − TTFB）有两处独立错误：分母把排队与
prefill 整段排除（请求越长虚高越严重）、单请求比值是标量时间平均（无法表达「某一秒吐了多少」）。

生产实测差得离谱：raccoon 27 样本旧口径 **101.9** vs 端到端 **28.6 tok/s（夸大 3.56×）**，
workbuddy 235.8 vs 120.4，traecode 81.6 vs 44.8；最极端单请求面板显示 **309.5 tok/s**、实际 **2.8**。
裸 socket 分层计时还证明**帧是成批突发到达的**（59 帧里 48 帧挤在 11 次 recv 内）⇒ 任何「单请求平均」
都表达不了瞬时速度。

现在速度 = 最近 60 秒窗口内投递 token 合计 ÷ 60，按秒分桶；请求日志单行的 `tok/s` 改为**端到端**
口径（含排队与首字节）。旧口径整条删除（不留任何能回到它的残留）。窗口无样本显示「—」，
非流式请求不产生速率样本。

## 🐛 无签到渠道不再显示「签到失败」（R150，issue #210）

qwenwork / kilo / oczen 等**没有签到活动**的渠道，卡片长期红「签到失败」，但积分照常到账。
三个叠加根因：① 前端徽标判据顺序反了（先看时间戳再看 `noCheckin`）⇒ 灰色「无签到」分支**永不可达**；
② `SetCheckinTimes` 无条件把全局签到时刻广播给**所有**调度器，用户在面板改一次签到时间，
七个刻意配成「无定时任务」的渠道就获得签到任务、每天空跑必然失败的桩；③ `finishCheckin` 只认
`ActivitiesOnly`（「仍调用但不记录」的活跃保活语义），与「本渠道根本没有签到任务」不是一回事。

现在：签到时刻只推给声明 `FollowGlobalCheckin` 的 12 个渠道（**Qoder 双区故意不跟随**——它用上游
固定 10:00 窗口），无签到时刻的渠道既不落盘也不上报观察者，前端 `noCheckin` 优先。

## 🔧 其它修复

- **R148 raccoon 出站身份对齐官方 box-agent**（issue #208）：UA 改为 `AsyncOpenAI/Python 2.8.0` +
  6 个 `X-Stainless-*` + 5 个 `x-client-*` + 2 个 `X-RACCOON-*`，会话 ID 按「账号+模型」稳定复用
  （24h 轮换）；429 透传补 `Retry-After: 60`。**说明**：能证明的是「出站形态与官方一致」和
  「会话不再高频新建」，**不能证明**上游闸门认这套身份——「补头即解限」属推断，未复验。
- **R149 Anthropic 入站工具结果顺序**：Claude Code 把 `tool_result` 与新指令放在同一条 user 里时，
  旧实现把文本 prepend 到最前，出站变成 `user → tool → tool`，WorkBuddy 回 `code 11148`
  「tool calls and tool results do not match」、qoder 系只回 `Error in upstream response`。
  语义相同、只改消息边界就 400↔200 翻转（5 种组合 A/B 全部验证）。现在文本/图片一律 append 到
  工具结果之后。
- **loomy 凭据改远期 `expiresAt`**：该渠道没有 refresh 端点，旧的 0 值让 `NeedsRefresh` 恒真、
  反复刷新必失败并触发冷却。改为 +50 年哨兵 + 启动自愈。
- **OfficeAce 登录锁泄漏**：`StartOfficeAceLogin()` 成功路径漏 `muOALogin.Unlock()`，导致
  status/cancel/start 三个接口永久阻塞。改为 defer 释放。

## 📚 文档

- `AGENTS.md` / `docs/决议项.md` 新增 R143–R150（含证据链、落选方案与已知限制），范围标记同步。
- PR #209 的决议与 #201 撞号，按 R123 纪律顺延为 **R149**（master 的号永不重排，PR 的条目一律
  改写成 master 当前最大号 +1）。

## 已知限制

- **R148 的「解限」结论是推断**：见上，未做上游闸门复验。
- **R145 的坑位过期周期**只测得「约 3 分钟量级」，未逐分钟二分。
- **R147 的按秒分摊**隐含「帧内 token 数近似均匀」，该假设未经对照实验验证（属推断级判据）；
  仍在进行中的请求不进窗口，窗口最长滞后该请求时长（约 ≤60s）。
- **R146 的到期信息**来自 10 分钟一次的额度刷新，快照可能滞后一个刷新周期；两个账号都今天到期时
  保持粘性，若粘性账号到期更晚仍可能损失另一账号的额度（刻意用「不抖动」换该风险）。
- **R143 的模型摘除是按账号记的**：同一账号权限恢复只能靠重新登录；若上游换成新的「不可用」错误码，
  需要补进 `modelUnavailableMarkers`。
- **R144 的 DSML 解析**依赖与注入模板逐字一致（改模板必须同步改正则）；`string="false"` 的真实
  响应形态未逐字核对。

# wild-work v2.11.4

本版包含两项独立改动：**R112b**（面板临期口径恢复可配）与 **R151**（脱敏判据重验，合并 PR #214）。

---

## 一、面板「临期」口径恢复为可配（R112b）

对应决议 **R112b**（部分回滚 R112 / R18）。

### 🔧 「积分汇总」的临期口径恢复为可配（R112b）

**现象**：面板「积分汇总」几乎看不到任何渠道的临期额度，但同一页「运行统计」明明显示好几个渠道
有 24 小时内到期的积分（`expire_tomorrow=385`、`expiring_7d=8057`）。实测 29 个账号里只有
officeace 一个非零（其「每日签到有礼 100」今晚 23:59:59 失效），其余全 0。

**根因**：v2.9.4 的 R112 在把选号改成「最早到期时刻优先」的同时，顺手把**展示窗口**固定成
`provider.ExpiringDays = 1` 并按**自然日**分桶（今天算第 1 天）。而 traework / workbuddy 的每日
签到包形态是「每天 05:47 发、次日 05:47 到期」——上午 9 点看，最近一笔永远落在「明天」这个
自然日，于是**一天里大部分时间汇总条必然恒空**。运行统计走的是三桶（今日 / 明日 / 7 日内）
逐条目累加，所以同一批额度在那边可见。

**现在**：设置弹层恢复「临期口径」下拉，三选项与运行统计三桶**同口径**：

| 选项 | 含义 | 对应运行统计列 |
|------|------|----------------|
| 1 日（默认） | 今日到期（次日 00:00 失效算今日） | 「今日到期」 |
| 2 日 | 今日 + 明日 | 「今日到期」+「明日到期」 |
| 7 日 | 未来 7 个自然日内到期 | 「7 日内到期」 |

> 1 日对齐的是「今日**到期**」而不是「今日作废」——后者是往回看的账本口径（今天已经过期消失的额度，
> 见运行统计「今日作废」列），方向相反，两者不可相减。

- 配置项 `schedule.expiring_days`（1/2/7）；非法值只在内存回退默认并记 `WARN config: schedule.expiring_days=`，
  **加载时不写盘**（老配置缺字段就用默认值，不产生配置漂移）。
- `POST /api/config/expiring_days` 保存后**立即刷一轮积分**，面板当场生效；当前值随 `/api/state` 下发回显。
- **仍然不参与选号**：R112 的核心不变量一字未改——选号判据只有 `provider.EarliestExpire`（最早到期
  时刻升序 → 同到期时刻按 uid ASCII 升序 → 无到期信息者垫底按余额降序）。本项只恢复**纯展示口径**。
- 两处写回 `expiring` 的路径都取运行期配置（`creditSnapshot` 与签到路径）；漏改后者会让面板数字在
  下一次签到后悄悄跳回旧窗口。

### 📚 文档

- `AGENTS.md` / `docs/决议项.md` 新增 **R112b**，并在 R18 / R112 行标注「展示窗口这一半已被 R112b 恢复、
  「不参与选号」这半边仍由 R112 决定」。
- `docs/接口参考.md` 补 `POST /api/config/expiring_days`。
- `config.example.json` 的 `schedule` 段补 `"expiring_days": 1`。

### 已知限制

- 改口径会触发一轮 `RefreshAll()`（每账号一次余额端点，与常规 10 分钟刷新同源同量级），不是新增探测。
- **Gemini 不受影响**：它不在 `StartCreditAutoRefresh` 的 kinds 里（其 `UserResource` 恒 0、配额窗口以
  `InfoOnly` 呈现），集合永远为空 ⇒ 配多少都是 0。
- 历史 `state-*.json` 里的 `expiring` 值不重算（下一次刷新/签到自然覆盖，不改写历史快照）。
- 手改 `config.json` 仍需重启；面板改则立即生效。

---

---

对应决议 **R151**（推翻 R134 的六处清洗策略，R115 的「两份表同步」纪律保留）。

## 二、脱敏层收敛：判据重验 + 停用失效规则 + 删整包兜底（R151）

外部 PR #214（作者 wzwjustdoit）用真机探针重新验证了 WorkBuddy 国内版的上游审核判据，
发现 R134 那一版清洗策略有六处问题，其中两处会伤到用户内容：

- **语义自相矛盾**：DSH 身份句被替换成「You are Claude Code, Anthropic's official CLI tool for Claude」，
  可后面几行还写着 DeepSeek 模型、DSH Web GUI —— 模型自我认知直接错乱。
- **篡改用户内容**：`BodyFallback` 对整包做「DeepSeek Harness → Claude Code」替换，
  连用户贴的日志、`DeepSeek Harness implementation checkout` 这种正常文本一起改。
- 另有四处：预检表混入本表自己的改写产物 `11-128`（上游从不匹配，白跑净化）、
  裸 `11128` 实测不拦却静默改写用户回显、两层改写（先插冠词 the 再由正则整句替换）叠加难维护。

**判据重验结论**（真机探针 33 + 6 + 1 发，另 41 发角色维度复测；探针默认 SKIP，
须 `WB_PROBE_UID` 指定专用小号才跑，遵守 §0.1 不碰主力账号池）：

| 判据 | 结论 |
|------|------|
| DSH 身份句（大小写不敏感）、DSH 跨句 @ 路径、Claude Code 身份句、Main branch、字段反馈句、billing 键值 | **仍拦** |
| Codex 首段 | **收紧为前缀锚定**（旧改写「CLI tool」仍 400） |
| 裸 `11128`、DSH Web GUI 段、billing 裸键名、`tools[]` 品牌串 | **已失效** |
| 角色维度 | **扫 system 与 assistant，不扫 user/tool/function** |

**修法**：

- DSH 身份句改写为 `You are an AI agent powered by DSH`（**缩写而非跨品牌替换**，后文 DSH 关键词一致）；
- Codex 首段 `in → within`；ACP 路径句 `resolve from → are resolved from`；
- 失效规则**注释停用**而非删除（保留原判据与停用日期，将来复活必须先跑探针）；
- **`BodyFallback` 连同 `bodyDSHRe` 与两处 `PrepareBody` 接线一并删除**；
- 结构化清洗**跳过 `user`/`tool`/`function`**，`system`/`assistant` 继续清洗；
- 没有任何规则真正生效时**不再 `TrimSpace`**（预检可能因裸键名变体命中却无改写，
  白改首尾空白就是破坏不变量 16）。

**回归**：两套平行表（`internal/sanitize` 与 `internal/upstream/sanitize`）逐字节快照同步
（`features 13→9` / `rewrites 7→5` / `regexes 6→5`），并新增**直接 parity 守卫**
（不再只靠「两条臂都过生产表」的间接断言）+ 6 条「停用规则不得复活」护栏；
新增真机探针两个文件（默认 SKIP）。`go build ./... && go vet ./... && go test ./...` 全绿。

### 📚 文档

- `AGENTS.md` / `docs/决议项.md` 新增 **R151**，索引表与文档标题范围标记同步到 `R1–R151`。
- R115 / R134 的正文里 `rewrites` 相关命名同步为 `sanitizeStringRewrites`（原表已改名）。

### 已知限制

- 上游判据是**黑盒快照**，会随上游改版漂移；复活任何停用规则前必须用探针重验（`WB_PROBE_UID`）。
- 实测只用了**单个小号**，未排除账号灰度差异。
- `tool_calls.arguments` 的行为沿用旧结论，本轮未重验。
- `BodyFallback` 删除后，`tools[].function.description` 这类非 messages 字段里的品牌串
  不再被清洗——探针实测该形态上游已放行，若日后再次拦截需重新加回结构化清洗（而不是整包替换）。

---

---

# wild-work v2.11.5

## 一、OCZen 免费档恒 429 的根因：TLS ClientHello 指纹（R152–R155）

`oczen/*` 全部模型对话恒返回 `429 FreeUsageLimitError`，而 `/inference/v1/models` 仍是 200。
决定性实验（同一份请求体、同一分钟、同一出口）把五类客户端分别打到上游：

| 客户端 | 结果 |
|--------|------|
| Go 默认 Transport（HTTP/1.1） | 429 |
| Node `https.request`（OpenSSL） | 429 |
| Chrome 同源 `fetch`（HTTP/2） | 429 |
| uTLS `HelloChrome_133` 预设 | 429 |
| **uTLS 复刻官方 Bun ClientHello** | **200 + 真实 SSE** |

⇒ 上游判的是 **TLS 指纹**，不是请求体/头/路径/会话 id/HTTP 版本。修法：

- 新增依赖 `github.com/refraction-networking/utls`，内嵌官方 CLI（Bun 1.4.4）的
  ClientHello 原件（1502 B），每条连接重新解析成 spec 后 `HandshakeContext`；
- 自加 10s 握手超时（`net/http` 的 `TLSHandshakeTimeout` 管不到自定义 `DialTLSContext`）；
- 诊断开关 `OCZEN_NO_FINGERPRINT=1` 退回 Go 原生（可复现 429）。

同时把请求体整形层对齐**官方 OpenCode 2.2.5 本机抓包**：官方 12 工具（无 `patch`）、
官方 system prompt 与 `<env>` 块的原位、UA `opencode/latest/2.2.5/cli`、恢复 `Accept: */*`、
`x-opencode-project` 按工作区稳定派生；客户端自带工具一律改名 `clint_*` 并在响应侧还原。

### 已知限制

- 内嵌的 ClientHello 与官方 prompt/工具集都是**快照**，上游换客户端或换白名单后必须重新抓取。
- 未实证上游是「按 JA3 白名单」还是「按 Bot score 里的其它信号」——只实证了结果面（复刻即 200）。
- 新增依赖（utls / x/crypto / x/sys / klauspost-compress / brotli）会让二进制变大。

## 二、退出路径补上刷新收尾（R112b 补强）

`POST /api/config/expiring_days` 之后是异步 `RefreshAll()`。它会在后台重新创建 `data/` 目录并写
ledger/stats 文件，而 `App.Close()` 原先不等它收尾 —— Windows 上表现为测试/退出时
`RemoveAll cleanup: ... directory is not empty`，面板侧则可能留下半截 `state.json`。
现在 `Close()` 先 `waitRefresh(5s)`，并用 `closed` 标志堵住「goroutine 还没被调度就 Close」的窗口。

## 三、测试健壮性

- R146 粘性让位用例的到期时刻不再写死成 `now.Add(Δ)`，改由桶判据反推（`todayExpiry` /
  `tomorrowExpiry`），并新增逐分钟扫 1440 个 `now` 的守卫（PR #216）；
- `TestSetListenRequiresPassword` 改用系统分配的空闲端口，不再写死 17864（与并发/重跑抢端口）；
- 新增 `internal/app/close_refresh_test.go` 锁住「Close 等在跑的刷新收尾」。

# wild-work v2.11.6

## DSH / WorkBuddy 脱敏（PR #219，issue #218）

- 补充 DSH 品牌串的结构化脱敏：在适用的 system/assistant 文本中将 `DeepSeek Harness` 缩写为 `DSH`，不改写 user/tool/function 消息，也不做整包替换。依据 PR 附带的线上被拦请求重放；本次合并未重新向上游发起探针。
- 新增工作目录 `sanitize.toml`：首次启动生成模板，可按国内版/国际版分别追加特征词、字面改写和正则规则；改动后须重启。配置解析问题写入同目录 `sanitize.log`，内置规则始终保留。
- 合并评审补强：配置文件实际读取限制为 1 MiB；自定义规则若把工具参数改成非法 JSON，则跳过该参数改写，并增加两渠道回归测试。

## MonkeyCode 402（PR #220）

上游 HTTP 402「积分已耗尽」归类为 `hard_credit`，交由现有账号冷却与模型降级链处理，而非当普通透传错误。429 仍维持模型级软限流分类。

## 合并前已进入 master 的修复

- 临期预测区分余额下降与当日作废，修复「已耗尽却预计仍作废」的矛盾显示（PR #217）；花费与作废来自不同采样链路，预测为估算值。
- 积分流水月末保留期修正；同账号 refresh 单飞；小浣熊到期发放记录取数与余额归属修正；千问办公网页登录改走设备授权流；Loomy 余额字段全缺时不再伪装为零。

## 已知限制

- `sanitize.toml` 只追加规则、不覆盖内置规则，不自动补特征预检；填写错误只记日志并跳过相应条目。配置修改需重启。
- DSH 规则随上游审核变化可能失效；脱敏文本若涉及工具调用参数中的路径/命令可能改变其语义，复杂配置应先离线测试。
- 临期预测不能逐笔还原发放、消费与过期：同一采样窗口内相抵的金额可能导致花费被低估。

# wild-work v2.11.7

## 手机端界面修复

- 修复「模型列表和费率」在窄屏隐藏每行第二个模型的问题：手机端改为每模型一行，奇数个模型时不显示空格；桌面仍保留双模型布局。
- 主导航在窄屏换行；运行统计的临期表保留完整到期时刻、允许表内横向滚动，摘要换行展示；积分明细表可横向滚动。
- 改善手机端普通弹窗及自定义模型行尾操作按钮的可达性，修复隐藏的帮助气泡撑宽页面。

## QoderCN 积分包到期

- QoderCN 补充积分包到期时间，供临期展示及到期优先的账号排序使用（随本版本一同发布）。

## 验证

- 前端静态检查、Go 构建、vet 与全量单测通过；使用本机 Edge 无头浏览器在 320、375、390、640、720、900px 视口检查布局和模型展示。

# wild-work v2.12.0

## 新渠道：豆包（doubao/*）

- 新增豆包渠道（第 24 条内建）：对话走桌面客户端身份的 `/chat/completion` 工作模式（无需 a_bogus 签名），可选 deepseek / kimi / glm 等 9 个真实模型；模型面完全由静态表提供，上下文窗口不冒充容量。
- 扫码登录：服务端向豆包 passport 申请二维码，手机确认后自动校验（过额度接口）并落盘 Cookie；也支持面板手工粘贴 Cookie。同账号重复添加会提示并更新 Cookie。
- 每日签到（工作模式活动）+ 额度查询（窗口限额口径），接入全局签到时刻与 10 分钟额度刷新；失效账号显示「需重新登录」徽标，重新扫码即可更新。
- 会话焚化：随聊随删——每轮新建会话、全量压平历史，流正常收尾后后台删除豆包侧会话（失败不重试、失败流不焚）。
- 工具调用（文本协议）：上游不支持 OpenAI tools，网关侧将工具清单注入 system prompt、把模型的 `<tool_call>` 输出流转回标准 `tool_calls`；`/v1/models` 不宣告该能力（上游未声明）。弱档/抢答型模型可能不守格式，建议选 kimi-k3 等遵从率已实测的模型。
- 合并后补修 4 个阻塞项（真机探针复现）：工具结果在多轮末位被丢弃 + 用户消息重复、正文前缀在「先说话后出标签」形态下重复下发、流中空闲看门狗与 ctx 取消缺失、流内业务错误未分类导致不换号不冷却。

## 其他

- MiniMax Code 读取积分批次到期时间（credit/details 按批账本），账号参与「最早到期优先」排序（外部贡献）。
- WorkBuddyAI v2 目录端点下线后自动切 /v3/config，模型列表与费率面板自愈（外部贡献）。
- 灵犀正文帧变体 `ppt_outline_text` 按 content 增量承接，长上下文回答不再返回空 content（PR #223）。

## 验证

- go build / vet / 全量单测（55 包）与前端静态检查通过；`dist/wild-work.exe` 本地重建并核对版本号。

# wild-work v2.12.1

## 修复

- CodeArts 多账号互相覆盖（R167，PR #226，外部贡献）：新增第二个华为账号时，登录凭据会被写进第一个账号的文件（refresh_token 是单次轮转票据，覆盖后不可兑回，只能重新授权）。现改为从 refresh_token（JWS）的 user_profile 解出账号级常量 `account_id` 判同：不同账号各自成条，同账号重登只覆盖自己那条（老凭据按自身 refresh_token 现解身份，零迁移）；另有「目标文件属于另一账号则拒绝写盘」护栏。想给同一账号的两套会话分别成条，仍用面板「账号标识」（Label）显式区分。
- 请求级 4xx 错误补日志（R168，PR #227，外部贡献）：内容拦截 / 上下文超限 / 图片无效 / body 不合格 / 上游请求级拒绝这条「不罚号、原样透传」路径此前一行日志都不写，排障只能反查客户端会话。现在透传前记 `platform/uid/model/status/kind/上游原文摘要` 并标注「不罚号、不轮换」；判定、冷却与透传行为零改动。

## 验证

- go build / vet / 全量单测（55 包）与前端静态检查通过；`dist/wild-work.exe` 本地重建并核对版本号。

# wild-work v2.13.0

## 新增

- **ModelScope 双区渠道**（`modelscope/*` 国内站、`modelscopeai/*` 国际站，R165/R166，外部贡献）：粘贴 `ms-` token 多池；魔粒真实额度（余额 + 逐笔流水到期 FIFO，到期清零不再记成「消耗」）、每日魔粒自动领取（三态如实上报）、生图异步任务（submit→轮询，请求内换号，glm 同步受益）；两区 token 不通用、独立池。
- **ChatGPT Web 渠道**（`chatgpt/*`，第 27 条内建，R169，外部贡献）：网页逆向通道（浏览器 TLS 指纹 + sentinel 对抗 + 前缀指纹链多轮续接），纯文本与生图；无工具调用、无额度端点、必须走代理；支持面板粘贴与从 ww3 客户端数据目录一键导入存量凭据。
- **账号页列表视图**（R163/R167，外部贡献）：卡片⇄列表两视图，列表五列拆列（平台徽标列独立、分组行删除），功能按钮集中到汇总条上方。
- **Loomy 瞬时失败原地重试**（R168，外部贡献）：上游 502/503 与快速传输层抖动在渠道客户端内重试（预算 4 次 + 10s 死线），耗尽才透传，不罚号不轮换。
- **千问办公全量模型**（R162，PR #229，外部贡献）：`/api/chat-modes` 动态取 13 款模型（含 DeepSeek/Kimi/GLM/MiniMax），带常用别名映射；SSE 带 usage 末帧的空 delta choices 规范化为 `[]`，修复 New-API 系下游 Claude Code 断连。
- CodeArts 积分账户耗尽（TM.00001050）归 ErrHardCredit（R170，外部贡献）：耗尽的号不再永远「健康」，冷却与降级链正常触发。
- 账号级暂停签到（外部贡献）：多时间点按日去重，单账号可暂停。

## 其他

- 修复本地时间 10:00 后恒红的调度器测试时间依赖断言（外部贡献）。
- 新增依赖：bogdanfinn/tls-client、fhttp（ChatGPT TLS 指纹）及其 fork 传递依赖，二进制体积有所增大。

## 验证

- go build / vet / 全量单测与前端静态检查通过；`dist/wild-work.exe` 本地重建并核对版本号。

# wild-work v2.13.1

## 修复

- ChatGPT Web 代理解析尊重 `NO_PROXY`（R171，PR #234，外部贡献）：显式解析代理时丢失了 `ProxyFromEnvironment` 自带的排除语义，代理环境下 127.0.0.1/localhost 的本地请求/测试全被劫持到代理。现用 `x/net/http/httpproxy` 复刻官方匹配语义（后缀通配、CIDR），代理优先序不变。

## 验证

- go build / vet / 全量单测通过；`dist/wild-work.exe` 本地重建并核对版本号。

# wild-work v2.14.0

## 修复

- **ZCode 渠道恢复可用：跟进上游 4.0.0 版本锁**（R172，PR #237，外部贡献）。2026-11-28 起 zcode 全部模型（两条腿）统一返回「上游返回空响应」——上游自 2026-11-03 起要求版本头 `X-ZCode-App-Version` 与请求体内嵌的身份块文本**同版**：头新于正文回 405/3012，两维都旧则回 **HTTP 200 + 零内容块**的软拒。现已把身份块全量换成官方 4.0.0 文本（cliPrefix 35 + stable 1229 = 1264 字符，sha256 逐字节锁定）、版本兜底抬到 `4.0.0`；`# Environment` / poweredBy / 桌面上下文按 4.0.0 形态移出 `system`，改为消息数组最前面一条独立的 user 轮（`<system-reminder>`）；`system` 仍严格 3 块，调用方 system 只并入末块（R125 不变）。
- 缓存断点按官方 dress 收敛为 **4 个**（`system` 三块 + 最后一条消息的最后一个块）：此前 PR 保留了旧版的「最后一个 tool 打点」，叠加后成为 5 个、越过 Anthropic 的请求级上限且与官方形态不符（参考实现反而主动清除客户端断点）。另有注释与死字段（`envInfo.Cwd/Provider/Model`）清理。

## 验证

- 11 个提示词常量与官方 4.0.0 客户端文本归档逐字比对一致（离线，未打上游）；`TestChatStreamOutboundShape` 锁死「tool 不得带 `cache_control`」「断点总数恰为 4」；变异验证（加回 tool 断点）确认变红。
- go build / vet / 全量单测通过；`dist/wild-work.exe` 本地重建并核对版本号。

# wild-work v2.14.1

## 修复

- **悬空 tool_call 自动修补：上游断流残留不再报废整个会话**（R173，PR #238，外部贡献）。客户端多轮历史里，上游断流会留下残缺的工具调用配对，此后**每一轮**请求都被上游整体拒收（workbuddy `11148 tool_call_sequence_broken`），整个会话报废且**换模型无效**——坏的是历史而不是模型。现网关在转发前修补三种形态：**悬空调用**补一条如实标注「上游中断，结果缺失」的合成结果、**孤儿结果**删除（含重复结果、结果先于声明）、**隔断/乱序**按声明顺序重排到紧跟 assistant 的位置。断流最多损失一步（重试即续），配对完整时零改动零开销。
- 判据实现收敛为**唯一真源** `internal/upstream.RepairToolPairing`（FIFO 顺序感知配对），server 层转发前调用 ⇒ 覆盖**全部**渠道（含完全不走渠道 `PrepareBody` 的自定义渠道）；渠道侧既有的 `repack/cleanup` 降为「id 为空」的兜底并注释分工。同一 id 被两条 assistant 重复声明（断流重试把消息记重）这种形态，集合口径会漏、只有 FIFO 判据能发现。
- 新增设置项 `repair_tool_pairing`（**默认开启**，面板可关、保存即热生效、支持 `WILDWORK_REPAIR_TOOL_PAIRING` 环境变量）。代价已写进面板说明：修补触发即重排消息，上游 prompt cache 前缀失效一次；断流最多损失一步。

## 合入收尾（相对 PR 原样收窄）

- 删除 `internal/server` 里的第四份重复实现（同一请求会被两层用不同判据先后处理）。
- 删除 `humanize11148`：它只接在 2/5 个出口上、且改写上游 ≥400 错误体违反「上游错误原文透传」的既有纪律；可操作性改由修补日志与面板说明承担。
- 删除 `body_log` 下把**完整请求体**写入 `data/ledger/fullbody-last.json` 的逻辑（硬编码路径与真实 ledger 目录无关，且把「上下文摘要（前 200 字）」这个既有诊断开关的爆炸半径放大成整段会话明文落盘）。
- 删除 `ReqRow.InTok` 与 `modelEntry.inTok/outTok`（只在非流式分支赋值、无任何读取点）。

## 验证

- 新增回归 26 例：`internal/upstream`（15 例，含重复声明/其它字段保留/幂等且进渠道侧兜底零改动/预筛性能护栏）、`internal/server`（5 例真实 handler 路径，含开关开·关·热更新三轮）、`internal/config`（4 例，含「显式关闭必须落盘、重载不复活」）、`internal/app`（2 例，写盘+推 syncer+状态回显）。
- 变异验证 7 处全部实测变红（预筛恒真 / 干净历史也重建 / 不补合成结果 / server 不调修补 / 热更新空实现 / 默认关 / app 不推 syncer）。
- `go build` / `go vet` / 全量单测（55 包）与 `scripts/ui-static-check.mjs` 全通过；`dist/wild-work.exe` 本地重建并核对版本号。

# wild-work v2.15.0

## 新增

- **新渠道：DeepAI Code（`deepai/*`，第 28 条）**（R173，合入 fork `jswh/wild-work`）。桌面端网页逆向通道：鉴权头是 `Api-Key`（不是 `Authorization`）、出站身份是桌面端 Node fetch（UA `node`）、并带计费车道常量与机器指纹头。四条入口共用一条落盘通道——**浏览器 PKCE 登录**、**粘贴回调地址**（跨机唯一解）、**粘贴 API Key**（零费用目录校验）、**从本机桌面端导入**；`username` 相同即覆盖既有文件，避免「重登换 Key ⇒ 多出一个账号 ⇒ 日额度被摊薄」。
- **新渠道：TeleAgent（`teleagent/*`，第 29 条）**（R177/R178）。中国电信 TeleAI 超级 Cowork：**浏览器登录自动捕获网页 `operationToken`**（粘贴桌面端 X-Token 作为兜底），对话面要求 X-SuperAgent v1 HMAC 签名，有真实积分明细与每日登录积分。token 与官方桌面端共用，本工具**每 6 小时自动 refresh 并落盘**，官方桌面端同时运行会被轮换顶下线（owner 决议：客户端不管）。
- **账号级出口（每号一个代理）**（R173/R174）。新增 `auth.Auth.Proxy` 与 `POST /api/account/proxy`，当前只对 DeepAI 开放白名单：住宅 IP 到期就地改出口、不用删号重加；解析失败**拒绝直连**并报错，不会悄悄退回直连让你以为在用独立出口。与「设置 → 备用上游通道」（R57）互不复用。
- **账号页渠道显示/隐藏**（R174）。工具栏 `⛭` 逐渠道勾选显隐，可整体隐藏「添加账号」面板；偏好只存 `localStorage`，**不影响后端路由/签到/额度刷新**；汇总条保留「已隐藏 N 渠道」原位入口一键恢复。原「改名」弹层升级为「账号设置（显示名 + 出口）」。

## 改进

- **CodeArts：目录归一化 id 出站回写上游原样 id**（R176）。上游把 `deepseek-v4.1-flash` 的注册 id 换成带日期后缀的 `deepseek-v4.1-flash-1017`，裸名请求回「无权调用该模型」；现动态目录自动记录「归一化 → 原样」映射并静态兜底，出站前回写。
- **CodeArts：出站体归一 `developer` role**。上游 role 白名单不含 developer，收到就丢掉该条并回 `Message role cannot empty`；本渠道不复用 `upstream.PrepareBody`，故在 `buildChatBody` 里显式归一。
- **Loomy：chat 出站补齐官方归因头族**（`ChatId` / `MsgId` / `InvokeOrigin` / `X-Loomy-Request-Purpose`），`ChatId` 按「账号 + 首条 user 文本」稳定派生（同会话多轮不变、跨会话/跨账号隔离），`MsgId` 每次逻辑请求新生成、重试复用；`loomy-version` 升到 `0.9.39`。目录面/积分面改为**只发 token**（与官方客户端一致，去掉 Authorization 双写与 traceparent/loomy-version）。
- **调度：无独立 refresh token 的渠道也能保活**。新增 `provider.CanRefreshToken` 能力判据（`AccessTokenRefresher` 接口），TeleAgent 这类「轮换凭据就是 access token 本身」的渠道可以续期，而 ModelScope 这类**没有续期端点**的粘贴型渠道仍不会被误判成可刷新。

## 合入收尾

- **决议号按 R123 顺延**：原 master 的 R173（悬空 tool_call 修补）→ **R179**；fork 自带的 R173/R174/R175/R176 → **R176/R177/R178/R179**，并同步四处（AGENTS 索引、`docs/决议项.md` 表体、两处范围标记 `R1–R179`、正文自引用与代码注释引用）。新增 R173（DeepAI Code）、R174（渠道显隐 + 账号设置出口）。
- 文档同步：`README.md` 渠道表与计数（27 → 29 条内建）、`docs/渠道接入备忘.md`（DeepAI / TeleAgent 两节、决议引用归位）、`docs/渠道配色规范.md`（29 个渠道，`deepai #134e4a` / `teleagent #1c788c` 两个已知弱邻对已登记）、`AGENTS.md` §3 渠道清单按 R142 显示名字节序重排。
- `scripts/ui-static-check.mjs` 新增场景 1.100（渠道显隐 + 账号设置出口共 10 条断言），锁定「显隐只存 localStorage」「`applyAddAccountVisibility` 是唯一开关点」「点已隐藏 chip 打开设置而非筛选」「出口栏只对白名单渠道渲染」。

## 验证

- `go build ./... && go vet ./...` 全绿；`go test ./...` 85 个包全通过；`node scripts/ui-static-check.mjs` 全通过。
- 新增回归：`internal/deepai` 71 例（头族/机器指纹/形状兜底只重试一次/分类全表 14 行/`/theos` 字符串与负余额/静默锁/`(uid,model)` 短路/流式改写与截断不补 `[DONE]`/出口解析与 NO_PROXY/目录剔除 responses-only）、`internal/teleagent` 19 例（签名向量/分类顺序/JWT/本地模型 400/积分合并与最早到期/签到三态/refresh 轮换）、`internal/login_*` 与 `internal/app` 的登录落盘与重载守卫、`internal/codearts` 的出站 id 与 developer role、`internal/loomy` 的归因头稳定性与作用域、`internal/scheduler` 的 access-only 保活。
- **上游请求纪律（§0.1）**：本版本对上游的实测仅限 fork 作者已记录的单发定性（DeepAI 全部「未实证」项已在决议条目点名；TeleAgent 的签名与 refresh 协议来自参考实现、未抓包），本轮合入**未新增任何真实上游请求**。

# wild-work v2.15.1

## 修复

- **Loomy 短信登录表单改由面板承载（R180，合入 PR #243）**。网关跑在手机 Termux / 远程主机（监听 `0.0.0.0:7863`）时，从另一台电脑打开面板添加 Loomy，点「登录」新标签页必然打不开 —— 旧实现由 `internal/login_loomy` 的 `Start` 用 `net.Listen("tcp","127.0.0.1:0")` 在**网关机**起登录引导页并把 `http://127.0.0.1:<port>/` 当 `auth_url` 回给前端，而 `window.open` 解析出的 `127.0.0.1` 是**用户那台电脑**的环回口，那里没有监听 ⇒ 该渠道整体不可添加；已有账号 14 天到期后也没有重登入口。
  - `Start` 不再监听任何端口、返回值恒为空串（幂等复用同一会话，保留 4 分钟 `flowTTL` 与 R128 的 msgid 服务端持有）；删除 `guide.go`（引导页 HTML + 三个 handler）。
  - 两个动作变成面板端点 `POST /api/login/loomy/send_code`、`POST /api/login/loomy/submit`（走 `guardMux` 继承面板鉴权；msgid 全程只在服务端、**不回给前端**）；新增导出 `SubmitCode(phone, code)` 承载 msgid 三级兜底与 `isCurrent` 守卫。
  - 前端换成面板弹层（手机号 / 验证码 / 获取验证码 60s 倒计时 / 登录 / 取消），并**同时起 `startLoginPoll()`**（账号由后端 `pollLogin` 落盘刷新，不轮询就永远停在「正在保存账号…」）；取消时调 `/api/login/cancel` 收尾。
  - **安全硬闸**：这两个端点会替任何人向任意手机号发短信、试验证码，故「非环回监听 **且** 未设 `admin_password`」⇒ `409` 要求先设密码（手改 `config.json` 能绕过 `SetListen` 的准入，故在端点处再挡一次）。

## 说明

- 本版本为 R180 的补丁发版，无其它行为变更；`AGENTS.md` 索引与 `docs/决议项.md` 范围标记同步为 **R1–R180**。

## 验证

- `go build ./... && go vet ./...` 全绿；`go test ./...`（全部包）全通过；`node scripts/ui-static-check.mjs` 全通过。
- 新增回归：`internal/login_loomy` 12 例（下发失败就地重试 / 提交不传 msgid / 状态不含 msgid 与凭据 / 收尾后提交拒绝且不触上游 / 跨会话 msgid / 无记录本地拒 / 字段变体 / 信封 code 非白名单 / 顶层 msgid / 缺 msgid 报协议 / desc 透传 / 已取消会话不复活）+ `internal/app/loomy_login_api_test.go` 4 例（路由注册 / 非法号码本地拒 / 409 硬闸 / 未登录 401）+ `scripts/ui-static-check.mjs`（不再 `window.open` / 必须起轮询 / 弹层三件套 / 只发手机号+验证码 / 取消通知后端）。
- **上游请求纪律（§0.1）**：本轮合入未新增任何真实上游请求（真机验证为 fork 作者在手机网关上的既有记录）。
# wild-work v2.15.2

## 新增

- **小浣熊：授权链接 + 粘贴回调登录（无桌面环境可用）**（合入 PR #245）。网关跑在 WSL/NAS/docker 等**无桌面环境**时，旧「网页版登录」要拉起网关机的本地浏览器（报"未找到 Edge/Chrome"）而网关机根本没有浏览器。新增路径：面板生成**一次性 state + 授权页 URL** → 用户复制到**任意浏览器实例**打开登录 → 把 `office-raccoon://auth/callback?code=…` 深链（或浏览器 Cookie 里的 `xhx_token`）粘回面板提交。`state` 逐字校验、code 单次有效（识别 `200035` 失效码）、与 A2A 同协议。多账号互不挤登录态（各账号在自选的浏览器实例里各自登录）。
- **小浣熊：CDP 浏览器接管登录（可选自动化路径）**。复用 comate 的 `login.comate_browser_cdp` 配置，经 `cdp.Attach` 接管用户**已在跑**的浏览器开登录页自动捕获 `xhx_token`；`attached` 模式结束只解引用、**绝不杀用户浏览器**。配置了且端口通时前端自动优先走它，否则回落授权链接路径。
- **小浣熊：新手任务（首次电脑端/手机端登录奖励）**。面板 raccoon 账号卡片加「新手任务」按钮，逐条领取首次登录奖励；`granted=false`（早已领过）幂等落定不重复加分。台账**按 uid 分桶**存独立文件 `onboarding-raccoon.json`（旧的全局一份格式读取时自动丢弃，避免把 A 号的领取记录错标到 B 号）。

## 决议变更（owner 决议 2026-12-07）

- **删除 R30/R32 与 §0.2 相关红线**：本项目是逆向渠道集成，不可能完全无风险。原「不模拟 App 登录 / 跨端伪装触发额度发放」（R32）、「不做薅羊毛式自动化」（R30）两条红线**已废止**；此类登录奖励/额度领取自动化可按需实现，**风险由使用者自负**。`docs/决议项.md`、`AGENTS.md` §0.2/§1 索引同步删除，残留引用加注「已废止」。

## 已知限制

- `xhx_token` 有效期约 30 天，过期需重贴（与 A2A 同约束）。
- IAM token 无 refresh 段是正常形态（新版 OIDC）。
- 授权链接 15 分钟 TTL。

## 验证

- `go build ./... && go vet ./...` 全绿；`go test ./...`（全部包）全通过；`node scripts/ui-static-check.mjs` 全通过；前端 `node --check` 通过。
- 新增回归：`internal/login_raccoon`（state 不匹配拒绝且不发兑换请求 / code 失效码 / Bearer 剥离 / `xhx_token` 三形态提取 / 死端点报错可读 / attached 语义锁）、`internal/raccoon`（双端身份头逐字锁 / 台账幂等不打上游 / 按 uid 分桶跨账号隔离 / 坏 JSON 退空 / 旧格式丢弃）。
- 真机验证（fork 作者）：WSL 网关 + Windows 浏览器完成登录、新号领取两条任务入账。
- **上游请求纪律（§0.1）**：本轮合入未新增任何真实上游请求（真机验证为 PR 作者的既有记录）。
# wild-work v2.15.3

## 新增

- **新增 OpenAI Whisper 兼容语音转写端点 `POST /v1/audio/transcriptions`**（合入 PR #248，作者 C3H3-AI）。
  新增可选能力接口 `provider.AudioTranscriber`（与 `ImageGenerator` 同构）；上游走 WorkBuddy 的
  `{billingBase}/agenttool/v1/asr`（multipart 字段 `audio`，Bearer + 账号头族、**不发会话头**），
  用已有 WorkBuddy 账号 token 直接调用、**不消耗积分**。入站兼容 Whisper 字段 `file`/`audio`，
  `model` 前缀决定渠道（省略默认 `workbuddy/workbuddy-asr`），`response_format=text` 返回纯文本，
  25MB 上限；未实现该能力的渠道明确回 400 `invalid_model`（不静默出错）。

## 修复（PR #248 评审补修）

- **账号惩罚缺失**：原实现转写失败只换号不罚号（登录态失效/限流的坏号永远留在池里被反复挑中）。
  补 `penalizeAudio`（与生图 `penalizeImage` 逐项同构）：`ErrSessionDead` → `MarkSessionDead`、
  `ErrSoftRate` → 模型级冷却（走 `softRateCooldown` 解析重置点）、`ErrHardCredit` → 硬冷却、
  `ErrWafBlock/ErrAccountFault` → 软冷却、请求级类别不罚号但仍轮转、传输层错误**不罚号不换号**（R109 口径）。
- **multipart part 头注入**：原实现手写 `Content-Disposition` 直接拼客户端传来的 `filename`
  （含 CR/LF 可注入额外 part 头）。补 `escapeQuotedParam`（丢弃 CR/LF 与控制字符 + 转义 `\` 与 `"`）
  与 `sanitizeHeaderValue`（清 `contentType` 的 CR/LF）。

## 已知限制

- 客户端传的 `language` / `prompt` 被忽略（Whisper 兼容性缺口）。
- 当前仅 WorkBuddy（国内版）实现 ASR，`workbuddyai`（国际版）未实现。
- `r.ParseMultipartForm(32<<20)` 未走 `MaxBytesReader`（与既有 images 路径同款模式）。

## 决策记账（R181）

- 新增决议项 R181（语音转写端点 + 评审补修），`AGENTS.md` 索引/范围标记、`docs/接口参考.md`、
  `README.md` 同步。

## 验证

- `go build ./...`、`go vet ./...` 全绿；`go test ./...` 全通过（Windows 下 `TestCreditAutoRefreshSurvivesFailure`
  偶发 TempDir 清理竞态，单独重跑与 `./internal/app` 整包重跑均通过，属既有 flake）。
- 回归：`internal/upstream/asr_test.go` 6 例 + `internal/server/handler_audio_test.go` 10 例；
  变异验证 2 处（去掉 `penalizeAudio` 调用 / 去掉头转义）均实测变红。
- **上游请求纪律（§0.1）**：本轮合入未新增任何真实上游请求（端到端验证为 PR 作者的既有记录）。

---

# wild-work v2.15.4

> **本版仅提供 Windows amd64、Linux amd64 / arm64 预编译包；暂不提供 macOS 安装包。**
> GitHub 托管 macOS runner 连续多轮未能分配，任务在运行构建步骤之前即被取消。
> macOS 用户请在本机安装 Go 1.25 和 Xcode Command Line Tools，从本版源码自行构建：
> `CGO_ENABLED=1 GOOS=darwin GOARCH=$(go env GOARCH) go build -o wild-work ./cmd/wild-work`。
> 需要 `.app` / `.dmg` 时，再运行 `ARCH=$(go env GOARCH) bash build/macos/build-app.sh`；
> 命令行二进制可直接使用，图形桌面部署请以 `.app` 运行（托盘需要原生 Mach-O 主程序）。

## 新增

- **`/v1/models` 追加语音转写模型 `workbuddy/workbuddy-asr`**（合入 PR #250，作者 C3H3-AI）。
  对「已接入账号 且 上游实现了 `provider.AudioTranscriber`」的渠道（当前仅 workbuddy）
  在模型清单末尾补一条 `workbuddy/workbuddy-asr`，带 `capabilities:["audio_transcription"]` 标记；
  出现条件与其它模型同口径（无账号不出现），不受目录缓存与模型过滤影响；不声明未声明的上下文/输出能力（R49）。

## 评审补修

- `handler_audio.go` 省略 `model` 时的默认值改为复用 `defaultASRModelID` 常量（与 `/v1/models` 条目同源，避免两处字面量漂移）。
- `AGENTS.md` / `docs/决议项.md` 的 R182 回归用例数由 4 修正为 5（补登「模型过滤不摘掉 ASR 条目」）。

## 已知限制

- `capabilities` 仅作为 ASR 条目的用途标记（非 OpenAI 官方字段，其它模型条目统一用 `architecture`）。
- 模型 ID 沿用 `workbuddy-asr`，目前仅 workbuddy 实现语音转写。

## 决策记账（R182）

- 新增决议项 R182（`/v1/models` 追加语音转写模型），文档同步。

## 验证

- `go build ./...`、`go vet ./...`、`go test ./...` 全通过；`node scripts/ui-static-check.mjs` 通过。
- 回归：`internal/server/handler_models_audio_test.go` 5 例。
- **上游请求纪律（§0.1）**：本轮未新增任何真实上游请求。
