# ADR-0002：垂直模块切分、能力接口与合成根

- 状态：已交付
- 日期：2026-10（v1 归档期；已合并原 ADR-0001 能力接口决策）
- 来源：v1 归档期决策

## 背景与问题

原先采用水平切分（`api/` 170 包、`service/` 170 包、`repository/` 8 包、`models/` 48 文件），业务逻辑全压在 handler 上，且曾用 32 个 `type Deps struct` 装箱传递 `*gorm.DB`（本质上是 Service Locator）。**"每层都均匀有内容"与"`Deps` 等于依赖注入"两个假设均已被证伪。**

## 决策

1. **垂直切分**：每个业务模块自包含 `domain / app / adapter` 三段；`adapter` 合并 http 与 store，用文件粒度控制规模（`http.go` < 500 行、`mysql.go` < 800 行）。
2. **用窄能力接口取代 `Deps` 装箱**：handler/service 构造函数只接收消费方定义的窄接口（每接口 1–3 个方法），`Deps` 结构体全部删除并由 `archcheck` 禁止新增。
3. **合成根唯一**：`cmd/server/main.go`（与 `backend/app` 装配层）是唯一构造跨模块具体适配器并连线的地方；模块自身私有 adapter 由模块装配入口构造（无包级可变状态）。
4. **跨模块协作三条规则**：

| 需求 | 做法 | 禁止 |
| --- | --- | --- |
| 读别的模块数据 | 消费方定义窄接口（如 `ArticleGate`） | import 别的模块 domain |
| 被通知 | 发领域事件（outbox） | 直接调别的模块 service |
| 共享值对象 | 放 `internal/kernel` | 把业务实体放 kernel |

## 理由与已否决方案

改动局部化在 `internal/<module>/` 内，包数从 300+ 降到 36；窄能力接口真正限制调用面（拿不到 `*gorm.DB` 就无法跨表写 SQL），测试也无需构造庞大结构体。

已否决：保持水平切分补空、仅给 `Deps` 瘦身（仍含 `*gorm.DB`）、引入 wire/dig（12 个模块手写装配 ~150 行更清晰）、完整 DDD 限界上下文与防腐层（过度设计）。

## 代价 / 不做什么

- 目录认知成本与跨模块窄接口/mapper 样板增加；
- 构造函数参数变长（显式窄参数，不打包 `Deps`）；
- `article` 数据被多模块只读使用时，由各消费方分别定义最小端口。

## 当前生效约束

1. 依赖单向 `adapter → app → domain`，模块间零 import；
2. 禁止新增 `type Deps struct`（R2 管跨模块依赖打包，不禁止模块内部 unexported 私有协作者类型）；
3. `*gorm.DB` 只能出现在 `*/adapter/` 与 `platform/mysql/`，其余层出现数为 0；
4. 端口接口必须定义在使用方包内，实现方不得反向定义；
5. `internal/kernel` 只放 ID、分页、错误，不得放业务实体；
6. 全部模块处理器以 `router.Handlers` 显式参数传入路由树，路由包不持有包级处理器变量与 `SetXxxHandler`。

## 相关代码与文档

- 代码：[cmd/server/main.go](../../backend/cmd/server/main.go) · [backend/internal/article](../../backend/internal/article) · [backend/internal/kernel](../../backend/internal/kernel) · [tools/archcheck/rules.go](../../backend/tools/archcheck/rules.go)
- 文档：[架构总纲](../architecture/overview.md) · [治理 §二](../architecture/governance.md)
