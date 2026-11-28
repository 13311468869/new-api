import { describe, expect, it } from 'vitest'

import { rateLabel, zheLabel } from '../lib/rate'

describe('zheLabel 折数文案', () => {
  it('0.56 → 5.6折', () => {
    expect(zheLabel(0.56)).toBe('5.6折')
  })
  it('0.5 → 5折（不显示多余小数）', () => {
    expect(zheLabel(0.5)).toBe('5折')
  })
  it('0.456 → 4.6折（保留一位小数并四舍五入）', () => {
    expect(zheLabel(0.456)).toBe('4.6折')
  })
  it('0.01 → 0.1折', () => {
    expect(zheLabel(0.01)).toBe('0.1折')
  })
})

describe('rateLabel 折扣列文案', () => {
  it('0.56 → 5.6折', () => {
    expect(rateLabel(0.56)).toBe('5.6折')
  })
  it('1 → 原价', () => {
    expect(rateLabel(1)).toBe('原价')
  })
  it('大于 1（历史脏数据）→ 原价', () => {
    expect(rateLabel(1.2)).toBe('原价')
  })
  it('0 → 免费', () => {
    expect(rateLabel(0)).toBe('免费')
  })
  it('负数 → 免费', () => {
    expect(rateLabel(-0.5)).toBe('免费')
  })
  it('null / undefined / NaN → 原价', () => {
    expect(rateLabel(null)).toBe('原价')
    expect(rateLabel(undefined)).toBe('原价')
    expect(rateLabel(Number.NaN)).toBe('原价')
  })
  it('字符串数字也按折扣处理', () => {
    expect(rateLabel('0.5' as unknown as number)).toBe('5折')
  })
})
