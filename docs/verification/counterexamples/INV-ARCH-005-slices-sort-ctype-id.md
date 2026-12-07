# INV-ARCH-005 最小反例：`slices.Sort([]ctype.ID)` 经泛型 `cmp.Ordered` 绕过直接比较符

- **不变量 ID**：`INV-ARCH-005`（`platform/es/articlesync` × `tools/archcheck`，关联硬约束 A3）
- **状态**：`已证伪`（静态守卫 R13 覆盖 `< / <= / > / >=` 后识别出的残余泛型排序缺口）
- **对应 Go 代码**：
  - `backend/internal/platform/es/articlesync/article_sync_load.go:136`（`slices.Sort(articleIDs)`，`articleIDs` 类型 `[]ctype.ID`）
  - `backend/internal/platform/es/articlesync/article_sync_load.go:169`（`slices.Sort(result)`，`result` 类型 `[]ctype.ID`）
  - `backend/internal/platform/es/articlesync/article_sync_update.go:52`（`slices.Sort(articleIDs)`，`articleIDs` 类型 `[]ctype.ID`）

## 最小反例

`ctype.ID` 底层类型为 `string`，因此满足 Go 标准库泛型约束 `cmp.Ordered`（`~string`）。调用：

```go
ids := []ctype.ID{ctype.NewID(10), ctype.NewID(9)}
slices.Sort(ids)
// 结果为 ["10", "9"]，而非数值升序 ["9", "10"]！
```

虽然源码中未出现 `< / <= / > / >=` 二元表达式（故不触发 R13），但标准库 `slices.Sort` 内部执行 `~string` 字典序比较。

## 影响与处置结论

- 上述 3 处当前仅用于 ES 同步批次内的去重与确定性遍历顺序（不影响对外分页水位或权限）；但在非等长十进制 ID（如测试小 ID `9` vs `10` 或未来跨位数雪花 ID）下顺序与数值升序相反。
- **当前范围**：`backend/internal/platform/es/articlesync/` 不在 T6 #566 disjoint module ownership 内；已登记为 `已证伪`。
- **后续建议**：将 3 处改为 `slices.SortFunc(ids, func(a, b ctype.ID) int { return cmp.Compare(a.Uint64(), b.Uint64()) })`，并扩展 `archcheck` R13 拦截 `slices.{Sort,Min,Max,IsSorted,BinarySearch}` 与 `cmp.{Compare,Less}` 实例化为 `ctype.ID` 的调用。
