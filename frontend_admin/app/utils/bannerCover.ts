import type { BannerWritePayload } from '~/types/api'

import { bannerTitleText } from './bannerTitle'

/**
 * 轮播封面上传与写入的编排算术（#49；#200 上传前定形；#204 取景退场）。
 *
 * 为什么把这几步从页面里抽出来：页面里真正会出错的两处都不是渲染，而是
 *   1. 上传返回缺 `image_id` 时，会不会仍然创建一条没有封面的轮播；
 *   2. 更新（改标题）是整体替换，漏带字段会不会把该行其余值清掉。
 * 这两处都写成纯函数或可注入依赖的编排，页面只负责把用户动作接上。
 *
 * 封面在 #200 起就改成"上传前定形"（`~/utils/imageShaping` 的 `shapeForUpload`，
 * 两端同一份实现），#204 起取景窗与 crop 载荷一并退场：这里的请求体不再有
 * 任何取景参数，尺寸探针只服务于列表里的"封面尺寸"读数。
 */

/** 像素尺寸（封面或原图）。 */
export interface ImageSize {
  width: number
  height: number
}

/** 创建轮播的入参：标题总是显式带上（标题可空，封面已在客户端定形成 16:9）。 */
export function buildBannerCreatePayload(input: {
  coverImageId: string
  title?: string | null
  href: string
  show: boolean
}): BannerWritePayload {
  return {
    cover_image_id: input.coverImageId,
    title: bannerTitleText(input.title),
    href: input.href,
    show: input.show,
  }
}

/**
 * 浏览器 `Image` 的尺寸探针。
 *
 * 只要求三件浏览器真有的事：赋值 `src`、监听 `load` / `error`、读自然宽高。
 * 抽成接口是为了在 happy-dom 里不真的发图片请求也能覆盖"读到了"和"读不到"两条路径。
 */
export interface ImageSizeProbe {
  naturalWidth: number
  naturalHeight: number
  src: string
  addEventListener(type: 'load' | 'error', listener: () => void): void
}

/**
 * 在浏览器本地读一张图的像素尺寸（不经过后端、不先上传）。
 *
 * 读不到（文件损坏、格式不支持、加载失败）返回 `null`——调用方据此显示"尺寸未知"，
 * 而不是拿 0×0 冒充。
 */
export function readImageSize(url: string, createProbe: () => ImageSizeProbe): Promise<ImageSize | null> {
  return new Promise((resolve) => {
    const probe = createProbe()

    probe.addEventListener('load', () => {
      const size = { width: probe.naturalWidth, height: probe.naturalHeight }
      resolve(isPositiveSize(size) ? size : null)
    })
    probe.addEventListener('error', () => resolve(null))

    probe.src = url
  })
}

/** 正尺寸（像素宽高必须是有穷的正数）；0×0 视为"没读到"。 */
function isPositiveSize(size: ImageSize): boolean {
  return (
    Number.isFinite(size.width) &&
    Number.isFinite(size.height) &&
    size.width > 0 &&
    size.height > 0
  )
}

/** 列表里的"封面尺寸"：宽 × 高；尺寸读不到时返回 null。 */
export interface BannerCoverSizeView {
  width: number
  height: number
  label: string
}

/**
 * 把尺寸收成列表要显示的值。
 *
 * #204 起不再判"比例是否合规"：上传前就定形成 16:9，历史封面也不再提供
 * 重新取景的入口，列表只做纯粹的尺寸读数。
 */
export function describeBannerCoverSize(
  size: ImageSize | null | undefined,
): BannerCoverSizeView | null {
  if (!size || !isPositiveSize(size)) return null
  return {
    width: size.width,
    height: size.height,
    label: `${size.width} × ${size.height}`,
  }
}

// 「只改标题」那条路径（`buildBannerTitlePayload` / `saveBannerTitle`）随 #330 删除：
// 新增与编辑现在共用 `BannerFormModal`，更新走的是完整表单的整体替换，
// 不再存在"标题单独写一次"的入口。请求体仍由 `buildBannerCreatePayload` 生成。

