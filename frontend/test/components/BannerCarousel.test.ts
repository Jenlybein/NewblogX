import { mount } from "@vue/test-utils";
import { defineComponent, h, nextTick } from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import BannerCarousel from "~/components/article/BannerCarousel.vue";

const NuxtLinkStub = defineComponent({
  props: { to: { default: "" } },
  setup: (_props, { slots }) => () => h("a", slots.default?.()),
});

const banners = [
  { id: "b1", cover: "https://image.example.com/b1.png", abstract: "第一张" },
  { id: "b2", cover: "https://image.example.com/b2.png", abstract: "第二张" },
  { id: "b3", cover: "https://image.example.com/b3.png", abstract: "第三张" },
];

describe("BannerCarousel：首屏封面媒体层（底图 + 底部渐黑 + 降级态）", () => {
  it("有轮播时渲染第一张，切换点有 44px 触控区与 aria 文案", () => {
    const wrapper = mount(BannerCarousel, {
      props: { banners: banners as never },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");
    expect(wrapper.get(".banner-stage img").attributes("alt")).toContain("首页轮播图 1");
    expect(wrapper.findAll(".banner-dot")).toHaveLength(3);
    expect(wrapper.get(".banner-dot").attributes("aria-label")).toContain("第 1 张");
    expect(wrapper.get(".banner-dot.is-active").attributes("aria-current")).toBe("true");
  });

  it("点击第 3 个点切换图片", async () => {
    const wrapper = mount(BannerCarousel, {
      props: { banners: banners as never },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    await wrapper.findAll(".banner-dot")[2]?.trigger("click");
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b3.png");
  });

  it("只有 1 张时不渲染控件（没有可轮播的内容就不该出现箭头/圆点）", () => {
    const wrapper = mount(BannerCarousel, {
      props: { banners: banners.slice(0, 1) as never },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    expect(wrapper.findAll(".banner-dot")).toHaveLength(0);
    expect(wrapper.find(".banner-controls").exists()).toBe(false);
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");
  });

  it("单张带标题时挂 is-single：把少掉的控件行高度补回来（标题才不会掉到最下沿）", () => {
    const wrapper = mount(BannerCarousel, {
      props: {
        banners: [{ id: "s1", cover: "https://image.example.com/s1.png", title: "只有一张" }] as never,
      },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    // 控件仍然不渲染（单张没有可操作对象），但渐黑区要按有多控件时的高度排。
    expect(wrapper.find(".banner-controls").exists()).toBe(false);
    expect(wrapper.get(".banner-veil").classes()).toContain("is-single");
  });

  it("单张但没有标题时不挂 is-single：那会变成一条空的压暗带", () => {
    const wrapper = mount(BannerCarousel, {
      props: {
        banners: [{ id: "s2", cover: "https://image.example.com/s2.png", title: "" }] as never,
      },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    expect(wrapper.get(".banner-veil").classes()).toContain("is-titleless");
    expect(wrapper.get(".banner-veil").classes()).not.toContain("is-single");
  });

  it("≥2 张才渲染控件，且控件住在底部渐黑区里（不再是一颗玻璃胶囊）", () => {
    const wrapper = mount(BannerCarousel, {
      props: { banners: banners.slice(0, 2) as never },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    expect(wrapper.findAll(".banner-dot")).toHaveLength(2);
    expect(wrapper.findAll(".banner-arrow")).toHaveLength(2);
    // 控件是渐黑区的内容，不是并列的浮层。
    expect(wrapper.get(".banner-veil").find(".banner-controls").exists()).toBe(true);
    // 控件不再单独铺一块玻璃底：它就是渐黑区里的一行。
    expect(wrapper.get(".banner-controls").classes()).not.toContain("glass-thin");
  });

  it("图片加载失败切到失败态，切到下一张时恢复", async () => {
    const wrapper = mount(BannerCarousel, {
      props: { banners: banners.slice(0, 2) as never },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    await wrapper.get(".banner-photo__img").trigger("error");
    expect(wrapper.get(".banner-photo").classes()).toContain("is-failed");

    await wrapper.findAll(".banner-dot")[1]?.trigger("click");
    expect(wrapper.get(".banner-photo").classes()).not.toContain("is-failed");
  });

  it("视差只挂在外层容器：图片层不带任何取景行内样式（#204）", () => {
    const wrapper = mount(BannerCarousel, {
      props: {
        banners: banners.slice(0, 1) as never,
        photoStyle: { transform: "translateY(6px)" },
      },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    const parallaxLayer = wrapper.get(".banner-photo").attributes("style") ?? "";
    const imageLayer = wrapper.get(".banner-photo__img");

    // 视差（首屏编排传进来的 photoStyle）只在外层；图片固定铺满、居中，不再有
    // 焦点/缩放的行内样式（object-fit / object-position 由 CSS 承担）。
    expect(parallaxLayer).toContain("translateY(6px)");
    expect(imageLayer.attributes("style")).toBeUndefined();
  });

  it("历史封面（没有定形过）同样按居中兜底：图片层无行内样式、alt 语义完整", () => {
    const wrapper = mount(BannerCarousel, {
      props: { banners: banners.slice(0, 1) as never },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    const image = wrapper.get(".banner-photo__img");
    expect(image.attributes("style")).toBeUndefined();
    expect(image.attributes("alt")).toContain("首页轮播图 1");
  });

  it("空轮播：降级为统一空态（不是空白/报错）", () => {
    const wrapper = mount(BannerCarousel, {
      props: { banners: [] },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    expect(wrapper.get(".empty-state").text()).toContain("暂无轮播内容");
    expect(wrapper.find(".banner-stage").exists()).toBe(false);
  });

  it("异步加载中：空态标记 pending", () => {
    const wrapper = mount(BannerCarousel, {
      props: { banners: [], pending: true },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    expect(wrapper.get("[data-empty-state='true']").attributes("data-state")).toBe("pending");
  });
});

describe("BannerCarousel：轮播标题（纯文本、可空）", () => {
  const titled = [
    { id: "t1", cover: "https://image.example.com/t1.png", title: "春季上新" },
    { id: "t2", cover: "https://image.example.com/t2.png", title: "" },
    { id: "t3", cover: "https://image.example.com/t3.png", title: "第三张的标题" },
  ];

  it("有标题时在渐黑区里把标题渲染出来", () => {
    const wrapper = mount(BannerCarousel, {
      props: { banners: titled.slice(0, 1) as never },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    const title = wrapper.get(".banner-title");
    expect(title.text()).toBe("春季上新");
    // 标题与控件同住底部渐黑区：它是渐黑区的内容，不是叠在图上另起的一层。
    expect(wrapper.get(".banner-veil").find(".banner-title").exists()).toBe(true);
  });

  it("没有标题（空串）时不渲染文字区，不留一块空标题带", () => {
    const wrapper = mount(BannerCarousel, {
      props: { banners: titled.slice(1, 2) as never },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    expect(wrapper.find(".banner-title").exists()).toBe(false);
  });

  it("切换轮播时标题跟着换；切到无标题的一张就不渲染文字区", async () => {
    const wrapper = mount(BannerCarousel, {
      props: { banners: titled as never },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });
    expect(wrapper.get(".banner-title").text()).toBe("春季上新");

    await wrapper.findAll(".banner-dot")[1]?.trigger("click");
    expect(wrapper.find(".banner-title").exists()).toBe(false);

    await wrapper.findAll(".banner-dot")[2]?.trigger("click");
    expect(wrapper.get(".banner-title").text()).toBe("第三张的标题");
  });

  it("标题里含 HTML 标签时按纯文本显示（不被解析成 DOM）", () => {
    const wrapper = mount(BannerCarousel, {
      props: {
        banners: [{ id: "x", cover: "https://image.example.com/x.png", title: "<b>粗体</b> & <i>斜体</i>" }] as never,
      },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    const title = wrapper.get(".banner-title");
    expect(title.text()).toBe("<b>粗体</b> & <i>斜体</i>");
    // 标签没有被解析成元素：文字区里没有任何 b/i 子节点。
    expect(title.find("b").exists()).toBe(false);
    expect(title.find("i").exists()).toBe(false);
  });
});

/**
 * 自动轮播。
 *
 * 用假定时器把"等 6 秒"压成一次推进；判据只看"图有没有换"，
 * 不依赖实现里的具体 setInterval 句柄。
 */
describe("BannerCarousel：自动轮播", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  function mountWith(interval: number, list = banners) {
    return mount(BannerCarousel, {
      props: { banners: list as never, autoPlayInterval: interval },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });
  }

  it("到点自动切到下一张，并且循环回第一张", async () => {
    const wrapper = mountWith(6000);

    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");
    await vi.advanceTimersByTimeAsync(6000);
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b2.png");

    await vi.advanceTimersByTimeAsync(12000);
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");

    wrapper.unmount();
  });

  it("只有一张时不自动轮播", async () => {
    const wrapper = mountWith(6000, banners.slice(0, 1));

    await vi.advanceTimersByTimeAsync(30000);
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");

    wrapper.unmount();
  });

  it("指针停在上面时暂停，移开后恢复", async () => {
    const wrapper = mountWith(6000);
    const root = wrapper.get(".banner-stage");

    await root.trigger("mouseenter");
    await vi.advanceTimersByTimeAsync(20000);
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");

    await root.trigger("mouseleave");
    await vi.advanceTimersByTimeAsync(6000);
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b2.png");

    wrapper.unmount();
  });

  it("键盘焦点进入时暂停，移出后恢复（焦点路径与悬停同一口径）", async () => {
    const wrapper = mountWith(6000);
    const root = wrapper.get(".banner-stage");

    await root.trigger("focusin");
    await vi.advanceTimersByTimeAsync(20000);
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");

    await root.trigger("focusout");
    await vi.advanceTimersByTimeAsync(6000);
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b2.png");

    wrapper.unmount();
  });

  it("标签页切到后台时暂停，回到前台后重新计时", async () => {
    const wrapper = mountWith(6000);
    let visibility: DocumentVisibilityState = "hidden";
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      get: () => visibility,
    });

    try {
      document.dispatchEvent(new Event("visibilitychange"));
      await vi.advanceTimersByTimeAsync(20000);
      expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");

      visibility = "visible";
      document.dispatchEvent(new Event("visibilitychange"));
      await vi.advanceTimersByTimeAsync(6000);
      expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b2.png");
    } finally {
      Reflect.deleteProperty(document, "visibilityState");
      wrapper.unmount();
    }
  });

  it("手动点过圆点后重新计时：不会紧接着又被自动切走", async () => {
    const wrapper = mountWith(6000);

    await vi.advanceTimersByTimeAsync(5000);
    await wrapper.findAll(".banner-dot")[2]?.trigger("click");
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b3.png");

    // 只过 2 秒（原本 5+2 会到 7 秒触发），不应被切走。
    await vi.advanceTimersByTimeAsync(2000);
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b3.png");

    wrapper.unmount();
  });

  it("间隔 ≤ 0 时关闭自动轮播（显式静态展示）", async () => {
    const wrapper = mountWith(0);

    await vi.advanceTimersByTimeAsync(30000);
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");

    wrapper.unmount();
  });
});

/**
 * 换图交叉淡入（#432）。
 *
 * 只钉 DOM 契约：换图瞬间新旧两帧同存（新帧在前、旧帧挂 `is-leaving` 淡出），
 * 过渡结束后旧帧被卸载。不钉像素、不钉过渡曲线实现。
 */
describe("BannerCarousel：换图交叉淡入", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  function mountStatic() {
    return mount(BannerCarousel, {
      props: { banners: banners as never, autoPlayInterval: 0 },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });
  }

  it("换图时新图出现、旧图以出场契约淡出，160ms 后旧帧卸载", async () => {
    const wrapper = mountStatic();

    await wrapper.findAll(".banner-dot")[1]?.trigger("click");

    const frames = wrapper.findAll(".banner-photo");
    expect(frames, "换图瞬间新旧两帧同存").toHaveLength(2);
    // 新帧在 DOM 前部（叠在旧帧之上由它承载可见画面），旧帧标记出场。
    expect(frames[0]!.get("img").attributes("src")).toContain("b2.png");
    expect(frames[0]!.classes()).not.toContain("is-leaving");
    expect(frames[1]!.get("img").attributes("src")).toContain("b1.png");
    expect(frames[1]!.classes()).toContain("is-leaving");

    // 交叉淡入是 160ms：差 1ms 旧帧还在，到点才卸载。
    await vi.advanceTimersByTimeAsync(159);
    expect(wrapper.findAll(".banner-photo")).toHaveLength(2);

    await vi.advanceTimersByTimeAsync(1);
    expect(wrapper.findAll(".banner-photo")).toHaveLength(1);
    expect(wrapper.get(".banner-photo img").attributes("src")).toContain("b2.png");
  });

  it("过渡中途反向切换：回到旧图时它仍是当前帧，旧图淡出后只剩一张", async () => {
    const wrapper = mountStatic();

    await wrapper.findAll(".banner-dot")[1]?.trigger("click");
    // 80ms 后（还没到 160ms）切回第 1 张。
    await vi.advanceTimersByTimeAsync(80);
    await wrapper.findAll(".banner-dot")[0]?.trigger("click");

    expect(wrapper.get(".banner-photo img").attributes("src")).toContain("b1.png");

    await vi.advanceTimersByTimeAsync(160);
    expect(wrapper.findAll(".banner-photo")).toHaveLength(1);
    expect(wrapper.get(".banner-photo img").attributes("src")).toContain("b1.png");
  });

  it("减少动态：换图直接切，不留出场帧", async () => {
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: query.includes("prefers-reduced-motion"),
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }));

    const wrapper = mountStatic();

    await wrapper.findAll(".banner-dot")[1]?.trigger("click");

    expect(wrapper.findAll(".banner-photo")).toHaveLength(1);
    expect(wrapper.get(".banner-photo img").attributes("src")).toContain("b2.png");
  });
});

/**
 * 播放 / 暂停控件（#432）。
 *
 * 读者能显式让轮播停下来：暂停期间不自动翻页、指针移开或标签页切回也不恢复；
 * 按钮的 aria 文案随状态在「暂停轮播 / 继续轮播」之间切换。
 */
describe("BannerCarousel：播放/暂停控件", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  function mountPlaying(interval = 6000) {
    return mount(BannerCarousel, {
      props: { banners: banners as never, autoPlayInterval: interval },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });
  }

  it("默认播放（标签为「暂停轮播」）；点击后暂停、不再自动翻页，再点恢复", async () => {
    const wrapper = mountPlaying();
    // 水合安全：`userPaused` 初始 true（按钮先显示「继续轮播」），挂载后非 reduce
    // 才切回默认播放；等一次 nextTick 让初始渲染的更新落盘。
    await nextTick();

    expect(wrapper.get(".banner-playback").attributes("aria-label")).toBe("暂停轮播");

    await wrapper.get(".banner-playback").trigger("click");
    expect(wrapper.get(".banner-playback").attributes("aria-label")).toBe("继续轮播");

    await vi.advanceTimersByTimeAsync(18000);
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");

    await wrapper.get(".banner-playback").trigger("click");
    expect(wrapper.get(".banner-playback").attributes("aria-label")).toBe("暂停轮播");

    await vi.advanceTimersByTimeAsync(6000);
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b2.png");

    wrapper.unmount();
  });

  it("暂停是显式的：指针移开不会把它偷偷恢复", async () => {
    const wrapper = mountPlaying();
    const root = wrapper.get(".banner-stage");

    await wrapper.get(".banner-playback").trigger("click");
    await vi.advanceTimersByTimeAsync(6000);
    await root.trigger("mouseleave");
    await vi.advanceTimersByTimeAsync(18000);

    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");

    wrapper.unmount();
  });

  it("暂停期间手动切换仍生效，但不会因此重新开始自动翻页", async () => {
    const wrapper = mountPlaying();

    await wrapper.get(".banner-playback").trigger("click");
    await wrapper.findAll(".banner-dot")[2]?.trigger("click");
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b3.png");

    await vi.advanceTimersByTimeAsync(18000);
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b3.png");

    wrapper.unmount();
  });

  it("减少动态：播放按钮禁用并说明原因，点击不改变暂停态、不排定时器", async () => {
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: query.includes("prefers-reduced-motion"),
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }));

    const wrapper = mountPlaying();
    await nextTick();

    // 默认暂停：30 秒都不换图。
    await vi.advanceTimersByTimeAsync(30000);
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");

    // spec 432：控件行提供播放/暂停切换 —— 减少动态下控件仍在，但禁用。
    const playback = wrapper.get(".banner-playback");
    expect(playback.attributes("aria-label")).toBe("已按系统偏好关闭自动轮播");
    expect(playback.attributes("disabled")).toBeDefined();
    expect(playback.attributes("aria-disabled")).toBe("true");

    // 禁用态点击不启动自动播放：暂停态不变，也不排任何 interval。
    expect(vi.getTimerCount()).toBe(0);
    await playback.trigger("click");
    expect(vi.getTimerCount()).toBe(0);
    expect(wrapper.get(".banner-playback").attributes("aria-label")).toBe(
      "已按系统偏好关闭自动轮播",
    );

    await vi.advanceTimersByTimeAsync(6000);
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");

    wrapper.unmount();
  });

  it("显式静态展示（间隔 ≤ 0）同样不摆按了没反应的播放控件", async () => {
    const wrapper = mount(BannerCarousel, {
      props: { banners: banners as never, autoPlayInterval: 0 },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    expect(wrapper.find(".banner-playback").exists()).toBe(false);

    wrapper.unmount();
  });
});

/**
 * 预载下一张（#432）：空闲时用 `new Image()` 拉下一张封面，
 * 不占首屏最大一张图的加载带宽，也不重复预载当前这张。
 */
describe("BannerCarousel：预载下一张", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  /** 假图片构造器：只记录被拉取的地址，不真的发请求。 */
  function stubImageLoader(): string[] {
    const loaded: string[] = [];
    class FakeImage {
      decoding = "";
      set src(value: string) {
        loaded.push(value);
      }
    }
    vi.stubGlobal("Image", FakeImage);
    // 让预载走 rAF 兜底（happy-dom 没有 requestIdleCallback 时同理）。
    vi.stubGlobal("requestIdleCallback", undefined);
    return loaded;
  }

  function mountStatic() {
    return mount(BannerCarousel, {
      props: { banners: banners as never, autoPlayInterval: 0 },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });
  }

  it("首屏主图加载时不抢跑：预载推迟到空闲回调，挂载当下不拉任何图", async () => {
    const loaded = stubImageLoader();
    const wrapper = mountStatic();

    // 挂载即有下一张，但预载必须等空闲 —— 不跟首屏最大一张抢带宽。
    expect(loaded).toEqual([]);

    await vi.advanceTimersByTimeAsync(20);

    expect(loaded).toContain("https://image.example.com/b2.png");
    expect(loaded).not.toContain("https://image.example.com/b1.png");

    wrapper.unmount();
  });

  it("手动换图后跟着新的当前索引预载（始终只预载下一张）", async () => {
    const loaded = stubImageLoader();
    const wrapper = mountStatic();

    await wrapper.findAll(".banner-dot")[1]?.trigger("click");
    await vi.advanceTimersByTimeAsync(20);

    expect(loaded).toContain("https://image.example.com/b3.png");
    expect(loaded).not.toContain("https://image.example.com/b1.png");

    wrapper.unmount();
  });

  it("只有一张时不预载（没有下一张可拉）", async () => {
    const loaded = stubImageLoader();
    const wrapper = mount(BannerCarousel, {
      props: { banners: banners.slice(0, 1) as never, autoPlayInterval: 0 },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    await vi.advanceTimersByTimeAsync(20);
    expect(loaded).toEqual([]);

    wrapper.unmount();
  });
});

describe("BannerCarousel：水平滑动手势", () => {
  function dispatchSwipe(
    el: Element,
    from: { x: number; y: number },
    to: { x: number; y: number },
  ) {
    el.dispatchEvent(
      new PointerEvent("pointerdown", {
        bubbles: true,
        pointerId: 1,
        button: 0,
        clientX: from.x,
        clientY: from.y,
      }),
    );
    el.dispatchEvent(
      new PointerEvent("pointerup", {
        bubbles: true,
        pointerId: 1,
        button: 0,
        clientX: to.x,
        clientY: to.y,
      }),
    );
  }

  it("左滑切下一张，右滑切上一张", async () => {
    const wrapper = mount(BannerCarousel, {
      props: { banners: banners as never, autoPlayInterval: 0 },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    const photo = wrapper.get(".banner-photo").element;
    dispatchSwipe(photo, { x: 200, y: 100 }, { x: 130, y: 105 });
    await wrapper.vm.$nextTick();
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b2.png");

    dispatchSwipe(photo, { x: 130, y: 100 }, { x: 210, y: 102 });
    await wrapper.vm.$nextTick();
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");

    wrapper.unmount();
  });

  it("以纵向滚动为主的手势不切图", async () => {
    const wrapper = mount(BannerCarousel, {
      props: { banners: banners as never, autoPlayInterval: 0 },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    const photo = wrapper.get(".banner-photo").element;
    dispatchSwipe(photo, { x: 200, y: 100 }, { x: 170, y: 190 });
    await wrapper.vm.$nextTick();
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");

    wrapper.unmount();
  });

  it("单张轮播忽略水平滑动", async () => {
    const wrapper = mount(BannerCarousel, {
      props: { banners: banners.slice(0, 1) as never, autoPlayInterval: 0 },
      global: { stubs: { NuxtLink: NuxtLinkStub } },
    });

    const photo = wrapper.get(".banner-photo").element;
    dispatchSwipe(photo, { x: 200, y: 100 }, { x: 120, y: 100 });
    await wrapper.vm.$nextTick();
    expect(wrapper.get(".banner-stage img").attributes("src")).toContain("b1.png");

    wrapper.unmount();
  });
});
