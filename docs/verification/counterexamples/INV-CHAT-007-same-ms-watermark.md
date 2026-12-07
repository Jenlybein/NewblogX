# INV-CHAT-007 最小反例：清空会话同毫秒新消息被严格时间水位隐藏

- **不变量 ID**：`INV-CHAT-007`（`chat` 模块，关联 ADR-0018 约束 12 / 13 / 17）
- **状态**：`已证伪`（零 DDL 边界下的过强隐式假设）
- **规约文件**：`docs/verification/tla/chat_dual_channel.tla#PostClearSameMsVisible`
- **对应 Go 代码**：
  - `backend/internal/chat/adapter/mysql/visibility.go`（`applyClearWatermark`：`send_time > (SELECT send_time FROM chat_msg_models WHERE id = clear_before_msg_id)`）
  - `backend/internal/chat/adapter/mysql/chat.go`（`DeleteSessions` 推进 `clear_before_msg_id`；`Send` 恢复软删会话并令 `unread_count` 加 1）
  - `backend/internal/platform/mysql/ddl/schema.sql`（`chat_msg_models.send_time datetime(3)`，毫秒精度）

## 复现命令

```bash
# 先确保已按 scripts/tool-versions.env 安装 tla2tools.jar（node scripts/gates/install.mjs tla），
# 再将 chat_dual_channel.tla 复制到临时目录并配合含 `INVARIANT PostClearSameMsVisible` 的 .cfg 运行 TLC：
java -XX:+UseParallelGC -cp ".cache/blogx-tools/tla/${TLA_VERSION}/tla2tools.jar" tlc2.TLC \
  -workers 1 -seed 1 -fp 0 -cleanup -config cex.cfg chat_dual_channel.tla
```

其中 `cex.cfg`：

```tla
SPECIFICATION Spec
CONSTANTS
    MaxTime = 2
    PageSize = 1
    MaxMsgs = 2
INVARIANTS
    PostClearSameMsVisible
```

## TLC 原始最小反例 Trace（深度 4，173 generated / 116 distinct，exit=12）

```text
Error: Invariant PostClearSameMsVisible is violated.
Error: The behavior up to this point is:
State 1: <Initial predicate>
/\ now = 1
/\ dbMsgs = {}
/\ clearBeforeId = 0
/\ clearCount = 0
/\ sessionDeleted = FALSE
/\ unreadCount = 0
/\ postClearSentIds = {}
/\ postClearStrictIds = {}

State 2: <HttpSendIdempotent line 215 of module chat_dual_channel>
/\ now = 1
/\ dbMsgs = { [ sender |-> "alice", sendTime |-> 1, id |-> 109, receiver |-> "bob", status |-> "sent" ] }
/\ clearBeforeId = 0
/\ sessionDeleted = FALSE
/\ unreadCount = 1

State 3: <ClearSession line 337 of module chat_dual_channel>
/\ now = 1
/\ dbMsgs = { [ sender |-> "alice", sendTime |-> 1, id |-> 109, receiver |-> "bob", status |-> "sent" ] }
/\ clearBeforeId = 109
/\ clearCount = 1
/\ sessionDeleted = TRUE
/\ unreadCount = 0

State 4: <HttpSendIdempotent line 215 of module chat_dual_channel>
/\ now = 1
/\ dbMsgs = {
     [ sender |-> "alice", sendTime |-> 1, id |-> 109, receiver |-> "bob", status |-> "sent" ],
     [ sender |-> "bob",   sendTime |-> 1, id |-> 105, receiver |-> "alice", status |-> "sent" ]
   }
/\ clearBeforeId = 109
/\ sessionDeleted = FALSE
/\ unreadCount = 0
/\ postClearSentIds = {105}
/\ postClearStrictIds = {}
```

## 同理影响（对端同毫秒发送）

若 State 4 由 `"alice"` 以 `"k_low"`（派生主键 `102 < 109`）在**同一 `datetime(3)` 毫秒 `now = 1`** 发送给 `"bob"`：

1. `Send` 恢复 Bob 会话并将 `unread_count` 增至 `1`（且 `last_msg_content` 展示新消息摘要）；
2. `ListMessages` 使用 `send_time > watermark.send_time`（`1 > 1` 为假），返回空列表；
3. `MarkReadSession` 复用同一 `visibilityScope`，命中 `0` 行，`unread_count` 暂留 `1`；
4. 30 分钟 `ReconcileChatUnread` 按同一 `visibilityScope.unread()` 覆盖写回 `0`（四读面恢复一致，但该条同毫秒消息在 Bob 侧列表持续不可见）。

## 根因与处置结论

在 ADR-0018 零 DDL 约束（A1：禁止给 `chat_msg_models` / `chat_session_models` 加单调序号列）且幂等派生主键落在非单调 FNV-1a 号段 `[2^62, 2^63)` 的前提下，仅凭 `(send_time, id)` **在数学上无法区分**「清空前同毫秒写入的 `id=102`」与「清空后同毫秒写入的 `id=102`」。

- **规约修订**：`INV-CHAT-005`（`ClearWatermarkTimeBased`）显式声明前提假设「清空后新消息的 `send_time` 严格晚于水位消息的 `datetime(3)` 毫秒」，该假设下由 TLC 穷举证明 0 违例。
- **是否当期改代码**：属于亚毫秒级零 DDL 权衡（不构成越权、数据损坏或安全泄露）；若未来产品要求消除该 1ms 窗口，需另开 ADR 评估「在 `Send` 事务内将 `send_time` 钳至 `> watermark.send_time`（+1ms）」或新增单调序号列。
