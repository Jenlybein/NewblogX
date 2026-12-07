import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

import type { SiteSidebarCardItem } from "~/types/api";
import { sidebarCardViews, type SidebarCardView } from "~/utils/sidebarCards";

const SIDEBAR_CARDS_RENDER_CONTRACT = JSON.parse(
  readFileSync(join(process.cwd(), "../scripts/fixtures/sidebar-cards-contract.json"), "utf8"),
) as { cards: SiteSidebarCardItem[]; expected: SidebarCardView[] };

/**
 * 读者站一侧的跨端渲染契约用例。
 *
 * 表格在 `scripts/fixtures/sidebar-cards-contract.json`，后台预览那一侧读取同一份纯 JSON 夹具断言，
 * 避免后台跨包 import 读者站源码。这里钉住读者站的出口 `sidebarCardViews`：
 * 种类分派、标题回退、排序、权重、合集文案、空数据隐藏、未知种类忽略。
 */
describe("右栏渲染模型：读者站出口与跨端契约表逐项相等", () => {
  it("同一份卡片数据经 sidebarCardViews 得到的模型与契约表完全一致", () => {
    expect(sidebarCardViews(SIDEBAR_CARDS_RENDER_CONTRACT.cards)).toEqual(
      SIDEBAR_CARDS_RENDER_CONTRACT.expected,
    );
  });
});
