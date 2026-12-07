# INV-PURE-002 最小反例：`ai.scene_skills` 删除默认键在重启深度合并后复活

- **不变量 ID**：`INV-PURE-002`（`platform/config` 模块，关联 ADR-0020 / `GLOSSARY.md`「深度合并」）
- **状态**：`已证伪`（JSON 递归合并契约下的结构性边界）
- **对应 Go 代码与默认配置**：
  - `backend/internal/platform/config/merge.go:69-88`（`mergeMaps`：两边同为 `map[string]any` 时递归合并，缺键保留 `base` 默认值，`null` 不覆盖）
  - `backend/config/site_default_settings.yaml:200-212`（`ai.scene_skills` 预置 3 个默认键：`search_answer`、`moderation`、`scoring`；对照同文件 `L215-216` 对 `ai.profiles` 的注释：「只内置不可删除的 default 档位……避免重启合并复活已删档位」）
  - `backend/internal/platform/config/runtime_invariants_test.go`（`TestMergeMaps_AlgebraAndSceneSkillsResurrection` 可执行复现用例）

## 最小可复现反例

设默认值：
```json
{
  "scene_skills": {
    "search_answer": ["jelly-voice"],
    "moderation": ["moderation"]
  }
}
```
管理员在运行期删除 `search_answer` 键并落库：
```json
{
  "scene_skills": {
    "moderation": ["moderation"]
  }
}
```
进程重启执行 `decodeSection(SectionAI, defaults, payloads)`：
- `baseMap["scene_skills"]` 与 `override["scene_skills"]` 均为 `map[string]any`；
- `mergeMaps` 递归合并后，未出现在 `override` 中的 `"search_answer"` 从 `baseMap` 复制回结果；
- 重启后 `got.SceneSkills["search_answer"] == ["jelly-voice"]`（已删键复活）。

若改写为显式空数组：
```json
{
  "scene_skills": {
    "search_answer": [],
    "moderation": ["moderation"]
  }
}
```
因 `mergeMaps` 对数组执行**整体替换**（规则 3），重启后 `got.SceneSkills["search_answer"]` 保持 `[]`。

## 复现命令

```bash
cd backend && go test -count=1 -v ./internal/platform/config/... -run TestMergeMaps_AlgebraAndSceneSkillsResurrection
```

## 根因与处置结论

在无 schema 元数据的 JSON 往返模型中，固定字段结构体（如 `conf.Site.Login`，缺键必须用默认值补齐以实现「新增字段零迁移」）与动态键值映射（如 `map[string][]string` 的 `ai.scene_skills`）均序列化为 JSON object `map[string]any`。取消 `mergeMaps` 对象递归会破坏 `深度合并` 核心契约与 `TestDecodeSection_嵌套结构逐字段合并`；删除 `site_default_settings.yaml` 中的 `search_answer` 默认值则会违背 `TestDefaultSettingsYaml_搜索回答绑定捏捏的口径skill`。

- **当前处置**：保留 `mergeMaps` 既定契约，登记为 `已证伪`；运营需摘除默认场景 skill 时应写入**空数组 `[]`**（而非删除 map 键）。若未来需要支持真删默认 map 键，须在 `decodeSection` 引入显式「整表替换路径白名单」或将默认值改由首次补种（`seedMissing`）提供而非每次重启合并。
