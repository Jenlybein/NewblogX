import { describe, expect, it } from "vitest";
import {
  buildAiConversationPrompt,
  classifyAgentStreamEnvelopeError,
  parseAgentSseBlock,
  parseAiSseDataBlock,
  resolveAiRequestUrl,
} from "~/services/ai";

describe("ai service helpers", () => {
  it("returns the latest input directly when there is no history", () => {
    expect(buildAiConversationPrompt([], "  帮我找 Nuxt 文章  ")).toBe("帮我找 Nuxt 文章");
  });

  it("builds a compact transcript prompt when recent history exists", () => {
    const prompt = buildAiConversationPrompt(
      [
        { role: "user", content: "第一问" },
        { role: "assistant", content: "第一答" },
        { role: "user", content: "第二问" },
      ],
      "继续展开说说",
    );

    expect(prompt).toContain("用户：第一问");
    expect(prompt).toContain("助手：第一答");
    expect(prompt).toContain("用户：第二问");
    expect(prompt).toContain("用户：继续展开说说");
  });

  it("parses ai sse data blocks into API envelopes", () => {
    const payload = parseAiSseDataBlock('event: message\ndata: {"code":0,"data":{"content":"你好"},"msg":"成功"}');

    expect(payload).toEqual({
      code: 0,
      data: {
        content: "你好",
      },
      msg: "成功",
    });
  });

  it("returns null for empty sse blocks", () => {
    expect(parseAiSseDataBlock("event: message")).toBeNull();
  });

  it("deduplicates api prefixes when resolving ai request urls", () => {
    expect(resolveAiRequestUrl("/api", "/api/ai/search/llm")).toBe("/api/ai/search/llm");
    expect(resolveAiRequestUrl("/edge", "/api/ai/search/llm")).toBe("/edge/api/ai/search/llm");
    expect(resolveAiRequestUrl("/edge/api", "/api/ai/search/llm")).toBe("/edge/api/ai/search/llm");
  });

  it("classifies agent stream envelope errors strictly by structured code/status, not Chinese substrings", () => {
    expect(
      classifyAgentStreamEnvelopeError({ code: 1003, msg: "custom text", data: {} }).kind,
    ).toBe("auth");
    expect(
      classifyAgentStreamEnvelopeError({ code: 1001, msg: "anything", data: {} }, 200, "ai.run_not_found").kind,
    ).toBe("expired");
    expect(
      classifyAgentStreamEnvelopeError({ code: 1001, msg: "anything", data: {} }, 200, "ai.run_forbidden").kind,
    ).toBe("forbidden");
    expect(
      classifyAgentStreamEnvelopeError({ code: 1002, msg: "anything", data: {} }, 200, "ai.daily_limit_exceeded").kind,
    ).toBe("quota");
    expect(
      classifyAgentStreamEnvelopeError({ code: 1002, msg: "anything", data: {} }, 200, "ai.timeout").kind,
    ).toBe("timeout");
    expect(
      classifyAgentStreamEnvelopeError({ code: 1001, msg: "请先登录已过期无权", data: {} }).kind,
    ).toBe("generic");
  });

  it("parses replay flag on agent SSE frames", () => {
    const ev = parseAgentSseBlock(
      'id: 100-2\nevent: ui_action\ndata: {"id":"100-2","type":"ui_action","replay":true,"data":{"action":"set_theme"}}',
    );
    expect(ev).toEqual({
      id: "100-2",
      type: "ui_action",
      replay: true,
      data: { action: "set_theme" },
    });
  });
});
