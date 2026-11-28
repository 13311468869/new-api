// 客户定价展示用的折扣文案工具（纯函数，便于单测）
import { WILDCARD_MODEL } from '../types'

/** 0.45 → 4.5折；1 及以上不在此函数处理 */
export function zheLabel(rate: number): string {
  const zhe = Math.round(rate * 100) / 10
  return `${zhe}折`
}

/** 折扣列文案：>=1 原价、<=0 免费、其余按折展示；缺失值按原价 */
export function rateLabel(discountRatio: number | null | undefined): string {
  if (discountRatio == null) return '原价'
  const rate = Number(discountRatio)
  if (!Number.isFinite(rate) || rate >= 1) return '原价'
  if (rate <= 0) return '免费'
  return zheLabel(rate)
}

/** 是否为通配（全模型默认）行 */
export function isWildcardModel(modelName: string): boolean {
  return modelName === WILDCARD_MODEL
}
