/**
 * 内容过滤页的未保存改动计数（纯函数）。
 *
 * 词表与白名单的保存归属已经统一收口到 `runtimeConfigOwnership.ts`，
 * 这里只保留两页的脏标记计算，保持单职责。
 */
import type { ContentFilterWord } from '~/types/api'

/**
 * 词表的未保存改动数：新增 + 删除 + 档位/类目被改动的条目数。
 *
 * 按"条"而不是按"字段"计：一条词同时改了档位和类目也只算一条。
 */
export function countWordTableChanges(
  baseline: readonly ContentFilterWord[],
  next: readonly ContentFilterWord[],
): number {
  const before = new Map(baseline.map((entry) => [entry.word.toLowerCase(), entry]))
  const after = new Map(next.map((entry) => [entry.word.toLowerCase(), entry]))

  let changes = 0
  for (const [key, entry] of after) {
    const previous = before.get(key)
    if (!previous || previous.tier !== entry.tier || previous.category !== entry.category) {
      changes += 1
    }
  }
  for (const key of before.keys()) {
    if (!after.has(key)) changes += 1
  }
  return changes
}

/** 白名单（词/短语）的未保存改动数：新增 + 删除条数（大小写不敏感去重）。 */
export function countTagChanges(
  baseline: readonly string[] | undefined,
  next: readonly string[],
): number {
  const before = new Set((baseline ?? []).map((item) => item.toLowerCase()))
  const after = new Set(next.map((item) => item.toLowerCase()))

  let changes = 0
  for (const key of after) {
    if (!before.has(key)) changes += 1
  }
  for (const key of before) {
    if (!after.has(key)) changes += 1
  }
  return changes
}
